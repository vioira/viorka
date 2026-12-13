package gateway

import (
	"encoding/json"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/vioira/viorka/internal/auth"
	"github.com/vioira/viorka/internal/monitoring"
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

func TestProbeConcurrencyDelivery(t *testing.T) {
	ctx := t.Context()
	store, err := storage.Open(ctx, filepath.Join(t.TempDir(), "panel.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if err := store.Bootstrap(ctx, auth.User{ID: "admin", Username: "admin", Role: "admin", PasswordHash: "unused"}); err != nil {
		t.Fatal(err)
	}
	if err := store.InitSettings(ctx, "https://panel.example"); err != nil {
		t.Fatal(err)
	}
	node, err := auth.NewAgents(store).CreateEnrollment(ctx, "admin", "node", "vps")
	if err != nil {
		t.Fatal(err)
	}
	configure := func(normal, low int) {
		t.Helper()
		cfg, err := store.Settings(ctx)
		if err != nil {
			t.Fatal(err)
		}
		cfg.TCPProbeTargets = []string{"a.example:80"}
		cfg.TCPProbeNames = []string{"A"}
		cfg.TCPProbeConcurrency, cfg.TCPProbeLowResourceConcurrency = normal, low
		if err := store.SaveSettings(ctx, "admin", cfg); err != nil {
			t.Fatal(err)
		}
	}
	ingress := monitoring.NewTelemetryIngress(nil)
	connect := func(supported bool) *telemetrySession {
		return &telemetrySession{
			repo: store, ingress: ingress, node: node.ID, token: "session", generation: auth.Random(), expires: time.Now().Add(time.Minute),
			tcpProbeSupported: true, tcpProbeSettingsSupported: true, icmpProbes: true, tcpProbeConcurrency: supported,
		}
	}
	push := func(s *telemetrySession, revision, normal, low uint64, partial bool) {
		t.Helper()
		initial := s.settings.Revision == 0
		var got v1.TelemetrySettings
		if err := s.push(ctx, func(e v1.Envelope) error {
			if initial {
				if err := v1.ValidateTelemetryJSON(e.Payload, "TelemetryReady", false); err != nil {
					return err
				}
				var ready v1.TelemetryReady
				if err := json.Unmarshal(e.Payload, &ready); err != nil {
					return err
				}
				got = *ready.Settings
				return nil
			}
			if err := v1.ValidateTelemetryJSON(e.Payload, "TelemetrySettings", false); err != nil {
				return err
			}
			return json.Unmarshal(e.Payload, &got)
		}, initial); err != nil {
			t.Fatal(err)
		}
		targets, names := []string{"icmp:a.example"}, []string{"A"}
		if !s.icmpProbes {
			targets, names = nil, nil
		}
		if got.Revision != revision || got.TcpProbe == nil || !got.TcpProbe.UseGlobal ||
			!slices.Equal(got.TcpProbe.Targets, targets) || !slices.Equal(got.TcpProbe.Names, names) ||
			got.TcpProbe.Concurrency != normal || got.TcpProbe.LowResourceConcurrency != low {
			t.Fatalf("unexpected revision %d or probe settings %+v", got.Revision, got.TcpProbe)
		}
		reply := v1.Message("node.settings.v3_result", node.ID, "reply", v1.TelemetrySettingsResult{Revision: revision, AppliedRevision: revision, State: "applied"})
		reply.CorrelationID = s.pending
		if err := s.result(ctx, reply); err != nil || !s.applied {
			t.Fatalf("telemetry activation failed: %v", err)
		}
		recorded, err := store.TelemetrySettingsResult(ctx, node.ID)
		want := v1.TelemetrySettingsResult{Revision: revision, AppliedRevision: revision, State: "applied"}
		if partial {
			want.State, want.ErrorCode = "failed", "invalid_settings"
		}
		if err != nil || recorded == nil || *recorded != want {
			t.Fatalf("receipt = %+v, %v, want %+v", recorded, err, want)
		}
	}
	// A capability change alone leaves the default settings untouched.
	configure(8, 2)
	push(connect(true), 2, 0, 0, false)
	legacy := connect(false)
	push(legacy, 2, 0, 0, false)
	configure(8, 3)
	push(legacy, 3, 0, 0, true)
	push(connect(false), 3, 0, 0, true)
	push(connect(true), 4, 0, 3, false)
	current := connect(true)
	push(current, 4, 0, 3, false)
	configure(12, 4)
	push(current, 5, 12, 4, false)
	push(connect(false), 6, 0, 0, true)
	push(connect(false), 6, 0, 0, true)
	push(connect(true), 7, 12, 4, false)
	// An Agent without ICMP support can acknowledge the empty subset, but
	// must not report the desired probe configuration as fully applied.
	noICMP := connect(true)
	noICMP.icmpProbes = false
	push(noICMP, 8, 12, 4, true)
	push(connect(true), 9, 12, 4, false)
}
