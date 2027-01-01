package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"

	"github.com/vioira/viorka/internal/proxy"
)

const candidateEngineBatch = 20

// All rows in a batch have passed subscriptionActor and the node export
// grant check on the same read snapshot. Nothing outlives this batch.
type candidateEngine struct {
	subscriptionEngine
	engine                                                   proxy.Engine
	observedRevision                                         int64
	observedSealed, restoreReason                            string
	endpoints                                                map[string]proxy.Endpoint
	targetCommand, targetCredentials, targetRaw, targetActor string
	appliedCommand, appliedCredentials, appliedRaw           string
	appliedRevision                                          int64
	online, uninstalling, review                             bool
	sharedIDs                                                []string
}

func candidateEnginesTx(ctx context.Context, tx *sql.Tx, actor string, admin bool, after, eligible string) ([]*candidateEngine, error) {
	rows, err := tx.QueryContext(ctx, `SELECT e.id,e.node_id,e.name,coalesce(e.version,''),n.name,n.state='offline',
 e.ownership,e.status,e.observed_revision,n.state='online',r.state,coalesce(r.draft_needs_review,0),
 coalesce(r.observed_revision,0),coalesce(r.observed_encrypted,''),coalesce(r.reason,''),
 coalesce(t.revision,0),coalesce(t.sync_error,''),coalesce(t.command_encrypted,''),coalesce(t.credential_encrypted,''),coalesce(t.public_snapshot,''),coalesce(t.updated_by,''),
 coalesce(a.revision,0),coalesce(a.command_encrypted,''),coalesce(a.credential_encrypted,''),coalesce(a.public_snapshot,''),
 EXISTS(SELECT 1 FROM shared_user_services k WHERE k.engine_id=e.id),
 EXISTS(SELECT 1 FROM engine_operations u WHERE u.engine_id=e.id AND u.operation='engine.uninstall' AND u.active=1)
 FROM engines e JOIN nodes n ON n.id=e.node_id
 LEFT JOIN engine_targets t ON t.engine_id=e.id AND e.name!='realm'
 LEFT JOIN subscription_restore_engines r ON r.engine_id=e.id
 LEFT JOIN engine_operations a ON a.task_id=(SELECT o.task_id FROM engine_operations o JOIN tasks t ON t.id=o.task_id
    WHERE o.engine_id=e.id AND o.operation='engine.apply' AND `+currentInstallationOperation+` AND t.state='succeeded'
    ORDER BY o.revision DESC LIMIT 1) AND e.name!='realm'
 WHERE e.id>? AND `+eligible+` AND e.ownership='managed'
 AND (?=1 OR EXISTS(SELECT 1 FROM engine_node_grants g WHERE g.node_id=e.node_id AND g.user_id=? AND g.can_export=1))
 AND (e.name='realm' OR t.engine_id IS NOT NULL OR EXISTS(SELECT 1 FROM shared_user_services k WHERE k.engine_id=e.id))
 ORDER BY e.id LIMIT ?`, after, admin, actor, candidateEngineBatch)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	cache := cachedExportReads(ctx, tx)
	cache.candidates = make(map[string]*candidateEngine, candidateEngineBatch)
	var engines []*candidateEngine
	var shared, restored []any
	for rows.Next() {
		var c candidateEngine
		e := &c.subscriptionEngine
		var recovery sql.NullString
		var hasShared bool
		m := &c.engine
		if err := rows.Scan(&e.ID, &e.NodeID, &e.Name, &e.Version, &e.NodeName, &e.Offline,
			&m.Ownership, &m.Status, &m.ObservedRevision, &c.online, &recovery, &c.review,
			&c.observedRevision, &c.observedSealed, &c.restoreReason,
			&m.PublishedRevision, &m.SyncError, &c.targetCommand, &c.targetCredentials, &c.targetRaw, &c.targetActor,
			&c.appliedRevision, &c.appliedCommand, &c.appliedCredentials, &c.appliedRaw, &hasShared, &c.uninstalling); err != nil {
			return nil, err
		}
		engines = append(engines, &c)
		if e.Name == "realm" {
			continue
		}
		m.ID, m.NodeID, m.Name = e.ID, e.NodeID, e.Name
		if !hasShared && c.targetRaw != "" {
			if err := json.Unmarshal([]byte(c.targetRaw), &m.PublishedDraft); err != nil {
				return nil, err
			}
		}
		cache.candidates[e.ID] = &c
		cache.recovery[e.ID] = recovery
		if recovery.String == "matched" {
			restored = append(restored, e.ID)
		}
		if hasShared {
			shared = append(shared, e.ID)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()
	if len(shared) > 0 {
		if err := loadSharedCandidates(ctx, tx, cache, shared); err != nil {
			return nil, err
		}
	}
	if len(restored) > 0 {
		if err := loadCandidateEndpoints(ctx, tx, cache, restored); err != nil {
			return nil, err
		}
	}
	return engines, nil
}

// Shared endpoints also need draft-only services, capability negotiation and
// sync diagnostics. Reuse the full engine projection only for this subset.
func loadSharedCandidates(ctx context.Context, tx *sql.Tx, cache *exportReadCache, ids []any) error {
	list := placeholders(len(ids))
	rows, err := tx.QueryContext(ctx, `SELECT `+engineColumns+` FROM engines e LEFT JOIN engine_drafts d ON d.engine_id=e.id WHERE e.id IN (`+list+`)`, ids...)
	if err != nil {
		return err
	}
	for rows.Next() {
		e, err := scanEngine(rows)
		if err != nil {
			rows.Close()
			return err
		}
		cache.candidates[e.ID].engine = e
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	rows, err = tx.QueryContext(ctx, `SELECT k.engine_id,k.service_id FROM shared_user_services k WHERE k.engine_id IN (`+list+`) ORDER BY k.engine_id,k.service_id`, ids...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id, service string
		if err := rows.Scan(&id, &service); err != nil {
			return err
		}
		// Retained user state alone does not make a removed service a
		// candidate. Bound this list by the draft and published services.
		c := cache.candidates[id]
		match := func(s proxy.Service) bool { return s.ID == service && s.SharedUsers }
		if slices.ContainsFunc(c.engine.Draft.Services, match) ||
			c.engine.PublishedDraft != nil && slices.ContainsFunc(c.engine.PublishedDraft.Services, match) {
			c.sharedIDs = append(c.sharedIDs, service)
		}
	}
	return rows.Err()
}

func loadCandidateEndpoints(ctx context.Context, tx *sql.Tx, cache *exportReadCache, ids []any) error {
	rows, err := tx.QueryContext(ctx, `SELECT engine_id,service_id,public_host,public_port FROM subscription_restore_endpoints WHERE engine_id IN (`+placeholders(len(ids))+`)`, ids...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id, service string
		var endpoint proxy.Endpoint
		if err := rows.Scan(&id, &service, &endpoint.Host, &endpoint.Port); err != nil {
			return err
		}
		c := cache.candidates[id]
		if c.endpoints == nil {
			c.endpoints = make(map[string]proxy.Endpoint)
		}
		c.endpoints[service] = endpoint
	}
	return rows.Err()
}

// A missing confirmation has no usable endpoint, including after restoration.
func confirmedExportEndpoint(ctx context.Context, tx *sql.Tx, id, service string) (proxy.Endpoint, error) {
	if cache := cachedExportReads(ctx, tx); cache != nil && cache.candidates[id] != nil {
		return cache.candidates[id].endpoints[service], nil
	}
	var ep proxy.Endpoint
	err := tx.QueryRowContext(ctx, `SELECT public_host,public_port FROM subscription_restore_endpoints WHERE engine_id=? AND service_id=?`, id, service).Scan(&ep.Host, &ep.Port)
	if errors.Is(err, sql.ErrNoRows) {
		return proxy.Endpoint{}, nil
	}
	return ep, err
}
