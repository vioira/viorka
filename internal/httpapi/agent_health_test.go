package httpapi

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/vioira/viorka/internal/auth"
	"github.com/vioira/viorka/internal/monitoring"
	v1 "github.com/vioira/viorka/protocol/v1"
)

func TestAgentHealthIndependentFromMetrics(t *testing.T) {
	f := setup(t, "viewer")
	node, key := f.enroll()
	ctx, cancel := context.WithTimeout(t.Context(), 18*time.Second)
	defer cancel()
	recorder, err := monitoring.NewTelemetryRecorder(ctx, f.store, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	f.gate.ConfigureTelemetry(monitoring.NewTelemetryIngress(recorder))
	c, _, err := websocket.Dial(ctx, "wss"+strings.TrimPrefix(f.server.URL, "https")+"/api/v1/agents/ws", &websocket.DialOptions{HTTPClient: f.server.Client(), HTTPHeader: http.Header{"Authorization": []string{"Bearer " + f.token(node, key)}}})
	if err != nil {
		t.Fatal(err)
	}
	defer c.CloseNow()
	send(tWriter{t, c}, v1.Message("system.hello", node, auth.Random(), v1.Hello{OS: "linux", Arch: "amd64", ProtocolVersions: []string{v1.Version}, Capabilities: []string{
		v1.TelemetryCapability, v1.TelemetryWebSocketCapability, v1.DiagnosticsCapability, v1.CalibrationErrorsCapability,
		v1.EngineCapability, v1.EngineRelayAdmissionCapability, v1.EngineServiceActivityCapability, v1.EngineServiceMeterCapability, v1.AgentUpdateCapability, "secret-unknown-capability",
	}}))
	var ack v1.HelloAck
	if e := receive(t, c); e.Type != "system.hello_ack" || v1.Decode(e.Payload, &ack) != nil || !ack.Diagnostics || !ack.CalibrationErrors || !ack.ServiceMeter {
		t.Fatal("diagnostic negotiation failed")
	}
	ready := receive(t, c)
	var settings v1.TelemetryReady
	if v1.DecodeTelemetry(ready.Payload, &settings, false) != nil || settings.Settings == nil {
		t.Fatal("missing settings")
	}
	applied := v1.Message("node.settings.v3_result", node, auth.Random(), v1.TelemetrySettingsResult{Revision: settings.Settings.Revision, AppliedRevision: settings.Settings.Revision, State: "applied"})
	applied.CorrelationID = ready.MessageID
	send(tWriter{t, c}, applied)

	stream := browserTestSocket(t, f)
	browserSend(t, stream, browserMessage{Type: "subscribe", Enabled: true, Scope: "node=" + node + "&view=health", Generation: 1})
	first := readBrowserMetrics(t, stream).Items[node].AgentHealth
	if first == nil || first.ConnectedAt == nil || first.HeartbeatAt != nil || first.Diagnostics != nil || f.gate.TelemetryDemand(node).References != 0 {
		t.Fatalf("unexpected health baseline %+v", first)
	}
	if slices.Contains(first.Capabilities, "secret-unknown-capability") || !slices.Contains(first.Capabilities, v1.AgentUpdateCapability) ||
		!slices.Contains(first.Capabilities, v1.EngineRelayAdmissionCapability) ||
		!slices.Contains(first.Capabilities, v1.EngineServiceMeterCapability) || first.ServiceMeter != v1.ServiceMeterWaiting {
		t.Fatal("unfiltered capabilities", first.Capabilities)
	}
	d := &v1.TelemetryDiagnostics{Mode: "degraded", Refusals: 3, SendError: "overloaded", PendingSamples: 7, PendingBytes: 380, BufferLimitBytes: 512 << 10, BufferLimitSamples: 512}
	send(tWriter{t, c}, v1.Message("node.heartbeat", node, auth.Random(), v1.Heartbeat{Diagnostics: d, ServiceMeter: v1.ServiceMeterDenied}))
	frame := readBrowserMetrics(t, stream).Items[node]
	if frame.AgentHealth == nil || frame.AgentHealth.ServiceMeter != v1.ServiceMeterDenied || frame.AgentHealth.HeartbeatAt == nil || frame.AgentHealth.Diagnostics == nil || frame.AgentHealth.Diagnostics.PendingSamples != 7 || !frame.ManagementOnline || !frame.Stale {
		t.Fatalf("health did not advance independently: %+v", frame.AgentHealth)
	}
	path := "/api/v1/nodes/" + node + "/metrics"
	expectStatus(t, f.request("GET", path, nil, false), 401)
	rest := decodeResponse[monitoring.Snapshot](t, f.request("GET", path, nil, true), 200)
	if rest.AgentHealth == nil || rest.AgentHealth.ServiceMeter != v1.ServiceMeterDenied || rest.AgentHealth.Diagnostics == nil || rest.AgentHealth.Diagnostics.Refusals != 3 {
		t.Fatal("REST missing health")
	}
	// Arbitrary strings must never be forwarded, even by a negotiated Agent.
	d.SendError = "unsafe-detail"
	send(tWriter{t, c}, v1.Message("node.heartbeat", node, auth.Random(), v1.Heartbeat{Diagnostics: d}))
	if _, _, err = c.Read(ctx); err == nil || ctx.Err() != nil {
		t.Fatalf("malformed diagnostic accepted: %v", err)
	}
	for f.gate.AgentHealth(node).ConnectedAt != nil {
		select {
		case <-ctx.Done():
			t.Fatal("stale session retained")
		case <-time.After(10 * time.Millisecond):
		}
	}
}
