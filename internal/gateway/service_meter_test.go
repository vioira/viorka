package gateway

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/vioira/viorka/internal/monitoring"
	v1 "github.com/vioira/viorka/protocol/v1"
)

func TestServiceMeterNegotiationAndCorrelation(t *testing.T) {
	g := New(nil, nil)
	q := v1.TelemetryServiceMeterRequest{Targets: []*v1.TelemetryServiceMeterTarget{{EngineID: "engine", ServiceID: "svc", Revision: 1}}}
	if _, err := g.ReadServiceMeters(t.Context(), "node", q); !errors.Is(err, monitoring.MeterOffline) {
		t.Fatal("offline reader", err)
	}
	g.health["node"] = sessionHealth(v1.Hello{Capabilities: []string{v1.EngineServiceActivityCapability, v1.EngineSingboxUserCapability}}, v1.HelloAck{}, time.Now())
	if _, err := g.ReadServiceMeters(t.Context(), "node", q); !errors.Is(err, monitoring.MeterLegacy) {
		t.Fatal("legacy reader", err)
	}
	life, cancel := context.WithCancel(t.Context())
	defer cancel()
	s := &meterSession{requests: make(chan meterCall, 1), done: life.Done()}
	g.meters["node"] = s
	got := make(chan error, 1)
	go func() { _, err := g.ReadServiceMeters(t.Context(), "node", q); got <- err }()
	call := <-s.requests
	var sent v1.Envelope
	send := func(e v1.Envelope) error { sent = e; return nil }
	if err := s.dispatch(call, "node", true, send); err != nil || sent.Type != "engine.service_meter" {
		t.Fatal(err)
	}
	r := v1.Message("engine.service_meter_result", "node", "response", v1.TelemetryServiceMeterResult{Status: v1.ServiceMeterDenied, SampledAt: time.Now()})
	r.CorrelationID = "late"
	if status, ok := s.receive(r); !ok || status != "" || s.pending == nil {
		t.Fatal("late reply completed pending call")
	}
	r.CorrelationID = sent.MessageID
	if status, ok := s.receive(r); !ok || status != v1.ServiceMeterDenied || s.pending != nil {
		t.Fatal("active reply ignored")
	}
	if err := <-got; !errors.Is(err, monitoring.ServiceMeterError(v1.ServiceMeterDenied)) {
		t.Fatal("permission error not propagated", err)
	}
	go func() { _, err := g.ReadServiceMeters(t.Context(), "node", q); got <- err }()
	call = <-s.requests
	if err := s.dispatch(call, "node", true, send); err != nil {
		t.Fatal(err)
	}
	bad := v1.Message("engine.service_meter_result", "node", "reply", v1.TelemetryServiceMeterResult{Status: v1.ServiceMeterReady, SampledAt: time.Now(), Samples: []*v1.TelemetryServiceMeterSample{{EngineID: "other", ServiceID: "svc", Revision: 1, CounterEpoch: "0123456789abcdef0123456789abcdef"}}})
	bad.CorrelationID = sent.MessageID
	if _, ok := s.receive(bad); ok {
		t.Fatal("accepted foreign engine")
	}
	cancel()
	if err := <-got; !errors.Is(err, monitoring.MeterOffline) {
		t.Fatal("disconnected session returned success", err)
	}
}

func TestServiceMeterTimeoutAndBusy(t *testing.T) {
	g := New(nil, nil)
	s := &meterSession{requests: make(chan meterCall, 1), done: t.Context().Done()}
	g.meters["node"] = s
	q := v1.TelemetryServiceMeterRequest{Targets: []*v1.TelemetryServiceMeterTarget{{EngineID: "engine", ServiceID: "svc", Revision: 1}}}
	read := func(ctx context.Context) (meterCall, <-chan error) {
		got := make(chan error, 1)
		go func() {
			_, err := g.ReadServiceMeters(ctx, "node", q)
			got <- err
		}()
		return <-s.requests, got
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	send := func(v1.Envelope) error { return nil }
	first, result := read(ctx)
	if err := s.dispatch(first, "node", true, send); err != nil {
		t.Fatal(err)
	}
	old := s.correlation
	second, rejected := read(t.Context())
	if err := s.dispatch(second, "node", true, send); err != nil {
		t.Fatal(err)
	}
	if err := <-rejected; !errors.Is(err, monitoring.ServiceMeterError(v1.ServiceMeterBusy)) || s.correlation != old {
		t.Fatal("overlapping request replaced a live call", err)
	}
	cancel()
	if err := <-result; !errors.Is(err, monitoring.MeterTimeout) {
		t.Fatal("canceled request reported success", err)
	}
	next, retried := read(t.Context())
	if err := s.dispatch(next, "node", true, send); err != nil || s.correlation == old {
		t.Fatal("stale call blocked retry", err)
	}
	reply := v1.Message("engine.service_meter_result", "node", "response", v1.TelemetryServiceMeterResult{Status: v1.ServiceMeterWaiting, SampledAt: time.Now()})
	reply.CorrelationID = old
	if status, ok := s.receive(reply); !ok || status != "" || s.pending == nil {
		t.Fatal("late reply completed retry")
	}
	reply.CorrelationID = s.correlation
	if _, ok := s.receive(reply); !ok || !errors.Is(<-retried, monitoring.ServiceMeterError(v1.ServiceMeterWaiting)) {
		t.Fatal("retry lost its own reply")
	}
}
