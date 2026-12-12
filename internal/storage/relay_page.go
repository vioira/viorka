package storage

import (
	"context"
	"database/sql"
	"slices"

	"github.com/vioira/viorka/internal/proxy"
	"github.com/vioira/viorka/internal/subscription"
)

const relayDiagnosticColumns = `r.quota_drain_user_id IS NOT NULL,
 ((r.quota_user_id IS NOT NULL OR r.quota_drain_user_id IS NOT NULL) AND n.relay_admission_capable=0),
 EXISTS(SELECT 1 FROM quota_service_masks m WHERE m.engine_id=e.id AND m.service_id=r.id),
 r.confirmed_revision,r.quota_apply_revision,e.last_absent_revision,r.verify_after,n.state='online',
 coalesce(json_extract(t.result_json,'$.engine.status'),''),r.id,n.id,n.name,r.draft_json,
 r.target_revision,e.observed_revision,e.observed_at,r.stopped_at,e.status,l.node_id,
 (n.state='online' AND n.relay_probe_capable=1),coalesce(p.path_json,''),coalesce(p.landing_confirmation,''),
 coalesce(p.operation,''),coalesce(p.task_id,''),coalesce(t.state,''),coalesce(t.updated_at,''),
 coalesce(json_extract(t.result_json,'$.error_code'),t.last_error,''),coalesce(et.sync_error,''),
 EXISTS(SELECT 1 FROM subscription_restore_engines z WHERE z.engine_id=e.id AND z.state!='matched')`

const relayDiagnosticJoins = ` JOIN nodes n ON n.id=e.node_id LEFT JOIN tasks t ON t.id=p.task_id
 LEFT JOIN engine_targets et ON et.engine_id=e.id`

type relayDiagnostic struct {
	route                                      proxy.RelayRoute
	draftRaw, pathRaw, confirmation            string
	operation, landingNode, status, syncError  string
	isolated, admissionUnavailable, savedBlock bool
	detached, landingAllowed                   bool
	confirmed, absent, quotaRevision           int64
	verifyAfter, reportedStatus                string
}

func (d *relayDiagnostic) dest() []any {
	r := &d.route
	return []any{&d.detached, &d.admissionUnavailable, &d.savedBlock, &d.confirmed, &d.quotaRevision,
		&d.absent, &d.verifyAfter, &r.Online, &d.reportedStatus, &r.ID, &r.EntryNode, &r.EntryName,
		&d.draftRaw, &r.TargetRevision, &r.ObservedRevision, &r.ObservedAt, &r.StoppedAt, &d.status,
		&d.landingNode, &r.ProbeCapable, &d.pathRaw, &d.confirmation, &d.operation, &r.TaskID, &r.TaskState,
		&r.TaskAt, &r.ErrorCode, &d.syncError, &d.isolated}
}

// A reader belongs to one actor and one transaction. Only list readers
// populate the maps, bounded by a chunk of visible route IDs. Single-route
// operations and subscription exports still perform their own grant checks.
type relayReader struct {
	store    *Store
	tx       *sql.Tx
	actor    string
	entries  map[string]*relayEntryRead
	landings map[relayLandingKey]relayPath
	probes   map[relayRevision]relayProbeRead
}

type relayEntryRead struct {
	reviewed bool
	base     *proxy.RelayPublishBase
	target   *engineTarget
	blocked  map[string]bool
	siblings []relaySibling
}

type relaySibling struct{ id, name string }

func (read *relayReader) entry(engine string) *relayEntryRead {
	if v := read.entries[engine]; v != nil {
		return v
	}
	v := &relayEntryRead{}
	if read.entries != nil {
		read.entries[engine] = v
	}
	return v
}

func (read *relayReader) affected(ctx context.Context, entry *relayEntryRead, engine, id string) ([]string, error) {
	if entry.siblings == nil {
		// Fetch one extra visible publication to exclude the current route.
		rows, err := read.tx.QueryContext(ctx, `SELECT r.id,json_extract(p.path_json,'$.name')`+relayReadFrom+`
 WHERE r.engine_id=? AND r.deleted=0 AND p.operation='publish' AND `+relayReadLanding+` ORDER BY r.id LIMIT 33`, read.actor, engine)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		entry.siblings = []relaySibling{}
		for rows.Next() {
			var sibling relaySibling
			if err = rows.Scan(&sibling.id, &sibling.name); err != nil {
				return nil, err
			}
			entry.siblings = append(entry.siblings, sibling)
		}
		if err = rows.Err(); err != nil {
			return nil, err
		}
	}
	names := []string{}
	for _, sibling := range entry.siblings {
		if sibling.id != id {
			names = append(names, sibling.name)
			if len(names) == 32 {
				break
			}
		}
	}
	return names, nil
}

// Loopback legality also depends on which entry engine is dialing. Cache
// only the current identity proof, never a client link or a verdict about
// whether a particular publication matches it.
type relayLandingKey struct{ entry, engine, service string }

func (read *relayReader) landing(ctx context.Context, edit proxy.RelayEdit) (relayPath, subscription.ClientNode, error) {
	key := relayLandingKey{edit.EngineID, edit.LandingEngineID, edit.LandingServiceID}
	if path, ok := read.landings[key]; ok {
		return path, subscription.ClientNode{}, nil
	}
	path, node, err := relayLanding(ctx, read.store, read.tx, read.actor, edit)
	if read.landings != nil && err == nil {
		read.landings[key] = path
	}
	return path, node, err
}

type relayRevision struct {
	id       string
	revision int64
}

type relayProbeRead struct {
	summary  *proxy.RelayProbeSummary
	lastCode string
	public   *proxy.RelayPublicProbe
}

const relayProbeEvidence = `(t.state='succeeded' OR (t.state='failed' AND json_extract(t.result_json,'$.engine.error_code') IN ('engine_result_unknown','engine_config_unavailable')))`

// A failed replacement can still serve the prior revision. Keep the latest
// task for display separate from evidence and the epoch-bound public result.
func (read *relayReader) loadProbes(ctx context.Context, args []any) error {
	if len(args) == 0 {
		return nil
	}
	rows, err := read.tx.QueryContext(ctx, `SELECT x.route_id,x.revision,
 coalesce((SELECT json_extract(t.result_json,'$.engine.error_code')
   FROM relay_probe_tasks p JOIN tasks t ON t.id=p.task_id
   WHERE p.route_id=x.route_id AND p.revision=x.revision AND `+relayProbeEvidence+`
   ORDER BY t.created_at DESC,t.id DESC LIMIT 1),''),
 coalesce(last_task.id,''),coalesce(last_task.state,''),coalesce(last_task.updated_at,''),
 coalesce(json_extract(last_task.result_json,'$.engine.relay_probe.listen'),''),
 coalesce(json_extract(last_task.result_json,'$.engine.relay_probe.dial'),''),
 coalesce(json_extract(last_task.result_json,'$.error_code'),last_task.last_error,''),
 coalesce(q.check_id,''),coalesce(q.revision,0),coalesce(q.host,''),coalesce(q.port,0),coalesce(q.state,''),
 coalesce(q.source,''),coalesce(q.detail,''),coalesce(q.checked_at,''),coalesce(q.address,'')
 FROM relay_routes r JOIN relay_publications x ON x.route_id=r.id AND x.revision IN (r.target_revision,r.confirmed_revision)
 LEFT JOIN relay_public_probes q ON q.route_id=x.route_id AND q.revision=x.revision AND q.epoch=r.verify_after
 LEFT JOIN tasks last_task ON last_task.id=(
    SELECT t.id FROM relay_probe_tasks p JOIN tasks t ON t.id=p.task_id
    WHERE p.route_id=x.route_id AND p.revision=x.revision ORDER BY t.created_at DESC,t.id DESC LIMIT 1)
 WHERE r.id IN (`+placeholders(len(args))+`)`, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var key relayRevision
		var v relayProbeRead
		var p proxy.RelayProbeSummary
		var q proxy.RelayPublicProbe
		if err = rows.Scan(&key.id, &key.revision, &v.lastCode, &p.TaskID, &p.State, &p.At, &p.Listen,
			&p.Dial, &p.ErrorCode, &q.ID, &q.Revision, &q.Endpoint.Host, &q.Endpoint.Port, &q.State,
			&q.Source, &q.Detail, &q.At, &q.Address); err != nil {
			return err
		}
		if p.TaskID != "" {
			v.summary = &p
		}
		if q.Revision != 0 {
			v.public = &q
		}
		read.probes[key] = v
	}
	return rows.Err()
}

const relayReadBatchSize = 64

// Visit unique routes in index order. Stream results to avoid retaining a
// second list of full diagnostics on highly connected services.
func (s *Store) visitRelayPageTx(ctx context.Context, tx *sql.Tx, actor string, ids []string, visit func(proxy.RelayRoute)) error {
	for batch := range slices.Chunk(ids, relayReadBatchSize) {
		read := relayReader{store: s, tx: tx, actor: actor,
			entries: map[string]*relayEntryRead{}, landings: map[relayLandingKey]relayPath{}, probes: map[relayRevision]relayProbeRead{}}
		records, err := read.loadRoutes(ctx, batch)
		if err != nil {
			return err
		}
		var published []any
		for i := range records {
			d := &records[i]
			if d.landingAllowed && d.pathRaw != "" {
				published = append(published, d.route.ID)
			}
		}
		if err = read.loadProbes(ctx, published); err != nil {
			return err
		}
		for i := range records {
			route, _, err := read.resolve(ctx, &records[i], false, false)
			if err != nil {
				return err
			}
			route.Landings = relayLandings(route)
			visit(route)
		}
	}
	return nil
}

func (read *relayReader) loadRoutes(ctx context.Context, ids []string) ([]relayDiagnostic, error) {
	args := []any{read.actor}
	for _, id := range ids {
		args = append(args, id)
	}
	rows, err := read.tx.QueryContext(ctx, `SELECT `+relayDiagnosticColumns+`,
 (u.role='admin' OR (u.role='operator' AND entry_grant.can_manage=1)),
 (p.route_id IS NULL OR EXISTS(SELECT 1 FROM engines pub WHERE pub.id=json_extract(p.path_json,'$.landing_engine_id')))
 AND (r.confirmed_revision=0 OR r.confirmed_revision>=r.target_revision OR coalesce(t.state,'')!='failed'
 OR EXISTS(SELECT 1 FROM engines prev WHERE prev.id=json_extract(prior_path.path_json,'$.landing_engine_id'))),
 `+relayReadLanding+
		relayReadFrom+relayDiagnosticJoins+`
 WHERE r.deleted=0 AND u.role!='member' AND r.id IN (`+placeholders(len(ids))+`) AND `+relayReadAccess+` ORDER BY r.id`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	records := make([]relayDiagnostic, 0, len(ids))
	for rows.Next() {
		var d relayDiagnostic
		var landingsPresent bool
		if err = rows.Scan(append(d.dest(), &d.route.CanManage, &landingsPresent, &d.landingAllowed)...); err != nil {
			return nil, err
		}
		if d.landingAllowed && !landingsPresent {
			return nil, sql.ErrNoRows
		}
		records = append(records, d)
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	if len(records) != len(ids) {
		return nil, proxy.ErrForbidden
	}
	return records, nil
}
