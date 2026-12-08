package storage

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"time"

	"github.com/vioira/viorka/internal/auth"
	"github.com/vioira/viorka/internal/proxy"
	"github.com/vioira/viorka/internal/subscription"
	v1 "github.com/vioira/viorka/protocol/v1"
)

// The identity model is chosen when the service is created. An old service
// identifier must never turn a downloaded service password into a personal one.
func recordSharedModes(ctx context.Context, tx *sql.Tx, actor string, e proxy.Engine, draft proxy.Draft) error {
	for _, svc := range draft.Services {
		var shared bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM shared_user_services WHERE engine_id=? AND service_id=?)`, e.ID, svc.ID).Scan(&shared); err != nil {
			return err
		}
		if shared == svc.SharedUsers {
			continue
		}
		if shared {
			return proxy.ErrConflict
		}
		switch e.Name {
		case "xray":
			if !e.SharedUsersCapable || !v1.EngineVersionSupported("xray", e.Version) || svc.Protocol != "" {
				return proxy.ErrUnavailable
			}
			// A legacy quota update restarts Xray. Its shared members expect
			// individual account changes to leave existing transfers alone.
			var legacyQuota bool
			if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM quota_subscription_services WHERE engine_id=?)`, e.ID).Scan(&legacyQuota); err != nil {
				return err
			}
			if legacyQuota {
				return proxy.ErrConflict
			}
		case "sing-box":
			if !e.SingboxMetering || !e.SingboxUsersCapable || !v1.EngineVersionSupported("sing-box", e.Version) || !v1.SingboxSharedServiceSupported(svc.Protocol, svc.Method) {
				return proxy.ErrUnavailable
			}
			var role string
			if err := tx.QueryRowContext(ctx, `SELECT role FROM users WHERE id=?`, actor).Scan(&role); err != nil {
				return err
			}
			if role != "admin" {
				return proxy.ErrForbidden
			}
		default:
			return proxy.ErrUnavailable
		}
		for _, old := range e.Draft.Services {
			if old.ID == svc.ID {
				return proxy.ErrConflict
			}
		}
		if e.PublishedDraft != nil {
			for _, old := range e.PublishedDraft.Services {
				if old.ID == svc.ID {
					return proxy.ErrConflict
				}
			}
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO shared_user_services(engine_id,service_id) VALUES(?,?)`, e.ID, svc.ID); err != nil {
			return err
		}
	}
	return nil
}

const sharedUserLinks = `SELECT sub.user_id,l.engine_id,l.service_id FROM subscriptions sub
 JOIN subscription_service_links l ON l.subscription_id=sub.id AND l.invalidated=0
 JOIN shared_user_services s ON s.engine_id=l.engine_id AND s.service_id=l.service_id
 JOIN engines e ON e.id=s.engine_id AND e.node_id=l.node_id
 JOIN users u ON u.id=sub.user_id AND u.disabled=0 AND u.role='member'
 JOIN users owner ON owner.id=sub.owner_id AND owner.disabled=0 AND (owner.role='admin' OR (owner.role='operator' AND EXISTS(SELECT 1 FROM engine_node_grants a WHERE a.user_id=owner.id AND a.node_id=e.node_id AND a.can_export=1)))`

func (s *Store) sharedCredential(id string) (string, error) {
	uid, err := randomServiceUUID()
	if err != nil {
		return "", err
	}
	return s.sealEngine("shared-grant:"+id, []byte(uid))
}

func (s *Store) openSingboxGrantCredential(id, sealed string) (singboxSharedCredential, error) {
	var credential singboxSharedCredential
	raw, err := s.openEngine("shared-grant:"+id, sealed)
	if err != nil {
		return credential, err
	}
	if err := json.Unmarshal(raw, &credential); err != nil {
		return singboxSharedCredential{}, errors.New("invalid saved sing-box credential")
	}
	return credential, nil
}

func (s *Store) sharedCredentialForService(ctx context.Context, tx *sql.Tx, id, engine, service string) (string, error) {
	var name, raw string
	if err := tx.QueryRowContext(ctx, `SELECT e.name,coalesce(d.services_json,'[]') FROM engines e LEFT JOIN engine_drafts d ON d.engine_id=e.id WHERE e.id=?`, engine).Scan(&name, &raw); err != nil {
		return "", err
	}
	if name == "xray" {
		return s.sharedCredential(id)
	}
	if name != "sing-box" {
		return "", proxy.ErrInvalid
	}
	target, err := s.readTarget(ctx, tx, engine)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return "", err
	}
	var wire *v1.EngineService
	for _, candidate := range target.Command.Services {
		if candidate.ID == service && candidate.SharedUsers {
			wire = candidate
			break
		}
	}
	if wire == nil {
		var draft proxy.Draft
		if err = json.Unmarshal([]byte(raw), &draft.Services); err != nil {
			return "", err
		}
		if err = resolveDraftReferences(ctx, tx, &draft); err != nil {
			return "", err
		}
		for _, candidate := range draft.Services {
			if candidate.ID == service && candidate.SharedUsers && !candidate.PendingDelete {
				wire = &v1.EngineService{SharedUsers: true, Protocol: candidate.Protocol, Method: candidate.Method}
				break
			}
		}
	}
	credential, err := newSingboxSharedCredential(wire)
	if err != nil {
		return "", err
	}
	rawCredential, err := json.Marshal(credential)
	if err != nil {
		return "", err
	}
	return s.sealEngine("shared-grant:"+id, rawCredential)
}

func (s *Store) syncMemberGrants(ctx context.Context, tx *sql.Tx) error {
	// No engine IO occurs here. Both the intent and its queued job are visible
	// only after the surrounding account/subscription transaction commits.
	rows, err := tx.QueryContext(ctx, `WITH links AS (`+sharedUserLinks+`)
 SELECT coalesce(g.id,''),l.user_id,l.engine_id,l.service_id,1 FROM links l
 LEFT JOIN shared_user_grants g ON g.user_id=l.user_id AND g.engine_id=l.engine_id AND g.service_id=l.service_id
 WHERE g.id IS NULL OR g.linked=0
 UNION ALL SELECT g.id,g.user_id,g.engine_id,g.service_id,0 FROM shared_user_grants g WHERE g.linked=1 AND NOT EXISTS
 (SELECT 1 FROM links l WHERE l.user_id=g.user_id AND l.engine_id=g.engine_id AND l.service_id=g.service_id)`)
	if err != nil {
		return err
	}
	type change struct {
		id, user, engine, service string
		linked                    bool
	}
	var changes []change
	for rows.Next() {
		var c change
		if err = rows.Scan(&c.id, &c.user, &c.engine, &c.service, &c.linked); err != nil {
			rows.Close()
			return err
		}
		changes = append(changes, c)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	for _, c := range changes {
		fresh := c.id == ""
		if fresh {
			c.id = auth.Random()
		}
		var sealed string
		if c.linked {
			sealed, err = s.sharedCredentialForService(ctx, tx, c.id, c.engine, c.service)
			if err != nil {
				return err
			}
		}
		if fresh {
			_, err = tx.ExecContext(ctx, `INSERT INTO shared_user_grants(id,user_id,engine_id,service_id,version,credential_encrypted,linked,desired_present) VALUES(?,?,?,?,1,?,1,0)`, c.id, c.user, c.engine, c.service, sealed)
		} else {
			_, err = tx.ExecContext(ctx, `UPDATE shared_user_grants SET linked=?,desired_present=0,version=version+1,credential_version=credential_version+?,credential_encrypted=?,next_check='',
				last_error=CASE WHEN restore_pending=1 OR last_error='verify_restored_version' THEN 'verify_restored_version' ELSE '' END,
				restore_pending=CASE WHEN restore_pending=1 AND EXISTS(SELECT 1 FROM engines e WHERE e.id=engine_id AND e.name='sing-box') THEN 1 ELSE 0 END WHERE id=?`, c.linked, c.linked, sealed, c.id)
		}
		if err != nil {
			return err
		}
		if c.linked {
			allowed, err := sharedGrantQuotaAllows(ctx, tx, c.id, c.user, time.Now())
			if err != nil {
				return err
			}
			if _, err = tx.ExecContext(ctx, `UPDATE shared_user_grants SET desired_present=? WHERE id=?`, allowed, c.id); err != nil {
				return err
			}
		}
		if err = s.recordSharedIntent(ctx, tx, c.id, ""); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) recordSharedIntent(ctx context.Context, tx *sql.Tx, id, actor string) error {
	var node, service, encrypted, engine string
	var version, credentialVersion int64
	var present bool
	if err := tx.QueryRowContext(ctx, `SELECT e.node_id,g.service_id,g.version,g.desired_present,g.credential_encrypted,e.name,g.credential_version FROM shared_user_grants g JOIN engines e ON e.id=g.engine_id WHERE g.id=?`, id).Scan(&node, &service, &version, &present, &encrypted, &engine, &credentialVersion); err != nil {
		return err
	}
	action := "revoke"
	if present {
		action = "ensure"
	}
	var intent any
	if engine == "sing-box" {
		change := v1.EngineSingboxGrantChange{ServiceID: service, GrantID: id, Version: uint64(version), CredentialVersion: uint64(credentialVersion), Action: action}
		if present {
			credential, err := s.openSingboxGrantCredential(id, encrypted)
			if err != nil {
				return err
			}
			change.Username, change.Password, change.Uuid = credential.Username, credential.Password, credential.UUID
		}
		intent = change
	} else {
		change := v1.EngineUserChange{ServiceID: service, GrantID: id, Version: uint64(version), Action: action}
		if present {
			credential, err := s.openEngine("shared-grant:"+id, encrypted)
			if err != nil {
				return err
			}
			change.Uuid = string(credential)
		}
		intent = change
	}
	payload, err := json.Marshal(intent)
	if err != nil {
		return err
	}
	sealed, err := s.sealEngine("shared-intent:"+id, payload)
	if err != nil {
		return err
	}
	hash := sha256.Sum256(payload)
	if _, err := tx.ExecContext(ctx, `INSERT INTO config_revisions(id,node_id,resource_kind,resource_id,revision,sha256,desired_json,created_by,created_at)
 VALUES(?,?,'shared_user',?,?,?,?,NULLIF(?,''),?)`, auth.Random(), node, id, version, hex.EncodeToString(hash[:]), sealed, actor, now()); err != nil {
		return err
	}
	if err := audit(ctx, tx, actor, "subscription.grant.update", "shared_user", id); err != nil {
		return err
	}
	if engine == "sing-box" {
		return nil
	}
	// Cancel work that has never reached the Agent. A dispatched operation can
	// still complete. Its version is fenced in both the Agent and reply handler.
	if _, err := tx.ExecContext(ctx, `UPDATE tasks SET state='cancelled',updated_at=? WHERE state='queued' AND id IN (SELECT task_id FROM shared_user_jobs WHERE grant_id=? AND version<?)`, now(), id, version); err != nil {
		return err
	}
	_, err = queueSharedJob(ctx, tx, id, node, version, action)
	return err
}

func queueSharedJob(ctx context.Context, tx *sql.Tx, grant, node string, version int64, op string) (string, error) {
	task := auth.Random()
	if _, err := tx.ExecContext(ctx, `INSERT INTO tasks(id,node_id,task_type,idempotency_key,revision,state,created_at,updated_at,deadline_at,max_attempts) VALUES(?,?,?,?,?,'queued',?,?,?,1)`, task, node, v1.EngineUserOperation, task, version, now(), now(), at(time.Now().Add(5*time.Minute))); err != nil {
		return "", err
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO shared_user_jobs(task_id,grant_id,version,operation) VALUES(?,?,?,?)`, task, grant, version, op)
	return task, err
}

func (s *Store) rotateSharedGrantTx(ctx context.Context, tx *sql.Tx, actor, sub, engine, service string, version int64) (string, error) {
	if version < 1 {
		return "", subscription.ErrInvalid
	}
	item, err := subscriptionBaseTx(ctx, tx, actor, sub, true)
	if err != nil {
		return "", err
	}
	var id, node string
	var quarantined bool
	err = tx.QueryRowContext(ctx, `SELECT g.id,e.node_id,e.name='sing-box' AND g.restore_pending=1 FROM shared_user_grants g JOIN engines e ON e.id=g.engine_id JOIN subscriptions s ON s.user_id=g.user_id JOIN subscription_service_links l ON l.subscription_id=s.id AND l.engine_id=g.engine_id AND l.service_id=g.service_id WHERE s.id=? AND l.invalidated=0 AND g.engine_id=? AND g.service_id=? AND g.linked=1`, item.ID, engine, service).Scan(&id, &node, &quarantined)
	if errors.Is(err, sql.ErrNoRows) {
		return "", subscription.ErrNotFound
	}
	if err != nil {
		return "", err
	}
	if quarantined {
		return "", subscription.ErrConflict
	}
	if err = subscriptionExportAccessTx(ctx, tx, actor, node); err != nil {
		return "", err
	}
	if err = subscriptionExportAccessTx(ctx, tx, item.OwnerID, node); err != nil {
		return "", err
	}
	sealed, err := s.sharedCredentialForService(ctx, tx, id, engine, service)
	if err != nil {
		return "", err
	}
	r, err := tx.ExecContext(ctx, `UPDATE shared_user_grants SET credential_encrypted=?,version=version+1,credential_version=credential_version+1,restore_pending=0,next_check='',
		last_error=CASE WHEN restore_pending=1 OR last_error='verify_restored_version' THEN 'verify_restored_version' ELSE '' END WHERE id=? AND version=?`, sealed, id, version)
	if err != nil {
		return "", err
	}
	n, err := r.RowsAffected()
	if err != nil {
		return "", err
	}
	if n != 1 {
		return "", subscription.ErrConflict
	}
	if err = s.recordSharedIntent(ctx, tx, id, actor); err != nil {
		return "", err
	}
	return node, nil
}
