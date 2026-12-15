package storage

import (
	"context"
	"crypto/subtle"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"github.com/vioira/viorka/internal/alerts"
	"github.com/vioira/viorka/internal/auth"
	"github.com/vioira/viorka/internal/realtime"
)

type alertReader interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func readAlertConfig(ctx context.Context, q alertReader) (alerts.Config, error) {
	var raw string
	var rev, delay int
	err := q.QueryRowContext(ctx, `SELECT config_json,alert_config.revision,COALESCE((SELECT offline_alert_minutes FROM system_settings WHERE id=1),0) FROM alert_config WHERE id=1`).Scan(&raw, &rev, &delay)
	c := alerts.Defaults()
	if err != nil {
		return c, err
	}
	if raw != "" {
		if err = json.Unmarshal([]byte(raw), &c); err != nil {
			return c, err
		}
	}
	for i, r := range c.Rules {
		if r.ID == alerts.Builtin {
			c.Rules[i].Enabled = delay > 0
			if delay > 0 {
				c.Rules[i].WindowMinutes = delay
			}
		}
	}
	c.Revision = rev
	c.Silences, err = loadSilences(ctx, q)
	return c, err
}
func (s *Store) AlertSettings(ctx context.Context) (alerts.View, error) {
	tx, e := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if e != nil {
		return alerts.View{}, e
	}
	defer tx.Rollback()
	c, e := readAlertConfig(ctx, tx)
	v := alerts.View{Config: c, Delivery: map[string]alerts.DeliveryStatus{}, Credentials: map[string]bool{}, Queues: map[string]alerts.DeliveryQueue{}}
	if e != nil {
		return v, e
	}
	// A new entry can overwrite last_state and be due before a retry at the
	// front of the queue. Only the FIFO head can be dispatched.
	rows, e := tx.QueryContext(ctx, `
		SELECT c.id,c.secret_encrypted!='',c.last_state,c.last_at,c.last_detail,
		       coalesce(q.pending,0),q.oldest_ms,d.id,d.attempts,d.due_ms
		FROM alert_channels c
		LEFT JOIN (
			SELECT channel_id,count(*) AS pending,min(created_ms) AS oldest_ms,min(position) AS head
			FROM alert_deliveries GROUP BY channel_id
		) q ON q.channel_id=c.id
		LEFT JOIN alert_deliveries d ON d.channel_id=c.id AND d.position=q.head`)
	if e != nil {
		return v, e
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var has bool
		var d alerts.DeliveryStatus
		var q alerts.DeliveryQueue
		var head sql.NullString
		var oldest, attempts, due sql.NullInt64
		if e = rows.Scan(&id, &has, &d.State, &d.At, &d.Detail, &q.Pending, &oldest, &head, &attempts, &due); e != nil {
			return v, e
		}
		if oldest.Valid {
			q.OldestAt = at(time.UnixMilli(oldest.Int64))
		}
		if due.Valid && attempts.Int64 > 0 && attempts.Int64 < maxAlertAttempts {
			if active, _ := s.alertSending.Load(head.String); active != int(attempts.Int64) {
				q.NextRetryAt = at(time.UnixMilli(due.Int64))
			}
		}
		v.Queues[id] = q
		v.Credentials[id] = has
		if d.State != "" {
			v.Delivery[id] = d
		}
	}
	return v, rows.Err()
}

// The Bark device key selects the recipient even when the server URL is unchanged.
// Re-entering the same key must preserve the channel's pending notifications.
func (s *Store) barkDeviceChanged(ctx context.Context, tx *sql.Tx, id, key string) (bool, error) {
	var encrypted string
	if err := tx.QueryRowContext(ctx, "SELECT secret_encrypted FROM alert_channels WHERE id=?", id).Scan(&encrypted); err != nil {
		return false, err
	}
	if encrypted == "" { // A restored channel has no saved credential.
		return true, nil
	}
	previous, err := s.openEngine("notification/"+id, encrypted)
	if err != nil {
		return false, err
	}
	defer clear(previous)
	return subtle.ConstantTimeCompare(previous, []byte(key)) != 1, nil
}

func (s *Store) SaveAlertSettings(ctx context.Context, actor string, edit alerts.Edit) error {
	s.alertConfigMu.Lock()
	defer s.alertConfigMu.Unlock()
	c := edit.Config
	tx, e := s.db.BeginTx(ctx, nil)
	if e != nil {
		return e
	}
	defer tx.Rollback()
	res, e := tx.ExecContext(ctx, "UPDATE alert_config SET revision=revision+1 WHERE id=1 AND revision=?", c.Revision)
	if e != nil {
		return e
	}
	if n, e := res.RowsAffected(); e != nil {
		return e
	} else if n != 1 {
		return auth.ErrConflict
	}
	old, e := readAlertConfig(ctx, tx)
	if e != nil {
		return e
	}
	if c.Silences == nil {
		c.Silences = old.Silences
	}
	if e = c.Validate(); e != nil {
		return e
	}
	prior := map[string]alerts.Channel{}
	for _, ch := range old.Channels {
		prior[ch.ID] = ch
	}
	for id, n := range edit.ExpectedCancellations {
		if _, exists := prior[id]; !exists || n < 0 || n > 1000 {
			return auth.ErrInvalid
		}
	}
	cancelled := map[string]int64{}
	cancelQueue := func(id string) error {
		result, err := tx.ExecContext(ctx, "DELETE FROM alert_deliveries WHERE channel_id=?", id)
		if err != nil {
			return err
		}
		cancelled[id], err = result.RowsAffected()
		return err
	}
	for id := range edit.Secrets {
		if !slices.ContainsFunc(c.Channels, func(ch alerts.Channel) bool { return ch.ID == id }) {
			return auth.ErrInvalid
		}
	}
	for _, ch := range c.Channels {
		p, exists := prior[ch.ID]
		delete(prior, ch.ID)
		secret := edit.Secrets[ch.ID]
		if secret != "" && !ch.ValidSecret(secret) {
			return auth.ErrInvalid
		}
		targetChanged := p.Kind != ch.Kind || p.Target != ch.Target || p.TopicID != ch.TopicID || p.Proxy != ch.Proxy || p.SMTPServer != ch.SMTPServer || p.SMTPFrom != ch.SMTPFrom || p.SMTPUser != ch.SMTPUser
		if exists && !targetChanged && ch.Kind == "bark" && secret != "" {
			targetChanged, e = s.barkDeviceChanged(ctx, tx, ch.ID, secret)
			if e != nil {
				return e
			}
		}
		// A write-only webhook URL may itself select a new recipient.
		if exists && (targetChanged || secret != "" && ch.Target == "") {
			if e = cancelQueue(ch.ID); e != nil {
				return e
			}
			if _, e = tx.ExecContext(ctx, "UPDATE alert_channels SET last_state='',last_at='',last_detail='' WHERE id=?", ch.ID); e != nil {
				return e
			}
			if secret == "" && (p.Kind != ch.Kind || ch.Kind == "bark" || ch.Kind == "smtp") {
				return auth.ErrInvalid
			}
		}
		if secret != "" {
			enc, e := s.sealEngine("notification/"+ch.ID, []byte(secret))
			if e != nil {
				return e
			}
			if _, e = tx.ExecContext(ctx, `INSERT INTO alert_channels(id,secret_encrypted) VALUES(?,?) ON CONFLICT(id) DO UPDATE SET secret_encrypted=excluded.secret_encrypted`, ch.ID, enc); e != nil {
				return e
			}
		} else if !exists {
			return auth.ErrInvalid
		}
	}
	for id := range prior {
		if e = cancelQueue(id); e != nil {
			return e
		}
		if _, e = tx.ExecContext(ctx, "DELETE FROM alert_channels WHERE id=?", id); e != nil {
			return e
		}
	}
	priorRules := map[string]alerts.Rule{}
	for _, r := range old.Rules {
		priorRules[r.ID] = r
	}
	var delay int
	validatedNodes := map[string]bool{}
	nowMS := time.Now().UnixMilli()
	for i, r := range c.Rules {
		p, exists := priorRules[r.ID]
		if r.ID == alerts.Builtin && r.Enabled {
			delay = r.WindowMinutes
		}
		if exists && p.SameCondition(r) {
			delete(priorRules, r.ID)
			c.Rules[i].Since = p.Since
		} else {
			c.Rules[i].Since = nowMS
		}
		for _, category := range r.Categories {
			if slices.Contains(p.Categories, category) {
				continue
			}
			var present bool
			if e = tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM node_categories WHERE id=?)", category).Scan(&present); e != nil {
				return e
			}
			if !present {
				return auth.ErrInvalid
			}
		}
		for _, node := range r.Nodes {
			if validatedNodes[node] || slices.Contains(p.Nodes, node) {
				continue
			}
			var present int
			if e = tx.QueryRowContext(ctx, "SELECT 1 FROM nodes WHERE id=?", node).Scan(&present); errors.Is(e, sql.ErrNoRows) {
				return auth.ErrInvalid
			} else if e != nil {
				return e
			}
			validatedNodes[node] = true
		}
	}
	for id := range priorRules {
		if _, e = tx.ExecContext(ctx, "DELETE FROM alert_states WHERE rule_id=?", id); e != nil {
			return e
		}
	}
	if _, e = tx.ExecContext(ctx, "UPDATE system_settings SET revision=revision+1,offline_alert_minutes=? WHERE id=1 AND offline_alert_minutes!=?", delay, delay); e != nil {
		return e
	}
	if delay == 0 {
		if _, e = tx.ExecContext(ctx, "UPDATE nodes SET offline_alert_since=NULL WHERE offline_alert_since IS NOT NULL"); e != nil {
			return e
		}
	}
	if e = saveSilences(ctx, tx, c.Silences); e != nil {
		return e
	}
	c.Silences = nil
	raw, e := json.Marshal(c)
	if e != nil {
		return e
	}
	if _, e = tx.ExecContext(ctx, "UPDATE alert_config SET config_json=? WHERE id=1", string(raw)); e != nil {
		return e
	}
	if e = audit(ctx, tx, actor, "notifications.configure", "settings", "notifications"); e != nil {
		return e
	}
	// Check only after validating the whole edit. Re-entering the saved Bark
	// key cancels nothing, and a mismatch rolls back the entire transaction.
	for id, n := range edit.ExpectedCancellations {
		if cancelled[id] != int64(n) {
			return alerts.ErrQueueChanged
		}
	}
	return s.commitChanges(tx, realtime.Change{Kind: "settings"})
}

// An empty node selector means every node. Disable rules whose final explicit
// target was removed before persisting the new scope.
func removeAlertNode(ctx context.Context, tx *sql.Tx, node string) (bool, error) {
	cfg, err := readAlertConfig(ctx, tx)
	if err != nil {
		return false, err
	}
	changed := false
	for i := range cfg.Rules {
		r := &cfg.Rules[i]
		idx := slices.Index(r.Nodes, node)
		if idx < 0 {
			continue
		}
		changed = true
		r.Nodes = slices.Delete(r.Nodes, idx, idx+1)
		if len(r.Nodes) == 0 {
			r.Enabled = false
			if r.ID == alerts.Builtin {
				if _, err = tx.ExecContext(ctx, "UPDATE system_settings SET offline_alert_minutes=0,revision=revision+1 WHERE id=1 AND offline_alert_minutes!=0"); err != nil {
					return false, err
				}
				if _, err = tx.ExecContext(ctx, "UPDATE nodes SET offline_alert_since=NULL WHERE offline_alert_since IS NOT NULL"); err != nil {
					return false, err
				}
			}
		}
	}
	if !changed {
		return false, nil
	}
	cfg.Revision++
	cfg.Silences = nil
	raw, err := json.Marshal(cfg)
	if err != nil {
		return false, err
	}
	_, err = tx.ExecContext(ctx, "UPDATE alert_config SET revision=?,config_json=? WHERE id=1", cfg.Revision, string(raw))
	return true, err
}
