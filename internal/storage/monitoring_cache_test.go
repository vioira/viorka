package storage

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/vioira/viorka/internal/inventory"
	v1 "github.com/vioira/viorka/protocol/v1"
)

func TestProbeSettingsCacheFollowsCommits(t *testing.T) {
	ctx := t.Context()
	s := testStore(t)
	if err := s.InitSettings(ctx, "https://panel.test"); err != nil {
		t.Fatal(err)
	}
	// New panels ship with targets. Explicitly start with no targets to
	// exercise the negative cache before adding an inherited target.
	cfg, err := s.Settings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	cfg.TCPProbeTargets, cfg.TCPProbeNames, cfg.TCPProbeDisplayTargets = nil, nil, nil
	if err := s.SaveSettings(ctx, "admin", cfg); err != nil {
		t.Fatal(err)
	}
	cfg.Revision++
	ids := []string{"global", "local"}
	for _, id := range ids {
		metricNode(t, s, id)
	}
	initial, err := s.ProbeSettingsForNodes(ctx, []string{"global", "local", "absent"})
	if err != nil || len(initial) != 2 || initial["global"] != nil || initial["local"] != nil {
		t.Fatal(initial, err)
	}
	if selected, err := s.TCPProbeDisplayTargets(ctx); err != nil || selected != nil {
		t.Fatal(selected, err)
	}
	cfg.TCPProbeTargets = []string{"global.test:443"}
	cfg.TCPProbeNames = []string{"Global"}
	cfg.TCPProbeDisplayTargets = slices.Clone(cfg.TCPProbeTargets)
	if err = s.SaveSettings(ctx, "admin", cfg); err != nil {
		t.Fatal(err)
	}
	inherited, err := s.ProbeSettingsForNodes(ctx, ids)
	if err != nil || inherited["global"] == nil || inherited["local"] == nil || !inherited["local"].UseGlobal {
		t.Fatal(inherited, err)
	}
	inherited["global"].Names[0] = "changed"
	inherited["global"].Targets[0] = "changed.test:80"
	selected, err := s.TCPProbeDisplayTargets(ctx)
	if err != nil || !slices.Equal(selected, cfg.TCPProbeTargets) {
		t.Fatal(selected, err)
	}
	selected[0] = "changed.test:80"
	local, err := s.TelemetrySettings(ctx, "local")
	if err != nil {
		t.Fatal(err)
	}
	local.TcpProbe = &v1.TelemetryTCPProbeSettings{Targets: []string{"local.test:80"}}
	if _, err := s.SaveTelemetrySettings(ctx, "admin", "local", local); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ProbeSettingsForNodes(ctx, []string{"local"}); err != nil {
		t.Fatal(err)
	}
	// Cached settings do not queue behind an unrelated writer. Neither the
	// display selection nor the node settings may alias earlier responses.
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	short, stop := context.WithTimeout(ctx, time.Second)
	defer stop()
	got, err := s.ProbeSettingsForNodes(short, ids)
	if err != nil || got["local"] == nil || got["global"] == nil || !slices.Equal(got["local"].Targets, local.TcpProbe.Targets) ||
		!slices.Equal(got["global"].Targets, []string{"icmp:global.test"}) || !slices.Equal(got["global"].Names, cfg.TCPProbeNames) {
		t.Fatal(got, err)
	}
	if selected, err := s.TCPProbeDisplayTargets(short); err != nil || !slices.Equal(selected, cfg.TCPProbeTargets) {
		t.Fatal(selected, err)
	}
	tx.Rollback()
	cfg.Revision++
	cfg.TCPProbeDisplayTargets = []string{}
	if err := s.SaveSettings(ctx, "admin", cfg); err != nil {
		t.Fatal(err)
	}
	if selected, err := s.TCPProbeDisplayTargets(ctx); err != nil || selected == nil || len(selected) != 0 {
		t.Fatal("explicit empty selection lost", selected, err)
	}
	if _, err := s.ProbeSettingsForNodes(ctx, ids); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteNode(ctx, "admin", "local"); err != nil {
		t.Fatal(err)
	}
	if got, err := s.ProbeSettingsForNodes(ctx, ids); err != nil || len(got) != 1 || got["global"] == nil {
		t.Fatal("deleted node retained by cache", got, err)
	}
}

func TestMonitoringPolicyCachesFollowCommits(t *testing.T) {
	ctx := t.Context()
	s := testStore(t)
	if err := s.InitSettings(ctx, "https://example.com"); err != nil {
		t.Fatal(err)
	}
	before, _, _, err := s.StatusVersion(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if v, err := s.RealtimeUpdates(ctx); err != nil || !v {
		t.Fatal(v, err)
	}
	// Warm reads must not wait behind an unrelated writer on the only connection.
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	short, stop := context.WithTimeout(ctx, time.Second)
	defer stop()
	if _, _, _, err := s.StatusVersion(short); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RealtimeUpdates(short); err != nil {
		t.Fatal(err)
	}
	tx.Rollback()
	cfg, err := s.Settings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	cfg.RealtimeUpdates = false
	if err = s.SaveSettings(ctx, "admin", cfg); err != nil {
		t.Fatal(err)
	}
	if enabled, err := s.RealtimeUpdates(ctx); err != nil || enabled {
		t.Fatal("stale realtime policy", err)
	}
	if err = s.SaveStatusPublication(ctx, "admin", inventory.StatusPublication{Revision: before, Enabled: false, Nodes: []inventory.PublishedNode{}}); err != nil {
		t.Fatal(err)
	}
	if after, _, enabled, err := s.StatusVersion(ctx); err != nil || enabled || after != before+1 {
		t.Fatal("stale publication policy", after, err)
	}
}
