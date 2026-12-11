package storage

import (
	"context"
	"database/sql"
	"errors"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/vioira/viorka/internal/auth"
	"github.com/vioira/viorka/internal/realtime"
	"modernc.org/sqlite"
	"time"
)

func constraint(err error) error {
	var pg *pgconn.PgError
	if errors.As(err, &pg) && (pg.Code == "23505" || pg.Code == "23503" || pg.Code == "23514" || pg.Code == "23502") {
		return auth.ErrConflict
	}
	var e *sqlite.Error
	if errors.As(err, &e) && e.Code()&255 == 19 {
		return auth.ErrConflict
	}
	return err
}
func (s *Store) Accounts(ctx context.Context, limit, offset int) ([]auth.Account, int, error) {
	tx, err := s.reader().BeginTx(ctx, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return nil, 0, err
	}
	defer tx.Rollback()
	cutoff := now()
	var total int
	if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM (SELECT id FROM users WHERE deleted_at='' AND role!='member' UNION ALL SELECT id FROM user_invitations WHERE expires_at>?) accounts`, cutoff).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, e := tx.QueryContext(ctx, `SELECT id,username,email,role,CASE WHEN disabled=0 THEN 'active' ELSE 'disabled' END,'' FROM users WHERE deleted_at='' AND role!='member' UNION ALL SELECT id,username,email,role,'invited',expires_at FROM user_invitations WHERE expires_at>? ORDER BY id LIMIT ? OFFSET ?`, cutoff, limit, offset)
	if e != nil {
		return nil, 0, e
	}
	defer rows.Close()
	out := []auth.Account{}
	for rows.Next() {
		var a auth.Account
		if e = rows.Scan(&a.ID, &a.Username, &a.Email, &a.Role, &a.Status, &a.ExpiresAt); e != nil {
			return nil, 0, e
		}
		out = append(out, a)
	}
	return out, total, rows.Err()
}
func (s *Store) ChangePassword(ctx context.Context, id, old, next, keep string) error {
	tx, e := s.db.BeginTx(ctx, nil)
	if e != nil {
		return e
	}
	defer tx.Rollback()
	r, e := tx.ExecContext(ctx, `UPDATE users SET password_hash=? WHERE id=? AND password_hash=? AND disabled=0`, next, id, old)
	if e != nil {
		return e
	}
	n, _ := r.RowsAffected()
	if n != 1 {
		return auth.ErrConflict
	}
	if _, e = tx.ExecContext(ctx, `UPDATE login_history SET ended_at=?,end_reason='password_changed' WHERE user_id=? AND token_hash!=? AND ended_at=''`, now(), id, keep); e != nil {
		return e
	}
	if _, e = tx.ExecContext(ctx, `DELETE FROM web_sessions WHERE user_id=? AND token_hash!=?`, id, keep); e != nil {
		return e
	}
	if e = audit(ctx, tx, id, "password.change", "user", id); e != nil {
		return e
	}
	return s.commitAlertEvents(tx, true, realtime.Change{Kind: "access", UserID: id})
}
func (s *Store) LogoutAll(ctx context.Context, id string) error {
	tx, e := s.db.BeginTx(ctx, nil)
	if e != nil {
		return e
	}
	defer tx.Rollback()
	if _, e = tx.ExecContext(ctx, `UPDATE login_history SET ended_at=?,end_reason='logout_all' WHERE user_id=? AND ended_at=''`, now(), id); e != nil {
		return e
	}
	if _, e = tx.ExecContext(ctx, `DELETE FROM web_sessions WHERE user_id=?`, id); e != nil {
		return e
	}
	if e = audit(ctx, tx, id, "sessions.revoke", "user", id); e != nil {
		return e
	}
	return s.commitAlertEvents(tx, true, realtime.Change{Kind: "access", UserID: id})
}
func (s *Store) Invite(ctx context.Context, actor string, a auth.Account, hash string, expires time.Time) error {
	tx, e := s.db.BeginTx(ctx, nil)
	if e != nil {
		return e
	}
	defer tx.Rollback()
	if _, e = tx.ExecContext(ctx, `DELETE FROM user_invitations WHERE expires_at<=?`, now()); e != nil {
		return e
	}
	var n int
	if e = tx.QueryRowContext(ctx, `SELECT count(*) FROM users WHERE username=?`, a.Username).Scan(&n); e != nil {
		return e
	}
	if n != 0 {
		return auth.ErrConflict
	}
	if _, e = tx.ExecContext(ctx, `INSERT INTO user_invitations VALUES(?,?,?,?,?,?,?)`, a.ID, hash, a.Username, a.Email, a.Role, at(expires), actor); e != nil {
		return constraint(e)
	}
	if e = audit(ctx, tx, actor, "user.invite", "invitation", a.ID); e != nil {
		return e
	}
	return tx.Commit()
}
func (s *Store) AcceptInvitation(ctx context.Context, hash string, u auth.User) error {
	tx, e := s.db.BeginTx(ctx, nil)
	if e != nil {
		return e
	}
	defer tx.Rollback()
	var a auth.Account
	var actor string
	e = tx.QueryRowContext(ctx, `SELECT id,username,email,role,created_by FROM user_invitations WHERE token_hash=? AND expires_at>?`, hash, now()).Scan(&a.ID, &a.Username, &a.Email, &a.Role, &actor)
	if errors.Is(e, sql.ErrNoRows) {
		return auth.ErrUnauthorized
	}
	if e != nil {
		return e
	}
	if _, e = tx.ExecContext(ctx, `INSERT INTO users(id,username,email,role,password_hash,created_at) VALUES(?,?,?,?,?,?)`, u.ID, a.Username, a.Email, a.Role, u.PasswordHash, now()); e != nil {
		return constraint(e)
	}
	if _, e = tx.ExecContext(ctx, `DELETE FROM user_invitations WHERE id=?`, a.ID); e != nil {
		return e
	}
	if e = audit(ctx, tx, u.ID, "invitation.accept", "user", u.ID); e != nil {
		return e
	}
	return tx.Commit()
}
func protectAdmin(ctx context.Context, tx *sql.Tx, id string) error {
	var role string
	e := tx.QueryRowContext(ctx, `SELECT role FROM users WHERE id=? AND disabled=0`, id).Scan(&role)
	if errors.Is(e, sql.ErrNoRows) {
		return auth.ErrNotFound
	}
	if e != nil {
		return e
	}
	if role == "admin" {
		var n int
		if e = tx.QueryRowContext(ctx, `SELECT count(*) FROM users WHERE role='admin' AND disabled=0`).Scan(&n); e != nil {
			return e
		}
		if n <= 1 {
			return auth.ErrConflict
		}
	}
	return nil
}
func (s *Store) RemoveAccount(ctx context.Context, actor, id string) error {
	tx, e := s.db.BeginTx(ctx, nil)
	if e != nil {
		return e
	}
	defer tx.Rollback()
	if e = activeAdmin(ctx, tx, actor); e != nil {
		return e
	}
	r, e := tx.ExecContext(ctx, `DELETE FROM user_invitations WHERE id=?`, id)
	if e != nil {
		return e
	}
	n, _ := r.RowsAffected()
	if n == 0 {
		if e = protectAdmin(ctx, tx, id); e != nil {
			return e
		}
		if e = transferAdminOwnership(ctx, tx, actor, id); e != nil {
			return e
		}
		updated, err := tx.ExecContext(ctx, `UPDATE users SET disabled=1 WHERE id=? AND deleted_at='' AND role!='member'`, id)
		if err != nil {
			return err
		}
		if count, err := updated.RowsAffected(); err != nil {
			return err
		} else if count != 1 {
			return auth.ErrNotFound
		}
		if _, e = tx.ExecContext(ctx, `UPDATE login_history SET ended_at=?,end_reason='account_disabled' WHERE user_id=? AND ended_at=''`, now(), id); e != nil {
			return e
		}
		if _, e = tx.ExecContext(ctx, `DELETE FROM web_sessions WHERE user_id=?`, id); e != nil {
			return e
		}
	}
	if e = s.syncMemberGrants(ctx, tx); e != nil {
		return e
	}
	if e = audit(ctx, tx, actor, "user.remove", "user", id); e != nil {
		return e
	}
	return s.commitAlertEvents(tx, true, realtime.Change{Kind: "access", UserID: id}, realtime.Change{Kind: "engines"}, realtime.Change{Kind: "tasks"})
}
func (s *Store) ChangeRole(ctx context.Context, actor, id, role string) error {
	tx, e := s.db.BeginTx(ctx, nil)
	if e != nil {
		return e
	}
	defer tx.Rollback()
	if role != "admin" {
		if e = protectAdmin(ctx, tx, id); e != nil {
			return e
		}
	}
	if e = activeAdmin(ctx, tx, actor); e != nil {
		return e
	}
	if role != "admin" {
		if e = transferAdminOwnership(ctx, tx, actor, id); e != nil {
			return e
		}
	}
	r, e := tx.ExecContext(ctx, `UPDATE users SET role=? WHERE id=? AND disabled=0 AND role!='member'`, role, id)
	if e != nil {
		return e
	}
	n, _ := r.RowsAffected()
	if n != 1 {
		return auth.ErrNotFound
	}
	if _, e = tx.ExecContext(ctx, `UPDATE login_history SET ended_at=?,end_reason='role_changed' WHERE user_id=? AND ended_at=''`, now(), id); e != nil {
		return e
	}
	if _, e = tx.ExecContext(ctx, `DELETE FROM web_sessions WHERE user_id=?`, id); e != nil {
		return e
	}
	if role == "viewer" {
		if _, e = tx.ExecContext(ctx, `UPDATE engine_node_grants SET can_manage=0 WHERE user_id=?`, id); e != nil {
			return e
		}
	}
	if e = s.syncMemberGrants(ctx, tx); e != nil {
		return e
	}
	if e = audit(ctx, tx, actor, "user.role", "user", id); e != nil {
		return e
	}
	return s.commitAlertEvents(tx, true, realtime.Change{Kind: "access", UserID: id}, realtime.Change{Kind: "engines"}, realtime.Change{Kind: "tasks"})
}
