package storage

import (
	"context"
	"errors"
	"fmt"
	"github.com/vioira/viorka/internal/auth"
	"github.com/vioira/viorka/internal/settings"
	"github.com/vioira/viorka/migrations"
	v1 "github.com/vioira/viorka/protocol/v1"
	"slices"
	"testing"
)

func TestTelemetrySettingsIndependentRevisionAndResults(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	a := auth.NewAgents(s)
	e, err := a.CreateEnrollment(ctx, "admin", "settings", "vps")
	if err != nil {
		t.Fatal(err)
	}
	settings, err := s.TelemetrySettings(ctx, e.ID)
	if err != nil || settings != v1.DefaultTelemetrySettings() {
		t.Fatal(settings, err)
	}
	settings.LogLevel = "debug"
	settings.CollectionSeconds = 60
	settings.HttpReportSeconds = 30
	if _, err = s.SaveTelemetrySettings(ctx, "missing-user", e.ID, settings); err == nil {
		t.Fatal("audit failure ignored")
	}
	current, _ := s.TelemetrySettings(ctx, e.ID)
	if current != v1.DefaultTelemetrySettings() {
		t.Fatal("audit failure mutated settings")
	}
	saved, err := s.SaveTelemetrySettings(ctx, "admin", e.ID, settings)
	if err != nil || saved.Revision != 2 {
		t.Fatal(saved, err)
	}
	if _, err = s.SaveTelemetrySettings(ctx, "admin", e.ID, settings); !errors.Is(err, auth.ErrConflict) {
		t.Fatal(err)
	}
	if err = s.RecordTelemetrySettingsResult(ctx, e.ID, v1.TelemetrySettingsResult{Revision: 1, AppliedRevision: 1, State: "applied"}); err != nil {
		t.Fatal(err)
	}
	if result, err := s.TelemetrySettingsResult(ctx, e.ID); err != nil || result != nil {
		t.Fatal("stale result", result, err)
	}
	applied := v1.TelemetrySettingsResult{Revision: 2, AppliedRevision: 2, State: "applied"}
	if err = s.RecordTelemetrySettingsResult(ctx, e.ID, applied); err != nil {
		t.Fatal(err)
	}
	if err = s.RecordTelemetrySettingsResult(ctx, e.ID, v1.TelemetrySettingsResult{Revision: 2, State: "failed", ErrorCode: "persist_failed"}); err != nil {
		t.Fatal(err)
	}
	if result, err := s.TelemetrySettingsResult(ctx, e.ID); err != nil || result == nil || *result != applied {
		t.Fatal("terminal regression", result, err)
	}
	saved, err = s.SaveTelemetrySettings(ctx, "admin", e.ID, saved)
	if err != nil {
		t.Fatal(err)
	}
	if result, err := s.TelemetrySettingsResult(ctx, e.ID); err != nil || result != nil {
		t.Fatal("old result not cleared", result, err)
	}
	if _, err = s.db.Exec(`DELETE FROM nodes WHERE id=?`, e.ID); err != nil {
		t.Fatal(err)
	}
	if err = s.RecordTelemetrySettingsResult(ctx, e.ID, applied); err != nil {
		t.Fatal(err)
	}
	var count int
	if err = s.db.QueryRow(`SELECT count(*) FROM node_telemetry_settings WHERE node_id=?`, e.ID).Scan(&count); err != nil || count != 0 {
		t.Fatal("deleted settings resurrected", count, err)
	}
}

func TestTCPProbeGlobalInheritanceAndOverride(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	if err := s.InitSettings(ctx, "https://panel.test"); err != nil {
		t.Fatal(err)
	}
	agents := auth.NewAgents(s)
	first, err := agents.CreateEnrollment(ctx, "admin", "first", "vps")
	if err != nil {
		t.Fatal(err)
	}
	second, err := agents.CreateEnrollment(ctx, "admin", "second", "vps")
	if err != nil {
		t.Fatal(err)
	}
	local, _ := s.TelemetrySettings(ctx, second.ID)
	local.TcpProbe = &v1.TelemetryTCPProbeSettings{Targets: []string{"1.1.1.1:443"}, Names: []string{"节点出口"}}
	local, err = s.SaveTelemetrySettings(ctx, "admin", second.ID, local)
	if err != nil {
		t.Fatal(err)
	}
	before, _ := s.TelemetrySettings(ctx, first.ID)
	before.LogLevel = "debug"
	before, err = s.SaveTelemetrySettings(ctx, "admin", first.ID, before)
	if err != nil {
		t.Fatal(err)
	}
	service := settings.New(s)
	global, err := service.Get(ctx)
	if err != nil {
		t.Fatal(err)
	}
	global.TCPProbeTargets = []string{"example.com:443"}
	global.TCPProbeNames = []string{"全局出口"}
	global, err = service.Save(ctx, "admin", global)
	if err != nil {
		t.Fatal(err)
	}
	inherited, _ := s.TelemetrySettings(ctx, first.ID)
	if inherited.Revision != before.Revision+1 || inherited.LogLevel != "debug" || inherited.TcpProbe == nil || !inherited.TcpProbe.UseGlobal || !slices.Equal(inherited.TcpProbe.Targets, []string{"icmp:example.com"}) || !slices.Equal(inherited.TcpProbe.Names, global.TCPProbeNames) {
		t.Fatalf("inherit: %+v", inherited)
	}
	independent, _ := s.TelemetrySettings(ctx, second.ID)
	if independent.Revision != local.Revision || !slices.Equal(independent.TcpProbe.Targets, local.TcpProbe.Targets) || !slices.Equal(independent.TcpProbe.Names, local.TcpProbe.Names) {
		t.Fatal("overrode independent node")
	}
	if _, err = s.SaveTelemetrySettings(ctx, "admin", first.ID, before); !errors.Is(err, auth.ErrConflict) {
		t.Fatal("stale node save accepted", err)
	}
	third, err := agents.CreateEnrollment(ctx, "admin", "third", "vps")
	if err != nil {
		t.Fatal(err)
	}
	fresh, _ := s.TelemetrySettings(ctx, third.ID)
	if fresh.TcpProbe == nil || !fresh.TcpProbe.UseGlobal {
		t.Fatal("new node did not inherit")
	}
	independent.TcpProbe = &v1.TelemetryTCPProbeSettings{Targets: []string{}}
	independent, err = s.SaveTelemetrySettings(ctx, "admin", second.ID, independent)
	if err != nil {
		t.Fatal(err)
	}
	global.TCPProbeTargets = []string{"example.net:443"}
	global, err = service.Save(ctx, "admin", global)
	if err != nil {
		t.Fatal(err)
	}
	disabled, _ := s.TelemetrySettings(ctx, second.ID)
	if disabled.TcpProbe == nil || disabled.TcpProbe.UseGlobal || len(disabled.TcpProbe.Targets) != 0 || disabled.Revision != independent.Revision {
		t.Fatal("empty override lost")
	}
	disabled.TcpProbe = &v1.TelemetryTCPProbeSettings{Targets: []string{}, UseGlobal: true}
	restored, err := s.SaveTelemetrySettings(ctx, "admin", second.ID, disabled)
	if err != nil || !restored.TcpProbe.UseGlobal || !slices.Equal(restored.TcpProbe.Targets, global.TCPProbeTargets) {
		t.Fatal("restore latest global", restored, err)
	}
	oldRevision := restored.Revision
	global.PanelName = "Other"
	global, err = service.Save(ctx, "admin", global)
	if err != nil {
		t.Fatal(err)
	}
	restored, _ = s.TelemetrySettings(ctx, second.ID)
	if restored.Revision != oldRevision {
		t.Fatal("unrelated global edit changed node revision")
	}
	global.TCPProbeTargets = []string{}
	global.TCPProbeNames = []string{}
	if _, err = service.Save(ctx, "admin", global); err != nil {
		t.Fatal(err)
	}
	inherited, _ = s.TelemetrySettings(ctx, first.ID)
	if inherited.TcpProbe != nil {
		t.Fatal("clearing global did not disable inherited targets")
	}
}

func TestTCPProbeDisplaySelection(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	if err := s.InitSettings(ctx, "https://panel.test"); err != nil {
		t.Fatal(err)
	}
	service := settings.New(s)
	v, err := service.Get(ctx)
	if err != nil || !slices.Equal(v.TCPProbeNames, []string{"电信", "联通", "移动"}) || len(v.TCPProbeTargets) != 3 || v.TCPProbeDisplayTargets != nil {
		t.Fatal(v, err)
	}
	for i := 3; i < 30; i++ {
		v.TCPProbeTargets = append(v.TCPProbeTargets, fmt.Sprintf("probe%d.example.org:443", i))
		v.TCPProbeNames = append(v.TCPProbeNames, "")
	}
	v.TCPProbeDisplayTargets = slices.Clone(v.TCPProbeTargets[22:])
	if _, err = service.Save(ctx, "admin", v); err != nil {
		t.Fatal(err)
	}
	v, err = service.Get(ctx)
	if err != nil || !slices.Equal(v.TCPProbeDisplayTargets, v.TCPProbeTargets[22:]) {
		t.Fatal(v, err)
	}
	for _, invalid := range [][]string{v.TCPProbeTargets[:9], {v.TCPProbeTargets[0], v.TCPProbeTargets[0]}, {"unknown.example.com:443"}} {
		v.TCPProbeDisplayTargets = invalid
		if _, err = service.Save(ctx, "admin", v); !errors.Is(err, auth.ErrInvalid) {
			t.Fatal(invalid, err)
		}
	}
	v.TCPProbeDisplayTargets = []string{}
	if _, err = service.Save(ctx, "admin", v); err != nil {
		t.Fatal(err)
	}
	v, err = service.Get(ctx)
	if err != nil || v.TCPProbeDisplayTargets == nil || len(v.TCPProbeDisplayTargets) != 0 {
		t.Fatal(v, err)
	}
}

func TestDefaultICMPProbeMigration(t *testing.T) {
	s := testStore(t)
	ctx := t.Context()
	if err := s.InitSettings(ctx, "https://panel.test"); err != nil {
		t.Fatal(err)
	}
	cfg, err := s.Settings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	cfg.TCPProbeTargets, cfg.TCPProbeNames = []string{"global.example:8443"}, nil
	if err := s.SaveSettings(ctx, "admin", cfg); err != nil {
		t.Fatal(err)
	}
	migration := probeDeliveryMigration(t, s)
	agents := auth.NewAgents(s)
	for _, tc := range []struct {
		name                       string
		hasSettings                bool
		method, probe              any
		wantMethod, source, target string
	}{
		{"unacknowledged", false, nil, nil, "icmp", "global.example:8443", "icmp:global.example"},
		{"inherited", true, nil, nil, "icmp", "global.example:8443", "icmp:global.example"},
		{"custom", true, nil, `{"targets":["example.org:8080"]}`, "icmp", "example.org:8080", "icmp:example.org"},
		{"disabled", true, nil, `{"targets":[]}`, "icmp", "", ""},
		{"explicit ICMP", true, "icmp", nil, "icmp", "global.example:8443", "icmp:global.example"},
		{"explicit TCP", true, "tcp", nil, "tcp", "global.example:8443", "global.example:8443"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			node, err := agents.CreateEnrollment(ctx, "admin", tc.name, "vps")
			if err != nil {
				t.Fatal(err)
			}
			tx, err := s.db.BeginTx(ctx, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer tx.Rollback()
			if tc.hasSettings {
				_, err = tx.ExecContext(ctx, `INSERT INTO node_telemetry_settings(node_id,revision,collection_seconds,http_report_seconds,wss_report_seconds,connection_mode,probe_method,tcp_probe_json,result_json)
					VALUES(?,5,30,60,2,'auto_http_wss',?,?,'{"revision":5,"applied_revision":5,"state":"applied"}')`, node.ID, tc.method, tc.probe)
				if err != nil {
					t.Fatal(err)
				}
			}
			if _, err = tx.ExecContext(ctx, migration); err != nil {
				t.Fatal(err)
			}
			got, err := readTelemetrySettings(ctx, tx, node.ID)
			wantRevision := uint64(1)
			if tc.hasSettings {
				wantRevision = 5
			}
			if err != nil || got.ProbeMethod != tc.wantMethod || got.Revision != wantRevision {
				t.Fatalf("unexpected settings: %+v, %v", got, err)
			}
			if got.ProbeSource == nil || got.TcpProbe == nil || got.TcpProbe.UseGlobal != (tc.probe == nil) {
				t.Fatalf("unexpected probe source: %+v", got)
			}
			if tc.source == "" {
				if len(got.ProbeSource.Targets) != 0 || len(got.TcpProbe.Targets) != 0 {
					t.Fatal("disabled targets re-enabled")
				}
			} else if !slices.Equal(got.ProbeSource.Targets, []string{tc.source}) || !slices.Equal(got.TcpProbe.Targets, []string{tc.target}) {
				t.Fatalf("source %v, effective %v", got.ProbeSource.Targets, got.TcpProbe.Targets)
			}
			var applied bool
			if err = tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM node_telemetry_settings WHERE node_id=? AND result_json IS NOT NULL)", node.ID).Scan(&applied); err != nil || applied != tc.hasSettings {
				t.Fatalf("unexpected receipt: %t, %v", applied, err)
			}
		})
	}
}

func TestReserveProbeDelivery(t *testing.T) {
	s := testStore(t)
	ctx := t.Context()
	if err := s.InitSettings(ctx, "https://panel.test"); err != nil {
		t.Fatal(err)
	}
	node, err := auth.NewAgents(s).CreateEnrollment(ctx, "admin", "probe", "vps")
	if err != nil {
		t.Fatal(err)
	}
	check := func(expected uint64, mode string, want uint64, applied bool) {
		t.Helper()
		revision, err := s.ReserveProbeDelivery(ctx, node.ID, expected, mode, false)
		if err != nil || revision != want {
			t.Fatalf("reserved %d, want %d: %v", revision, want, err)
		}
		result, err := s.TelemetrySettingsResult(ctx, node.ID)
		if err != nil || (result != nil) != applied {
			t.Fatalf("unexpected result: %+v, %v", result, err)
		}
	}
	check(1, "full", 1, false)
	if err := s.RecordTelemetrySettingsResult(ctx, node.ID, v1.TelemetrySettingsResult{Revision: 1, AppliedRevision: 1, State: "applied"}); err != nil {
		t.Fatal(err)
	}
	check(1, "full", 1, true)
	check(1, "omitted", 2, false)
	if _, err = s.ReserveProbeDelivery(ctx, node.ID, 1, "full", false); !errors.Is(err, auth.ErrConflict) {
		t.Fatalf("stale delivery accepted: %v", err)
	}
	global, err := s.Settings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	global.TCPProbeNames[0] = "renamed"
	if err = s.SaveSettings(ctx, "admin", global); err != nil {
		t.Fatal(err)
	}
	check(3, "full", 3, false)
	if _, err = s.ReserveProbeDelivery(ctx, "missing", 1, "full", false); !errors.Is(err, auth.ErrNotFound) {
		t.Fatalf("missing node: %v", err)
	}
}

func TestProbeDeliveryMigration(t *testing.T) {
	s := testStore(t)
	ctx := t.Context()
	if err := s.InitSettings(ctx, "https://panel.test"); err != nil {
		t.Fatal(err)
	}
	migration := probeDeliveryMigration(t, s)
	if _, err := s.db.ExecContext(ctx, `INSERT INTO nodes(id,name,kind,created_at,last_seen_at) VALUES
			('new','new','vps','now',NULL), ('implicit','implicit','vps','now','now'),
			('lost','lost','vps','now','now'), ('partial','partial','vps','now','now'),
			('applied','applied','vps','now','now'), ('conflict','conflict','vps','now','now');
		INSERT INTO node_telemetry_settings(node_id,revision,collection_seconds,http_report_seconds,wss_report_seconds,connection_mode,result_json) VALUES
			('lost',5,30,60,2,'auto_http_wss',NULL),
			('partial',5,30,60,2,'auto_http_wss','{"revision":5,"applied_revision":5,"state":"failed","error_code":"invalid_settings"}'),
			('applied',5,30,60,2,'auto_http_wss','{"revision":5,"applied_revision":5,"state":"applied"}'),
			('conflict',5,30,60,2,'auto_http_wss','{"revision":5,"applied_revision":5,"state":"failed","error_code":"revision_conflict"}')`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.ExecContext(ctx, migration); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		node      string
		old, want uint64
	}{
		{"new", 1, 1}, {"implicit", 1, 2}, {"lost", 5, 6},
		{"partial", 5, 6}, {"applied", 5, 5}, {"conflict", 5, 6},
	} {
		for _, expected := range []uint64{tc.old, tc.want} {
			got, err := s.ReserveProbeDelivery(ctx, tc.node, expected, "full", false)
			if err != nil || got != tc.want {
				t.Fatalf("%s: reserved %d, want %d: %v", tc.node, got, tc.want, err)
			}
		}
	}
}

// Recreate the pre-delivery table shape in the isolated fixture before
// applying the same delivery migration to each set of existing nodes.
func probeDeliveryMigration(t *testing.T, s *Store) string {
	t.Helper()
	files, prefix := migrations.Files, ""
	if s.DriverName() == "postgres" {
		files, prefix = migrations.PostgresFiles, "postgres/"
	}
	migration, err := files.ReadFile(prefix + "0030_probe_delivery.up.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.ExecContext(t.Context(), "ALTER TABLE node_telemetry_settings DROP COLUMN probe_delivery"); err != nil {
		t.Fatal(err)
	}
	return string(migration)
}
