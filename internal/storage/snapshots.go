package storage

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/vioira/viorka/internal/inventory"
	"github.com/vioira/viorka/internal/proxy"
	"github.com/vioira/viorka/internal/settings"
	"github.com/vioira/viorka/migrations"
	v1 "github.com/vioira/viorka/protocol/v1"
	"net/url"
	"path/filepath"
	"strings"
)

func snapshotDB(path string, readOnly bool) (*sql.DB, error) {
	absolute, e := filepath.Abs(path)
	if e != nil {
		return nil, e
	}
	u := url.URL{Scheme: "file", Path: absolute}
	q := u.Query()
	if readOnly {
		q.Set("mode", "ro")
	}
	q.Add("_pragma", "foreign_keys(1)")
	u.RawQuery = q.Encode()
	db, e := sql.Open("sqlite", u.String())
	if e == nil {
		db.SetMaxOpenConns(1)
	}
	return db, e
}
func ValidateSnapshot(ctx context.Context, path string) error {
	db, e := snapshotDB(path, true)
	if e != nil {
		return e
	}
	defer db.Close()
	var result string
	if e = db.QueryRowContext(ctx, `PRAGMA quick_check`).Scan(&result); e != nil {
		return e
	}
	if result != "ok" {
		return fmt.Errorf("invalid snapshot integrity")
	}
	rows, e := db.QueryContext(ctx, `PRAGMA foreign_key_check`)
	if e != nil {
		return e
	}
	bad := rows.Next()
	e = rows.Err()
	rows.Close()
	if e != nil {
		return e
	}
	if bad {
		return fmt.Errorf("snapshot has foreign key violations")
	}
	files, e := migrations.Files.ReadDir(".")
	if e != nil {
		return e
	}
	var count int
	if e = db.QueryRowContext(ctx, `SELECT count(*) FROM schema_migrations`).Scan(&count); e != nil {
		return e
	}
	var publication, category int64
	if e = db.QueryRowContext(ctx, `SELECT revision,category_revision FROM status_publication WHERE id=1`).Scan(&publication, &category); e != nil {
		return fmt.Errorf("invalid status publication: %w", e)
	}
	if e := validateSnapshotDomains(ctx, db); e != nil {
		return e
	}
	if err := validateSnapshotPresets(ctx, db); err != nil {
		return err
	}
	if err := validateSnapshotTCPProbes(ctx, db); err != nil {
		return err
	}
	var invalidLink bool
	if e = db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM subscriptions WHERE token_hash IS NULL AND token_encrypted!='')`).Scan(&invalidLink); e != nil || invalidLink {
		return fmt.Errorf("invalid subscription token storage in snapshot")
	}
	rows, e = db.QueryContext(ctx, `SELECT DISTINCT agent_update_proxy FROM nodes WHERE agent_update_proxy!=''`)
	if e != nil {
		return e
	}
	for rows.Next() {
		var prefix string
		if err := rows.Scan(&prefix); err != nil {
			rows.Close()
			return err
		}
		if !v1.ValidUpdateProxy(prefix) {
			rows.Close()
			return fmt.Errorf("invalid Agent update proxy in snapshot")
		}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()
	var invalidUpdates int
	if e = db.QueryRowContext(ctx, `SELECT count(*) FROM nodes WHERE agent_update_delivery NOT IN (0,1) OR agent_auto_update NOT IN (0,1) OR agent_update_capable NOT IN (0,1) OR agent_management_connected NOT IN (0,1)`).Scan(&invalidUpdates); e != nil || invalidUpdates > 0 {
		return fmt.Errorf("invalid Agent update policy in snapshot")
	}
	var invalidEngineCapabilities bool
	if e = db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM nodes WHERE realm_udp_capable NOT IN (0,1) OR socks5_capable NOT IN (0,1) OR http_capable NOT IN (0,1) OR certificate_capable NOT IN (0,1) OR hysteria2_capable NOT IN (0,1) OR tuic_capable NOT IN (0,1) OR ss_inbound_capable NOT IN (0,1) OR ss_outbound_capable NOT IN (0,1)) OR EXISTS(SELECT 1 FROM engine_targets WHERE requires_realm_udp NOT IN (0,1) OR requires_socks5 NOT IN (0,1) OR requires_http NOT IN (0,1) OR requires_certificate NOT IN (0,1) OR requires_hysteria2 NOT IN (0,1) OR requires_tuic NOT IN (0,1) OR requires_ss_inbound NOT IN (0,1) OR requires_ss_outbound NOT IN (0,1)) OR EXISTS(SELECT 1 FROM engine_operations WHERE requires_realm_udp NOT IN (0,1) OR requires_socks5 NOT IN (0,1) OR requires_http NOT IN (0,1) OR requires_certificate NOT IN (0,1) OR requires_hysteria2 NOT IN (0,1) OR requires_tuic NOT IN (0,1) OR requires_ss_inbound NOT IN (0,1) OR requires_ss_outbound NOT IN (0,1))`).Scan(&invalidEngineCapabilities); e != nil || invalidEngineCapabilities {
		return fmt.Errorf("invalid engine capability metadata in snapshot")
	}
	for _, table := range []string{"user_quotas", "service_quota_cursors", "quota_service_masks", "member_subscriptions", "certificate_alerts", "certificates", "certificate_versions", "certificate_node_grants", "certificate_deployments", "certificate_scan_settings", "certificate_scan_runs", "certificate_scan_items", "relay_public_probes", "relay_probe_tasks", "relay_public_bindings", "relay_routes", "relay_publications", "agent_release_assets", "status_nodes", "node_categories", "node_category_members", "status_exchange_rates"} {
		var exists int
		if e = db.QueryRowContext(ctx, "SELECT count(*) FROM sqlite_master WHERE type='table' AND name=?", table).Scan(&exists); e != nil {
			return e
		}
		if exists != 1 {
			return fmt.Errorf("missing snapshot table %s", table)
		}
	}
	var invalidTransport bool
	if e = db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM relay_public_bindings WHERE transport NOT IN ('tcp','udp'))`).Scan(&invalidTransport); e != nil || invalidTransport {
		return fmt.Errorf("invalid relay transport in snapshot")
	}
	if _, e = db.ExecContext(ctx, `SELECT user_id,engine_id,service_id,assigned_at FROM quota_subscription_services LIMIT 0`); e != nil {
		return fmt.Errorf("invalid snapshot subscription service mapping: %w", e)
	}
	if err := validateSnapshotCertificates(ctx, db); err != nil {
		return err
	}
	if count != len(files) {
		return fmt.Errorf("incompatible snapshot schema")
	}
	for _, file := range files {
		data, e := migrations.Files.ReadFile(file.Name())
		if e != nil {
			return e
		}
		sum := sha256.Sum256(data)
		var hash string
		if e = db.QueryRowContext(ctx, `SELECT sha256 FROM schema_migrations WHERE version=? OR (?='0002_auth_and_task_leases.up.sql' AND version='0002_m0.up.sql')`, file.Name(), file.Name()).Scan(&hash); e != nil {
			return e
		}
		if hash != hex.EncodeToString(sum[:]) {
			return fmt.Errorf("snapshot schema mismatch")
		}
	}
	return nil
}
func validateSnapshotCertificates(ctx context.Context, db *sql.DB) error {
	var invalid bool
	err := db.QueryRowContext(ctx, `SELECT
 NOT EXISTS(SELECT 1 FROM certificate_scan_settings WHERE id=1)
 OR EXISTS(SELECT 1 FROM certificates c
   WHERE c.latest_version != coalesce((SELECT max(version) FROM certificate_versions WHERE certificate_id=c.id),0)
      OR NOT EXISTS(SELECT 1 FROM certificate_versions WHERE certificate_id=c.id AND version=c.target_version))
 OR EXISTS(SELECT 1 FROM certificate_deployments d WHERE d.queued_version>0 AND NOT EXISTS(SELECT 1 FROM certificate_versions v WHERE v.certificate_id=d.certificate_id AND v.version=d.queued_version))
 OR EXISTS(SELECT 1 FROM certificate_versions v WHERE NOT json_valid(v.san_json)
   OR json_type(v.san_json)!='array' OR EXISTS(SELECT 1 FROM json_each(v.san_json) WHERE type!='text'))`).Scan(&invalid)
	if err != nil {
		return fmt.Errorf("validate certificate snapshot: %w", err)
	}
	if invalid {
		return errors.New("invalid certificate metadata in snapshot")
	}
	return nil
}
func validateSnapshotPresets(ctx context.Context, db *sql.DB) error {
	rows, err := db.QueryContext(ctx, "SELECT name,protocol,config_json FROM protocol_presets")
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var name, protocol, raw string
		if err := rows.Scan(&name, &protocol, &raw); err != nil {
			return err
		}
		var c proxy.PresetConfig
		decoder := json.NewDecoder(strings.NewReader(raw))
		decoder.DisallowUnknownFields()
		if decoder.Decode(&c) != nil || c.Name != name || c.Protocol != protocol || proxy.ValidatePreset(c) != nil {
			return errors.New("invalid protocol preset in snapshot")
		}
	}
	return rows.Err()
}
func validateSnapshotTCPProbes(ctx context.Context, db *sql.DB) error {
	var targets, names, display string
	err := db.QueryRowContext(ctx, `SELECT tcp_probe_targets,tcp_probe_names,COALESCE(tcp_probe_display_targets,'null') FROM system_settings WHERE id=1`).Scan(&targets, &names, &display)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("read snapshot TCP settings: %w", err)
	}
	if err == nil {
		var cfg settings.Config
		if json.Unmarshal([]byte(targets), &cfg.TCPProbeTargets) != nil || json.Unmarshal([]byte(names), &cfg.TCPProbeNames) != nil || json.Unmarshal([]byte(display), &cfg.TCPProbeDisplayTargets) != nil || !cfg.ValidTCPProbes() {
			return errors.New("invalid snapshot TCP settings")
		}
	}
	// Older slots have typed SQL constraints. Validate the new variable-length tail
	// together with their addresses, including duplicate detection across slots.
	rows, err := db.QueryContext(ctx, `SELECT target_1,target_2,target_3,extra_targets FROM tcp_probe_history WHERE json_array_length(extra_targets)>0
 UNION ALL SELECT target_1,target_2,target_3,extra_targets FROM tcp_probe_history_old WHERE json_array_length(extra_targets)>0`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var first, second, third, raw string
		if err := rows.Scan(&first, &second, &third, &raw); err != nil {
			return err
		}
		var tail []*v1.TelemetryTCPProbe
		if err := json.Unmarshal([]byte(raw), &tail); err != nil {
			return err
		}
		if err := v1.ValidateTCPProbeResults(tail); err != nil {
			return fmt.Errorf("invalid snapshot TCP history: %w", err)
		}
		addresses := []string{first, second, third}
		for _, probe := range tail {
			addresses = append(addresses, probe.Target)
		}
		if err := v1.ValidateTCPProbeTargets(addresses); err != nil {
			return fmt.Errorf("invalid snapshot TCP history targets: %w", err)
		}
	}
	return rows.Err()
}

func validateSnapshotDomains(ctx context.Context, db *sql.DB) error {
	rows, err := db.QueryContext(ctx, `SELECT domain FROM nodes WHERE domain != '' OR domain IS NULL`)
	if err != nil {
		return fmt.Errorf("read snapshot node domains: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var domain string
		if err := rows.Scan(&domain); err != nil {
			return err
		}
		if normalized, ok := inventory.NormalizeNodeDomain(domain); !ok || domain != normalized {
			return fmt.Errorf("invalid node domain in snapshot")
		}
	}
	return rows.Err()
}

func PrepareRestoredSnapshot(ctx context.Context, path string) error {
	db, e := snapshotDB(path, false)
	if e != nil {
		return e
	}
	defer db.Close()
	tx, e := db.BeginTx(ctx, nil)
	if e != nil {
		return e
	}
	defer tx.Rollback()
	_, e = tx.ExecContext(ctx, `DELETE FROM alert_deliveries; DELETE FROM alert_states; UPDATE alert_channels SET secret_encrypted='',last_state='',last_at='',last_detail=''; UPDATE nodes SET socks5_capable=0,http_capable=0,certificate_capable=0,agent_update_delivery=0,agent_management_connected=0,agent_auto_update=0,agent_update_capable=0, outage_since=NULL,offline_alert_since=NULL; UPDATE backup_policy SET enabled=0,s3_json=json_set(s3_json,'$.enabled',json('false')),secret_encrypted='',revision=revision+1; UPDATE system_settings SET auto_backup=0,revision=revision+1; UPDATE node_registration_tokens SET revoked_at=strftime('%Y-%m-%dT%H:%M:%fZ','now') WHERE revoked_at IS NULL; DELETE FROM web_sessions; DELETE FROM agent_sessions; DELETE FROM agent_challenges; DELETE FROM user_invitations; UPDATE nodes SET enrollment_revoked_at=strftime('%Y-%m-%dT%H:%M:%fZ','now') WHERE enrollment_token_hash IS NOT NULL AND enrollment_revoked_at IS NULL; UPDATE nodes SET state='offline' WHERE state='online'; UPDATE tasks SET state='failed',last_error='Panel database restored' WHERE state IN ('queued','dispatched','accepted','running'); UPDATE managed_engine_recoveries SET snapshot_encrypted='' WHERE snapshot_encrypted!=''; UPDATE engine_operations SET active=0 WHERE task_id IN (SELECT id FROM tasks WHERE state='failed' AND last_error='Panel database restored'); UPDATE subscriptions SET token_hash=NULL,token_encrypted='',version=version+1; UPDATE member_subscriptions SET token_hash=NULL,token_encrypted=''; DELETE FROM subscription_restore_endpoints; DELETE FROM subscription_restore_engines; INSERT INTO subscription_restore_engines(engine_id,restored_at,state) SELECT id,strftime('%Y-%m-%dT%H:%M:%fZ','now'),'pending' FROM engines WHERE ownership='managed';`)
	if e != nil {
		return e
	}
	epoch := now()
	if _, e = tx.ExecContext(ctx, `UPDATE certificate_deployments SET state='restore_pending',active_task_id='',attempts=0,staged_version=0,desired_version=coalesce(nullif(queued_version,0),desired_version),queued_version=0,
 observed_version=0,observed_leaf_sha256='',service_results_json='[]',last_error_code='',last_error_message='',next_retry_at='',updated_at=?`, epoch); e != nil {
		return e
	}
	if _, e = tx.ExecContext(ctx, `INSERT INTO relay_public_probes(route_id,revision,epoch,host,port,requested_by,check_id,state,due_at)
 SELECT q.route_id,q.revision,?,q.host,q.port,q.requested_by,lower(hex(randomblob(16))),'queued',? FROM relay_public_probes q JOIN relay_routes r ON r.id=q.route_id AND r.target_revision=q.revision AND r.verify_after=q.epoch WHERE r.stopped_at='' AND r.deleted=0`, epoch, epoch); e != nil {
		return e
	}
	if _, e = tx.ExecContext(ctx, `UPDATE relay_routes SET confirmed_revision=0,verify_after=?`, epoch); e != nil {
		return e
	}
	if e = tx.Commit(); e != nil {
		return e
	}
	var busy, log, checkpointed int
	if e = db.QueryRowContext(ctx, `PRAGMA wal_checkpoint(TRUNCATE)`).Scan(&busy, &log, &checkpointed); e != nil {
		return e
	}
	if busy != 0 {
		return fmt.Errorf("restored snapshot is busy")
	}
	return nil
}

// CheckpointBeforeRestore requires exclusive process ownership and no application connections.
func CheckpointBeforeRestore(ctx context.Context, path string) error {
	db, e := snapshotDB(path, false)
	if e != nil {
		return e
	}
	defer db.Close()
	var busy, log, checkpointed int
	if e = db.QueryRowContext(ctx, `PRAGMA wal_checkpoint(TRUNCATE)`).Scan(&busy, &log, &checkpointed); e != nil {
		return e
	}
	if busy != 0 {
		return fmt.Errorf("database is busy; stop all Panel processes before restoring")
	}
	return nil
}
