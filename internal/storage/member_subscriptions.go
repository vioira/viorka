package storage

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/vioira/viorka/internal/auth"
	"github.com/vioira/viorka/internal/proxy"
	"github.com/vioira/viorka/internal/realtime"
	"github.com/vioira/viorka/internal/subscription"
)

func memberSubscriptionID(ctx context.Context, tx *sql.Tx, actor, memberID string) (string, error) {
	if _, err := subscriptionActor(ctx, tx, actor, true); err != nil {
		return "", err
	}
	var id string
	err := tx.QueryRowContext(ctx, `SELECT id FROM subscriptions WHERE user_id=?`, memberID).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return "", subscription.ErrNotFound
	}
	return id, err
}

func (s *Store) memberSubscriptionResponseTx(ctx context.Context, tx *sql.Tx, actor, memberID, token string) (subscription.MemberOnboardResponse, error) {
	var out subscription.MemberOnboardResponse
	var err error
	out.Member, err = s.memberDetailTx(ctx, tx, actor, memberID)
	if err != nil || token == "" {
		return out, err
	}
	rules, err := subscriptionRulesTx(ctx, tx, out.Member.Subscription.ID)
	if err != nil {
		return out, err
	}
	out.URL, out.FormatURLs = subscription.DownloadLinks(token, rules)
	return out, nil
}

func (s *Store) UpdateMemberSubscription(ctx context.Context, actor, memberID string, edit subscription.Edit) (subscription.MemberDetail, error) {
	var out subscription.MemberDetail
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	id, err := memberSubscriptionID(ctx, tx, actor, memberID)
	if err != nil {
		return out, err
	}
	if err = s.updateSubscriptionTx(ctx, tx, actor, id, edit); err != nil {
		return out, err
	}
	out, err = s.memberDetailTx(ctx, tx, actor, memberID)
	if err != nil {
		return out, err
	}
	return out, s.commitChanges(tx, realtime.Change{Kind: "engines"}, realtime.Change{Kind: "tasks"})
}

// ClaimRestoredMemberSubscription only applies to an orphaned subscription in
// a restored backup. The previous download token stays revoked.
func (s *Store) ClaimRestoredMemberSubscription(ctx context.Context, actor, memberID string, version int64) (subscription.MemberDetail, error) {
	var out subscription.MemberDetail
	if version < 1 {
		return out, subscription.ErrInvalid
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	id, err := memberSubscriptionID(ctx, tx, actor, memberID)
	if err != nil {
		return out, err
	}
	res, err := tx.ExecContext(ctx, `UPDATE subscriptions SET owner_id=?,version=version+1,updated_at=?
		WHERE id=? AND version=? AND token_hash IS NULL AND owner_id IN (SELECT id FROM users WHERE deleted_at!='')`, actor, now(), id, version)
	if err = changedAccount(res, err); err != nil {
		return out, err
	}
	if err = s.syncMemberGrants(ctx, tx); err != nil {
		return out, err
	}
	if err = audit(ctx, tx, actor, "subscription.claim_restored", "subscription", id); err != nil {
		return out, err
	}
	out, err = s.memberDetailTx(ctx, tx, actor, memberID)
	if err != nil {
		return out, err
	}
	return out, s.commitChanges(tx, realtime.Change{Kind: "engines"}, realtime.Change{Kind: "tasks"})
}

func (s *Store) MemberSubscriptionLink(ctx context.Context, actor, memberID string) (subscription.MemberOnboardResponse, error) {
	var out subscription.MemberOnboardResponse
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	id, err := memberSubscriptionID(ctx, tx, actor, memberID)
	if err != nil {
		return out, err
	}
	_, token, err := s.subscriptionLinkTx(ctx, tx, actor, id)
	if err != nil {
		return out, err
	}
	out, err = s.memberSubscriptionResponseTx(ctx, tx, actor, memberID, token)
	if err != nil {
		return out, err
	}
	return out, tx.Commit()
}

func (s *Store) RotateMemberSubscription(ctx context.Context, actor, memberID string, version int64, revoke bool) (subscription.MemberOnboardResponse, error) {
	var out subscription.MemberOnboardResponse
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	id, err := memberSubscriptionID(ctx, tx, actor, memberID)
	if err != nil {
		return out, err
	}
	token, err := s.rotateSubscriptionTx(ctx, tx, actor, id, version, revoke)
	if err != nil {
		return out, err
	}
	out, err = s.memberSubscriptionResponseTx(ctx, tx, actor, memberID, token)
	if err != nil {
		return out, err
	}
	return out, tx.Commit()
}

func (s *Store) DeleteMemberSubscription(ctx context.Context, actor, memberID string, version int64) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	id, err := memberSubscriptionID(ctx, tx, actor, memberID)
	if err != nil {
		return err
	}
	if err = s.deleteSubscriptionTx(ctx, tx, actor, id, version); err != nil {
		return err
	}
	return s.commitChanges(tx, realtime.Change{Kind: "engines"}, realtime.Change{Kind: "tasks"})
}

func (s *Store) MemberSubscriptionAccess(ctx context.Context, actor, memberID string) ([]subscription.Access, error) {
	if err := s.flushSubscriptionAccess(ctx); err != nil {
		return nil, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	id, err := memberSubscriptionID(ctx, tx, actor, memberID)
	if err != nil {
		return nil, err
	}
	items, err := s.subscriptionAccessTx(ctx, tx, actor, id)
	if err != nil {
		return nil, err
	}
	return items, tx.Commit()
}

func (s *Store) ClearMemberSubscriptionAccess(ctx context.Context, actor, memberID string) error {
	if err := s.flushSubscriptionAccess(ctx); err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	id, err := memberSubscriptionID(ctx, tx, actor, memberID)
	if err != nil {
		return err
	}
	if err = s.clearSubscriptionAccessTx(ctx, tx, actor, id); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) RotateMemberGrant(ctx context.Context, actor, memberID, engineID, serviceID string, version int64) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	id, err := memberSubscriptionID(ctx, tx, actor, memberID)
	if err != nil {
		return err
	}
	node, err := s.rotateSharedGrantTx(ctx, tx, actor, id, engineID, serviceID, version)
	if err != nil {
		return err
	}
	return s.commitChanges(tx, realtime.Change{Kind: "tasks", NodeID: node}, realtime.Change{Kind: "engines", NodeID: node, EngineID: engineID})
}

func (s *Store) MemberGrantLink(ctx context.Context, actor, memberID, engineID, serviceID string) (string, error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	id, err := memberSubscriptionID(ctx, tx, actor, memberID)
	if err != nil {
		return "", err
	}
	link, err := s.memberGrantLinkTx(ctx, tx, id, engineID, serviceID)
	if err != nil {
		return "", err
	}
	if err := audit(ctx, tx, actor, "member.grant.export", "member_grant", memberID+"/"+engineID+"/"+serviceID); err != nil {
		return "", err
	}
	if err := tx.Commit(); err != nil {
		return "", err
	}
	return link, nil
}

func (s *Store) PortalGrantLink(ctx context.Context, token, engineID, serviceID, userAgent string) (string, error) {
	if !subscription.ValidToken(token) {
		return "", subscription.ErrNotFound
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	tokenHash := auth.Hash(token)
	var id string
	err = tx.QueryRowContext(ctx, `SELECT s.id FROM subscriptions s JOIN users u ON u.id=s.user_id
		WHERE s.token_hash=? AND u.role='member' AND u.disabled=0`, tokenHash).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return "", subscription.ErrNotFound
	}
	if err != nil {
		return "", err
	}
	link, exportErr := s.memberGrantLinkTx(ctx, tx, id, engineID, serviceID)
	result := "ok"
	switch {
	case errors.Is(exportErr, subscription.ErrForbidden):
		result = "forbidden"
	case errors.Is(exportErr, subscription.ErrNoServices), errors.Is(exportErr, subscription.ErrNotFound):
		result = "no_services"
	case exportErr != nil:
		result = "unavailable"
	}
	access := subscriptionAccessRecord{id, safeSubscriptionUserAgent(userAgent, token), "", linkAccessFormat, result, time.Now()}
	if err := tx.Commit(); err != nil {
		return "", err
	}
	if err := s.enqueueSubscriptionAccess(ctx, access); err != nil {
		return "", err
	}
	return link, exportErr
}

func (s *Store) memberGrantLinkTx(ctx context.Context, tx *sql.Tx, id, engineID, serviceID string) (string, error) {
	if !proxy.ValidID(engineID) || !proxy.ValidID(serviceID) {
		return "", subscription.ErrInvalid
	}
	var owner, member string
	err := tx.QueryRowContext(ctx, `SELECT owner_id,user_id FROM subscriptions WHERE id=? AND token_hash IS NOT NULL`, id).Scan(&owner, &member)
	if errors.Is(err, sql.ErrNoRows) {
		return "", subscription.ErrNotFound
	}
	if err != nil {
		return "", err
	}
	if err = checkMemberDownload(ctx, tx, id); err != nil {
		return "", err
	}
	if _, err = subscriptionActor(ctx, tx, owner, false); err != nil {
		return "", err
	}
	refs, err := authorizedSubscriptionRefsTx(ctx, tx, id, owner)
	if err != nil {
		return "", err
	}
	node, err := s.selectedMemberNodeTx(ctx, tx, owner, id, refs, engineID, serviceID)
	if err == nil {
		return node.ConnectionLink()
	}
	if !errors.Is(err, subscription.ErrNotFound) {
		return "", err
	}
	var assigned bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM relay_routes WHERE id=? AND engine_id=? AND quota_user_id=? AND deleted=0)`, serviceID, engineID, member).Scan(&assigned); err != nil {
		return "", err
	}
	if !assigned {
		return "", subscription.ErrNotFound
	}
	blocked, err := quotaBlockedTx(ctx, tx, member, "relay", time.Now())
	if err != nil {
		return "", err
	}
	if blocked {
		return "", subscription.ErrForbidden
	}
	r, relay, err := s.relayDetailTx(ctx, tx, owner, serviceID, true)
	if errors.Is(err, proxy.ErrForbidden) {
		return "", subscription.ErrForbidden
	}
	if err != nil {
		return "", err
	}
	if relay == nil || r.ServingPath == nil {
		return "", subscription.ErrNoServices
	}
	landing, err := s.selectedMemberNodeTx(ctx, tx, owner, id, refs, r.ServingPath.LandingEngineID, r.ServingPath.LandingServiceID)
	if errors.Is(err, subscription.ErrNotFound) {
		return "", subscription.ErrNoServices
	}
	if err != nil {
		return "", err
	}
	if !bindMemberRelay(relay, *landing) {
		return "", subscription.ErrNoServices
	}
	return relay.ConnectionLink()
}

func (s *Store) selectedMemberNodeTx(ctx context.Context, tx *sql.Tx, owner, id string, refs []storedServiceRef, engineID, serviceID string) (*subscription.ClientNode, error) {
	for _, ref := range refs {
		if ref.invalidated || ref.ref.EngineID != engineID || ref.ref.ServiceID != serviceID {
			continue
		}
		view, node, err := s.subscriptionServiceTx(ctx, tx, owner, id, ref.ref, false)
		if err != nil {
			return nil, err
		}
		if view.Status == "forbidden" {
			return nil, subscription.ErrForbidden
		}
		if view.Status != "available" || node == nil {
			return nil, subscription.ErrNoServices
		}
		return node, nil
	}
	return nil, subscription.ErrNotFound
}
