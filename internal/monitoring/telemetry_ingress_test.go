package monitoring

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"github.com/vioira/viorka/internal/alerts"
	v1 "github.com/vioira/viorka/protocol/v1"
	"log/slog"
	"os"
	"strings"
	"testing"
	"time"
)

func ingressFixture(t *testing.T) (v1.TelemetryBatch, time.Time) {
	t.Helper()
	raw, err := os.ReadFile("../../api/agent/v1/examples/node.metrics.v3.json")
	if err != nil {
		t.Fatal(err)
	}
	var e struct {
		Payload v1.TelemetryBatch `json:"payload"`
	}
	if err = json.Unmarshal(raw, &e); err != nil {
		t.Fatal(err)
	}
	return e.Payload, e.Payload.Fast[0].SampledAt
}
func TestTelemetryIngressAtomicAdmissionAndDualChannelDedup(t *testing.T) {
	b, now := ingressFixture(t)
	ctx := context.Background()
	repo := &telemetryMemoryRepo{}
	recorder, err := NewTelemetryRecorder(ctx, repo, now)
	if err != nil {
		t.Fatal(err)
	}
	s := NewTelemetryIngress(recorder)
	session := strings.Repeat("a", 64)
	settings := v1.DefaultTelemetrySettings()
	raw, _ := json.Marshal(b)
	if _, err = s.ReceiveWebSocket(ctx, b.NodeID, session, "generation-1", b.BatchID, raw, true, now); !errors.Is(err, ErrTelemetrySession) {
		t.Fatal("unnegotiated upload", err)
	}
	if err = s.Activate(b.NodeID, session, "generation-1", now.Add(time.Hour), settings, now); err != nil {
		t.Fatal(err)
	}
	// A valid fast group followed by a contradictory full group changes neither
	// the active run nor any checkpoint. Correcting it must accept both groups.
	one := uint64(1)
	b.Full[0].Processes = &one
	invalid, _ := json.Marshal(b)
	if _, err = s.ReceiveWebSocket(ctx, b.NodeID, session, "generation-1", b.BatchID, invalid, false, now); err == nil {
		t.Fatal("bad late group accepted")
	}
	if recorder.nodes[b.NodeID] != nil || s.bindings[b.NodeID].run != "" {
		t.Fatal("invalid batch mutated state")
	}
	reply, err := s.ReceiveWebSocket(ctx, b.NodeID, session, "generation-1", b.BatchID, raw, false, now)
	if err != nil || reply.AcceptedCount != 2 || reply.DuplicateCount != 0 {
		t.Fatal(reply, err)
	}
	reply, err = s.ReceiveWebSocket(ctx, b.NodeID, session, "generation-1", b.BatchID, raw, true, now)
	if err != nil || reply.AcceptedCount != 0 || reply.DuplicateCount != 2 {
		t.Fatal("cross-channel duplicate", reply, err)
	}
	if err = recorder.Flush(ctx, now, true); err != nil {
		t.Fatal(err)
	}
	if len(repo.commits) != 1 || len(repo.commits[0]) != 1 || len(repo.commits[0][0].Checkpoints) != 2 {
		t.Fatal("unexpected persisted checkpoint state", repo.commits)
	}
	// Disconnect does not remove the binding: HTTP only needs the authenticated
	// session. Renewed management generation fences delayed WSS messages.
	if err = s.Activate(b.NodeID, session, "generation-2", now.Add(time.Hour), settings, now); err != nil {
		t.Fatal(err)
	}
	if _, err = s.ReceiveWebSocket(ctx, b.NodeID, session, "generation-1", b.BatchID, raw, false, now); !errors.Is(err, ErrTelemetrySession) {
		t.Fatal(err)
	}
	if _, err = s.ReceiveWebSocket(ctx, b.NodeID, session, "generation-2", b.BatchID, raw, false, now); err != nil {
		t.Fatal(err)
	}
	b.Full[0].Processes = nil
	b.RunID = "22222222-2222-4222-8222-222222222222"
	other, _ := json.Marshal(b)
	if _, err = s.ReceiveWebSocket(ctx, b.NodeID, session, "generation-2", b.BatchID, other, true, now); !errors.Is(err, ErrTelemetryRun) {
		t.Fatal("run switched inside session", err)
	}
	if _, err = s.ReceiveWebSocket(ctx, b.NodeID, session, "generation-2", b.BatchID, raw, true, now.Add(time.Hour)); !errors.Is(err, ErrTelemetrySession) {
		t.Fatal("expired", err)
	}
	s.Forget(b.NodeID)
	if _, err = s.ReceiveWebSocket(ctx, b.NodeID, session, "generation-2", b.BatchID, raw, true, now); !errors.Is(err, ErrTelemetrySession) {
		t.Fatal("forgotten", err)
	}
}

func TestTelemetryIngressSharedBudgetAndCancellation(t *testing.T) {
	b, now := ingressFixture(t)
	ctx := context.Background()
	r, err := NewTelemetryRecorder(ctx, &telemetryMemoryRepo{}, now)
	if err != nil {
		t.Fatal(err)
	}
	s := NewTelemetryIngress(r)
	session := strings.Repeat("a", 64)
	if err = s.Activate(b.NodeID, session, "generation", now.Add(time.Hour), v1.DefaultTelemetrySettings(), now); err != nil {
		t.Fatal(err)
	}
	// Malformed requests consume the same budget through either channel.
	for i := 0; i < 32; i++ {
		if _, err = s.ReceiveWebSocket(ctx, b.NodeID, session, "generation", b.BatchID, []byte("{}"), i%2 == 0, now); err == nil || errors.Is(err, ErrTelemetryRate) {
			t.Fatal(i, err)
		}
	}
	raw, _ := json.Marshal(b)
	if _, err = s.ReceiveWebSocket(ctx, b.NodeID, session, "generation", b.BatchID, raw, true, now); !errors.Is(err, ErrTelemetryRate) {
		t.Fatal(err)
	}
	if _, err = s.ReceiveWebSocket(ctx, b.NodeID, session, "generation", b.BatchID, raw, false, now.Add(time.Second)); err != nil {
		t.Fatal("budget recovery", err)
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err = s.ReceiveWebSocket(cancelled, b.NodeID, session, "generation", b.BatchID, raw, true, now); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestTCPProbeNegotiationAndSnapshot(t *testing.T) {
	b, now := ingressFixture(t)
	median := 12.0
	b.Full[0].TcpProbes = &v1.TelemetryTCPProbeBatch{SampledAt: b.Full[0].SampledAt, Targets: []*v1.TelemetryTCPProbe{{Target: "example.com:443", Loss: 25, Ping: median}}}
	raw, _ := json.Marshal(b)
	ctx := context.Background()
	r, err := NewTelemetryRecorder(ctx, &telemetryMemoryRepo{}, now)
	if err != nil {
		t.Fatal(err)
	}
	s := NewTelemetryIngress(r)
	session := strings.Repeat("a", 64)
	settings := v1.DefaultTelemetrySettings()
	if err := s.Activate(b.NodeID, session, "g", now.Add(time.Hour), settings, now); err != nil {
		t.Fatal(err)
	}
	for _, http := range []bool{true, false} {
		if _, err := s.ReceiveWebSocket(ctx, b.NodeID, session, "g", b.BatchID, raw, http, now); err == nil {
			t.Fatal("unnegotiated TCP probe accepted")
		}
	}
	if r.nodes[b.NodeID] != nil {
		t.Fatal("rejected probe mutated recorder")
	}
	if err := s.Activate(b.NodeID, session, "g", now.Add(time.Hour), settings, now, TelemetryCapabilities{TCPProbe: true}); err != nil {
		t.Fatal(err)
	}
	receipt, err := s.ReceiveWebSocket(ctx, b.NodeID, session, "g", b.BatchID, raw, false, now)
	if err != nil || receipt.State != "accepted" {
		t.Fatalf("probe not accepted: %+v %v", receipt, err)
	}
	view := telemetryFullView(b.Full[0])
	median = 99
	b.Full[0].TcpProbes.Targets[0].Target = "changed"
	if view.TcpProbes.Targets[0].Ping != 12 || view.TcpProbes.Targets[0].Target != "example.com:443" {
		t.Fatal("probe snapshot aliases input")
	}
}

func TestTelemetryIngressRejectionDiagnosticsAreBounded(t *testing.T) {
	b, now := ingressFixture(t)
	ctx := context.Background()
	recorder, err := NewTelemetryRecorder(ctx, &telemetryMemoryRepo{}, now)
	if err != nil {
		t.Fatal(err)
	}
	ingress := NewTelemetryIngress(recorder)
	session := strings.Repeat("a", 64)
	if err := ingress.Activate(b.NodeID, session, "generation", now.Add(time.Hour), v1.DefaultTelemetrySettings(), now); err != nil {
		t.Fatal(err)
	}
	var output bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&output, nil)))
	defer slog.SetDefault(old)
	raw, _ := json.Marshal(b)
	var value map[string]any
	json.Unmarshal(raw, &value)
	value["secret-property"] = "secret-value"
	raw, _ = json.Marshal(value)
	for _, offset := range []time.Duration{0, time.Second, time.Minute} {
		if _, err := ingress.ReceiveWebSocket(ctx, b.NodeID, session, "generation", b.BatchID, raw, true, now.Add(offset)); !errors.Is(err, v1.ErrTelemetryPayload) {
			t.Fatal(err)
		}
	}
	if strings.Count(output.String(), "Telemetry batch rejected") != 2 || strings.Contains(output.String(), "secret") || strings.Contains(output.String(), session) {
		t.Fatal(output.String())
	}
	if recorder.nodes[b.NodeID] != nil || ingress.bindings[b.NodeID].run != "" {
		t.Fatal("rejected batch changed state")
	}
}

func TestScopedResourceNegotiation(t *testing.T) {
	b, now := ingressFixture(t)
	limit := uint64(128 << 20)
	b.Full[0].Resources = &v1.TelemetryResources{Memory: &v1.TelemetryCgroupBudget{Scope: "node", Current: 17, Max: &limit}}
	raw, err := json.Marshal(b)
	if err != nil {
		t.Fatal(err)
	}
	r, err := NewTelemetryRecorder(t.Context(), &telemetryMemoryRepo{}, now)
	if err != nil {
		t.Fatal(err)
	}
	s := NewTelemetryIngress(r)
	session := strings.Repeat("a", 64)
	activate := func(enabled bool) {
		if err := s.Activate(b.NodeID, session, "g", now.Add(time.Hour), v1.DefaultTelemetrySettings(), now, TelemetryCapabilities{Resources: enabled}); err != nil {
			t.Fatal(err)
		}
	}
	activate(false)
	for _, http := range []bool{true, false} {
		if _, err := s.ReceiveWebSocket(t.Context(), b.NodeID, session, "g", b.BatchID, raw, http, now); !errors.Is(err, v1.ErrTelemetryPayload) {
			t.Fatal(err)
		}
	}
	activate(true)
	receipt, err := s.ReceiveWebSocket(t.Context(), b.NodeID, session, "g", b.BatchID, raw, false, now)
	if err != nil || receipt.State != "accepted" {
		t.Fatal(receipt, err)
	}
	view, err := s.Live(b.NodeID, now, Cursor{}, false, false)
	if err != nil || view.Full.Resources.Memory.Current != "17" || *view.Full.Resources.Memory.Max != "134217728" || view.Full.Resources.AgentRSSBytes != nil {
		t.Fatal(view.Full, err)
	}
}

type delayedAlertEvaluator struct {
	node             string
	started, release chan struct{}
}

func (e *delayedAlertEvaluator) EvaluateAlerts(ctx context.Context, b v1.TelemetryBatch, _ v1.TelemetrySettings, _ bool, _ [3]uint64, _ time.Time, _ *alerts.Windows) error {
	if b.NodeID == e.node {
		close(e.started)
		select {
		case <-e.release:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return nil
}

func TestSlowTelemetryNodeDoesNotBlockPeers(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	b, at := ingressFixture(t)
	r, err := NewTelemetryRecorder(ctx, &telemetryMemoryRepo{}, at)
	if err != nil {
		t.Fatal(err)
	}
	s := NewTelemetryIngress(r)
	// Saturate the parser if a slow persistence callback retains its slot.
	s.parsing = make(chan struct{}, 1)
	session := strings.Repeat("a", 64)
	for _, id := range []string{b.NodeID, "another-node"} {
		if err := s.Activate(id, session, "generation", at.Add(time.Hour), v1.DefaultTelemetrySettings(), at); err != nil {
			t.Fatal(err)
		}
	}
	e := &delayedAlertEvaluator{b.NodeID, make(chan struct{}), make(chan struct{})}
	s.ConfigureAlerts(e)
	admit := func(id string) error {
		batch := b
		batch.NodeID = id
		raw, err := json.Marshal(batch)
		if err != nil {
			return err
		}
		_, err = s.ReceiveWebSocket(ctx, id, session, "generation", b.BatchID, raw, false, at)
		return err
	}
	first := make(chan error, 1)
	go func() { first <- admit(b.NodeID) }()
	select {
	case <-e.started:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if err := admit(b.NodeID); !errors.Is(err, ErrTelemetryOverloaded) {
		t.Fatalf("duplicate waiter occupied admission slot: %v", err)
	}
	if err := admit("another-node"); err != nil {
		t.Fatal(err)
	}
	live, err := s.LiveWithDaily("another-node", at, Cursor{}, false, true, nil)
	if err != nil || live.Fast == nil {
		t.Fatal("peer not readable", live, err)
	}
	// Forget must wait for the old writer before removing its committed cache.
	forgotten := make(chan struct{})
	go func() { s.Forget(b.NodeID); close(forgotten) }()
	flushCtx, stop := context.WithTimeout(ctx, 20*time.Millisecond)
	defer stop()
	if err := r.Flush(flushCtx, at, true); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal("forced flush claimed completion before pending admission", err)
	}
	close(e.release)
	if err := <-first; err != nil {
		t.Fatal(err)
	}
	select {
	case <-forgotten:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if live, err := s.LiveWithDaily(b.NodeID, at, Cursor{}, false, true, nil); err != nil || live.Fast != nil {
		t.Fatal("forgotten cache resurrected", err)
	}
	if err := admit(b.NodeID); !errors.Is(err, ErrTelemetrySession) {
		t.Fatal("forgotten session admitted", err)
	}
	r.Forget(b.NodeID)
	if err := r.Flush(ctx, at, true); err != nil {
		t.Fatal(err)
	}
}

func TestTelemetryAdmissionReceiptsBeforeDecode(t *testing.T) {
	b, now := ingressFixture(t)
	repo := &telemetryMemoryRepo{}
	recorder, err := NewTelemetryRecorder(t.Context(), repo, now)
	if err != nil {
		t.Fatal(err)
	}
	s := NewTelemetryIngress(recorder)
	session := strings.Repeat("b", 64)
	if err = s.Activate(b.NodeID, session, "current", now.Add(time.Hour), v1.DefaultTelemetrySettings(), now); err != nil {
		t.Fatal(err)
	}
	if cap(s.parsing) != 8 {
		t.Fatal("unexpected parse budget")
	}
	for range cap(s.parsing) {
		s.parsing <- struct{}{}
	}
	receive := func(generation, id string, raw []byte) (v1.TelemetryReceipt, error) {
		return s.ReceiveWebSocket(t.Context(), b.NodeID, session, generation, id, raw, true, now)
	}
	for _, id := range []string{"", "!bad", strings.Repeat("x", 129)} {
		if r, err := receive("current", id, []byte("{}")); !errors.Is(err, v1.ErrTelemetryPayload) || r.BatchID != "" {
			t.Fatal("invalid ID admitted")
		}
	}
	if r, err := receive("old", b.BatchID, []byte("{}")); !errors.Is(err, ErrTelemetrySession) || r.BatchID != "" {
		t.Fatal("stale generation")
	}
	for i := 0; i < 33; i++ {
		code, want := "overloaded", ErrTelemetryOverloaded
		if i == 32 {
			code, want = "rate_limited", ErrTelemetryRate
		}
		id := strings.Repeat("x", i+1)
		// This is not a batch. An attempt to decode it would fail.
		r, err := receive("current", id, []byte("{}"))
		if !errors.Is(err, want) || r.BatchID != id || r.State != "rejected" || r.ErrorCode != code || r.Validate(2) != nil || len(r.DailyTrafficAcks) != 0 {
			t.Fatal(i, r, err)
		}
	}
	if len(s.live.entries) > 0 || s.bindings[b.NodeID].run != "" || len(repo.commits) != 0 {
		t.Fatal("early rejection changed telemetry")
	}
	for range cap(s.parsing) {
		<-s.parsing
	}
	now = now.Add(time.Second)
	raw, _ := json.Marshal(b)
	if r, err := receive("current", "other", raw); !errors.Is(err, v1.ErrTelemetryPayload) || r.BatchID != "other" || r.ErrorCode != "invalid_batch" {
		t.Fatal(r, err)
	}
	if r, err := receive("current", b.BatchID, raw); err != nil || r.AcceptedCount != 2 {
		t.Fatal(r, err)
	}
}
