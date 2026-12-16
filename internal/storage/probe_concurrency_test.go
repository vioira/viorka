package storage

import (
	"errors"
	"path/filepath"
	"slices"
	"testing"

	"github.com/vioira/viorka/internal/auth"
	"github.com/vioira/viorka/internal/realtime"
	"github.com/vioira/viorka/internal/settings"
	v1 "github.com/vioira/viorka/protocol/v1"
)

func TestProbeConcurrency(t *testing.T) {
	ctx, s := t.Context(), testStore(t)
	if err := s.InitSettings(ctx, "https://panel.test"); err != nil {
		t.Fatal(err)
	}
	service := settings.New(s)
	cfg, err := service.Get(ctx)
	if err != nil || cfg.TCPProbeConcurrency != 8 || cfg.TCPProbeLowResourceConcurrency != 2 {
		t.Fatal(cfg, err)
	}
	for _, limits := range [][2]int{{0, 1}, {1, 0}, {31, 1}, {1, 31}} {
		invalid := cfg
		invalid.TCPProbeConcurrency, invalid.TCPProbeLowResourceConcurrency = limits[0], limits[1]
		if _, err := service.Save(ctx, "admin", invalid); !errors.Is(err, auth.ErrInvalid) {
			t.Fatalf("accepted invalid limits %v: %v", limits, err)
		}
		if _, err := s.db.ExecContext(ctx, "UPDATE system_settings SET tcp_probe_concurrency=?,tcp_probe_low_resource_concurrency=?", limits[0], limits[1]); err == nil {
			t.Fatalf("database accepted invalid limits %v", limits)
		}
	}
	metricNode(t, s, "inherited")
	metricNode(t, s, "custom")
	local := v1.DefaultTelemetrySettings()
	local.TcpProbe = &v1.TelemetryTCPProbeSettings{Targets: []string{"example.org:8080"}}
	local, err = s.SaveTelemetrySettings(ctx, "admin", "custom", local)
	if err != nil || local.TcpProbe.Concurrency != 0 || local.TcpProbe.LowResourceConcurrency != 0 {
		t.Fatal(local, err)
	}
	if _, err := s.ReserveProbeDelivery(ctx, "custom", local.Revision, "full", false); err != nil {
		t.Fatal(err)
	}
	applied := v1.TelemetrySettingsResult{Revision: local.Revision, AppliedRevision: local.Revision, State: "applied"}
	if err := s.RecordTelemetrySettingsResult(ctx, "custom", applied); err != nil {
		t.Fatal(err)
	}
	events := s.Events().Subscribe(func(c realtime.Change) bool { return c.Kind == "telemetry_settings" })
	defer events.Close()
	// A combined edit advances each node once, including implicit revisions.
	cfg.TCPProbeTargets, cfg.TCPProbeNames = nil, nil
	cfg.TCPProbeConcurrency, cfg.TCPProbeLowResourceConcurrency = 30, 1
	if _, err := service.Save(ctx, "missing-user", cfg); err == nil {
		t.Fatal("ignored audit failure")
	}
	if changes, _ := events.Drain(); len(changes) != 0 {
		t.Fatalf("uncommitted changes: %v", changes)
	}
	if result, err := s.TelemetrySettingsResult(ctx, "custom"); err != nil || result == nil || *result != applied {
		t.Fatal("lost receipt on rollback", result, err)
	}
	cfg, err = service.Save(ctx, "admin", cfg)
	if err != nil {
		t.Fatal(err)
	}
	changes, reset := events.Drain()
	if reset || len(changes) != 2 {
		t.Fatal(changes, reset)
	}
	for node, revision := range map[string]uint64{"inherited": 2, "custom": local.Revision + 1} {
		if !slices.Contains(changes, realtime.Change{Kind: "telemetry_settings", NodeID: node, Revision: revision}) {
			t.Fatalf("missing revision event for %s: %v", node, changes)
		}
		got, err := s.NodeTelemetrySettings(ctx, node)
		if err != nil || got.Revision != revision || got.TcpProbe == nil || got.TcpProbe.Concurrency != 30 || got.TcpProbe.LowResourceConcurrency != 1 {
			t.Fatalf("node %s: %+v, %v", node, got, err)
		}
		if node == "inherited" {
			if got.ProbeSource != nil || !got.TcpProbe.UseGlobal || got.TcpProbe.Targets == nil || len(got.TcpProbe.Targets) != 0 {
				t.Fatalf("empty global source: %+v", got)
			}
		} else if got.TcpProbe.UseGlobal || !slices.Equal(got.TcpProbe.Targets, local.TcpProbe.Targets) {
			t.Fatalf("lost local targets: %+v", got.TcpProbe)
		}
		if result, err := s.TelemetrySettingsResult(ctx, node); err != nil || result != nil {
			t.Fatal("stale receipt", result, err)
		}
		if reserved, err := s.ReserveProbeDelivery(ctx, node, revision, "full", true); err != nil || reserved != revision {
			t.Fatal("double revision advance", reserved, err)
		}
	}
	// A capability change advances once. Repeated reservations are stable.
	rev := local.Revision + 1
	for _, tc := range []struct {
		delivered bool
		advance   uint64
	}{{true, 0}, {false, 1}, {false, 0}, {true, 1}} {
		got, err := s.ReserveProbeDelivery(ctx, "custom", rev, "full", tc.delivered)
		if err != nil || got != rev+tc.advance {
			t.Fatalf("concurrency delivered=%t revision=%d: %v", tc.delivered, got, err)
		}
		rev = got
	}
	local, err = s.TelemetrySettings(ctx, "custom")
	if err != nil {
		t.Fatal(err)
	}
	local.TcpProbe.Concurrency = 29
	if _, err := s.SaveTelemetrySettings(ctx, "admin", "custom", local); !errors.Is(err, auth.ErrInvalid) {
		t.Fatal("accepted node concurrency override", err)
	}
	local.TcpProbe.Concurrency = 30
	local.TcpProbe.Targets[0] = "other.example.org:443"
	if _, err := s.SaveTelemetrySettings(ctx, "admin", "custom", local); err != nil {
		t.Fatal("rejected matching projection", err)
	}
	source, err := s.NodeTelemetrySettings(ctx, "custom")
	if err != nil || source.ProbeSource == nil || source.ProbeSource.Concurrency != 0 || source.ProbeSource.LowResourceConcurrency != 0 {
		t.Fatal("persisted global limits in local targets", source, err)
	}
	for _, limits := range []struct {
		normal, low         int
		wantNormal, wantLow uint64
	}{{8, 1, 0, 1}, {1, 2, 1, 0}, {8, 2, 0, 0}} {
		cfg.TCPProbeConcurrency, cfg.TCPProbeLowResourceConcurrency = limits.normal, limits.low
		cfg, err = service.Save(ctx, "admin", cfg)
		if err != nil {
			t.Fatal(err)
		}
		rev++
		got, err := s.TelemetrySettings(ctx, "custom")
		if err != nil || got.Revision != rev+1 || got.TcpProbe.Concurrency != limits.wantNormal || got.TcpProbe.LowResourceConcurrency != limits.wantLow {
			t.Fatal(limits, got, err)
		}
	}
	if got, err := s.TelemetrySettings(ctx, "inherited"); err != nil || got.TcpProbe != nil {
		t.Fatal("restoring defaults enabled probes", got, err)
	}
}

func TestProbeConcurrencySnapshot(t *testing.T) {
	ctx, s := t.Context(), testStore(t)
	if err := s.InitSettings(ctx, "https://panel.test"); err != nil {
		t.Fatal(err)
	}
	metricNode(t, s, "node")
	if _, err := s.ReserveProbeDelivery(ctx, "node", 1, "full", false); err != nil {
		t.Fatal(err)
	}
	result := v1.TelemetrySettingsResult{Revision: 1, AppliedRevision: 1, State: "applied"}
	if err := s.RecordTelemetrySettingsResult(ctx, "node", result); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "snapshot")
	if err := s.Backup(ctx, path); err != nil {
		t.Fatal(err)
	}
	db, err := snapshotDB(path, false)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.ExecContext(ctx, dropTaskAttemptSchema(false)+`
		DROP TABLE agent_rollout_members; DROP TABLE agent_rollout;
		ALTER TABLE nodes DROP COLUMN engine_profile;
		ALTER TABLE nodes DROP COLUMN outbound_ip_mode_capable;
		ALTER TABLE engines DROP COLUMN outbound_ip_mode;
		ALTER TABLE engine_drafts DROP COLUMN outbound_ip_mode;
		ALTER TABLE engine_operations DROP COLUMN requires_outbound_ip_mode;
		ALTER TABLE engine_targets DROP COLUMN requires_outbound_ip_mode;
		ALTER TABLE system_settings DROP COLUMN tcp_probe_concurrency;
		ALTER TABLE system_settings DROP COLUMN tcp_probe_low_resource_concurrency;
		ALTER TABLE node_telemetry_settings DROP COLUMN probe_concurrency_delivered;
		DELETE FROM schema_migrations WHERE version>='0031_probe_concurrency.up.sql'`); err != nil {
		t.Fatal(err)
	}
	if err := ValidateBackupSnapshot(ctx, path); err != nil {
		t.Fatal(err)
	}
	restored := &Store{db: db}
	if cfg, err := restored.Settings(ctx); err != nil || cfg.TCPProbeConcurrency != 8 || cfg.TCPProbeLowResourceConcurrency != 2 {
		t.Fatal(cfg, err)
	}
	if rev, err := restored.ReserveProbeDelivery(ctx, "node", 1, "full", false); err != nil || rev != 1 {
		t.Fatal("upgrade changed the delivered settings", rev, err)
	}
	if got, err := restored.TelemetrySettingsResult(ctx, "node"); err != nil || got == nil || *got != result {
		t.Fatal("upgrade lost the receipt", got, err)
	}
	if _, err := db.ExecContext(ctx, `UPDATE node_telemetry_settings SET tcp_probe_json='{"targets":[],"concurrency":4}'`); err != nil {
		t.Fatal(err)
	}
	if err := ValidateSnapshot(ctx, path); err == nil {
		t.Fatal("accepted snapshot with a node concurrency override")
	}
}
