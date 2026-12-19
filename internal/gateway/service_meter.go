package gateway

import (
	"context"
	"time"

	"github.com/vioira/viorka/internal/auth"
	"github.com/vioira/viorka/internal/monitoring"
	v1 "github.com/vioira/viorka/protocol/v1"
)

type meterCall struct {
	ctx     context.Context
	request v1.TelemetryServiceMeterRequest
	result  chan v1.TelemetryServiceMeterResult
}

type meterSession struct {
	requests chan meterCall
	done     <-chan struct{}
	// Only the session loop accesses the fields below.
	pending     *meterCall
	correlation string
	window      time.Time
	count       int
}

func (g *Gateway) ReadServiceMeters(ctx context.Context, node string, q v1.TelemetryServiceMeterRequest) (monitoring.ServiceMeterReading, error) {
	var empty monitoring.ServiceMeterReading
	if !q.Valid() {
		return empty, monitoring.MeterChanged
	}
	g.mu.Lock()
	session := g.meters[node]
	_, online := g.health[node]
	g.mu.Unlock()
	if session == nil {
		if online {
			return empty, monitoring.MeterLegacy
		}
		return empty, monitoring.MeterOffline
	}
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	call := meterCall{ctx, q, make(chan v1.TelemetryServiceMeterResult, 1)}
	select {
	case session.requests <- call:
	case <-session.done:
		return empty, monitoring.MeterOffline
	default:
		return empty, monitoring.ServiceMeterError(v1.ServiceMeterBusy)
	}
	select {
	case r := <-call.result:
		if r.Status != v1.ServiceMeterReady {
			return empty, monitoring.ServiceMeterError(r.Status)
		}
		return monitoring.ServiceMeterReading{Result: r, Done: session.done}, nil
	case <-session.done:
		return empty, monitoring.MeterOffline
	case <-ctx.Done():
		return empty, monitoring.MeterTimeout
	}
}

func (s *meterSession) dispatch(c meterCall, node string, active bool, send func(v1.Envelope) error) error {
	if c.ctx.Err() != nil {
		return nil
	}
	if time.Since(s.window) >= time.Minute {
		s.window = time.Now()
		s.count = 0
	}
	if !active || s.count >= 30 || s.pending != nil && s.pending.ctx.Err() == nil {
		c.result <- v1.TelemetryServiceMeterResult{Status: v1.ServiceMeterBusy}
		return nil
	}
	s.correlation = auth.Random()
	s.pending = &c
	s.count++
	return send(v1.Message("engine.service_meter", node, s.correlation, c.request))
}

func (s *meterSession) receive(e v1.Envelope) (string, bool) {
	if e.Revision != nil || e.CorrelationID == "" {
		return "", false
	}
	c := s.pending
	if c == nil || e.CorrelationID != s.correlation || c.ctx.Err() != nil {
		return "", true
	}
	var r v1.TelemetryServiceMeterResult
	if v1.ValidateTelemetryJSON(e.Payload, "TelemetryServiceMeterResult", false) != nil || v1.Decode(e.Payload, &r) != nil || !r.Matches(c.request) {
		return "", false
	}
	s.pending = nil
	c.result <- r
	if r.Status == v1.ServiceMeterMismatch || r.Status == v1.ServiceMeterBusy {
		return "", true
	}
	return r.Status, true
}
