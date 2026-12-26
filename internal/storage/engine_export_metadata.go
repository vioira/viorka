package storage

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"time"

	"github.com/vioira/viorka/internal/proxy"
	"github.com/vioira/viorka/internal/subscription"
	v1 "github.com/vioira/viorka/protocol/v1"
)

// The command digest supports endpoint-only updates. The per-service proof
// binds the applied credential to its public landing and contains no login data.
type publicExportSnapshot struct {
	Command  string                         `json:"command"`
	Intent   string                         `json:"intent"`
	Services map[string]publicExportService `json:"services"`
}
type publicExportService struct {
	Enabled bool   `json:"enabled"`
	Shared  bool   `json:"shared,omitempty"`
	Proof   string `json:"proof,omitempty"`
}

func (s *Store) exportCommandDigest(command v1.EngineCommand) string {
	command.Version, command.RunIntent = "", ""
	command.AllowUnreachable = false
	mac := hmac.New(sha256.New, s.engineKey)
	mac.Write([]byte(canonicalCommand(command)))
	return hex.EncodeToString(mac.Sum(nil))
}

func (s *Store) publicExportMetadata(t engineTarget) (string, error) {
	snapshot := publicExportSnapshot{Command: s.exportCommandDigest(t.Command), Intent: t.Command.RunIntent, Services: make(map[string]publicExportService, len(t.Command.Services))}
	for _, wire := range t.Command.Services {
		if wire == nil {
			continue
		}
		snapshot.Services[wire.ID] = publicExportService{Enabled: wire.Enabled && !wire.AdmissionBlocked, Shared: wire.SharedUsers}
	}
	if t.Command.Name != "realm" {
		for _, svc := range t.Draft.Services {
			entry, ok := snapshot.Services[svc.ID]
			if !ok || !entry.Enabled || entry.Shared || svc.SharedUsers || !svc.Enabled || svc.PendingDelete || !proxy.ValidHost(svc.PublicHost) || svc.PublicPort == 0 {
				continue
			}
			cred, ok := t.Credentials[svc.ID]
			if !ok {
				continue
			}
			u, err := serviceConnectionURL(svc, cred)
			if err != nil {
				return "", err
			}
			node, err := subscription.ParseClientLink(u.String())
			if err != nil {
				return "", err
			}
			node.ServiceRef = subscription.ServiceRef{NodeID: t.Node, EngineID: t.ID, ServiceID: svc.ID}
			entry.Proof = s.relayExportProof(node, proxy.Endpoint{Host: svc.ListenHost, Port: svc.ListenPort})
			snapshot.Services[svc.ID] = entry
		}
	}
	raw, err := json.Marshal(snapshot)
	return string(raw), err
}

// Upgrade existing serving targets and apply receipts once. Inactive historical
// revisions cannot become a serving source until replayed as a new operation.
func (s *Store) backfillExportMetadata(ctx context.Context) error {
	for after := ""; ; {
		// Pin a bounded number of engines per transaction. Committed projections
		// survive interruption and are skipped when initialization resumes.
		next, err := s.backfillExportBatch(ctx, after)
		if err != nil {
			return err
		}
		if next == "" {
			break
		}
		after = next
	}
	return s.backfillConfirmedEndpointMetadata(ctx)
}

func (s *Store) backfillExportBatch(ctx context.Context, after string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	var boundary sql.NullString
	if err = tx.QueryRowContext(ctx, `SELECT max(id) FROM (SELECT id FROM engines WHERE id>? ORDER BY id LIMIT 16) batch`, after).Scan(&boundary); err != nil || !boundary.Valid {
		return "", err
	}
	rows, err := tx.QueryContext(ctx, `WITH selected AS (SELECT id,node_id FROM engines WHERE id>? AND id<=?),
    eligible AS (
      SELECT o.task_id FROM selected e JOIN engine_operations o ON o.engine_id=e.id WHERE o.operation='engine.apply' AND o.active=1
      UNION ALL SELECT (SELECT o.task_id FROM engine_operations o JOIN tasks t ON t.id=o.task_id WHERE o.engine_id=e.id AND o.operation='engine.apply' AND t.state='succeeded' AND `+currentInstallationOperation+` ORDER BY o.revision DESC LIMIT 1) FROM selected e)
    SELECT 0,e.id,e.node_id,t.engine_id,t.command_encrypted,t.public_snapshot,t.credential_encrypted FROM selected e JOIN engine_targets t ON t.engine_id=e.id WHERE t.export_metadata=''
    UNION ALL SELECT 1,o.engine_id,e.node_id,o.task_id,o.command_encrypted,o.public_snapshot,o.credential_encrypted FROM eligible x JOIN engine_operations o ON o.task_id=x.task_id JOIN selected e ON e.id=o.engine_id WHERE o.export_metadata=''`, after, boundary.String)
	if err != nil {
		return "", err
	}
	defer rows.Close()
	type record struct {
		id, raw   string
		operation bool
	}
	var batch []record
	for rows.Next() {
		var t engineTarget
		var operation bool
		var key, cmd, draft, creds string
		if err = rows.Scan(&operation, &t.ID, &t.Node, &key, &cmd, &draft, &creds); err != nil {
			return "", err
		}
		if err = json.Unmarshal([]byte(draft), &t.Draft); err != nil {
			return "", err
		}
		raw, err := s.openEngine(t.ID, cmd)
		if err != nil {
			return "", err
		}
		if err = json.Unmarshal(raw, &t.Command); err != nil {
			return "", err
		}
		raw, err = s.openEngine(t.ID, creds)
		if err != nil {
			return "", err
		}
		if err = json.Unmarshal(raw, &t.Credentials); err != nil {
			return "", err
		}
		metadata, err := s.publicExportMetadata(t)
		if err != nil {
			return "", err
		}
		batch = append(batch, record{key, metadata, operation})
	}
	if err = rows.Err(); err != nil {
		return "", err
	}
	rows.Close()
	for _, item := range batch {
		update := `UPDATE engine_targets SET export_metadata=? WHERE engine_id=?`
		if item.operation {
			update = `UPDATE engine_operations SET export_metadata=? WHERE task_id=?`
		}
		if _, err = tx.ExecContext(ctx, update, item.raw, item.id); err != nil {
			return "", err
		}
	}
	return boundary.String, tx.Commit()
}

func (s *Store) updatePublicSnapshot(ctx context.Context, tx *sql.Tx, t engineTarget, actor string) error {
	raw, err := json.Marshal(t.Draft)
	if err != nil {
		return err
	}
	metadata, err := s.publicExportMetadata(t)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `UPDATE engine_targets SET public_snapshot=?,export_metadata=?,updated_by=? WHERE engine_id=? AND revision=?`, string(raw), metadata, actor, t.ID, t.Revision)
	if err == nil && t.Command.UsesHopping() {
		err = refreshEngineReservations(ctx, tx, t.ID, t.Node)
	}
	return err
}

type relayTargetState struct {
	draft   proxy.Draft
	intent  string
	blocked bool
}

func (s *Store) relayTargetStateTx(ctx context.Context, tx *sql.Tx, engine, service string, metadataOnly bool, entry *relayEntryRead) (relayTargetState, error) {
	var state relayTargetState
	if !metadataOnly {
		if entry.target == nil {
			t, err := s.readTarget(ctx, tx, engine)
			if err != nil {
				return state, err
			}
			entry.target = &t
		}
		t := entry.target
		state.draft, state.intent = t.Draft, t.Command.RunIntent
		for _, svc := range t.Command.Services {
			if svc.ID == service {
				state.blocked = !svc.Enabled || svc.AdmissionBlocked
				break
			}
		}
		return state, nil
	}
	var draft, metadata string
	err := tx.QueryRowContext(ctx, `SELECT public_snapshot,export_metadata FROM engine_targets WHERE engine_id=?`, engine).Scan(&draft, &metadata)
	if err != nil {
		return state, err
	}
	var snapshot publicExportSnapshot
	if err = json.Unmarshal([]byte(metadata), &snapshot); err != nil {
		return state, err
	}
	if err = json.Unmarshal([]byte(draft), &state.draft); err != nil {
		return state, err
	}
	state.intent = snapshot.Intent
	if svc, ok := snapshot.Services[service]; ok {
		state.blocked = !svc.Enabled
	}
	return state, nil
}

// These sources follow the task, observation, and endpoint precedence used by
// engineConnectionsTx. Callers restrict selected_engines before expanding JSON.
const directSourceCTEs = `published AS (
        SELECT e.id,e.observed_revision,t.revision,t.sync_error,t.public_snapshot,t.export_metadata,
           (SELECT o.task_id FROM engine_operations o JOIN tasks task ON task.id=o.task_id
            WHERE o.engine_id=e.id AND o.operation='engine.apply' AND task.state='succeeded' AND ` + currentInstallationOperation + ` ORDER BY o.revision DESC LIMIT 1) AS applied_task
        FROM engines e JOIN engine_targets t ON t.engine_id=e.id WHERE e.id IN (SELECT engine_id FROM selected_engines)
    ), sources AS (
        SELECT p.*,op.public_snapshot applied_snapshot,op.export_metadata applied_metadata,
           p.revision<=p.observed_revision AND (op.task_id IS NULL OR
             (p.sync_error='' AND json_extract(p.export_metadata,'$.command')=json_extract(op.export_metadata,'$.command'))) AS use_target,
           (z.state='matched' AND z.observed_encrypted<>'' AND z.observed_revision>0 AND z.observed_revision>=coalesce(op.revision,0)) AS use_observation,
           (z.reason='reenrollment' AND z.observed_encrypted='') AS await_reenrollment
        FROM published p LEFT JOIN engine_operations op ON op.task_id=p.applied_task LEFT JOIN subscription_restore_engines z ON z.engine_id=p.id
    ), endpoints AS (
        SELECT p.id engine_id,svc.value,CASE WHEN p.use_target THEN p.export_metadata ELSE p.applied_metadata END metadata
        FROM sources p CROSS JOIN json_each(CASE WHEN p.use_target THEN p.public_snapshot ELSE p.applied_snapshot END,'$.services') svc
    )`

// l.service_id identifies the selected service. An endpoint-only edit overlays
// an applied or observed command only while both normalized commands match.
const confirmedServiceProof = `CASE WHEN p.use_observation THEN CASE
    WHEN p.sync_error='' AND p.revision<=p.observed_revision
      AND json_extract(rest.export_metadata,'$.command')=json_extract(p.export_metadata,'$.command')
      AND EXISTS(SELECT 1 FROM json_each(p.public_snapshot,'$.services') j WHERE json_extract(j.value,'$.id')=l.service_id
        AND (coalesce(json_extract(j.value,'$.public_host'),'')<>rest.public_host OR coalesce(CAST(json_extract(j.value,'$.public_port') AS INTEGER),0)<>rest.public_port))
    THEN '' ELSE coalesce(json_extract(rest.export_metadata,'$.proof'),'') END
  WHEN z.state IS NOT NULL AND (rest.service_id IS NULL OR rest.public_host<>coalesce(json_extract(ep.value,'$.public_host'),'') OR rest.public_port<>coalesce(CAST(json_extract(ep.value,'$.public_port') AS INTEGER),0)) THEN ''
  ELSE coalesce(json_extract(ep.metadata,'$.services."' || l.service_id || '".proof'),'') END`

func publicRelayLandingMatches(ctx context.Context, tx *sql.Tx, path relayPath) (bool, error) {
	var proof string
	err := tx.QueryRowContext(ctx, `WITH selected_engines AS (SELECT CAST(? AS TEXT) engine_id), link AS (SELECT CAST(? AS TEXT) service_id), `+directSourceCTEs+`
    SELECT `+confirmedServiceProof+` FROM sources p JOIN engines e ON e.id=p.id CROSS JOIN link l
    LEFT JOIN endpoints ep ON ep.engine_id=e.id AND json_extract(ep.value,'$.id')=l.service_id
    LEFT JOIN subscription_restore_engines z ON z.engine_id=e.id
    LEFT JOIN subscription_restore_endpoints rest ON rest.engine_id=e.id AND rest.service_id=l.service_id
    WHERE e.ownership='managed' AND (z.state IS NULL OR (z.state='matched' AND NOT p.await_reenrollment)) AND `+runningRelayLanding, path.LandingEngineID, path.LandingServiceID).Scan(&proof)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return proof != "" && proof == path.ExportProof, err
}

// A post-restore observation can supersede the most recent successful task.
// Keep its proof on the confirmed endpoint: a pending target may subsequently
// contain different credentials and will no longer represent this observation.
func (s *Store) confirmedEndpointMetadata(ctx context.Context, tx *sql.Tx, engine, node, service, host string, port int) (string, error) {
	var sealed string
	var revision int64
	if err := tx.QueryRowContext(ctx, `SELECT observed_encrypted,observed_revision FROM subscription_restore_engines WHERE engine_id=?`, engine).Scan(&sealed, &revision); err != nil {
		return "", err
	}
	if sealed == "" || revision == 0 {
		return "{}", nil
	}
	raw, err := s.openEngine(engine, sealed)
	if err != nil {
		return "", err
	}
	var observation v1.EngineRecovery
	if err = json.Unmarshal(raw, &observation); err != nil {
		return "", err
	}
	if v1.ValidateRecoveryObservation(engine, &observation) != nil || int64(observation.Command.Revision) != revision {
		return "{}", nil
	}
	if observation.Command.Name == "realm" {
		return "{}", nil
	}
	for _, wire := range observation.Command.Services {
		if wire.ID != service || wire.SharedUsers || !wire.Enabled {
			continue
		}
		v, credential := observedService(wire)
		v.PublicHost, v.PublicPort = host, port
		u, err := serviceConnectionURL(v, credential)
		if err != nil {
			return "", err
		}
		n, err := subscription.ParseClientLink(u.String())
		if err != nil {
			return "", err
		}
		n.ServiceRef = subscription.ServiceRef{NodeID: node, EngineID: engine, ServiceID: service}
		value, err := json.Marshal(map[string]string{"command": s.exportCommandDigest(*observation.Command), "proof": s.relayExportProof(n, proxy.Endpoint{Host: v.ListenHost, Port: v.ListenPort})})
		return string(value), err
	}
	return "{}", nil
}

func (s *Store) backfillConfirmedEndpointMetadata(ctx context.Context) error {
	for {
		done, err := s.backfillConfirmedEndpoint(ctx)
		if done || err != nil {
			return err
		}
	}
}

func (s *Store) backfillConfirmedEndpoint(ctx context.Context) (bool, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	var engine, node, service, host string
	var port int
	err = tx.QueryRowContext(ctx, `SELECT ep.engine_id,e.node_id,ep.service_id,ep.public_host,ep.public_port FROM subscription_restore_endpoints ep JOIN engines e ON e.id=ep.engine_id WHERE ep.export_metadata IS NULL LIMIT 1`).Scan(&engine, &node, &service, &host, &port)
	if errors.Is(err, sql.ErrNoRows) {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	metadata, err := s.confirmedEndpointMetadata(ctx, tx, engine, node, service, host, port)
	if err != nil {
		return false, err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE subscription_restore_endpoints SET export_metadata=? WHERE engine_id=? AND service_id=?`, metadata, engine, service); err != nil {
		return false, err
	}
	return false, tx.Commit()
}
