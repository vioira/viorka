// Package realtime distributes bounded, ephemeral invalidations. Durable state
// remains in its owning repository; reconnecting clients always resynchronize.
package realtime

import (
	"hash/maphash"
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
	mu              sync.Mutex
	subs            map[*Subscription]struct{}
	nodeVersion     atomic.Uint64
	overviewVersion atomic.Uint64
	taskVersion     atomic.Uint64
	trafficVersion  atomic.Uint64
	metricSequence  uint64 // serialized by mu
	allMetrics      atomic.Uint64
	metricNodes     [256]atomic.Uint64
	allTCPHistory   atomic.Uint64
	tcpHistoryNodes [256]atomic.Uint64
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

// Projection versions fence browser snapshots against committed invalidations.
func (h *Hub) OverviewVersion() uint64 {
	if h == nil {
		return 0
	}
	return h.overviewVersion.Load()
}
func (h *Hub) TaskVersion() uint64 {
	if h == nil {
		return 0
	}
	return h.taskVersion.Load()
}
func (h *Hub) TrafficVersion() uint64 {
	if h == nil {
		return 0
	}
	return h.trafficVersion.Load()
}

// An unrelated node should not invalidate every detail view under sustained
// telemetry. Hash collisions simply trigger an extra refresh.
var metricVersionSeed = maphash.MakeSeed()

func (h *Hub) metricNodeVersion(node string) *atomic.Uint64 {
	return &h.metricNodes[maphash.String(metricVersionSeed, node)%uint64(len(h.metricNodes))]
}

func (h *Hub) tcpHistoryNodeVersion(node string) *atomic.Uint64 {
	return &h.tcpHistoryNodes[maphash.String(metricVersionSeed, node)%uint64(len(h.tcpHistoryNodes))]
}

// Ordinary live metrics do not change committed probe history. As with the
// live projection, collisions in this fixed-size table only force a refresh.
func (h *Hub) TCPHistoryVersion(node string) uint64 {
	if h == nil {
		return 0
	}
	return h.allTCPHistory.Load() + h.tcpHistoryNodeVersion(node).Load()
}

func (h *Hub) MetricsVersion(nodes ...string) uint64 {
	if h == nil {
		return 0
	}
	version := h.allMetrics.Load()
	for _, node := range nodes {
		version = max(version, h.metricNodeVersion(node).Load())
	}
	return version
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
	switch c.Kind {
	case "tasks":
		h.taskVersion.Add(1)
		h.overviewVersion.Add(1)
	case "access", "nodes", "node", "engines", "certificate.updated", "certificate.scan.completed", "certificate.alerts.updated", "notifications", "settings", "subscription.access", "agent.releases":
		h.overviewVersion.Add(1)
	}
	if c.DailyTraffic || c.Kind == "nodes" || c.Kind == "node" || c.Kind == "telemetry_settings" {
		h.trafficVersion.Add(1)
	}
	switch c.Kind {
	case "access", "settings":
		h.allTCPHistory.Add(1)
	case "tcp_history", "telemetry_settings", "nodes":
		if c.NodeID == "" {
			h.allTCPHistory.Add(1)
		} else {
			h.tcpHistoryNodeVersion(c.NodeID).Add(1)
		}
	}
	if c.Kind == "metrics" || c.Kind == "node" || c.Kind == "nodes" || c.Kind == "settings" || c.Kind == "telemetry_settings" || c.Kind == "telemetry_settings_result" || c.Kind == "access" || c.DailyTraffic {
		h.metricSequence++
		if c.NodeID == "" || c.Kind == "settings" || c.Kind == "access" {
			h.allMetrics.Store(h.metricSequence)
		} else {
			h.metricNodeVersion(c.NodeID).Store(h.metricSequence)
		}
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
