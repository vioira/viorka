package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"sync/atomic"
	"time"

	"github.com/vioira/viorka/internal/auth"
	"github.com/vioira/viorka/internal/inventory"
	"github.com/vioira/viorka/internal/monitoring"
	"github.com/vioira/viorka/internal/realtime"
	v1 "github.com/vioira/viorka/protocol/v1"
)

type metricSnapshotKey struct {
	node    string
	cursor  monitoring.Cursor
	summary bool
}

func metricExpiry(value monitoring.LiveSnapshot) time.Time {
	if value.Telemetry == nil {
		return time.Time{}
	}
	return value.Telemetry.CacheExpiry(value.TelemetryControl != nil && value.TelemetryControl.Mode == "realtime")
}

// Share each cursor read before applying per-connection views and deltas.
// The desired targets may have changed since the last Agent ACK.
func (a *api) sharedMetricDetail(ctx context.Context, node string, cursor monitoring.Cursor, summary bool) (monitoring.LiveSnapshot, error) {
	key := metricSnapshotKey{node: node, cursor: cursor, summary: summary}
	value, err := a.metricDetails.read(ctx, key, a.Events.MetricsVersion(node), time.Now(), func() (monitoring.LiveSnapshot, time.Time, error) {
		value, err := a.Gateway.ReadMetrics(node, cursor, summary)
		if err != nil {
			return value, time.Time{}, err
		}
		if t := value.Telemetry; t != nil && (t.TCPProbes != nil || t.Full != nil && t.Full.TcpProbes != nil) {
			queryCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
			defer cancel()
			config, err := a.currentProbeSettings(queryCtx, node)
			if err != nil {
				return monitoring.LiveSnapshot{}, time.Time{}, err
			}
			targets := configuredTCPProbeTargets(config)
			filtered := *t
			filtered.TCPProbes = currentTCPProbeSummary(t.TCPProbes, config, targets)
			if t.Full != nil {
				full := *t.Full
				full.TcpProbes = currentTCPProbes(full.TcpProbes, targets)
				filtered.Full = &full
			}
			value.Telemetry = &filtered
		}
		return value, metricExpiry(value), nil
	})
	// Connecting or disconnecting a viewer changes demand independently of
	// samples. Never publish this reader's value into the shared snapshot.
	if value.TelemetryControl != nil {
		control := *value.TelemetryControl
		control.References = a.Gateway.TelemetryDemand(node).References
		value.TelemetryControl = &control
	}
	return value, err
}

func (a *api) sharedMetricSummaries(ctx context.Context, ids []string) (map[string]monitoring.MetricSummary, error) {
	slices.Sort(ids)
	// JSON preserves ID boundaries even for arbitrary client-provided IDs.
	key, err := json.Marshal(ids)
	if err != nil {
		return nil, err
	}
	return a.metricSummaries.read(ctx, string(key), a.Events.MetricsVersion(ids...), time.Now(), func() (map[string]monitoring.MetricSummary, time.Time, error) {
		values, err := a.Gateway.ReadMetricSummaries(ctx, ids)
		if err != nil {
			return nil, time.Time{}, err
		}
		var probes, selected []string
		for id, value := range values {
			if t := value.Telemetry; t != nil && t.TCPProbes != nil {
				probes = append(probes, id)
			}
		}
		var configs map[string]*v1.TelemetryTCPProbeSettings
		if len(probes) > 0 {
			queryCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
			defer cancel()
			selected, err = a.listProbeSelection(queryCtx)
			if err != nil {
				return nil, time.Time{}, err
			}
			configs, err = a.Nodes.ProbeSettingsForNodes(queryCtx, probes)
			if err != nil {
				return nil, time.Time{}, err
			}
		}
		items := make(map[string]monitoring.MetricSummary, len(values))
		var expiry time.Time
		for id, value := range values {
			if value.Telemetry == nil {
				continue
			}
			items[id] = listMetricSummary(value.Snapshot, configs[id], selected)
			if at := metricExpiry(value); !at.IsZero() && (expiry.IsZero() || at.Before(expiry)) {
				expiry = at
			}
		}
		return items, expiry, nil
	})
}

type browserMetrics struct {
	// Publish immutable scopes to the Hub before reading each baseline.
	interest          atomic.Pointer[metricScope]
	trends            *monitoring.MetricTrendWindows
	a                 *api
	demand            *monitoring.DemandSubscription
	scope             string
	generation        uint64
	q                 metricScope
	cursor            monitoring.Cursor
	previous          monitoring.LiveSnapshot
	states            map[string]string
	changed           map[string]bool
	reset, membership bool
	next              time.Time
}

func (m *browserMetrics) clear() {
	m.interest.Store(nil)
	m.trends = nil
	m.states = nil
	m.changed = nil
	m.previous = monitoring.LiveSnapshot{}
	m.cursor = monitoring.Cursor{}
}

func (m *browserMetrics) refreshMembers(ctx context.Context) ([]string, error) {
	nodes, err := m.a.metricNodes(ctx, m.q)
	if err != nil {
		return nil, err
	}
	next := make(map[string]string, len(nodes))
	for _, n := range nodes {
		next[n.ID] = n.State
		if state, exists := m.states[n.ID]; !exists || state != n.State {
			m.changed[n.ID] = true
		}
	}
	// Viewing diagnostics must not itself change the Agent's reporting mode.
	requested := slices.Collect(maps.Keys(next))
	if m.q.view == "health" {
		requested = nil
	}
	if err := m.demand.Update(requested, time.Now()); err != nil {
		return nil, err
	}
	var removed = []string{}
	for id := range m.states {
		if _, ok := next[id]; !ok {
			removed = append(removed, id)
			delete(m.changed, id)
		}
	}
	m.states = next
	m.membership = false
	return removed, nil
}

func (m *browserMetrics) set(ctx context.Context, scope string, generation uint64, enabled bool) bool {
	if generation < m.generation {
		return true
	}
	if generation == m.generation && scope == m.scope && enabled && m.states != nil {
		return true
	}
	m.generation = generation
	m.scope = scope
	if scope == "" || !enabled {
		m.clear()
		return m.demand.Update(nil, time.Now()) == nil
	}
	q, err := parseMetricScope(&http.Request{URL: &url.URL{RawQuery: scope}})
	// Changing detail projections may keep the same sampling cursor.
	if m.q.node != q.node || q.node == "" {
		m.cursor = monitoring.Cursor{}
	}
	m.q = q
	m.states = nil
	m.changed = make(map[string]bool)
	m.previous = monitoring.LiveSnapshot{}
	m.trends = nil
	if err == nil {
		m.interest.Store(&q)
		_, err = m.refreshMembers(ctx)
	}
	if err != nil {
		m.scope = ""
		m.clear()
		m.demand.Update(nil, time.Now())
		return false
	}
	m.reset = true
	m.next = time.Time{}
	return true
}

func (m *browserMetrics) change(c realtime.Change) {
	if m.scope == "" || m.states == nil {
		return
	}
	if c.Kind == "settings" && m.q.node == "" || c.Kind == "nodes" && c.NodeID == "" {
		m.reset = true
		m.membership = true
		return
	}
	if !m.q.contains(c.NodeID) {
		return
	}
	switch {
	case c.Kind == "node" || c.Kind == "nodes":
		m.membership = true
	case c.Kind == "metrics", c.Kind == "telemetry_settings", c.DailyTraffic, c.Kind == "agent_health" && m.q.view == "health":
	default:
		return
	}
	if _, ok := m.states[c.NodeID]; ok {
		m.changed[c.NodeID] = true
	}
}

func (m *browserMetrics) due(now time.Time) bool {
	return m.scope != "" && (m.reset || m.membership || len(m.changed) > 0) && !now.Before(m.next)
}

func (m *browserMetrics) send(ctx context.Context, send func(browserFrame) bool) bool {
	removed := []string{}
	if m.membership {
		var err error
		removed, err = m.refreshMembers(ctx)
		if errors.Is(err, auth.ErrNotFound) {
			id := m.q.node
			m.scope = ""
			m.clear()
			m.demand.Update(nil, time.Now())
			return send(browserFrame{Type: "event", Event: "metrics", Generation: m.generation, Data: MetricFrame{Reset: true, Items: map[string]monitoring.LiveSnapshot{}, RemovedIDs: []string{id}}})
		}
		if err != nil {
			return false
		}
	}
	var data any
	if m.q.node == "" {
		ids := slices.Collect(maps.Keys(m.changed))
		if m.reset {
			ids = slices.Collect(maps.Keys(m.states))
		}
		if !m.reset && len(ids) == 0 && len(removed) == 0 {
			return true
		}
		items := make(map[string]monitoring.MetricSummary, len(ids))
		if len(ids) > 0 {
			var err error
			items, err = m.a.sharedMetricSummaries(ctx, ids)
			if err != nil {
				return false
			}
			// REST omits metrics when unavailable. A socket must explicitly
			// clear the old summary without inventing observations.
			if len(items) != len(ids) {
				items = maps.Clone(items)
				for _, id := range ids {
					if _, ok := items[id]; !ok {
						items[id] = monitoring.MetricSummary{}
					}
				}
			}
		}
		data = MetricSummaryFrame{Reset: m.reset, Items: items, RemovedIDs: removed}
	} else {
		id := m.q.node
		after := m.cursor
		if m.reset {
			after = monitoring.Cursor{}
		}
		value, err := m.a.sharedMetricDetail(ctx, id, after, false)
		if err != nil {
			return false
		}
		value.ManagementOnline = m.states[id] == "online"
		if !value.ManagementOnline && value.Telemetry == nil {
			value.Stale = true
		}
		m.cursor = monitoring.Cursor{Sequence: value.Sequence, Generation: value.Generation}
		if m.q.view == "live" {
			value, err = m.a.metricTrends(ctx, id, value, &m.trends, m.reset)
			if err != nil {
				return false
			}
		}
		if m.q.view == "health" {
			health := m.a.Gateway.AgentHealth(id)
			value.AgentHealth = &health
		}
		value = projectMetricView(value, m.q.view)
		data = MetricFrame{Reset: m.reset, Items: map[string]monitoring.LiveSnapshot{id: metricDelta(value, m.previous)}, RemovedIDs: removed}
		m.previous = value
		m.previous.MetricTrends = nil
		if value.Telemetry != nil {
			t := *value.Telemetry
			t.Points = nil
			m.previous.Telemetry = &t
		}
	}
	if !send(browserFrame{Type: "event", Event: "metrics", Generation: m.generation, Data: data}) {
		return false
	}
	m.reset = false
	clear(m.changed)
	interval := 5 * time.Second
	if m.q.view == "live" {
		interval = 2 * time.Second
	}
	m.next = time.Now().Add(interval)
	return true
}

type MetricFrame struct {
	Reset      bool                               `json:"reset"`
	Items      map[string]monitoring.LiveSnapshot `json:"items"`
	RemovedIDs []string                           `json:"removed_ids"`
}

type MetricSummaryFrame struct {
	Reset      bool                                `json:"reset"`
	Items      map[string]monitoring.MetricSummary `json:"items"`
	RemovedIDs []string                            `json:"removed_ids"`
}

type metricScope struct {
	node, view string
	ids        []string // sorted, distinct list visible in the browser
}

func (q metricScope) contains(id string) bool {
	if q.node != "" {
		return id == q.node
	}
	_, found := slices.BinarySearch(q.ids, id)
	return found
}

func parseMetricScope(r *http.Request) (metricScope, error) {
	q, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		return metricScope{}, auth.ErrInvalid
	}
	if ids, ok := q["id"]; ok {
		if len(q) != 1 || len(ids) > monitoring.MaxNodes {
			return metricScope{}, auth.ErrInvalid
		}
		slices.Sort(ids)
		for i, id := range ids {
			if id == "" || len(id) > 128 || (i > 0 && id == ids[i-1]) {
				return metricScope{}, auth.ErrInvalid
			}
		}
		return metricScope{ids: ids}, nil
	}
	if len(q) != 2 || len(q["node"]) != 1 || len(q["view"]) != 1 {
		return metricScope{}, auth.ErrInvalid
	}
	node, view := q.Get("node"), q.Get("view")
	if node == "" || len(node) > 128 || (view != "overview" && view != "live" && view != "history" && view != "settings" && view != "health") {
		return metricScope{}, auth.ErrInvalid
	}
	return metricScope{node: node, view: view}, nil
}
func (a *api) metricNodes(ctx context.Context, q metricScope) ([]inventory.NodeState, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	ids := q.ids
	if q.node != "" {
		ids = []string{q.node}
	}
	nodes, err := a.Nodes.MetricNodeStates(ctx, ids)
	if err == nil && q.node != "" && len(nodes) == 0 {
		return nil, auth.ErrNotFound
	}
	return nodes, err
}
