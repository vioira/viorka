package storage

import (
	"context"
	"database/sql"
	"errors"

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
