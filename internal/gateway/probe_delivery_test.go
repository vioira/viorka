package gateway

import (
	"encoding/json"
	"path/filepath"
	"slices"
	"testing"

	"github.com/vioira/viorka/internal/auth"
	"github.com/vioira/viorka/internal/storage"
	v1 "github.com/vioira/viorka/protocol/v1"
)

func TestProbeDeliveryAcrossSessions(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "panel.db")
	open := func() *storage.Store {
		t.Helper()
		store, err := storage.Open(ctx, path)
		if err != nil {
			t.Fatal(err)
		}
		return store
	}
	store := open()
	defer func() { store.Close() }()
	if err := store.Bootstrap(ctx, auth.User{ID: "admin", Username: "admin", Role: "admin", PasswordHash: "unused"}); err != nil {
		t.Fatal(err)
	}
	node, err := auth.NewAgents(store).CreateEnrollment(ctx, "admin", "node", "vps")
	if err != nil {
		t.Fatal(err)
	}
	targets := []string{"a.example:80", "b.example:80", "c.example:80", "d.example:80"}
	names := []string{"A", "B", "C", "D"}
	desired := v1.DefaultTelemetrySettings()
	desired.TcpProbe = &v1.TelemetryTCPProbeSettings{Targets: targets, Names: names}
	desired, err = store.SaveTelemetrySettings(ctx, "admin", node.ID, desired)
	if err != nil {
		t.Fatal(err)
	}
	ready := func(expanded, icmp bool, revision uint64, wantTargets, wantNames []string) {
		t.Helper()
		s := telemetrySession{repo: store, node: node.ID, tcpProbeSupported: true, tcpProbeSettingsSupported: true, expandedTCPProbes: expanded, icmpProbes: icmp}
		var message v1.TelemetryReady
		if err := s.push(ctx, func(e v1.Envelope) error { return json.Unmarshal(e.Payload, &message) }, true); err != nil {
			t.Fatal(err)
		}
		got := message.Settings
		if got == nil || got.Revision != revision || got.TcpProbe == nil || !slices.Equal(got.TcpProbe.Targets, wantTargets) || !slices.Equal(got.TcpProbe.Names, wantNames) {
			t.Fatalf("unexpected ready settings: %+v", got)
		}
	}
	revision := desired.Revision
	ready(false, false, revision, targets[:3], names[:3])
	// No receipt reached the Panel before restart. A new capability with no
	// effect on these targets must not invalidate the previous revision.
	store.Close()
	store = open()
	ready(false, true, revision, targets[:3], names[:3])
	ready(true, true, revision+1, targets, names)
	ready(true, true, revision+1, targets, names)
	ready(false, false, revision+2, targets[:3], names[:3])

	desired.Revision = revision + 2
	desired.TcpProbe = &v1.TelemetryTCPProbeSettings{Targets: []string{"icmp:a.example"}, Names: names[:1]}
	desired, err = store.SaveTelemetrySettings(ctx, "admin", node.ID, desired)
	if err != nil {
		t.Fatal(err)
	}
	ready(false, false, desired.Revision, nil, nil)
	ready(true, true, desired.Revision+1, desired.TcpProbe.Targets, names[:1])
}
