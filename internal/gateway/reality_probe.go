package gateway

import (
	"context"
	"errors"
	"time"

	"github.com/vioira/viorka/internal/auth"
	v1 "github.com/vioira/viorka/protocol/v1"
)

var ErrProbeOffline = errors.New("probe session unavailable")
var ErrProbeBusy = errors.New("probe session busy")

type probeCall struct {
	ctx     context.Context
	request v1.RealityProbeRequest
	result  chan v1.RealityProbeResult
}
type probeSession struct {
	requests chan probeCall
	done     <-chan struct{}
}

func (g *Gateway) ProbeOnline(node string) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.probes[node] != nil
}

func (g *Gateway) ProbeReality(ctx context.Context, node string, q v1.RealityProbeRequest) (v1.RealityProbeResult, error) {
	g.mu.Lock()
	s := g.probes[node]
	g.mu.Unlock()
	if s == nil {
		return v1.RealityProbeResult{}, ErrProbeOffline
	}
	c := probeCall{ctx, q, make(chan v1.RealityProbeResult, 1)}
	select {
	case s.requests <- c:
	case <-s.done:
		return v1.RealityProbeResult{}, ErrProbeOffline
	default:
		return v1.RealityProbeResult{}, ErrProbeBusy
	}
	select {
	case r := <-c.result:
		return r, nil
	case <-s.done:
		return v1.RealityProbeResult{}, ErrProbeOffline
	case <-ctx.Done():
		return v1.RealityProbeResult{}, ctx.Err()
	}
}

// Only the authenticated session loop owns pending calls and writes frames.
type probeWindow struct {
	pending map[string]probeCall
	start   time.Time
	count   int
}

func (p *probeWindow) hasPending() bool {
	for _, call := range p.pending {
		if call.ctx.Err() == nil {
			return true
		}
	}
	return false
}

func (p *probeWindow) dispatch(c probeCall, node string, send func(v1.Envelope) error) error {
	if c.ctx.Err() != nil {
		return nil
	}
	for id, call := range p.pending {
		if call.ctx.Err() != nil {
			delete(p.pending, id)
		}
	}
	if time.Since(p.start) >= time.Minute {
		p.start = time.Now()
		p.count = 0
	}
	if len(p.pending) >= 4 || p.count >= 60 {
		c.result <- v1.RealityProbeResult{Names: []string{}, Failure: "busy"}
		return nil
	}
	id := auth.Random()
	p.pending[id] = c
	p.count++
	return send(v1.Message("engine.reality_probe", node, id, c.request))
}
func (p *probeWindow) receive(e v1.Envelope) bool {
	if e.Revision != nil || e.CorrelationID == "" {
		return false
	}
	c, ok := p.pending[e.CorrelationID]
	if !ok {
		return true
	} // A cancelled HTTP request may have expired.
	var result v1.RealityProbeResult
	if v1.Decode(e.Payload, &result) != nil || !result.Valid(c.request) {
		return false
	}
	delete(p.pending, e.CorrelationID)
	c.result <- result
	return true
}
