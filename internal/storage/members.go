package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"github.com/vioira/viorka/internal/auth"
	"github.com/vioira/viorka/internal/proxy"
	"github.com/vioira/viorka/internal/subscription"
)

func (s *Store) CreateMember(ctx context.Context, actor string, account auth.Account, passwordHash string, input auth.AllocationInput) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = subscriptionActor(ctx, tx, actor, true); err != nil {
		return err
	}
	result, err := tx.ExecContext(ctx, `INSERT INTO users(id,username,email,password_hash,role,created_at,is_member,allocation_version)
		SELECT ?,?,?,?,'viewer',?,1,1 WHERE NOT EXISTS(SELECT 1 FROM user_invitations WHERE username=? AND expires_at>?)`, account.ID, account.Username, account.Email, passwordHash, now(), account.Username, now())
	if err != nil {
		return constraint(err)
	}
	if n, err := result.RowsAffected(); err != nil {
		return err
	} else if n != 1 {
		return auth.ErrConflict
	}
	if err = s.setMemberAllocationTx(ctx, tx, account.ID, input); err != nil {
		return err
	}
	if err = audit(ctx, tx, actor, "member.create", "user", account.ID); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) UpdateMemberAllocation(ctx context.Context, actor, id string, input auth.MemberEdit) (auth.MemberAllocation, error) {
	var out auth.MemberAllocation
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	if _, err = subscriptionActor(ctx, tx, actor, true); err != nil {
		return out, err
	}
	result, err := tx.ExecContext(ctx, `UPDATE users SET allocation_version=allocation_version+1 WHERE id=? AND is_member=1 AND disabled=0 AND allocation_version=?`, id, input.Version)
	if err != nil {
		return out, err
	}
	if n, err := result.RowsAffected(); err != nil {
		return out, err
	} else if n != 1 {
		return out, auth.ErrConflict
	}
	if err = s.setMemberAllocationTx(ctx, tx, id, input.AllocationInput); err != nil {
		return out, err
	}
	if err = audit(ctx, tx, actor, "member.allocate", "user", id); err != nil {
		return out, err
	}
	out, err = s.memberAllocationTx(ctx, tx, id, false)
	if err != nil {
		return out, err
	}
	return out, tx.Commit()
}

func (s *Store) MemberAllocation(ctx context.Context, actor, id string) (auth.MemberAllocation, error) {
	var out auth.MemberAllocation
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	self := actor == id
	if !self {
		if _, err = subscriptionActor(ctx, tx, actor, true); err != nil {
			return out, err
		}
	}
	out, err = s.memberAllocationTx(ctx, tx, id, self)
	if err != nil {
		return out, err
	}
	return out, tx.Commit()
}

func (s *Store) memberAllocationTx(ctx context.Context, tx *sql.Tx, id string, self bool) (auth.MemberAllocation, error) {
	out := auth.MemberAllocation{RelayRoutes: []auth.MemberRelay{}, RelayRouteIDs: []string{}, Subscriptions: []auth.MemberSubscription{}}
	if err := tx.QueryRowContext(ctx, `SELECT allocation_version FROM users WHERE id=? AND is_member=1 AND disabled=0`, id).Scan(&out.Version); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return out, auth.ErrNotFound
		}
		return out, err
	}
	t := time.Now().UTC()
	for kind, quota := range map[string]*auth.MemberQuota{"relay": &out.RelayQuota, "subscription": &out.SubscriptionQuota} {
		var start string
		if err := tx.QueryRowContext(ctx, `SELECT limit_bytes,reset_day,expires_at,used_bytes,period_start FROM user_quotas WHERE user_id=? AND kind=?`, id, kind).Scan(&quota.LimitBytes, &quota.ResetDay, &quota.ExpiresAt, &quota.UsedBytes, &start); err != nil {
			return out, err
		}
		if start < quotaPeriodStart(t, quota.ResetDay) {
			quota.UsedBytes = 0
		}
		quota.Status = quotaStatus(quota.LimitBytes, quota.UsedBytes, quota.ExpiresAt, t)
	}
	rows, err := tx.QueryContext(ctx, `SELECT r.id,r.draft_json,coalesce(p.path_json,''),r.quota_user_id IS NOT NULL FROM relay_routes r LEFT JOIN relay_publications p
		ON p.route_id=r.id AND p.revision=r.confirmed_revision AND p.operation='publish' AND r.stopped_at='' JOIN (`+relayBillingBindings+`) b ON b.service_id=r.id WHERE b.user_id=? ORDER BY r.id`, id)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var route auth.MemberRelay
		var draft, published string
		var explicit bool
		if err := rows.Scan(&route.ID, &draft, &published, &explicit); err != nil {
			return out, err
		}
		var path proxy.RelayPath
		if err = json.Unmarshal([]byte(draft), &path); err != nil {
			return out, err
		}
		route.Name = path.Name
		if published != "" {
			if err = json.Unmarshal([]byte(published), &path); err != nil {
				return out, err
			}
			route.PublicHost, route.PublicPort = path.Public.Host, path.Public.Port
		}
		if explicit {
			out.RelayRouteIDs = append(out.RelayRouteIDs, route.ID)
		}
		out.RelayRoutes = append(out.RelayRoutes, route)
	}
	if err = rows.Err(); err != nil {
		return out, err
	}
	rows, err = tx.QueryContext(ctx, `SELECT s.id,s.name,CASE WHEN s.token_hash IS NULL THEN '' ELSE m.token_encrypted END
		FROM member_subscriptions m JOIN subscriptions s ON s.id=m.subscription_id WHERE m.user_id=? ORDER BY s.id`, id)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var sub auth.MemberSubscription
		var encrypted string
		if err = rows.Scan(&sub.ID, &sub.Name, &encrypted); err != nil {
			return out, err
		}
		if self && encrypted != "" {
			token, err := s.openEngine("member-subscription:"+id+":"+sub.ID, encrypted)
			if err != nil {
				return out, err
			}
			sub.URL = "/api/v1/subscription-links/" + string(token)
		}
		out.Subscriptions = append(out.Subscriptions, sub)
	}
	return out, rows.Err()
}

func (s *Store) setMemberAllocationTx(ctx context.Context, tx *sql.Tx, id string, input auth.AllocationInput) error {
	if err := input.Validate(); err != nil {
		return err
	}
	t := time.Now().UTC()
	if err := rollQuotaPeriodsTx(ctx, tx, t); err != nil {
		return err
	}
	for kind, quota := range map[string]auth.QuotaConfig{"relay": input.RelayQuota, "subscription": input.SubscriptionQuota} {
		_, err := tx.ExecContext(ctx, `INSERT INTO user_quotas(user_id,kind,limit_bytes,reset_day,expires_at,used_bytes,period_start)
			VALUES(?,?,?,?,?,0,?) ON CONFLICT(user_id,kind) DO UPDATE SET limit_bytes=excluded.limit_bytes,reset_day=excluded.reset_day,expires_at=excluded.expires_at,period_start=excluded.period_start`, id, kind, quota.LimitBytes, quota.ResetDay, quota.ExpiresAt, quotaPeriodStart(t, quota.ResetDay))
		if err != nil {
			return err
		}
	}
	oldRoutes, err := memberResourceIDs(ctx, tx, `SELECT id FROM relay_routes WHERE quota_user_id=?`, id)
	if err != nil {
		return err
	}
	for _, route := range oldRoutes {
		if !slices.Contains(input.RelayRouteIDs, route) {
			if _, err = tx.ExecContext(ctx, `UPDATE relay_routes SET quota_user_id=NULL,quota_assigned_at='' WHERE id=? AND quota_user_id=?`, route, id); err != nil {
				return err
			}
		}
	}
	for _, route := range input.RelayRouteIDs {
		if slices.Contains(oldRoutes, route) {
			continue
		}
		result, err := tx.ExecContext(ctx, `UPDATE relay_routes SET quota_user_id=?,quota_assigned_at=? WHERE id=? AND deleted=0
			AND NOT EXISTS(SELECT 1 FROM subscription_service_links l WHERE l.engine_id=relay_routes.engine_id AND l.service_id=relay_routes.id AND l.invalidated=0)
			AND (quota_user_id IS NULL OR EXISTS(SELECT 1 FROM users u WHERE u.id=relay_routes.quota_user_id AND u.disabled=1))`, id, at(t), route)
		if err != nil {
			return err
		}
		if n, err := result.RowsAffected(); err != nil {
			return err
		} else if n != 1 {
			return auth.ErrConflict
		}
	}
	oldSubs, err := memberResourceIDs(ctx, tx, `SELECT subscription_id FROM member_subscriptions WHERE user_id=?`, id)
	if err != nil {
		return err
	}
	for _, sub := range oldSubs {
		if !slices.Contains(input.SubscriptionIDs, sub) {
			if _, err = tx.ExecContext(ctx, `DELETE FROM member_subscriptions WHERE subscription_id=? AND user_id=?`, sub, id); err != nil {
				return err
			}
		}
	}
	for _, sub := range input.SubscriptionIDs {
		if slices.Contains(oldSubs, sub) {
			continue
		}
		hash, encrypted, err := s.newMemberLink(id, sub)
		if err != nil {
			return err
		}
		result, err := tx.ExecContext(ctx, `INSERT INTO member_subscriptions(subscription_id,user_id,created_at,token_hash,token_encrypted)
			SELECT id,?,?,?,? FROM subscriptions WHERE id=? AND token_hash IS NOT NULL
			ON CONFLICT(subscription_id) DO UPDATE SET user_id=excluded.user_id,created_at=excluded.created_at,token_hash=excluded.token_hash,token_encrypted=excluded.token_encrypted
			WHERE EXISTS(SELECT 1 FROM users u WHERE u.id=member_subscriptions.user_id AND u.disabled=1)`, id, at(t), hash, encrypted, sub)
		if err != nil {
			return constraint(err)
		}
		if n, err := result.RowsAffected(); err != nil {
			return err
		} else if n != 1 {
			return auth.ErrConflict
		}
	}
	return validateMemberSubscriptionsTx(ctx, tx, id)
}

func memberResourceIDs(ctx context.Context, tx *sql.Tx, query string, args ...any) ([]string, error) {
	rows, err := tx.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var v string
		if err := rows.Scan(&v); err != nil {
			return nil, err
		}
		ids = append(ids, v)
	}
	return ids, rows.Err()
}

func (s *Store) newMemberLink(member, id string) (string, string, error) {
	token, err := subscriptionRandom()
	if err != nil {
		return "", "", err
	}
	encrypted, err := s.sealEngine("member-subscription:"+member+":"+id, []byte(token))
	return auth.Hash(token), encrypted, err
}

func (s *Store) rotateMemberLinkTx(ctx context.Context, tx *sql.Tx, id string, revoke bool) error {
	if revoke {
		_, err := tx.ExecContext(ctx, `UPDATE member_subscriptions SET token_hash=NULL,token_encrypted='' WHERE subscription_id=?`, id)
		return err
	}
	var member string
	err := tx.QueryRowContext(ctx, `SELECT user_id FROM member_subscriptions WHERE subscription_id=?`, id).Scan(&member)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	hash, encrypted, err := s.newMemberLink(member, id)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `UPDATE member_subscriptions SET token_hash=?,token_encrypted=? WHERE subscription_id=?`, hash, encrypted, id)
	return err
}

func checkMemberDownload(ctx context.Context, tx *sql.Tx, id string) error {
	var member string
	err := tx.QueryRowContext(ctx, `SELECT user_id FROM member_subscriptions WHERE subscription_id=?`, id).Scan(&member)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	blocked, err := quotaBlockedTx(ctx, tx, member, "subscription", time.Now().UTC())
	if err != nil {
		return err
	}
	if blocked {
		return subscription.ErrForbidden
	}
	return nil
}
