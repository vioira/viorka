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
	"os"
	"path/filepath"
	"strings"
)

func snapshotURL(path string, readOnly bool) (string, error) {
	absolute, e := filepath.Abs(path)
	if e != nil {
		return "", e
	}
	u := url.URL{Scheme: "file", Path: absolute}
	q := u.Query()
	if readOnly {
		q.Set("mode", "ro")
	}
	q.Add("_pragma", "foreign_keys(1)")
	u.RawQuery = q.Encode()
	return u.String(), nil
}

func snapshotDB(path string, readOnly bool) (*sql.DB, error) {
	uri, e := snapshotURL(path, readOnly)
	if e != nil {
		return nil, e
	}
	db, e := sql.Open("sqlite", uri)
	if e == nil {
		db.SetMaxOpenConns(1)
	}
	return db, e
}

// ValidateBackupSnapshot operates only on a private, temporary snapshot. A
// matching prefix of migration receipts can be advanced before domain checks.
func ValidateBackupSnapshot(ctx context.Context, path string) error {
	db, err := snapshotDB(path, false)
	if err != nil {
		return err
	}
	defer db.Close()
	files, err := migrations.Files.ReadDir(".")
	if err != nil {
		return err
	}
	var count int
	if err = db.QueryRowContext(ctx, `SELECT count(*) FROM schema_migrations`).Scan(&count); err != nil {
		return fmt.Errorf("read snapshot schema: %w", err)
	}
	if count == 0 || count > len(files) {
		return fmt.Errorf("incompatible snapshot schema")
	}
	if count < len(files) {
		if err = (&Store{db: db}).migrate(ctx, path, false); err != nil {
			return fmt.Errorf("upgrade temporary snapshot: %w", err)
		}
	}
	return ValidateSnapshot(ctx, path)
}

func ValidateSnapshot(ctx context.Context, path string) error {
	db, e := snapshotDB(path, true)
	if e != nil {
		return e
	}
	defer db.Close()
	var packed bool
	if e = db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM sqlite_schema WHERE lower(name) IN ('v3_hours','v3_meta'))`).Scan(&packed); e != nil {
		return e
	}
	if packed {
		return errors.New("packed traffic must be expanded before validation")
	}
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
		return fmt.Errorf("incompatible snapshot schema: %w", e)
	}
	if count != len(files) {
		return fmt.Errorf("incompatible snapshot schema")
	}
	for _, file := range files {
		data, err := migrations.Files.ReadFile(file.Name())
		if err != nil {
			return err
		}
		sum := sha256.Sum256(data)
		var hash string
		if err = db.QueryRowContext(ctx, `SELECT sha256 FROM schema_migrations WHERE version=?`, file.Name()).Scan(&hash); err != nil {
			return fmt.Errorf("incompatible snapshot migration %s: %w", file.Name(), err)
		}
		if hash != hex.EncodeToString(sum[:]) {
			return fmt.Errorf("snapshot migration checksum mismatch: %s", file.Name())
		}
	}
	var indexes int
	if e = db.QueryRowContext(ctx, `SELECT count(*) FROM sqlite_schema WHERE type='index' AND
		((tbl_name='tasks' AND name IN ('tasks_created_id','tasks_state_created_id','tasks_visible_created_id')) OR
		 (tbl_name='nodes' AND name='nodes_online_seen') OR (tbl_name='audit_logs' AND name='audit_logs_created_id'))`).Scan(&indexes); e != nil {
		return fmt.Errorf("validate scheduler indexes: %w", e)
	}
	if indexes != 5 {
		return errors.New("missing scheduler index in snapshot")
	}
	for _, table := range []string{"metrics_history", "metrics_history_old"} {
		var invalid bool
		if err := db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM `+table+`
			WHERE typeof(ram_percent_count)!='integer' OR typeof(swap_percent_count)!='integer'
			OR NOT ((ram_percent_count=0 AND ram_percent_sum IS NULL) OR (ram_percent_count>0 AND typeof(ram_percent_sum)='real' AND ram_percent_sum BETWEEN 0 AND 100.0*ram_percent_count))
			OR NOT ((swap_percent_count=0 AND swap_percent_sum IS NULL) OR (swap_percent_count>0 AND typeof(swap_percent_sum)='real' AND swap_percent_sum BETWEEN 0 AND 100.0*swap_percent_count)))`).Scan(&invalid); err != nil {
			return fmt.Errorf("validate memory history: %w", err)
		}
		if invalid {
			return errors.New("invalid memory history in snapshot")
		}
	}
	var invalidProbe bool
	if e = db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM relay_probe_tasks p JOIN tasks t ON t.id=p.task_id
		WHERE t.task_type!='engine.inspect' OR t.relay_probe_source NOT IN ('auto','manual','legacy','legacy_auto'))`).Scan(&invalidProbe); e != nil {
		return fmt.Errorf("validate relay probe tasks: %w", e)
	}
	if invalidProbe {
		return errors.New("invalid relay probe task in snapshot")
	}
	var invalidAttempts bool
	if e = db.QueryRowContext(ctx, `SELECT NOT EXISTS(SELECT 1 FROM sqlite_schema WHERE type='trigger' AND tbl_name='tasks' AND name='task_attempt_transition')
		OR EXISTS(SELECT 1 FROM task_attempt_events a JOIN tasks t ON t.id=a.task_id
		WHERE a.attempt>t.attempt OR julianday(a.recorded_at) IS NULL)`).Scan(&invalidAttempts); e != nil {
		return fmt.Errorf("validate task attempt events: %w", e)
	}
	if invalidAttempts {
		return errors.New("invalid task attempt history in snapshot")
	}
	var publication, category int64
	if e = db.QueryRowContext(ctx, `SELECT revision,category_revision FROM status_publication WHERE id=1 AND show_billing IN (0,1) AND daily_traffic_days IN (0,7,30,90,180,366)`).Scan(&publication, &category); e != nil {
		return fmt.Errorf("invalid status publication: %w", e)
	}
	if e := validateSnapshotAlerts(ctx, db); e != nil {
		return e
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
	if err := validateSnapshotCleanup(ctx, db); err != nil {
		return err
	}
	if err := validateMemberTrafficSnapshot(ctx, db); err != nil {
		return err
	}
	var validAgentUA bool
	if err := db.QueryRowContext(ctx, `SELECT
		(SELECT count(*) FROM agent_user_agent_settings)=1
		AND EXISTS(SELECT 1 FROM agent_user_agent_settings WHERE id=1
			AND mode IN ('off','observe','enforce') AND phase IN ('stable','prepared','rotating')
			AND ((revision=1 AND mode='off' AND phase='stable' AND values_encrypted='') OR (revision>1 AND values_encrypted!='')))
		AND NOT EXISTS(SELECT 1 FROM agent_user_agent_nodes WHERE revision<=1 OR length(matched) NOT IN (0,64)
			OR delivery NOT IN ('pending','applied','failed','stale','unsupported'))`).Scan(&validAgentUA); err != nil || !validAgentUA {
		return errors.New("invalid Agent User-Agent settings in snapshot")
	}
	var validTurnstile bool
	if err := db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM turnstile_settings WHERE id=1 AND revision>=1
		AND enabled IN (0,1) AND login_enabled IN (0,1) AND length(site_key)<=256
		AND ((enabled=0 AND login_enabled=0) OR (site_key!='' AND secret_encrypted!='')))`).Scan(&validTurnstile); err != nil || !validTurnstile {
		return errors.New("invalid Turnstile settings in snapshot")
	}
	var invalidUserCredentials bool
	if e = db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM users WHERE (role='member') != (password_hash IS NULL))
		OR EXISTS(SELECT 1 FROM users u WHERE u.role='member' AND (
			EXISTS(SELECT 1 FROM web_sessions WHERE user_id=u.id) OR
			EXISTS(SELECT 1 FROM passkeys WHERE user_id=u.id)))`).Scan(&invalidUserCredentials); e != nil {
		return fmt.Errorf("validate snapshot user credentials: %w", e)
	}
	if invalidUserCredentials {
		return errors.New("invalid user credentials in snapshot")
	}
	var duplicateRuleOrder bool
	if e = db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM subscription_rules
  GROUP BY COALESCE(order_key,id) HAVING count(*)>1)`).Scan(&duplicateRuleOrder); e != nil {
		return fmt.Errorf("validate subscription rule order: %w", e)
	}
	if duplicateRuleOrder {
		return errors.New("duplicate subscription rule ordering key in snapshot")
	}
	var invalidLink bool
	if e = db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM subscriptions
		WHERE (token_hash IS NULL AND token_encrypted!='') OR
		      (token_hash IS NOT NULL AND (length(token_hash)!=64 OR token_encrypted='')))`).Scan(&invalidLink); e != nil || invalidLink {
		return fmt.Errorf("invalid subscription token storage in snapshot")
	}
	var validPersonalIndex bool
	if e = db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM pragma_index_list('subscriptions') i
		WHERE "unique"=1 AND partial=0
		AND (SELECT count(*) FROM pragma_index_info(i.name))=1
		AND EXISTS(SELECT 1 FROM pragma_index_info(i.name) WHERE name='user_id'))
		AND NOT EXISTS(SELECT 1 FROM subscriptions s JOIN users u ON u.id=s.user_id WHERE u.role!='member')`).Scan(&validPersonalIndex); e != nil {
		return fmt.Errorf("validate personal subscription ownership: %w", e)
	}
	if !validPersonalIndex {
		return errors.New("invalid personal subscription ownership in snapshot")
	}
	var missingSubscriptionNode bool
	if e = db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM subscription_service_links l
		WHERE NOT EXISTS(SELECT 1 FROM nodes n WHERE n.id=l.node_id))`).Scan(&missingSubscriptionNode); e != nil {
		return fmt.Errorf("validate subscription nodes: %w", e)
	}
	if missingSubscriptionNode {
		return errors.New("subscription references a missing node in snapshot")
	}
	var validFetchCoverage bool
	if e = db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM subscription_fetch_coverage WHERE id=1 AND complete_since>=0)`).Scan(&validFetchCoverage); e != nil {
		return fmt.Errorf("validate snapshot subscription fetch coverage: %w", e)
	}
	if !validFetchCoverage {
		return errors.New("invalid subscription fetch coverage in snapshot")
	}
	if _, e = db.ExecContext(ctx, `SELECT accessed_at,format,successes FROM subscription_fetch_counts LIMIT 0`); e != nil {
		return fmt.Errorf("invalid snapshot subscription fetch counts: %w", e)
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
	var invalidGrant bool
	if e = db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM shared_user_grants g JOIN users u ON u.id=g.user_id
	JOIN engines eng ON eng.id=g.engine_id WHERE eng.name NOT IN ('xray','sing-box') OR u.role!='member' OR (g.linked=1 AND g.credential_encrypted='')
	OR typeof(g.credential_version)!='integer' OR g.credential_version<1 OR g.credential_version>g.version) OR EXISTS(
	SELECT 1 FROM shared_user_jobs j JOIN tasks t ON t.id=j.task_id JOIN shared_user_grants g ON g.id=j.grant_id JOIN engines eng ON eng.id=g.engine_id
	WHERE eng.name!='xray' OR t.node_id!=eng.node_id OR t.task_type!='engine.user.change' OR j.version>g.version)
	OR EXISTS(SELECT 1 FROM shared_grant_quota_cursors c JOIN shared_user_grants g ON g.id=c.grant_id WHERE c.user_id!=g.user_id OR c.version>g.version)
	OR EXISTS(SELECT 1 FROM singbox_admission a JOIN engines e ON e.id=a.engine_id WHERE e.name!='sing-box' OR a.sequence<=0 OR a.base_revision<=0 OR a.policy_encrypted=''
	OR a.confirmed_sequence<0 OR a.confirmed_sequence>a.sequence OR a.phase NOT IN ('apply','inspect','retry','confirmed')
	OR EXISTS(SELECT 1 FROM tasks t WHERE t.id=a.task_id AND (t.node_id!=e.node_id OR t.task_type!='engine.singbox.admission')))
	OR EXISTS(SELECT 1 FROM singbox_admission_blocks b WHERE b.requested NOT IN (0,1) OR b.confirmed NOT IN (0,1)
	OR (b.service_id='')=(b.grant_id='') OR (b.service_id!='' AND length(b.assignment)!=32)
	OR (b.grant_id!='' AND (b.credential_version<1 OR b.intent_version<b.credential_version)))
	OR EXISTS(SELECT 1 FROM singbox_user_jobs j JOIN tasks t ON t.id=j.task_id JOIN engines eng ON eng.id=j.engine_id
	WHERE eng.name!='sing-box' OR t.node_id!=eng.node_id OR t.task_type!='engine.singbox.users')
	OR EXISTS(SELECT 1 FROM singbox_grant_meters m JOIN engines eng ON eng.id=m.engine_id
	LEFT JOIN shared_user_grants g ON g.id=m.grant_id WHERE eng.name!='sing-box' OR m.held_at_retirement NOT IN (0,1) OR (g.id IS NOT NULL AND
	(g.user_id!=m.user_id OR g.engine_id!=m.engine_id OR g.service_id!=m.service_id OR g.credential_version<m.credential_version OR g.version<m.intent_version)))`).Scan(&invalidGrant); e != nil {
		return fmt.Errorf("validate shared grants: %w", e)
	}
	if invalidGrant {
		return fmt.Errorf("invalid shared grant ownership or job in snapshot")
	}
	if err := validateRolloutSnapshot(ctx, db); err != nil {
		return fmt.Errorf("validate Agent rollout: %w", err)
	}
	var invalidUpdates int
	if e = db.QueryRowContext(ctx, `SELECT count(*) FROM nodes WHERE agent_update_delivery NOT IN (0,1) OR agent_auto_update NOT IN (0,1) OR agent_update_capable NOT IN (0,1) OR agent_management_connected NOT IN (0,1)`).Scan(&invalidUpdates); e != nil || invalidUpdates > 0 {
		return fmt.Errorf("invalid Agent update policy in snapshot")
	}
	// Lifecycle operations capture the current draft for review, but only
	// engine.apply sends its outbound mode to the Agent.
	var invalidOutboundMode bool
	if e = db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM nodes WHERE outbound_ip_mode_capable NOT IN (0,1))
		OR EXISTS(SELECT 1 FROM engines WHERE outbound_ip_mode NOT IN ('','ipv4_only') OR (name='realm' AND outbound_ip_mode!=''))
		OR EXISTS(SELECT 1 FROM engine_drafts d JOIN engines e ON e.id=d.engine_id
			WHERE d.outbound_ip_mode NOT IN ('','ipv4_only') OR (e.name='realm' AND d.outbound_ip_mode!=''))
		OR EXISTS(SELECT 1 FROM (
			SELECT engine_id,requires_outbound_ip_mode AS required,1 AS applies,coalesce(json_extract(public_snapshot,'$.outbound_ip_mode'),'') AS mode FROM engine_targets
			UNION ALL
			SELECT engine_id,requires_outbound_ip_mode,operation='engine.apply',coalesce(json_extract(public_snapshot,'$.outbound_ip_mode'),'') FROM engine_operations
		) m JOIN engines e ON e.id=m.engine_id
			WHERE mode NOT IN ('','ipv4_only') OR (e.name='realm' AND mode!='') OR required!=(applies AND mode='ipv4_only'))`).Scan(&invalidOutboundMode); e != nil {
		return fmt.Errorf("validate outbound IP mode in snapshot: %w", e)
	}
	if invalidOutboundMode {
		return errors.New("invalid engine outbound IP mode in snapshot")
	}
	if e = validateSnapshotHysteria2Options(ctx, db); e != nil {
		return fmt.Errorf("invalid Hysteria2 options in snapshot: %w", e)
	}
	if e = validateSnapshotHopping(ctx, db); e != nil {
		return fmt.Errorf("invalid Hysteria2 hopping state in snapshot: %w", e)
	}
	var invalidEngineCapabilities bool
	if e = db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM nodes WHERE engine_profile NOT IN ('','sing-box','xray','realm') OR engine_download_proxy_capable NOT IN (0,1) OR engine_musl NOT IN (0,1) OR relay_admission_capable NOT IN (0,1) OR shared_users_capable NOT IN (0,1) OR singbox_users_capable NOT IN (0,1) OR singbox_admission_capable NOT IN (0,1) OR realm_udp_capable NOT IN (0,1) OR socks5_capable NOT IN (0,1) OR http_capable NOT IN (0,1) OR certificate_capable NOT IN (0,1) OR hopping_capable NOT IN (0,1) OR hysteria2_options_capable NOT IN (0,1) OR hysteria2_capable NOT IN (0,1) OR tuic_capable NOT IN (0,1) OR ss_inbound_capable NOT IN (0,1) OR ss_outbound_capable NOT IN (0,1)) OR EXISTS(SELECT 1 FROM engines WHERE singbox_metering NOT IN (0,1) OR (name!='sing-box' AND singbox_metering=1)) OR EXISTS(SELECT 1 FROM engine_targets WHERE requires_relay_admission NOT IN (0,1) OR requires_shared_users NOT IN (0,1) OR requires_singbox_users NOT IN (0,1) OR requires_realm_udp NOT IN (0,1) OR requires_socks5 NOT IN (0,1) OR requires_http NOT IN (0,1) OR requires_certificate NOT IN (0,1) OR requires_hopping NOT IN (0,1) OR requires_hysteria2_options NOT IN (0,1) OR requires_hysteria2 NOT IN (0,1) OR requires_tuic NOT IN (0,1) OR requires_ss_inbound NOT IN (0,1) OR requires_ss_outbound NOT IN (0,1)) OR EXISTS(SELECT 1 FROM engine_operations WHERE requires_engine_musl NOT IN (0,1) OR requires_relay_admission NOT IN (0,1) OR requires_shared_users NOT IN (0,1) OR requires_singbox_users NOT IN (0,1) OR requires_realm_udp NOT IN (0,1) OR requires_socks5 NOT IN (0,1) OR requires_http NOT IN (0,1) OR requires_certificate NOT IN (0,1) OR requires_hopping NOT IN (0,1) OR requires_hysteria2_options NOT IN (0,1) OR requires_hysteria2 NOT IN (0,1) OR requires_tuic NOT IN (0,1) OR requires_ss_inbound NOT IN (0,1) OR requires_ss_outbound NOT IN (0,1))`).Scan(&invalidEngineCapabilities); e != nil || invalidEngineCapabilities {
		return fmt.Errorf("invalid engine capability metadata in snapshot")
	}
	for _, table := range []string{"engine_hopping_reservations", "member_tags", "member_tag_bindings", "singbox_admission", "singbox_admission_blocks", "singbox_user_jobs", "singbox_grant_meters", "singbox_meter_collection", "shared_recovery_scans", "shared_recovery_jobs", "shared_recovery_orphans", "shared_grant_quota_cursors", "shared_user_jobs", "shared_user_grants", "shared_user_services", "user_quotas", "service_quota_cursors", "quota_service_masks", "certificate_alerts", "certificates", "certificate_versions", "certificate_node_grants", "certificate_deployments", "certificate_scan_settings", "certificate_scan_runs", "certificate_scan_items", "relay_public_probes", "relay_probe_tasks", "relay_public_bindings", "relay_routes", "relay_publications", "agent_release_assets", "status_nodes", "node_categories", "node_category_members", "status_exchange_rates"} {
		var exists int
		if e = db.QueryRowContext(ctx, "SELECT count(*) FROM sqlite_master WHERE type='table' AND name=?", table).Scan(&exists); e != nil {
			return e
		}
		if exists != 1 {
			return fmt.Errorf("missing snapshot table %s", table)
		}
	}
	var invalidMemberTags bool
	if e = db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM member_tags WHERE tone NOT IN ('neutral','success','info','warning','danger'))
		OR EXISTS(SELECT 1 FROM member_tag_bindings b JOIN users u ON u.id=b.user_id WHERE u.role!='member')`).Scan(&invalidMemberTags); e != nil || invalidMemberTags {
		return fmt.Errorf("invalid member tag metadata in snapshot")
	}
	var invalidProbeFailures bool
	if e = db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM relay_public_probes WHERE typeof(refresh_failures)!='integer' OR refresh_failures NOT BETWEEN 0 AND 3)`).Scan(&invalidProbeFailures); e != nil || invalidProbeFailures {
		return fmt.Errorf("invalid public probe refresh state in snapshot")
	}
	rows, e = db.QueryContext(ctx, `SELECT path_json,landing_confirmation FROM relay_publications WHERE landing_confirmation!=''`)
	if e != nil {
		return e
	}
	for rows.Next() {
		var raw, confirmation string
		if e = rows.Scan(&raw, &confirmation); e == nil {
			_, e = confirmedRelayPath(raw, confirmation)
		}
		if e != nil {
			rows.Close()
			return fmt.Errorf("validate relay credential confirmation: %w", e)
		}
	}
	if e = rows.Err(); e != nil {
		rows.Close()
		return e
	}
	rows.Close()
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
	return validateRegistrationCategoriesSnapshot(ctx, db)
}

func validateRegistrationCategoriesSnapshot(ctx context.Context, db *sql.DB) error {
	var ok bool
	err := db.QueryRowContext(ctx, `SELECT
		EXISTS(SELECT 1 FROM pragma_table_list WHERE name='node_registration_categories' AND type='table' AND strict=1)
		AND (SELECT count(*) FROM pragma_table_info('node_registration_categories')
			WHERE type='TEXT' AND "notnull"=1 AND ((name='token_id' AND pk=1) OR (name='category_id' AND pk=2) OR (name='kind' AND pk=0)))=3
		AND EXISTS(SELECT 1 FROM pragma_foreign_key_list('node_registration_categories')
			WHERE "from"='token_id' AND "table"='node_registration_tokens' AND "to"='id' AND on_delete='CASCADE')
		AND EXISTS(SELECT 1 FROM pragma_foreign_key_list('node_registration_categories')
			WHERE "table"='node_categories' AND on_delete='CASCADE'
			AND (("from"='category_id' AND "to"='id') OR ("from"='kind' AND "to"='kind')) GROUP BY id HAVING count(*)=2)
		AND EXISTS(SELECT 1 FROM pragma_index_list('node_registration_categories')
			WHERE name='registration_token_single_group' AND "unique"=1 AND partial=1)
		AND (SELECT group_concat(name) FROM pragma_index_info('registration_token_single_group'))='token_id'
		AND EXISTS(SELECT 1 FROM sqlite_schema WHERE name='registration_token_single_group' AND sql LIKE '%WHERE kind=''group''')
		AND (SELECT group_concat(name) FROM pragma_index_info('registration_category_tokens'))='category_id,kind'
		AND NOT EXISTS(SELECT 1 FROM node_registration_categories GROUP BY token_id
			HAVING count(*)>256 OR sum(kind='group')>1 OR sum(kind NOT IN ('group','tag'))>0)`).Scan(&ok)
	if err != nil {
		return fmt.Errorf("validate registration categories: %w", err)
	}
	if !ok {
		return errors.New("invalid registration categories in snapshot")
	}
	return nil
}

func validateMemberTrafficSnapshot(ctx context.Context, db *sql.DB) error {
	var ok bool
	err := db.QueryRowContext(ctx, `SELECT
		(SELECT count(*) FROM pragma_table_list WHERE name IN ('member_traffic_coverage','member_traffic_hourly') AND type='table' AND strict=1)=2
		AND (SELECT count(*) FROM member_traffic_coverage)=1
		AND EXISTS(SELECT 1 FROM member_traffic_coverage WHERE id=1 AND enabled_at_ms>0 AND datetime(enabled_at_ms/1000,'unixepoch') IS NOT NULL)
		AND EXISTS(SELECT 1 FROM pragma_table_info('member_traffic_coverage') WHERE name='id' AND type='INTEGER' AND pk=1)
		AND EXISTS(SELECT 1 FROM pragma_table_info('member_traffic_coverage') WHERE name='enabled_at_ms' AND type='INTEGER' AND "notnull"=1)
		AND (SELECT count(*) FROM pragma_table_info('member_traffic_hourly')
			WHERE "notnull"=1 AND type=CASE WHEN name IN ('user_id','kind') THEN 'TEXT' ELSE 'INTEGER' END)=13
		AND (SELECT group_concat(name,',' ORDER BY pk) FROM pragma_table_info('member_traffic_hourly') WHERE pk>0)='user_id,kind,hour_start'
		AND EXISTS(SELECT 1 FROM pragma_foreign_key_list('member_traffic_hourly')
			WHERE "from"='user_id' AND "table"='users' AND "to"='id' AND on_delete='CASCADE')
		AND EXISTS(SELECT 1 FROM pragma_index_list('member_traffic_hourly') WHERE name='member_traffic_expiry' AND partial=0)
		AND (SELECT group_concat(name) FROM pragma_index_info('member_traffic_expiry'))='hour_start'
		AND NOT EXISTS(SELECT 1 FROM member_traffic_hourly h LEFT JOIN users u ON u.id=h.user_id
			WHERE u.id IS NULL OR u.role!='member' OR u.deleted_at!='' OR h.kind NOT IN ('subscription','relay')
			OR hour_start<0 OR hour_start%3600!=0 OR last_recorded_at<hour_start
			OR min(upload_bytes,download_bytes,undirected_bytes,estimated_bytes,delayed_bytes)<0
			OR upload_bytes>9223372036854775807-download_bytes-undirected_bytes
			OR estimated_bytes>upload_bytes+download_bytes+undirected_bytes-delayed_bytes
			OR preceding_gap_hours NOT BETWEEN 0 AND hour_start/3600 OR (preceding_gap_hours>0 AND has_gap=0)
			OR has_observation NOT IN (0,1) OR has_estimate NOT IN (0,1) OR has_gap NOT IN (0,1)
			OR (has_observation=0 AND (has_gap=0 OR has_estimate=1 OR upload_bytes+download_bytes+undirected_bytes!=0))
			OR (estimated_bytes>0 AND has_estimate=0) OR (delayed_bytes>0 AND has_gap=0))`).Scan(&ok)
	if err != nil {
		return fmt.Errorf("validate member traffic: %w", err)
	}
	if !ok {
		return errors.New("invalid member traffic in snapshot")
	}
	return nil
}

// Validate the public projection without opening the encrypted listener
// credentials. A valid backup never carries a plaintext obfuscation password.
func validateSnapshotHysteria2Options(ctx context.Context, db *sql.DB) error {
	rows, err := db.QueryContext(ctx, `SELECT services_json,-1 FROM engine_drafts
		UNION ALL SELECT coalesce(json_extract(public_snapshot,'$.services'),'[]'),requires_hysteria2_options FROM engine_targets
		UNION ALL SELECT coalesce(json_extract(public_snapshot,'$.services'),'[]'),
			CASE WHEN operation='engine.apply' THEN requires_hysteria2_options ELSE -1 END FROM engine_operations
		WHERE requires_hysteria2_options=1 OR public_snapshot LIKE '%"masquerade%' OR public_snapshot LIKE '%"obfs%' OR instr(public_snapshot,'\u')`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var raw string
		var required int
		if err = rows.Scan(&raw, &required); err != nil {
			return err
		}
		var services []struct {
			proxy.Service
			Password json.RawMessage `json:"obfs_password"`
		}
		if err = json.Unmarshal([]byte(raw), &services); err != nil {
			return err
		}
		configured, active := false, false
		for _, svc := range services {
			if svc.Password != nil || !v1.ValidHysteria2Options(svc.Protocol, svc.Masquerade, svc.MasqueradeTitle, svc.MasqueradeBody, svc.MasqueradeURL, svc.Obfs) {
				return proxy.ErrHysteria2OptionsInvalid
			}
			if !svc.PendingDelete && (svc.Masquerade != "" || svc.Obfs != "") {
				configured = true
				// Disabled shared placeholders without metering may be absent from the wire.
				active = active || svc.Enabled || !svc.SharedUsers
			}
		}
		if required == 1 && !configured || required == 0 && active {
			return proxy.ErrHysteria2OptionsInvalid
		}
	}
	return rows.Err()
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
	var cfg settings.Config
	err := db.QueryRowContext(ctx, `SELECT tcp_probe_targets,tcp_probe_names,COALESCE(tcp_probe_display_targets,'null'),
		tcp_probe_concurrency,tcp_probe_low_resource_concurrency FROM system_settings WHERE id=1`).
		Scan(&targets, &names, &display, &cfg.TCPProbeConcurrency, &cfg.TCPProbeLowResourceConcurrency)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("read snapshot TCP settings: %w", err)
	}
	if err == nil {
		if json.Unmarshal([]byte(targets), &cfg.TCPProbeTargets) != nil || json.Unmarshal([]byte(names), &cfg.TCPProbeNames) != nil || json.Unmarshal([]byte(display), &cfg.TCPProbeDisplayTargets) != nil || !cfg.ValidTCPProbes() || !cfg.ValidProbeConcurrency() {
			return errors.New("invalid snapshot TCP settings")
		}
	}
	var invalidDelivery bool
	err = db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM node_telemetry_settings
		WHERE probe_concurrency_delivered NOT IN (0,1)
		OR (probe_concurrency_delivered=1 AND (probe_delivery IS NULL OR probe_delivery IN ('omitted','legacy')))
		OR json_type(tcp_probe_json,'$.concurrency') IS NOT NULL OR json_type(tcp_probe_json,'$.low_resource_concurrency') IS NOT NULL)`).Scan(&invalidDelivery)
	if err != nil {
		return fmt.Errorf("validate snapshot probe delivery: %w", err)
	}
	if invalidDelivery {
		return errors.New("invalid snapshot probe concurrency")
	}
	rows, err := db.QueryContext(ctx, `SELECT targets_json FROM tcp_probe_history
 UNION ALL SELECT targets_json FROM tcp_probe_history_old`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			return err
		}
		if _, err := decodeTCPObservations(raw); err != nil {
			return fmt.Errorf("invalid snapshot TCP history: %w", err)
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

// PreserveRestoreRevocations carries irreversible local decisions into the
// temporary restore image. Both PostgreSQL exports and SQLite use this format.
func PreserveRestoreRevocations(ctx context.Context, snapshot, previous string) error {
	if _, err := os.Stat(previous); os.IsNotExist(err) {
		return nil
	} else if err != nil {
		return err
	}
	prior, err := snapshotURL(previous, true)
	if err != nil {
		return err
	}
	dest, err := snapshotDB(snapshot, false)
	if err != nil {
		return err
	}
	defer dest.Close()
	tx, err := dest.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, `ATTACH DATABASE ? AS prior`, prior); err != nil {
		return err
	}
	var hasVersions, hasRetirements, hasTurnstile, hasAgentUA bool
	if err = tx.QueryRowContext(ctx, `SELECT
		EXISTS(SELECT 1 FROM prior.sqlite_master WHERE type='table' AND name='certificate_versions'),
		EXISTS(SELECT 1 FROM pragma_table_info('users','prior') WHERE name='deleted_at'),
		EXISTS(SELECT 1 FROM prior.sqlite_master WHERE type='table' AND name='turnstile_settings'),
		EXISTS(SELECT 1 FROM prior.sqlite_master WHERE type='table' AND name='agent_user_agent_settings')`).Scan(&hasVersions, &hasRetirements, &hasTurnstile, &hasAgentUA); err != nil {
		return err
	}
	// Restore cannot resurrect a retired header or old node observations.
	if _, err = tx.ExecContext(ctx, "DELETE FROM main.agent_user_agent_nodes"); err != nil {
		return err
	}
	if hasAgentUA {
		if _, err = tx.ExecContext(ctx, `UPDATE main.agent_user_agent_settings AS target SET
			revision=max(target.revision,live.revision)+1,mode=live.mode,phase=live.phase,values_encrypted=live.values_encrypted
			FROM prior.agent_user_agent_settings AS live WHERE target.id=live.id AND live.revision>1`); err != nil {
			return err
		}
	}
	if hasTurnstile {
		// A restore must not undo a local login policy change or revive a rotated key.
		// A freshly initialized destination has no administrator policy to preserve.
		_, err = tx.ExecContext(ctx, `UPDATE main.turnstile_settings AS target SET
			revision=max(target.revision,live.revision)+1,
			enabled=CASE WHEN upgraded THEN live.enabled ELSE 0 END,
			login_enabled=CASE WHEN upgraded OR live.enabled=1 THEN live.login_enabled ELSE 0 END,
			site_key=live.site_key,secret_encrypted=live.secret_encrypted FROM prior.turnstile_settings AS live,
			(SELECT EXISTS(SELECT 1 FROM prior.schema_migrations WHERE version='0029_turnstile_access.up.sql') AS upgraded)
			WHERE target.id=live.id AND live.revision>1`)
		if err != nil {
			return err
		}
	}
	if hasVersions {
		_, err = tx.ExecContext(ctx, `UPDATE main.certificate_versions AS v SET revoked_at=p.revoked_at
			FROM prior.certificate_versions AS p WHERE p.revoked_at!='' AND v.revoked_at=''
			AND v.certificate_id=p.certificate_id AND v.version=p.version AND v.leaf_sha256=p.leaf_sha256`)
		if err != nil {
			return err
		}
	}
	if hasRetirements {
		if err := preserveRetiredUsers(ctx, tx); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func preserveRetiredUsers(ctx context.Context, tx *sql.Tx) error {
	var retired bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM prior.users WHERE deleted_at!='')`).Scan(&retired); err != nil || !retired {
		return err
	}
	// Insert missing tombstones too. Otherwise a second restore could revive
	// accounts whose creation fell between the two backups.
	_, err := tx.ExecContext(ctx, `INSERT INTO main.users(id,username,password_hash,role,created_at,email,disabled,allocation_version,deleted_at)
		SELECT id,username,CASE WHEN role!='member' THEN '' END,role,created_at,'',1,allocation_version,deleted_at
		FROM prior.users WHERE deleted_at!='' ON CONFLICT(id) DO UPDATE SET username=excluded.username,email='',
		disabled=1,password_hash=excluded.password_hash,role=excluded.role,deleted_at=excluded.deleted_at,
		allocation_version=max(users.allocation_version,excluded.allocation_version)`)
	if err != nil {
		return err
	}
	var admin bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM main.users WHERE disabled=0 AND role='admin')`).Scan(&admin); err != nil {
		return err
	}
	if !admin {
		return errors.New("snapshot would have no active administrator after applying account retirements")
	}
	// Keep historical actor references and the original subscription owner.
	// An administrator can explicitly transfer surviving members' subscriptions.
	// Keep the detached grant identity so the Agent can reconcile its removal.
	_, err = tx.ExecContext(ctx, `
		DELETE FROM main.passkeys WHERE user_id IN (SELECT id FROM main.users WHERE deleted_at!='');
		DELETE FROM main.engine_node_grants WHERE user_id IN (SELECT id FROM main.users WHERE deleted_at!='');
		DELETE FROM main.member_tag_bindings WHERE user_id IN (SELECT id FROM main.users WHERE deleted_at!='');
		DELETE FROM main.member_traffic_hourly WHERE user_id IN (SELECT id FROM main.users WHERE deleted_at!='');
		UPDATE main.relay_routes SET quota_drain_user_id=quota_user_id,quota_user_id=NULL
			WHERE quota_user_id IN (SELECT id FROM main.users WHERE deleted_at!='');
		UPDATE main.shared_user_grants SET linked=0,desired_present=0,credential_encrypted='',version=version+1,
			next_check='',last_error='verify_restored_version',
			restore_pending=CASE WHEN engine_id IN (SELECT id FROM main.engines WHERE name='sing-box') THEN 1 ELSE 0 END
			WHERE (linked=1 OR desired_present=1 OR credential_encrypted!='') AND
			(user_id IN (SELECT id FROM main.users WHERE deleted_at!='') OR
			user_id IN (SELECT s.user_id FROM main.subscriptions s JOIN main.users o ON o.id=s.owner_id WHERE o.deleted_at!=''));
		DELETE FROM main.subscriptions WHERE user_id IN (SELECT id FROM main.users WHERE deleted_at!='');
		UPDATE main.subscriptions SET token_hash=NULL,token_encrypted='',version=version+1
			WHERE token_hash IS NOT NULL AND owner_id IN (SELECT id FROM main.users WHERE deleted_at!='');`)
	return err
}

// PrepareRestoreWithKey checks the archive before replacing the local database
// or opening an empty PostgreSQL destination that would generate a fresh key.
func PrepareRestoreWithKey(ctx context.Context, snapshot, keyPath string) error {
	if info, err := os.Lstat(keyPath); os.IsNotExist(err) {
		db, err := snapshotDB(snapshot, true)
		if err != nil {
			return err
		}
		err = checkAllEncryptedTables(ctx, db, "SELECT EXISTS(SELECT 1 FROM sqlite_master WHERE type='table' AND name=?)")
		db.Close()
		if err != nil {
			return err
		}
	} else if err != nil {
		return err
	} else if !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 || info.Size() != 32 {
		return fmt.Errorf("engine key must be a private 32-byte regular file")
	}
	return PrepareRestoredSnapshot(ctx, snapshot)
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
	// Never resume a plan from a restored backup.
	if _, e = tx.ExecContext(ctx, `DELETE FROM agent_rollout`); e != nil {
		return e
	}
	_, e = tx.ExecContext(ctx, `DELETE FROM alert_deliveries; DELETE FROM operational_alert_states; DELETE FROM alert_states; UPDATE alert_channels SET secret_encrypted='',last_state='',last_at='',last_detail=''; UPDATE nodes SET socks5_capable=0,http_capable=0,certificate_capable=0,agent_update_delivery=0,agent_management_connected=0,agent_auto_update=0,agent_update_capable=0, outage_since=NULL,offline_alert_since=NULL; UPDATE backup_policy SET enabled=0,s3_json=json_set(s3_json,'$.enabled',json('false')),secret_encrypted='',revision=revision+1; UPDATE system_settings SET auto_backup=0,revision=revision+1; UPDATE node_registration_tokens SET revoked_at=strftime('%Y-%m-%dT%H:%M:%fZ','now') WHERE revoked_at IS NULL; DELETE FROM web_sessions; DELETE FROM webauthn_challenges; DELETE FROM agent_sessions; DELETE FROM agent_challenges; DELETE FROM user_invitations; UPDATE nodes SET enrollment_revoked_at=strftime('%Y-%m-%dT%H:%M:%fZ','now') WHERE enrollment_token_hash IS NOT NULL AND enrollment_revoked_at IS NULL; UPDATE nodes SET state='offline' WHERE state='online'; UPDATE tasks SET state='failed',last_error='Panel database restored' WHERE state IN ('queued','dispatched','accepted','running'); UPDATE managed_engine_recoveries SET snapshot_encrypted='' WHERE snapshot_encrypted!=''; UPDATE engine_operations SET active=0 WHERE task_id IN (SELECT id FROM tasks WHERE state='failed' AND last_error='Panel database restored'); UPDATE subscriptions SET token_hash=NULL,token_encrypted='',version=version+1; DELETE FROM subscription_restore_endpoints; DELETE FROM subscription_restore_engines; INSERT INTO subscription_restore_engines(engine_id,restored_at,state) SELECT id,strftime('%Y-%m-%dT%H:%M:%fZ','now'),'pending' FROM engines WHERE ownership='managed';`)
	if e != nil {
		return e
	}
	// Restoring a snapshot can omit successful fetches between backup and recovery.
	if _, e = tx.ExecContext(ctx, `UPDATE subscription_fetch_coverage SET complete_since=unixepoch() WHERE id=1`); e != nil {
		return e
	}
	epoch := now()
	if _, e = tx.ExecContext(ctx, `UPDATE shared_user_grants SET restore_pending=linked, observed_version=0, observed_revision=0, observed_present=0, next_check='',
		last_error=CASE WHEN linked=0 THEN 'verify_restored_version' ELSE 'restore_verification_required' END;
		UPDATE shared_user_grants SET restore_pending=1,last_error='restore_verification_required' WHERE engine_id IN (SELECT id FROM engines WHERE name='sing-box');
		UPDATE singbox_grant_meters SET active=0;
		DELETE FROM shared_recovery_scans; UPDATE nodes SET engine_profile='',engine_download_proxy_capable=0,engine_musl=0,shared_users_capable=0,relay_admission_capable=0,singbox_users_capable=0,singbox_admission_capable=0; UPDATE singbox_admission SET phase='inspect',task_id='',next_check=''; DELETE FROM shared_grant_quota_cursors; DELETE FROM service_quota_cursors`); e != nil {
		return e
	}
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
