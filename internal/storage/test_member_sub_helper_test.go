package storage

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/vioira/viorka/internal/auth"
	"github.com/vioira/viorka/internal/subscription"
)

func createTestMember(ctx context.Context, s *Store, actor, id, username string, alloc auth.AllocationInput, sub *subscription.Edit) (subscription.Subscription, string, error) {
	if alloc.RelayQuota.ResetDay == 0 {
		alloc.RelayQuota.ResetDay = 1
	}
	if alloc.SubscriptionQuota.ResetDay == 0 {
		alloc.SubscriptionQuota.ResetDay = 1
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return subscription.Subscription{}, "", err
	}
	defer tx.Rollback()
	if _, err = subscriptionActor(ctx, tx, actor, true); err != nil {
		return subscription.Subscription{}, "", err
	}
	res, err := tx.ExecContext(ctx, `INSERT INTO users(id,username,role,created_at,allocation_version)
		SELECT ?,?,'member',?,1 WHERE NOT EXISTS(SELECT 1 FROM user_invitations WHERE username=? AND expires_at>?)`,
		id, username, now(), username, now())
	if err != nil {
		return subscription.Subscription{}, "", constraint(err)
	}
	if n, err := res.RowsAffected(); err != nil {
		return subscription.Subscription{}, "", err
	} else if n != 1 {
		return subscription.Subscription{}, "", auth.ErrConflict
	}
	if err = s.setMemberAllocationTx(ctx, tx, id, alloc); err != nil {
		return subscription.Subscription{}, "", err
	}
	var out subscription.Subscription
	var token string
	if sub != nil {
		subID, secret, err := s.createAndBindMemberSubTx(ctx, tx, actor, id, username, subscription.MemberActivateSubscriptionRequest{
			Name:     sub.Name,
			Port:     sub.Port,
			RuleIDs:  sub.RuleIDs,
			Services: sub.Services,
		})
		if err != nil {
			return subscription.Subscription{}, "", err
		}
		out, err = s.subscriptionDetailTx(ctx, tx, actor, subID, true)
		if err != nil {
			return subscription.Subscription{}, "", err
		}
		token = secret
	}
	return out, token, tx.Commit()
}

func createTestSub(ctx context.Context, s *Store, actor string, edit subscription.Edit) (subscription.Subscription, string, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return subscription.Subscription{}, "", err
	}
	defer tx.Rollback()
	if _, err = subscriptionActor(ctx, tx, actor, false); err != nil {
		return subscription.Subscription{}, "", err
	}
	if err = subscription.ValidateEdit(edit); err != nil {
		return subscription.Subscription{}, "", err
	}
	memberID := auth.Random()
	memberName := "m-" + memberID[:10]
	if _, err = tx.ExecContext(ctx, `INSERT INTO users(id,username,role,created_at,allocation_version) VALUES(?,?,'member',?,1)`, memberID, memberName, now()); err != nil {
		return subscription.Subscription{}, "", err
	}
	t := time.Now().UTC()
	for _, kind := range []string{"relay", "subscription"} {
		if _, err = tx.ExecContext(ctx, `INSERT INTO user_quotas(user_id,kind,limit_bytes,reset_day,expires_at,used_bytes,period_start) VALUES(?,?,0,1,'',0,?)`, memberID, kind, quotaPeriodStart(t, 1)); err != nil {
			return subscription.Subscription{}, "", err
		}
	}
	subID, token, err := s.createAndBindMemberSubTx(ctx, tx, actor, memberID, memberName, subscription.MemberActivateSubscriptionRequest{
		Name:     edit.Name,
		Port:     edit.Port,
		RuleIDs:  edit.RuleIDs,
		Services: edit.Services,
	})
	if err != nil {
		return subscription.Subscription{}, "", err
	}
	out, err := s.subscriptionDetailTx(ctx, tx, actor, subID, true)
	if err != nil {
		return subscription.Subscription{}, "", err
	}
	if err = tx.Commit(); err != nil {
		return subscription.Subscription{}, "", err
	}
	return out, token, nil
}

func createSubForExistingMember(ctx context.Context, s *Store, actor, memberID string, edit subscription.Edit) (subscription.Subscription, string, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return subscription.Subscription{}, "", err
	}
	defer tx.Rollback()
	if _, err = subscriptionActor(ctx, tx, actor, false); err != nil {
		return subscription.Subscription{}, "", err
	}
	var username string
	err = tx.QueryRowContext(ctx, `SELECT username FROM users WHERE id=? AND role='member'`, memberID).Scan(&username)
	if errors.Is(err, sql.ErrNoRows) {
		return subscription.Subscription{}, "", auth.ErrNotFound
	}
	if err != nil {
		return subscription.Subscription{}, "", err
	}
	subID, token, err := s.createAndBindMemberSubTx(ctx, tx, actor, memberID, username, subscription.MemberActivateSubscriptionRequest{
		Name:     edit.Name,
		Port:     edit.Port,
		RuleIDs:  edit.RuleIDs,
		Services: edit.Services,
	})
	if err != nil {
		return subscription.Subscription{}, "", err
	}
	out, err := s.subscriptionDetailTx(ctx, tx, actor, subID, true)
	if err != nil {
		return subscription.Subscription{}, "", err
	}
	if err = tx.Commit(); err != nil {
		return subscription.Subscription{}, "", err
	}
	return out, token, nil
}

func (s *Store) SubscriptionLink(ctx context.Context, actor, id string) (subscription.Subscription, string, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return subscription.Subscription{}, "", err
	}
	defer tx.Rollback()
	item, token, err := s.subscriptionLinkTx(ctx, tx, actor, id)
	if err != nil {
		return item, "", err
	}
	return item, token, tx.Commit()
}

func (s *Store) RotateSubscription(ctx context.Context, actor, id string, version int64, revoke bool) (string, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	token, err := s.rotateSubscriptionTx(ctx, tx, actor, id, version, revoke)
	if err != nil {
		return "", err
	}
	return token, tx.Commit()
}

func (s *Store) DeleteSubscription(ctx context.Context, actor, id string, version int64) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := s.deleteSubscriptionTx(ctx, tx, actor, id, version); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) SubscriptionAccess(ctx context.Context, actor, id string) ([]subscription.Access, error) {
	if err := s.flushSubscriptionAccess(ctx); err != nil {
		return nil, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	items, err := s.subscriptionAccessTx(ctx, tx, actor, id)
	if err != nil {
		return nil, err
	}
	return items, tx.Commit()
}

func (s *Store) ClearSubscriptionAccess(ctx context.Context, actor, id string) error {
	if err := s.flushSubscriptionAccess(ctx); err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := s.clearSubscriptionAccessTx(ctx, tx, actor, id); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) Subscription(ctx context.Context, actor, id string) (subscription.Subscription, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return subscription.Subscription{}, err
	}
	defer tx.Rollback()
	v, err := s.subscriptionDetailTx(ctx, tx, actor, id, false)
	if err != nil {
		return v, err
	}
	return v, tx.Commit()
}

func (s *Store) SaveSubscription(ctx context.Context, actor, id string, edit subscription.Edit) (subscription.Subscription, string, error) {
	var out subscription.Subscription
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return out, "", err
	}
	defer tx.Rollback()
	if err = s.updateSubscriptionTx(ctx, tx, actor, id, edit); err != nil {
		return out, "", err
	}
	out, err = s.subscriptionDetailTx(ctx, tx, actor, id, true)
	if err != nil {
		return out, "", err
	}
	return out, "", tx.Commit()
}

func (s *Store) RotateSharedGrant(ctx context.Context, actor, sub, engine, service string, version int64) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = s.rotateSharedGrantTx(ctx, tx, actor, sub, engine, service, version); err != nil {
		return err
	}
	return tx.Commit()
}
