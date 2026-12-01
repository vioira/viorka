package storage

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

// Fail after all telemetry DDL has executed but before its migration receipt.
// This tests actual SQLite transactional rollback and a subsequent clean retry;
// it does not simulate power loss or claim a kill-before-fsync guarantee.
func TestTelemetryMigrationReceiptFailureRollsBackDDL(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "migration.db")
	s, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	schema := func(db *sql.DB) []string {
		t.Helper()
		rows, err := db.Query(`SELECT type||':'||name||':'||coalesce(sql,'') FROM sqlite_master WHERE name NOT LIKE 'sqlite_%' AND name!='fail_telemetry_receipt' ORDER BY type,name`)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		var out []string
		for rows.Next() {
			var value string
			if err := rows.Scan(&value); err != nil {
				t.Fatal(err)
			}
			out = append(out, value)
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		return out
	}
	complete := schema(s.db)
	for _, file := range []string{"0044_certificates.down.sql", "0043_quic_inbounds.down.sql", "0042_remove_panel_telemetry.down.sql", "0041_node_probe_method.down.sql", "0040_annual_billing.down.sql", "0039_icmp_probe.down.sql", "0038_shadowsocks_presets.down.sql", "0037_tcp_probe_targets.down.sql", "0036_agent_update_delivery.down.sql", "0035_subscription_links.down.sql", "0034_node_domain.down.sql", "0033_relay_routes.down.sql", "0032_shadowsocks_outbound.down.sql", "0031_agent_updates.down.sql", "0030_engine_reenrollment.down.sql", "0029_cpu_cores.down.sql", "0028_public_status.down.sql", "0027_node_assets.down.sql", "0026_notification_rules.down.sql", "0025_origin_migration.down.sql", "0024_engine_recovery_capability.down.sql", "0023_offline_alerts.down.sql", "0018_tcp_probe_history.down.sql", "0017_tcp_probe_settings.down.sql", "0010_telemetry_settings.down.sql", "0009_telemetry_history.down.sql"} {
		data, err := os.ReadFile(filepath.Join("../../migrations", file))
		if err != nil {
			t.Fatal(err)
		}
		if _, err = s.db.Exec(string(data)); err != nil {
			t.Fatal(err)
		}
	}
	if _, err = s.db.Exec(`DELETE FROM schema_migrations WHERE version IN ('0044_certificates.up.sql','0043_quic_inbounds.up.sql','0042_remove_panel_telemetry.up.sql','0041_node_probe_method.up.sql','0040_annual_billing.up.sql','0039_icmp_probe.up.sql','0038_shadowsocks_presets.up.sql','0037_tcp_probe_targets.up.sql','0036_agent_update_delivery.up.sql','0035_subscription_links.up.sql','0034_node_domain.up.sql','0033_relay_routes.up.sql','0032_shadowsocks_outbound.up.sql','0031_agent_updates.up.sql','0030_engine_reenrollment.up.sql','0029_cpu_cores.up.sql','0028_public_status.up.sql','0027_node_assets.up.sql','0026_notification_rules.up.sql','0025_origin_migration.up.sql','0024_engine_recovery_capability.up.sql','0023_offline_alerts.up.sql','0009_telemetry_history.up.sql','0010_telemetry_settings.up.sql','0017_tcp_probe_settings.up.sql','0018_tcp_probe_history.up.sql')`); err != nil {
		t.Fatal(err)
	}
	before := schema(s.db)
	if _, err = s.db.Exec(`CREATE TRIGGER fail_telemetry_receipt BEFORE INSERT ON schema_migrations WHEN NEW.version='0009_telemetry_history.up.sql' BEGIN SELECT RAISE(ABORT,'injected telemetry receipt failure'); END`); err != nil {
		t.Fatal(err)
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	if reopened, err := Open(ctx, path); err == nil {
		reopened.Close()
		t.Fatal("migration failure reported success")
	}
	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	if got := schema(raw); !reflect.DeepEqual(got, before) {
		t.Fatal("failed migration left partial schema")
	}
	var count int
	if err = raw.QueryRow(`SELECT count(*) FROM schema_migrations`).Scan(&count); err != nil || count != 15 {
		t.Fatal("failed migration receipt persisted", count, err)
	}
	if _, err = raw.Exec(`DROP TRIGGER fail_telemetry_receipt`); err != nil {
		t.Fatal(err)
	}
	if err = raw.Close(); err != nil {
		t.Fatal(err)
	}
	recovered, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer recovered.Close()
	if got := schema(recovered.db); !reflect.DeepEqual(got, complete) {
		t.Fatal("retry did not restore complete schema and indexes")
	}
	if err = recovered.db.QueryRow(`SELECT count(*) FROM schema_migrations`).Scan(&count); err != nil || count != sqliteMigrationCount(t) {
		t.Fatal("retry missing receipts", count, err)
	}
}
