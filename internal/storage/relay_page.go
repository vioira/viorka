package storage

import (
	"context"
	"database/sql"
	"slices"
	"strings"

	"github.com/vioira/viorka/internal/proxy"
	"github.com/vioira/viorka/internal/subscription"
)

const relayDiagnosticColumns = `r.quota_drain_user_id IS NOT NULL,
 ((r.quota_user_id IS NOT NULL OR r.quota_drain_user_id IS NOT NULL) AND n.relay_admission_capable=0),
 EXISTS(SELECT 1 FROM quota_service_masks m WHERE m.engine_id=e.id AND m.service_id=r.id),
 r.confirmed_revision,r.quota_apply_revision,e.last_absent_revision,r.verify_after,n.state='online',
 coalesce(json_extract(t.result_json,'$.engine.status'),''),r.id,n.id,n.name,r.draft_json,
 r.target_revision,e.observed_revision,e.observed_at,r.stopped_at,e.status,l.node_id,
 (n.state='online' AND n.agent_management_connected=1 AND n.engine_capable=1 AND n.engine_profile IN ('','realm') AND n.relay_probe_capable=1),coalesce(p.path_json,''),coalesce(p.landing_confirmation,''),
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
// cache entry and landing evidence, with probes bounded to each chunk. Single-route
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
 last_task.id IS NOT NULL,
 coalesce(json_extract(last_task.result_json,'$.engine.relay_probe.listen'),''),
 coalesce(json_extract(last_task.result_json,'$.engine.relay_probe.dial'),''),
 coalesce(q.revision,0),coalesce(q.host,''),coalesce(q.port,0),coalesce(q.state,''),
 coalesce(q.checked_at,''),coalesce(q.address,'')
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
		var hasProbe bool
		if err = rows.Scan(&key.id, &key.revision, &v.lastCode, &hasProbe, &p.Listen,
			&p.Dial, &q.Revision, &q.Endpoint.Host, &q.Endpoint.Port, &q.State,
			&q.At, &q.Address); err != nil {
			return err
		}
		if hasProbe {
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

// Summary reads share the distribution verdict with diagnostics but never
// hydrate the Realm draft, publish review, sibling names or probe details.
// Read the minimum task and publication evidence needed to verify serving.
// The landing predicate is a prefilter: a prior target may have rolled back,
// so its membership must still be checked against the resolved path.
func (read *relayReader) summaries(ctx context.Context, where string, args []any, visit func(proxy.RelaySummary)) (int, string, error) {
	rows, err := read.tx.QueryContext(ctx, `SELECT r.id,n.id,n.name,n.state='online',r.draft_json,r.target_revision,e.observed_revision,r.stopped_at,
 coalesce(p.operation,''),coalesce(t.state,''),coalesce(t.updated_at,''),
 coalesce(p.path_json,''),coalesce(p.landing_confirmation,''),e.status,coalesce(et.sync_error,''),
 coalesce(json_extract(t.result_json,'$.engine.status'),''),coalesce(json_extract(t.result_json,'$.error_code'),t.last_error,''),
 r.confirmed_revision,e.last_absent_revision,r.quota_apply_revision,r.quota_drain_user_id IS NOT NULL,
 ((r.quota_user_id IS NOT NULL OR r.quota_drain_user_id IS NOT NULL) AND n.relay_admission_capable=0),
 EXISTS(SELECT 1 FROM quota_service_masks m WHERE m.engine_id=e.id AND m.service_id=r.id),
 EXISTS(SELECT 1 FROM subscription_restore_engines z WHERE z.engine_id=e.id AND z.state!='matched'),
 (u.role='admin' OR (u.role='operator' AND entry_grant.can_manage=1)),
 NOT EXISTS(SELECT 1 FROM engine_operations a WHERE a.engine_id=e.id AND a.active=1)
 AND (coalesce(et.revision,0)<=e.observed_revision OR coalesce(et.sync_error,'')!=''),
 (p.route_id IS NULL OR EXISTS(SELECT 1 FROM engines pub WHERE pub.id=json_extract(p.path_json,'$.landing_engine_id')))
 AND (r.confirmed_revision=0 OR r.confirmed_revision>=r.target_revision OR coalesce(t.state,'')!='failed'
 OR EXISTS(SELECT 1 FROM engines prev WHERE prev.id=json_extract(prior_path.path_json,'$.landing_engine_id'))),
 `+relayReadLanding+relayReadFrom+relayDiagnosticJoins+`
 WHERE r.deleted=0 AND u.role!='member' AND `+relayReadAccess+where+` ORDER BY r.id LIMIT ?`, append(append([]any{read.actor}, args...), relayReadBatchSize)...)
	if err != nil {
		return 0, "", err
	}
	defer rows.Close()
	type record struct {
		relayDiagnostic
		publishable bool
	}
	var records []record
	var published []any
	last := ""
	for rows.Next() {
		var d record
		r := &d.route
		var present bool
		if err = rows.Scan(&r.ID, &r.EntryNode, &r.EntryName, &r.Online, &d.draftRaw, &r.TargetRevision, &r.ObservedRevision, &r.StoppedAt,
			&d.operation, &r.TaskState, &r.TaskAt, &d.pathRaw, &d.confirmation, &d.status, &d.syncError, &d.reportedStatus, &r.ErrorCode,
			&d.confirmed, &d.absent, &d.quotaRevision, &d.detached, &d.admissionUnavailable, &d.savedBlock, &d.isolated,
			&r.CanManage, &d.publishable, &present, &d.landingAllowed); err != nil {
			return 0, "", err
		}
		if d.landingAllowed && !present {
			return 0, "", sql.ErrNoRows
		}
		if d.landingAllowed && d.pathRaw != "" {
			published = append(published, r.ID)
		}
		records = append(records, d)
		last = r.ID
	}
	if err = rows.Err(); err != nil {
		return 0, "", err
	}
	read.probes = map[relayRevision]relayProbeRead{}
	if err = read.loadProbes(ctx, published); err != nil {
		return 0, "", err
	}
	for i := range records {
		d := &records[i]
		r, _, err := read.resolve(ctx, &d.relayDiagnostic, false, false)
		if err != nil {
			return 0, "", err
		}
		visit(relayCard(r, d.publishable))
	}
	return len(records), last, nil
}

func relayCard(r proxy.RelayRoute, publishable bool) proxy.RelaySummary {
	path := func(p *proxy.RelayPath) *proxy.RelayPathSummary {
		if p == nil {
			return nil
		}
		return &proxy.RelayPathSummary{EngineID: p.EngineID, Name: p.Name, Version: p.Version, Public: p.Public, Listen: p.Listen, Dial: p.Dial,
			LandingEngineID: p.LandingEngineID, LandingServiceID: p.LandingServiceID, LandingName: p.LandingName, LandingProtocol: p.LandingProtocol}
	}
	out := proxy.RelaySummary{ID: r.ID, EntryNode: r.EntryNode, EntryName: r.EntryName, Draft: *path(&r.Draft), Published: path(r.Published), ServingPath: path(r.ServingPath),
		ServingRevision: r.ServingRevision, TargetRevision: r.TargetRevision, ObservedRevision: r.ObservedRevision, Online: r.Online,
		PublicStale: r.PublicStale, AppliedRunning: r.AppliedRunning, TaskState: r.TaskState, StoppedAt: r.StoppedAt, RemovedAt: r.RemovedAt,
		Reason: r.Reason, CanManage: r.CanManage, CleanupOnly: r.CleanupOnly, CanPublish: r.CanManage && !r.CleanupOnly && publishable, CredentialPending: r.CredentialReview != nil}
	if r.PublicProbe != nil {
		out.PublicState = r.PublicProbe.State
	}
	if r.Probe != nil {
		out.ListenState = r.Probe.Listen
		out.DialState = r.Probe.Dial
	}
	return out
}

func (s *Store) summaryReader(tx *sql.Tx, actor string) *relayReader {
	return &relayReader{store: s, tx: tx, actor: actor, entries: map[string]*relayEntryRead{}, landings: map[relayLandingKey]relayPath{}}
}

func (s *Store) visitRelayIDs(ctx context.Context, tx *sql.Tx, actor string, ids []string, visit func(proxy.RelaySummary)) error {
	read := s.summaryReader(tx, actor)
	for chunk := range slices.Chunk(ids, relayReadBatchSize) {
		args := make([]any, len(chunk))
		for i, id := range chunk {
			args[i] = id
		}
		n, _, err := read.summaries(ctx, " AND r.id IN ("+placeholders(len(args))+")", args, visit)
		if err != nil {
			return err
		}
		if n != len(chunk) {
			return proxy.ErrForbidden
		}
	}
	return nil
}

func (read *relayReader) visitScope(ctx context.Context, q proxy.RelayListQuery, visit func(proxy.RelaySummary)) error {
	where := ""
	var args []any
	if q.EntryEngine != "" {
		where += " AND r.engine_id=?"
		args = append(args, q.EntryEngine)
	}
	if q.LandingEngine != "" || q.Service != "" {
		var paths []string
		for _, alias := range []string{"r", "p", "prior_path"} {
			var cond []string
			for i, value := range []string{q.LandingEngine, q.Service} {
				if value == "" {
					continue
				}
				key := []string{"landing_engine_id", "landing_service_id"}[i]
				field := "r." + key
				if alias != "r" {
					field = "json_extract(" + alias + ".path_json,'$." + key + "')"
				}
				cond = append(cond, field+"=?")
				args = append(args, value)
			}
			paths = append(paths, "("+strings.Join(cond, " AND ")+")")
		}
		where += " AND (" + strings.Join(paths, " OR ") + ") AND " + relayReadLanding
	}
	last := ""
	for {
		n, next, err := read.summaries(ctx, where+" AND r.id>?", append(args, last), visit)
		if err != nil || n < relayReadBatchSize {
			return err
		}
		last = next
	}
}
