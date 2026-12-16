package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"github.com/vioira/viorka/internal/auth"
	"github.com/vioira/viorka/internal/realtime"
	"github.com/vioira/viorka/internal/settings"
	"slices"
	"strings"
	"time"
)

func (s *Store) InitSettings(ctx context.Context, origin string) error {
	origin, ok := settings.NormalizeOrigin(origin)
	if !ok {
		return auth.ErrInvalid
	}
	_, e := s.db.ExecContext(ctx, `INSERT INTO system_settings(id,revision,panel_name,public_origin,realtime_updates,auto_backup) VALUES(1,1,'Viorka',?,1,0) ON CONFLICT DO NOTHING`, origin)
	if e != nil {
		return e
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return err
	}
	defer tx.Rollback()
	s.monitoringCache.alerts.Store(nil)
	_, err = s.cachedAlertConfig(ctx, tx)
	return err
}
func (s *Store) Settings(ctx context.Context) (settings.Config, error) {
	var v settings.Config
	var targets, names string
	var display sql.NullString
	e := s.db.QueryRowContext(ctx, `SELECT revision,panel_name,public_origin,heartbeat_timeout_seconds,realtime_updates,offline_alert_minutes,
		subscription_portal_header,auto_backup,tcp_probe_targets,tcp_probe_names,tcp_probe_display_targets,tcp_probe_concurrency,tcp_probe_low_resource_concurrency
		FROM system_settings WHERE id=1`).Scan(&v.Revision, &v.PanelName, &v.PublicOrigin, &v.HeartbeatTimeoutSeconds, &v.RealtimeUpdates, &v.OfflineAlertMinutes,
		&v.SubscriptionPortalHeader, &v.AutoBackup, &targets, &names, &display, &v.TCPProbeConcurrency, &v.TCPProbeLowResourceConcurrency)
	if e == nil {
		e = json.Unmarshal([]byte(targets), &v.TCPProbeTargets)
	}
	if e == nil {
		e = json.Unmarshal([]byte(names), &v.TCPProbeNames)
	}
	if e == nil && display.Valid {
		e = json.Unmarshal([]byte(display.String), &v.TCPProbeDisplayTargets)
	}
	return v, e
}
func (s *Store) SaveSettings(ctx context.Context, actor string, v settings.Config) error {
	origin, ok := settings.NormalizeOrigin(v.PublicOrigin)
	if !ok || !v.ValidProbeConcurrency() || !v.ValidTCPProbes() {
		return auth.ErrInvalid
	}
	v.PublicOrigin = origin
	tx, e := s.db.BeginTx(ctx, nil)
	if e != nil {
		return e
	}
	defer tx.Rollback()
	var oldRaw, oldNames, oldOrigin string
	var oldDelay, oldConcurrency, oldLowResourceConcurrency int
	if e = tx.QueryRowContext(ctx, `SELECT tcp_probe_targets,tcp_probe_names,public_origin,offline_alert_minutes,tcp_probe_concurrency,tcp_probe_low_resource_concurrency
		FROM system_settings WHERE id=1`).Scan(&oldRaw, &oldNames, &oldOrigin, &oldDelay, &oldConcurrency, &oldLowResourceConcurrency); e != nil {
		return e
	}
	if strings.HasPrefix(oldOrigin, "https://") && !strings.HasPrefix(origin, "https://") {
		return auth.ErrInvalid
	}
	var oldTargets []string
	if e = json.Unmarshal([]byte(oldRaw), &oldTargets); e != nil {
		return e
	}
	targets := v.TCPProbeTargets
	if targets == nil {
		targets = []string{}
	}
	raw, e := json.Marshal(targets)
	if e != nil {
		return e
	}
	names := v.TCPProbeNames
	if names == nil {
		names = []string{}
	}
	rawNames, e := json.Marshal(names)
	if e != nil {
		return e
	}
	var display any
	if v.TCPProbeDisplayTargets != nil {
		rawDisplay, err := json.Marshal(v.TCPProbeDisplayTargets)
		if err != nil {
			return err
		}
		display = string(rawDisplay)
	}
	changes := []realtime.Change{{Kind: "settings"}}
	r, e := tx.ExecContext(ctx, `UPDATE system_settings SET revision=revision+1,panel_name=?,public_origin=?,heartbeat_timeout_seconds=?,realtime_updates=?,
		offline_alert_minutes=?,subscription_portal_header=?,auto_backup=?,tcp_probe_targets=?,tcp_probe_names=?,tcp_probe_display_targets=?,
		tcp_probe_concurrency=?,tcp_probe_low_resource_concurrency=? WHERE id=1 AND revision=?`,
		v.PanelName, v.PublicOrigin, v.HeartbeatTimeoutSeconds, v.RealtimeUpdates, v.OfflineAlertMinutes, v.SubscriptionPortalHeader, v.AutoBackup,
		string(raw), string(rawNames), display, v.TCPProbeConcurrency, v.TCPProbeLowResourceConcurrency, v.Revision)
	if e != nil {
		return e
	}
	n, e := r.RowsAffected()
	if e != nil {
		return e
	}
	if n != 1 {
		return auth.ErrConflict
	}
	if oldOrigin != v.PublicOrigin {
		if _, e = tx.ExecContext(ctx, `UPDATE nodes SET origin_migration=CASE WHEN origin_capable=0 THEN 'upgrade_required' ELSE 'pending' END WHERE state!='disabled' AND EXISTS(SELECT 1 FROM agent_credentials c WHERE c.node_id=nodes.id AND c.status='active')`); e != nil {
			return e
		}
		changes = append(changes, realtime.Change{Kind: "nodes"})
	}
	if oldDelay != v.OfflineAlertMinutes {
		if _, e = tx.ExecContext(ctx, "UPDATE alert_config SET revision=revision+1 WHERE id=1"); e != nil {
			return e
		}
	}
	if v.OfflineAlertMinutes == 0 {
		if _, e = tx.ExecContext(ctx, "DELETE FROM alert_states WHERE rule_id='node-offline'"); e != nil {
			return e
		}
		if _, e = tx.ExecContext(ctx, "UPDATE nodes SET offline_alert_since=NULL WHERE offline_alert_since IS NOT NULL"); e != nil {
			return e
		}
	}
	concurrencyChanged := oldConcurrency != v.TCPProbeConcurrency || oldLowResourceConcurrency != v.TCPProbeLowResourceConcurrency
	if concurrencyChanged || !slices.Equal(oldTargets, targets) || oldNames != string(rawNames) {
		// Independent targets still use global concurrency. A single upsert also
		// advances inheriting nodes only once when both settings change together.
		rows, err := tx.QueryContext(ctx, `INSERT INTO node_telemetry_settings(node_id,revision,collection_seconds,http_report_seconds,wss_report_seconds,connection_mode)
			SELECT id,2,30,60,2,'auto_http_wss' FROM nodes WHERE true
			ON CONFLICT(node_id) DO UPDATE SET revision=node_telemetry_settings.revision+1,result_json=NULL,probe_delivery=NULL,probe_concurrency_delivered=0
			WHERE ?=1 OR node_telemetry_settings.tcp_probe_json IS NULL
			RETURNING node_id,revision`, concurrencyChanged)
		if err != nil {
			return err
		}
		for rows.Next() {
			var node string
			var revision uint64
			if err = rows.Scan(&node, &revision); err != nil {
				rows.Close()
				return err
			}
			changes = append(changes, realtime.Change{Kind: "telemetry_settings", NodeID: node, Revision: revision})
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return err
		}
	}
	if _, e = tx.ExecContext(ctx, `UPDATE backup_policy SET enabled=?,revision=revision+1 WHERE id=1 AND enabled<>?`, v.AutoBackup, v.AutoBackup); e != nil {
		return e
	}
	if e = audit(ctx, tx, actor, "settings.update", "settings", "1"); e != nil {
		return e
	}
	return s.commitChanges(tx, changes...)
}

// Every inbox read, including a read-state mutation, resolves the current audience.
const notificationAudience = ` FROM notifications n JOIN users recipient ON recipient.id=? AND recipient.disabled=0
 AND recipient.role IN ('viewer','operator','admin')
 AND (n.target_user_id IS NULL OR n.target_user_id=recipient.id)
 AND (recipient.role='admin' OR n.min_role='viewer' OR (recipient.role='operator' AND n.min_role='operator')) `

func (s *Store) Notifications(ctx context.Context, user string) ([]settings.Notification, error) {
	rows, e := s.db.QueryContext(ctx, `SELECT n.id,coalesce(n.node_id,''),coalesce(node.name,''),n.created_at,n.title,n.event_kind,n.message,EXISTS(SELECT 1 FROM notification_reads r WHERE r.notification_id=n.id AND r.user_id=recipient.id)`+notificationAudience+` LEFT JOIN nodes node ON node.id=n.node_id ORDER BY n.created_at DESC,n.id DESC LIMIT 100`, user)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	items := []settings.Notification{}
	for rows.Next() {
		var v settings.Notification
		if e = rows.Scan(&v.ID, &v.NodeID, &v.NodeName, &v.CreatedAt, &v.Title, &v.EventKind, &v.Message, &v.Read); e != nil {
			return nil, e
		}
		items = append(items, v)
	}
	return items, rows.Err()
}
func (s *Store) AuditSystem(ctx context.Context, actor, action, id string) error {
	tx, e := s.db.BeginTx(ctx, nil)
	if e != nil {
		return e
	}
	defer tx.Rollback()
	if e = audit(ctx, tx, actor, action, "backup", id); e != nil {
		return e
	}
	return s.commitAlertEvents(tx, action == "backup.manual.failed")
}

// A stale heartbeat is always reflected in inventory. The preference only controls notification creation.
func (s *Store) SetNotificationRead(ctx context.Context, user, id string, read bool) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var exists int
	if err = tx.QueryRowContext(ctx, "SELECT 1"+notificationAudience+"WHERE n.id=?", user, id).Scan(&exists); errors.Is(err, sql.ErrNoRows) {
		return auth.ErrNotFound
	} else if err != nil {
		return err
	}
	if read {
		_, err = tx.ExecContext(ctx, "INSERT INTO notification_reads(user_id,notification_id) VALUES(?,?) ON CONFLICT DO NOTHING", user, id)
	} else {
		_, err = tx.ExecContext(ctx, "DELETE FROM notification_reads WHERE user_id=? AND notification_id=?", user, id)
	}
	if err != nil {
		return err
	}
	return s.commitChanges(tx, realtime.Change{Kind: "notifications", UserID: user})
}

// MarkNotificationsRead commits the explicitly selected window atomically.
// Notifications arriving after the user's snapshot remain unread.
func (s *Store) MarkNotificationsRead(ctx context.Context, user string, ids []string) error {
	if len(ids) == 0 || len(ids) > 100 {
		return auth.ErrInvalid
	}
	placeholders := strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",")
	args := make([]any, len(ids)+1)
	args[0] = user
	for i, id := range ids {
		args[i+1] = id
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var count int
	if err = tx.QueryRowContext(ctx, "SELECT count(*)"+notificationAudience+"WHERE n.id IN ("+placeholders+")", args...).Scan(&count); err != nil {
		return err
	}
	if count != len(ids) {
		return auth.ErrNotFound
	}
	values := append([]any{user}, args...)
	if _, err = tx.ExecContext(ctx, "INSERT INTO notification_reads(user_id,notification_id) SELECT ?,n.id"+notificationAudience+"WHERE n.id IN ("+placeholders+") ON CONFLICT DO NOTHING", values...); err != nil {
		return err
	}
	return s.commitChanges(tx, realtime.Change{Kind: "notifications", UserID: user})
}

// HeartbeatTimeout reads the current policy so existing connections observe edits.
func (s *Store) HeartbeatTimeout(ctx context.Context) (time.Duration, error) {
	var seconds int
	err := s.db.QueryRowContext(ctx, `SELECT coalesce((SELECT heartbeat_timeout_seconds FROM system_settings WHERE id=1),60)`).Scan(&seconds)
	return time.Duration(seconds) * time.Second, err
}
