package monitoring

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	v1 "github.com/vioira/viorka/protocol/v1"
)

func TestPrivateServiceActivityNegotiationHistoryAndExpiry(t *testing.T) {
	batch, now := ingressFixture(t)
	settings := v1.DefaultTelemetrySettings()
	recorder, err := NewTelemetryRecorder(t.Context(), &telemetryMemoryRepo{}, now)
	if err != nil {
		t.Fatal(err)
	}
	ingress := NewTelemetryIngress(recorder)
	session := strings.Repeat("a", 64)
	activate := func(capable bool) {
		t.Helper()
		if err := ingress.Activate(batch.NodeID, session, "gen", now.Add(time.Hour), settings, now, TelemetryCapabilities{ServiceActivity: capable}); err != nil {
			t.Fatal(err)
		}
	}
	count := uint64(2)
	activity := &v1.TelemetryEngineServiceActivity{EngineID: "eng", ServiceID: "svc", Revision: 1, PeerCount: &count, Peers: []string{"192.0.2.1"}}
	batch.Full[0].ServiceActivity = []*v1.TelemetryEngineServiceActivity{activity}
	upload := func(http bool) error {
		t.Helper()
		raw, err := json.Marshal(batch)
		if err != nil {
			t.Fatal(err)
		}
		_, err = ingress.ReceiveWebSocket(t.Context(), batch.NodeID, session, "gen", batch.BatchID, raw, http, now)
		return err
	}
	activate(false)
	for _, http := range []bool{true, false} {
		if err = upload(http); !errors.Is(err, v1.ErrTelemetryPayload) {
			t.Fatalf("accepted without negotiation: %v", err)
		}
	}
	activate(true)
	if err = upload(true); err != nil {
		t.Fatal(err)
	}
	now = now.Add(time.Second * 30)
	batch.Fast = []*v1.TelemetryFast{}
	batch.Full[0].Sequence++
	batch.Full[0].SampledAt = now
	activity.Peers = []string{"2001:db8::2"}
	if err = upload(false); err != nil {
		t.Fatal(err)
	}
	snapshot, err := ingress.ServiceActivity(batch.NodeID, now)
	if err != nil || len(snapshot.Services) != 1 {
		t.Fatal(snapshot, err)
	}
	got := snapshot.Services[0]
	if *got.PeerCount != 2 || len(got.Peers) != 1 || len(got.Recent) != 2 || got.Recent[0].IP != "2001:db8::2" || !got.Recent[0].LastSeenAt.Equal(now) {
		t.Fatal(got)
	}
	for _, summary := range []bool{true, false} {
		live, err := ingress.Live(batch.NodeID, now, Cursor{}, false, summary)
		if err != nil {
			t.Fatal(err)
		}
		raw, err := json.Marshal(live)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(raw), "2001:db8::2") || strings.Contains(string(raw), "192.0.2.1") {
			t.Fatal("viewer can read peer addresses")
		}
	}
	expired, err := ingress.ServiceActivity(batch.NodeID, snapshot.ExpiresAt)
	if err != nil || len(expired.Services) != 1 || expired.Services[0].PeerCount != nil || len(expired.Services[0].Peers) != 0 || len(expired.Services[0].Recent) != 2 {
		t.Fatal(expired, err)
	}
	old, err := ingress.ServiceActivity(batch.NodeID, now.Add(24*time.Hour))
	if err != nil || len(old.Services) != 1 || len(old.Services[0].Recent) > 0 {
		t.Fatal(old, err)
	}
	ingress.Forget(batch.NodeID)
	reset, err := ingress.ServiceActivity(batch.NodeID, now)
	if err != nil || len(reset.Services) != 0 {
		t.Fatal(reset, err)
	}
}

func TestUserTrafficRequiresNegotiationAndStaysPrivate(t *testing.T) {
	batch, now := ingressFixture(t)
	recorder, err := NewTelemetryRecorder(t.Context(), &telemetryMemoryRepo{}, now)
	if err != nil {
		t.Fatal(err)
	}
	ingress := NewTelemetryIngress(recorder)
	session := strings.Repeat("a", 64)
	const grant = "private-grant"
	batch.Full[0].UserTraffic = []*v1.TelemetryEngineUserTraffic{{
		EngineID: "xray", ServiceID: "entry", GrantID: grant, Version: 1, Generation: strings.Repeat("b", 32), Uplink: 100, Downlink: 72,
	}}
	raw, err := json.Marshal(batch)
	if err != nil {
		t.Fatal(err)
	}
	for _, capable := range []bool{false, true} {
		if err := ingress.Activate(batch.NodeID, session, "gen", now.Add(time.Hour), v1.DefaultTelemetrySettings(), now, TelemetryCapabilities{UserTraffic: capable}); err != nil {
			t.Fatal(err)
		}
		if !capable {
			for _, http := range []bool{false, true} {
				if _, err := ingress.ReceiveWebSocket(t.Context(), batch.NodeID, session, "gen", batch.BatchID, raw, http, now); !errors.Is(err, v1.ErrTelemetryPayload) {
					t.Fatalf("unnegotiated upload over http=%t: %v", http, err)
				}
			}
			continue
		}
		if _, err = ingress.ReceiveWebSocket(t.Context(), batch.NodeID, session, "gen", batch.BatchID, raw, true, now); err != nil {
			t.Fatal(err)
		}
	}
	for _, summary := range []bool{false, true} {
		view, err := ingress.Live(batch.NodeID, now, Cursor{}, false, summary)
		if err != nil {
			t.Fatal(err)
		}
		out, err := json.Marshal(view)
		if err != nil || strings.Contains(string(out), grant) || strings.Contains(string(out), "user_traffic") {
			t.Fatalf("unexpected private meter in live view: %v", err)
		}
	}
}
