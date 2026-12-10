// Package realtime distributes bounded, ephemeral invalidations. Durable state
// remains in its owning repository; reconnecting clients always resynchronize.
package realtime

import (
	"sync"
	"sync/atomic"

	v1 "github.com/vioira/viorka/protocol/v1"
)

type Change struct {
	AgentSessionChanged bool   `json:"-"`
	CertificateID       string `json:"certificate_id,omitempty"`
	RunID               string `json:"run_id,omitempty"`
	UpdateResult        bool   `json:"-"`
	NodeRenamed         bool   `json:"-"`
	DailyTraffic        bool   `json:"-"`
	QuotaMeterChanged   bool   `json:"-"`
	// TCPProbe is an immutable committed snapshot, internal to the process hub.
	TCPProbe *v1.TelemetryTCPProbeBatch `json:"-"`
	Revision uint64                     `json:"revision,omitempty"`
	TaskID   string                     `json:"task_id,omitempty"`
	EngineID string                     `json:"engine_id,omitempty"`
	Kind     string                     `json:"kind"`
	NodeID   string                     `json:"node_id,omitempty"`
	UserID   string                     `json:"-"`
}

type Hub struct {
	mu          sync.Mutex
	subs        map[*Subscription]struct{}
	nodeVersion atomic.Uint64
}

type Subscription struct {
	hub     *Hub
	Wake    chan struct{}
	filter  func(Change) bool
	pending map[Change]struct{}
	reset   bool
}

func New() *Hub { return &Hub{subs: make(map[*Subscription]struct{})} }

// Source lets adapters share the application hub without a global singleton.
type Source interface{ Events() *Hub }

// NodeVersion invalidates projections of node identity and presence.
func (h *Hub) NodeVersion() uint64 {
	if h == nil {
		return 0
	}
	return h.nodeVersion.Load()
}

func (h *Hub) Subscribe(filter func(Change) bool) *Subscription {
	s := &Subscription{hub: h, Wake: make(chan struct{}, 1), filter: filter, pending: make(map[Change]struct{})}
	h.mu.Lock()
	h.subs[s] = struct{}{}
	h.mu.Unlock()
	return s
}

func (h *Hub) Publish(c Change) {
	if h == nil {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if c.Kind == "node" || c.Kind == "nodes" {
		h.nodeVersion.Add(1)
	}
	for s := range h.subs {
		if !s.filter(c) {
			continue
		}
		if !s.reset {
			s.pending[c] = struct{}{}
			if len(s.pending) > 256 {
				clear(s.pending)
				s.reset = true
			}
		}
		select {
		case s.Wake <- struct{}{}:
		default:
		}
	}
}

func (s *Subscription) Drain() ([]Change, bool) {
	s.hub.mu.Lock()
	defer s.hub.mu.Unlock()
	changes := make([]Change, 0, len(s.pending))
	for c := range s.pending {
		changes = append(changes, c)
	}
	reset := s.reset
	clear(s.pending)
	s.reset = false
	return changes, reset
}

func (s *Subscription) Close() {
	s.hub.mu.Lock()
	delete(s.hub.subs, s)
	s.hub.mu.Unlock()
}
