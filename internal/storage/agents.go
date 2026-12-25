package storage

import (
	"context"
	"database/sql"
	"errors"
	"hash/maphash"
	"strings"
	"sync/atomic"
	"time"

	"github.com/vioira/viorka/internal/auth"
	"github.com/vioira/viorka/internal/inventory"
	"github.com/vioira/viorka/internal/realtime"
	v1 "github.com/vioira/viorka/protocol/v1"
)

func (s *Store) CreateEnrollment(ctx context.Context, actor string, opts auth.EnrollmentOptions, hash string, v auth.Enrollment) error {
	domain, valid := inventory.NormalizeNodeDomain(opts.Domain)
	if !valid || len(opts.Domain) > 254 {
		return inventory.ErrInvalidNodeDomain
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, `INSERT INTO nodes(id,enrollment_token_hash,name,kind,domain,enrollment_expires_at,created_by,created_at) VALUES(?,?,?,?,?,?,?,?)`, v.ID, hash, opts.Name, opts.Kind, domain, at(v.ExpiresAt), actor, now()); err != nil {
		return err
	}
	if err = audit(ctx, tx, actor, "node.create", "node", v.ID); err != nil {
		return err
	}
	if opts.Categories != nil {
		if err = assignEnrollmentCategories(ctx, tx, actor, v.ID, *opts.Categories); err != nil {
			return err
		}
	}
	if billing := opts.Billing; billing != nil {
		if billing.Price == nil && billing.ExpiresOn == nil {
			return auth.ErrInvalidEnrollmentBilling
		}
		_, err = saveNodeBillingTx(ctx, tx, actor, v.ID, inventory.BillingUpdate{
			ExpectedRevision: 1,
			Price:            billing.Price,
			Currency:         billing.Currency,
			PeriodMonths:     billing.PeriodMonths,
			ExpiresOn:        billing.ExpiresOn,
			TimeZone:         billing.TimeZone,
		})
		if errors.Is(err, auth.ErrInvalid) {
			return auth.ErrInvalidEnrollmentBilling
		}
		if err != nil {
			return err
		}
	}
	changes := []realtime.Change{{Kind: "nodes", NodeID: v.ID}}
	if opts.Traffic != nil {
		settings := v1.DefaultTelemetrySettings()
		settings.Traffic = opts.Traffic
		saved, err := saveTelemetrySettingsTx(ctx, tx, actor, v.ID, settings, "")
		if err != nil {
			return err
		}
		changes = append(changes, realtime.Change{Kind: "telemetry_settings", NodeID: v.ID, Revision: saved.Revision})
	}
	return s.commitChanges(tx, changes...)
}
func (s *Store) RevokeEnrollment(ctx context.Context, actor, id string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	r, err := tx.ExecContext(ctx, `UPDATE nodes SET enrollment_revoked_at=? WHERE id=?`, now(), id)
	if err != nil {
		return err
	}
	n, _ := r.RowsAffected()
	if n == 0 {
		return auth.ErrNotFound
	}
	if err = audit(ctx, tx, actor, "node.enrollment.revoke", "node", id); err != nil {
		return err
	}
	return tx.Commit()
}
func (s *Store) Enroll(ctx context.Context, hash, key string, engines ...*v1.EngineRecovery) (string, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	var id string
	err = tx.QueryRowContext(ctx, `UPDATE nodes SET enrollment_used_at=?,state='offline' WHERE enrollment_token_hash=? AND enrollment_used_at IS NULL AND enrollment_revoked_at IS NULL AND enrollment_expires_at>? AND state='pending' RETURNING id`, now(), hash, now()).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		// Recover a lost enrollment response only for the exact token/key binding.
		err = tx.QueryRowContext(ctx, `SELECT n.id FROM nodes n JOIN agent_credentials c ON c.node_id=n.id WHERE n.enrollment_token_hash=? AND n.enrollment_expires_at>? AND n.enrollment_revoked_at IS NULL AND n.state!='disabled' AND c.public_key=? AND c.status='active'`, hash, now(), key).Scan(&id)
		if errors.Is(err, sql.ErrNoRows) {
			return "", auth.ErrUnauthorized
		}
		if err != nil {
			return "", err
		}
		return id, s.commitChanges(tx, realtime.Change{Kind: "node", NodeID: id})
	}
	if err != nil {
		return "", err
	}
	var existing int
	if err = tx.QueryRowContext(ctx, `SELECT count(*) FROM agent_credentials WHERE public_key=?`, key).Scan(&existing); err != nil {
		return "", err
	}
	if existing > 0 {
		return "", auth.ErrConflict
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO agent_credentials(id,node_id,public_key,status,created_at) VALUES(?,?,?,'active',?)`, auth.Random(), id, key, now()); err != nil {
		return "", err
	}
	if err = s.recoverEngines(ctx, tx, id, engines); err != nil {
		return "", err
	}
	return id, s.commitChanges(tx, realtime.Change{Kind: "node", NodeID: id}, realtime.Change{Kind: "engines", NodeID: id})
}
func (s *Store) AgentKey(ctx context.Context, id string) (string, error) {
	var key string
	err := s.db.QueryRowContext(ctx, `SELECT c.public_key FROM agent_credentials c JOIN nodes n ON n.id=c.node_id WHERE c.node_id=? AND c.status='active' AND n.state!='disabled'`, id).Scan(&key)
	if errors.Is(err, sql.ErrNoRows) {
		err = auth.ErrUnauthorized
	}
	return key, err
}
func (s *Store) SaveChallenge(ctx context.Context, node string, c auth.Challenge) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, `DELETE FROM agent_challenges WHERE expires_at<=? OR node_id=?`, now(), node); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO agent_challenges VALUES(?,?,?,?)`, c.ID, node, c.Message, at(c.ExpiresAt)); err != nil {
		return err
	}
	return tx.Commit()
}
func (s *Store) ConsumeChallenge(ctx context.Context, id string, verify func(string, string) bool, hash string, expiry time.Time) (string, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	var node, msg, key string
	err = tx.QueryRowContext(ctx, `SELECT c.node_id,c.message,k.public_key FROM agent_challenges c JOIN agent_credentials k ON k.node_id=c.node_id JOIN nodes n ON n.id=c.node_id WHERE c.id=? AND c.expires_at>? AND k.status='active' AND n.state!='disabled'`, id, now()).Scan(&node, &msg, &key)
	if errors.Is(err, sql.ErrNoRows) {
		return "", auth.ErrUnauthorized
	}
	if err != nil {
		return "", err
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM agent_challenges WHERE id=?`, id); err != nil {
		return "", err
	}
	if !verify(key, msg) {
		if err = tx.Commit(); err != nil {
			return "", err
		}
		return "", auth.ErrUnauthorized
	}
	// Retain other nodes' expired sessions for safe refresh classification.
	// Each node replaces its own session; deletion still cascades with identity.
	if _, err = tx.ExecContext(ctx, `DELETE FROM agent_sessions WHERE node_id=?`, node); err != nil {
		return "", err
	}
	// Bind subsequent migration receipts to the exact challenge the node signed.
	_, rest, _ := strings.Cut(msg, "\n")
	origin, _, _ := strings.Cut(rest, "\n")
	if _, err = tx.ExecContext(ctx, `INSERT INTO agent_sessions(token_hash,node_id,expires_at,signed_origin) VALUES(?,?,?,?)`, hash, node, at(expiry), origin); err != nil {
		return "", err
	}
	return node, s.commitChanges(tx, realtime.Change{Kind: "node", NodeID: node, AgentSessionChanged: true})
}

// RotateAgentSession replaces the old credential only while the originating
// identity and bearer are still valid. A concurrent reset or renewal wins.
func (s *Store) RotateAgentSession(ctx context.Context, node, previous, next string, expiry time.Time, verify func(key, origin string) bool) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var key, origin string
	err = tx.QueryRowContext(ctx, `SELECT c.public_key,s.signed_origin FROM agent_sessions s
 JOIN agent_credentials c ON c.node_id=s.node_id JOIN nodes n ON n.id=s.node_id
 WHERE s.token_hash=? AND s.node_id=? AND s.expires_at>? AND c.status='active' AND n.state!='disabled'`, previous, node, now()).Scan(&key, &origin)
	if errors.Is(err, sql.ErrNoRows) {
		return auth.ErrUnauthorized
	}
	if err != nil {
		return err
	}
	if !verify(key, origin) {
		return auth.ErrUnauthorized
	}
	result, err := tx.ExecContext(ctx, `UPDATE agent_sessions SET token_hash=?,expires_at=?
 WHERE token_hash=? AND node_id=? AND signed_origin=? AND expires_at>? AND expires_at<? AND EXISTS (
 SELECT 1 FROM agent_credentials c JOIN nodes n ON n.id=c.node_id WHERE c.node_id=? AND c.public_key=? AND c.status='active' AND n.state!='disabled'
 )`, next, at(expiry), previous, node, origin, now(), at(expiry), node, key)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return auth.ErrUnauthorized
	}
	return s.commitChanges(tx, realtime.Change{Kind: "node", NodeID: node, AgentSessionChanged: true})
}

var agentSessionSeed = maphash.MakeSeed()

// Shards bound memory without retaining node IDs or credentials. A collision
// only causes another connection to recheck its own bearer on the primary.
func (s *Store) agentSessionGeneration(node string) *atomic.Uint64 {
	return &s.agentSessionGenerations[maphash.String(agentSessionSeed, node)%uint64(len(s.agentSessionGenerations))]
}
func (s *Store) AgentSessionGeneration(node string) uint64 {
	return s.agentSessionGeneration(node).Load()
}

func (s *Store) AgentSession(ctx context.Context, hash string) (string, time.Time, error) {
	var node, expiry, credential, state string
	err := s.db.QueryRowContext(ctx, `SELECT s.node_id,s.expires_at,c.status,n.state FROM agent_sessions s JOIN nodes n ON n.id=s.node_id JOIN agent_credentials c ON c.node_id=n.id WHERE s.token_hash=?`, hash).Scan(&node, &expiry, &credential, &state)
	if errors.Is(err, sql.ErrNoRows) {
		return "", time.Time{}, auth.ErrUnauthorized
	}
	if err != nil {
		return "", time.Time{}, err
	}
	// Permanent rejection takes precedence over expiration. Do not refresh a
	// revoked identity simply because its old token also expired.
	if credential != "active" {
		return "", time.Time{}, auth.ErrAgentIdentityRevoked
	}
	if state == "disabled" {
		return "", time.Time{}, auth.ErrAgentNodeDisabled
	}
	t, err := time.Parse(time.RFC3339Nano, expiry)
	if err != nil {
		return "", time.Time{}, err
	}
	if !t.After(time.Now()) {
		return "", time.Time{}, auth.ErrAgentSessionExpired
	}
	return node, t, nil
}
func (s *Store) RevokeNode(ctx context.Context, actor, id string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	r, err := tx.ExecContext(ctx, `UPDATE nodes SET state='disabled',agent_management_connected=0,agent_auto_update=0,origin_migration='',offline_alert_since=NULL,enrollment_revoked_at=? WHERE id=?`, now(), id)
	if err != nil {
		return err
	}
	n, _ := r.RowsAffected()
	if n == 0 {
		return auth.ErrNotFound
	}
	if _, err = tx.ExecContext(ctx, `UPDATE agent_credentials SET status='revoked',revoked_at=? WHERE node_id=?`, now(), id); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM agent_sessions WHERE node_id=?`, id); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM agent_challenges WHERE node_id=?`, id); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE tasks SET state='cancelled',updated_at=? WHERE node_id=? AND state IN ('queued','dispatched','accepted','running')`, now(), id); err != nil {
		return err
	}
	if err = audit(ctx, tx, actor, "node.revoke", "node", id); err != nil {
		return err
	}
	return s.commitChanges(tx, realtime.Change{Kind: "node", NodeID: id, AgentSessionChanged: true})
}
