package storage

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/vioira/viorka/internal/auth"
	"github.com/vioira/viorka/internal/subscription"
)

type storedServiceRef struct {
	ref         subscription.ServiceRef
	invalidated bool
	assignedAt  string
}

func subscriptionBaseTx(ctx context.Context, tx *sql.Tx, actor, id string, write bool) (subscription.Subscription, error) {
	var v subscription.Subscription
	if id == "" || len(id) > 128 {
		return v, subscription.ErrInvalid
	}
	var admin bool
	var err error
	if write {
		admin, err = subscriptionActor(ctx, tx, actor, false)
	} else {
		admin, err = subscriptionViewer(ctx, tx, actor)
	}
	if err != nil {
		return v, err
	}
	err = tx.QueryRowContext(ctx, `SELECT s.id,s.user_id,s.name,s.owner_id,s.mihomo_port,s.version,s.created_at,s.updated_at,s.token_hash IS NULL,o.deleted_at!='' FROM subscriptions s JOIN users o ON o.id=s.owner_id WHERE s.id=?`, id).Scan(&v.ID, &v.UserID, &v.Name, &v.OwnerID, &v.Port, &v.Version, &v.CreatedAt, &v.UpdatedAt, &v.Revoked, &v.OwnerRetired)
	if errors.Is(err, sql.ErrNoRows) {
		return v, subscription.ErrNotFound
	}
	if err != nil {
		return v, err
	}
	if !admin && v.OwnerID != actor {
		return v, subscription.ErrForbidden
	}
	return v, nil
}

func subscriptionRefsTx(ctx context.Context, tx *sql.Tx, id string) ([]storedServiceRef, error) {
	rows, err := tx.QueryContext(ctx, `SELECT node_id,engine_id,service_id,invalidated,assigned_at FROM subscription_service_links WHERE subscription_id=? ORDER BY position`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []storedServiceRef{}
	for rows.Next() {
		var item storedServiceRef
		if err = rows.Scan(&item.ref.NodeID, &item.ref.EngineID, &item.ref.ServiceID, &item.invalidated, &item.assignedAt); err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

func subscriptionRulesTx(ctx context.Context, tx *sql.Tx, id string) ([]subscription.Rule, error) {
	rows, err := tx.QueryContext(ctx, `SELECT `+subscriptionRuleColumns+` FROM subscription_rules r JOIN subscription_rule_links l ON l.rule_id=r.id WHERE l.subscription_id=? ORDER BY `+subscriptionRuleOrder, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []subscription.Rule{}
	for rows.Next() {
		v, err := scanSubscriptionRule(rows)
		if err != nil {
			return nil, err
		}
		items = append(items, v)
	}
	return items, rows.Err()
}

func subscriptionLastAccessTx(ctx context.Context, tx *sql.Tx, id string) (*subscription.AccessSummary, error) {
	var last subscription.AccessSummary
	err := tx.QueryRowContext(ctx, `SELECT at,format,result FROM subscription_accesses WHERE subscription_id=? ORDER BY id DESC LIMIT 1`, id).Scan(&last.At, &last.Format, &last.Result)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return &last, err
}

func (s *Store) subscriptionDetailTx(ctx context.Context, tx *sql.Tx, actor, id string, write bool) (subscription.Subscription, error) {
	v, err := subscriptionBaseTx(ctx, tx, actor, id, write)
	if err != nil {
		return v, err
	}
	v.LastAccess, err = subscriptionLastAccessTx(ctx, tx, id)
	if err != nil {
		return v, err
	}
	rules, err := subscriptionRulesTx(ctx, tx, id)
	if err != nil {
		return v, err
	}
	v.RuleIDs = make([]string, 0, len(rules))
	for _, rule := range rules {
		v.RuleIDs = append(v.RuleIDs, rule.ID)
	}
	v.Services, err = s.subscriptionServiceViewsTx(ctx, tx, id, v.OwnerID)
	return v, err
}

// Export checks the owner and all selected nodes before reading credentials.
// Use the same preflight for the console and portal. A failed preflight must
// not advertise a working link for another selection on the same subscription.
func (s *Store) subscriptionServiceViewsTx(ctx context.Context, tx *sql.Tx, id, owner string) ([]subscription.ServiceView, error) {
	ctx = withExportReads(ctx, tx, owner)
	refs, err := subscriptionRefsTx(ctx, tx, id)
	if err != nil {
		return nil, err
	}
	_, err = subscriptionActor(ctx, tx, owner, false)
	if err == nil {
		err = checkSubscriptionRefAccessTx(ctx, tx, owner, refs)
	}
	if err != nil && !errors.Is(err, subscription.ErrForbidden) {
		return nil, err
	}
	views := make([]subscription.ServiceView, 0, len(refs))
	denied := err != nil
	for _, ref := range refs {
		if denied {
			views = append(views, subscription.ServiceView{ServiceRef: ref.ref, Status: "forbidden", Reason: "permission_lost", IncompatibleFormats: []string{}})
			continue
		}
		view, _, err := s.subscriptionServiceTx(ctx, tx, owner, id, ref.ref, ref.invalidated)
		if err != nil {
			return nil, err
		}
		// A quota mask can close an enabled listener. Only the current
		// assignment's reading can explain whether its meter is stale.
		if view.Reason == "listener_disabled" && !view.SharedUsers {
			if err = tx.QueryRowContext(ctx, `SELECT coalesce(max(c.sampled_at),'') FROM subscription_service_links l
				JOIN subscriptions s ON s.id=l.subscription_id JOIN service_quota_cursors c ON c.user_id=s.user_id
				AND c.engine_id=l.engine_id AND c.service_id=l.service_id AND c.kind='subscription' AND c.assigned_at=l.assigned_at
				WHERE l.subscription_id=? AND l.engine_id=? AND l.service_id=? AND l.invalidated=0`, id, view.EngineID, view.ServiceID).Scan(&view.MeterSampledAt); err != nil {
				return nil, err
			}
		}
		views = append(views, view)
	}
	return views, nil
}

func validSubscriptionSearch(query string) bool {
	return len(query) <= 256 && utf8.ValidString(query) && strings.IndexFunc(query, unicode.IsControl) < 0
}

func (s *Store) updateSubscriptionTx(ctx context.Context, tx *sql.Tx, actor, id string, edit subscription.Edit) error {
	if err := subscription.ValidateEdit(edit); err != nil {
		return err
	}
	if id == "" || len(id) > 128 || edit.Version < 1 {
		return subscription.ErrInvalid
	}
	oldServices := map[subscription.ServiceRef]storedServiceRef{}
	oldRules := map[string]bool{}
	current, err := subscriptionBaseTx(ctx, tx, actor, id, true)
	if err != nil {
		return err
	}
	if current.Version != edit.Version {
		return subscription.ErrConflict
	}
	owner := current.OwnerID
	if _, err = subscriptionActor(ctx, tx, owner, false); err != nil {
		return err
	}
	refs, err := subscriptionRefsTx(ctx, tx, id)
	if err != nil {
		return err
	}
	for _, ref := range refs {
		oldServices[ref.ref] = ref
	}
	rules, err := subscriptionRulesTx(ctx, tx, id)
	if err != nil {
		return err
	}
	for _, rule := range rules {
		oldRules[rule.ID] = true
	}
	for _, ruleID := range edit.RuleIDs {
		var enabled bool
		err = tx.QueryRowContext(ctx, `SELECT enabled FROM subscription_rules WHERE id=?`, ruleID).Scan(&enabled)
		if errors.Is(err, sql.ErrNoRows) {
			return subscription.ErrInvalid
		}
		if err != nil {
			return err
		}
		if !enabled && !oldRules[ruleID] {
			return subscription.ErrInvalid
		}
	}
	for _, ref := range edit.Reselect {
		old, present := oldServices[ref]
		if !present || !old.invalidated {
			return subscription.ErrInvalid
		}
		view, _, err := s.subscriptionServiceTx(ctx, tx, owner, id, ref, false)
		if err != nil {
			return err
		}
		if err = validateMemberServiceSelectionTx(ctx, tx, current.UserID, view); err != nil {
			return err
		}
		old.invalidated = false
		old.assignedAt = now()
		oldServices[ref] = old
	}
	for _, ref := range edit.Services {
		old, present := oldServices[ref]
		view, _, err := s.subscriptionServiceTx(ctx, tx, owner, id, ref, old.invalidated)
		if err != nil {
			return err
		}
		if view.Status == "forbidden" {
			return subscription.ErrForbidden
		}
		if !present {
			if err = validateMemberServiceSelectionTx(ctx, tx, current.UserID, view); err != nil {
				return err
			}
		}
	}
	result, err := tx.ExecContext(ctx, `UPDATE subscriptions SET name=?,mihomo_port=?,version=version+1,updated_at=? WHERE id=? AND version=?`, edit.Name, edit.Port, now(), id, edit.Version)
	if err != nil {
		return err
	}
	if n, err := result.RowsAffected(); err != nil {
		return err
	} else if n != 1 {
		return subscription.ErrConflict
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM subscription_rule_links WHERE subscription_id=?`, id); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM subscription_service_links WHERE subscription_id=?`, id); err != nil {
		return err
	}
	for _, rule := range edit.RuleIDs {
		if _, err = tx.ExecContext(ctx, `INSERT INTO subscription_rule_links(subscription_id,rule_id) VALUES(?,?)`, id, rule); err != nil {
			return err
		}
	}
	for position, ref := range edit.Services {
		old := oldServices[ref]
		if old.assignedAt == "" {
			old.assignedAt = now()
		}
		if _, err = tx.ExecContext(ctx, `INSERT INTO subscription_service_links(subscription_id,node_id,engine_id,service_id,position,invalidated,assigned_at) VALUES(?,?,?,?,?,?,?)`, id, ref.NodeID, ref.EngineID, ref.ServiceID, position, old.invalidated, old.assignedAt); err != nil {
			return err
		}
	}
	if err = validateSubscriptionAssignmentTx(ctx, tx, id); err != nil {
		return err
	}
	if err = s.syncMemberGrants(ctx, tx); err != nil {
		return err
	}
	if err = audit(ctx, tx, actor, "subscription.update", "subscription", id); err != nil {
		return err
	}
	return nil
}

func (s *Store) subscriptionLinkTx(ctx context.Context, tx *sql.Tx, actor, id string) (subscription.Subscription, string, error) {
	var item subscription.Subscription
	item, err := subscriptionBaseTx(ctx, tx, actor, id, true)
	if err != nil {
		return item, "", err
	}
	var encrypted string
	err = tx.QueryRowContext(ctx, `SELECT token_encrypted FROM subscriptions WHERE id=? AND token_hash IS NOT NULL`, id).Scan(&encrypted)
	if errors.Is(err, sql.ErrNoRows) {
		return item, "", subscription.ErrNotFound
	}
	if err != nil {
		return item, "", err
	}
	secret, err := s.openEngine("subscription:"+id, encrypted)
	if err != nil {
		return item, "", err
	}
	return item, string(secret), nil
}

func (s *Store) rotateSubscriptionTx(ctx context.Context, tx *sql.Tx, actor, id string, version int64, revoke bool) (string, error) {
	if version < 1 {
		return "", subscription.ErrInvalid
	}
	var secret string
	var err error
	if !revoke {
		secret, err = subscriptionRandom()
		if err != nil {
			return "", err
		}
	}
	current, err := subscriptionBaseTx(ctx, tx, actor, id, true)
	if err != nil {
		return "", err
	}
	if current.Version != version || current.OwnerRetired && !revoke {
		return "", subscription.ErrConflict
	}
	var encrypted string
	var hash any
	if !revoke {
		hash = auth.Hash(secret)
		encrypted, err = s.sealEngine("subscription:"+id, []byte(secret))
		if err != nil {
			return "", err
		}
	}
	result, err := tx.ExecContext(ctx, `UPDATE subscriptions SET token_hash=?,token_encrypted=?,version=version+1,updated_at=? WHERE id=? AND version=?`, hash, encrypted, now(), id, version)
	if err != nil {
		return "", err
	}
	if n, err := result.RowsAffected(); err != nil {
		return "", err
	} else if n != 1 {
		return "", subscription.ErrConflict
	}
	action := "subscription.rotate"
	if revoke {
		action = "subscription.revoke"
	}
	if err = audit(ctx, tx, actor, action, "subscription", id); err != nil {
		return "", err
	}
	return secret, nil
}

func (s *Store) deleteSubscriptionTx(ctx context.Context, tx *sql.Tx, actor, id string, version int64) error {
	if version < 1 {
		return subscription.ErrInvalid
	}
	current, err := subscriptionBaseTx(ctx, tx, actor, id, true)
	if err != nil {
		return err
	}
	if current.Version != version {
		return subscription.ErrConflict
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM subscriptions WHERE id=? AND version=?`, id, version); err != nil {
		return err
	}
	if err = s.syncMemberGrants(ctx, tx); err != nil {
		return err
	}
	if err = audit(ctx, tx, actor, "subscription.delete", "subscription", id); err != nil {
		return err
	}
	return nil
}

func (s *Store) subscriptionAccessTx(ctx context.Context, tx *sql.Tx, actor, id string) ([]subscription.Access, error) {
	if _, err := subscriptionBaseTx(ctx, tx, actor, id, false); err != nil {
		return nil, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT id,at,user_agent,rule_id,format,result FROM subscription_accesses WHERE subscription_id=? ORDER BY id DESC LIMIT 20`, id)
	if err != nil {
		return nil, err
	}
	items := []subscription.Access{}
	for rows.Next() {
		var v subscription.Access
		if err = rows.Scan(&v.ID, &v.At, &v.UserAgent, &v.RuleID, &v.Format, &v.Result); err != nil {
			break
		}
		items = append(items, v)
	}
	if err == nil {
		err = rows.Err()
	}
	rows.Close()
	if err != nil {
		return nil, err
	}
	return items, nil
}

func (s *Store) clearSubscriptionAccessTx(ctx context.Context, tx *sql.Tx, actor, id string) error {
	if _, err := subscriptionBaseTx(ctx, tx, actor, id, true); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM subscription_accesses WHERE subscription_id=?`, id); err != nil {
		return err
	}
	if err := audit(ctx, tx, actor, "subscription.access.clear", "subscription", id); err != nil {
		return err
	}
	return nil
}
