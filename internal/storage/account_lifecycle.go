package storage

import (
	"context"
	"database/sql"
	"strings"

	"github.com/vioira/viorka/internal/auth"
	"github.com/vioira/viorka/internal/realtime"
	"github.com/vioira/viorka/internal/subscription"
)

func changedAccount(result sql.Result, err error) error {
	if err != nil {
		return constraint(err)
	}
	n, err := result.RowsAffected()
	if err == nil && n != 1 {
		return auth.ErrConflict
	}
	return err
}

func (s *Store) UpdateMemberProfile(ctx context.Context, actor, id string, in subscription.MemberProfileRequest) (subscription.MemberDetail, error) {
	var out subscription.MemberDetail
	name, email := strings.TrimSpace(in.Username), strings.TrimSpace(in.Email)
	if err := validateMemberProfile(name, email); err != nil {
		return out, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	if _, err = subscriptionActor(ctx, tx, actor, true); err != nil {
		return out, err
	}
	err = changedAccount(tx.ExecContext(ctx, `UPDATE users SET username=?,email=?,allocation_version=allocation_version+1
        WHERE id=? AND role='member' AND deleted_at='' AND allocation_version=? AND NOT EXISTS(SELECT 1 FROM user_invitations WHERE username=? AND expires_at>?)`, name, email, id, in.Version, name, now()))
	if err != nil {
		return out, err
	}
	if err = audit(ctx, tx, actor, "member.update", "user", id); err != nil {
		return out, err
	}
	out, err = s.memberDetailTx(ctx, tx, actor, id)
	if err != nil {
		return out, err
	}
	return out, s.commitChanges(tx, realtime.Change{Kind: "engines"})
}

func (s *Store) RestoreAccount(ctx context.Context, actor, id string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = activeAdmin(ctx, tx, actor); err != nil {
		return err
	}
	if err = changedAccount(tx.ExecContext(ctx, `UPDATE users SET disabled=0 WHERE id=? AND disabled=1 AND deleted_at='' AND role!='member'`, id)); err != nil {
		return err
	}
	if err = s.syncMemberGrants(ctx, tx); err != nil {
		return err
	}
	if err = audit(ctx, tx, actor, "user.restore", "user", id); err != nil {
		return err
	}
	return s.commitAlertEvents(tx, true, realtime.Change{Kind: "access", UserID: id}, realtime.Change{Kind: "engines"}, realtime.Change{Kind: "tasks"})
}

func (s *Store) DeleteDisabledAccount(ctx context.Context, actor, id string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = activeAdmin(ctx, tx, actor); err != nil {
		return err
	}
	// Keep actor foreign keys for audit and historical tasks. The internal name exceeds
	// the maximum length of an account name, freeing the original name for reuse.
	if err = changedAccount(tx.ExecContext(ctx, `UPDATE users SET username=?,email='',password_hash='',deleted_at=? WHERE id=? AND disabled=1 AND role!='member' AND deleted_at=''`, "deleted:"+auth.Random(), now(), id)); err != nil {
		return err
	}
	var ownsSubscriptions bool
	if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM subscriptions WHERE owner_id=?)`, id).Scan(&ownsSubscriptions); err != nil {
		return err
	}
	if ownsSubscriptions {
		return auth.ErrAccountOwnsSubscriptions
	}
	for _, q := range []string{`DELETE FROM passkeys WHERE user_id=?`, `DELETE FROM webauthn_challenges WHERE user_id=?`, `DELETE FROM engine_node_grants WHERE user_id=?`} {
		if _, err = tx.ExecContext(ctx, q, id); err != nil {
			return err
		}
	}
	if err = s.syncMemberGrants(ctx, tx); err != nil {
		return err
	}
	if err = audit(ctx, tx, actor, "user.delete", "user", id); err != nil {
		return err
	}
	return s.commitAlertEvents(tx, true, realtime.Change{Kind: "access", UserID: id}, realtime.Change{Kind: "engines"}, realtime.Change{Kind: "tasks"})
}

func (s *Store) DeleteDisabledMember(ctx context.Context, actor, id string, version int64) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = subscriptionActor(ctx, tx, actor, true); err != nil {
		return err
	}
	if err = changedAccount(tx.ExecContext(ctx, `UPDATE users SET username=?,email='',deleted_at=?,allocation_version=allocation_version+1 WHERE id=? AND allocation_version=? AND role='member' AND disabled=1 AND deleted_at=''`, "deleted:"+auth.Random(), now(), id, version)); err != nil {
		return err
	}
	// The detached billing owner continues blocking admission while the Agent reconciles.
	if _, err = tx.ExecContext(ctx, `UPDATE relay_routes SET quota_drain_user_id=quota_user_id,quota_user_id=NULL WHERE quota_user_id=?`, id); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM subscriptions WHERE user_id=?`, id); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM member_tag_bindings WHERE user_id=?`, id); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM member_traffic_hourly WHERE user_id=?`, id); err != nil {
		return err
	}
	if err = s.syncMemberGrants(ctx, tx); err != nil {
		return err
	}
	if err = audit(ctx, tx, actor, "member.delete", "user", id); err != nil {
		return err
	}
	return s.commitChanges(tx, realtime.Change{Kind: "engines"}, realtime.Change{Kind: "tasks"})
}
