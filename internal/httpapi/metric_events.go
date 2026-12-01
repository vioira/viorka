package httpapi

import (
	"context"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"time"

	"github.com/vioira/viorka/internal/auth"
	"github.com/vioira/viorka/internal/inventory"
	"github.com/vioira/viorka/internal/monitoring"
	"github.com/vioira/viorka/internal/realtime"
)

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

func (a *api) registerMetricEvents(routes routeRegistry) {
	routes.handle("GET /api/v1/metrics/events", "metricEvents", "viewer", 200, nil, MetricFrame{}, a.user("viewer", a.metricEvents))
}

func (a *api) metricEvents(w http.ResponseWriter, r *http.Request, session auth.Session) {
	q, err := parseMetricScope(r)
	if err != nil {
		problem(w, err)
		return
	}
	done, ok := a.startStream(w, r)
	if !ok {
		return
	}
	defer done()
	// Subscribe before reading the snapshot. Changes during the read stay queued.
	sub := a.Events.Subscribe(func(c realtime.Change) bool {
		return (c.Kind == "access" && (c.UserID == "" || c.UserID == session.User.ID)) || c.Kind == "settings" || ((c.Kind == "metrics" || c.Kind == "node" || c.Kind == "nodes" || c.DailyTraffic) && (c.NodeID == "" || q.contains(c.NodeID)))
	})
	defer sub.Close()
	nodes, err := a.metricNodes(r.Context(), q)
	if err != nil {
		problem(w, err)
		return
	}
	cursors := map[string]monitoring.Cursor{}
	previous := map[string]monitoring.LiveSnapshot{}
	var trends *monitoring.MetricTrendWindows
	states := map[string]string{}
	for _, node := range nodes {
		states[node.ID] = node.State
	}
	send := func(ids map[string]bool, reset bool, removed []string) bool {
		frame := MetricFrame{Reset: reset, Items: map[string]monitoring.LiveSnapshot{}, RemovedIDs: removed}
		summary := MetricSummaryFrame{Reset: reset, Items: map[string]monitoring.MetricSummary{}, RemovedIDs: removed}
		var selected []string
		var snapshots map[string]monitoring.LiveSnapshot
		if q.node == "" {
			var err error
			snapshots, err = a.Gateway.ReadMetricSummaries(r.Context(), slices.Collect(maps.Keys(ids)))
			if err != nil {
				return false
			}
			selected, err = a.listProbeSelection(r.Context())
			if err != nil {
				return false
			}
		}
		for id := range ids {
			after := cursors[id]
			if reset {
				after = monitoring.Cursor{}
			}
			value := snapshots[id]
			if q.node != "" {
				var err error
				value, err = a.Gateway.ReadMetrics(id, after, false)
				if err != nil {
					return false
				}
			}
			value.ManagementOnline = states[id] == "online"
			if states[id] != "online" && value.Telemetry == nil {
				value.Stale = true
			}
			cursors[id] = monitoring.Cursor{Sequence: value.Sequence, Generation: value.Generation}
			if q.node == "" {
				summary.Items[id] = listMetricSummary(value.Snapshot, selected)
			} else {
				if q.view == "live" {
					var err error
					value, err = a.metricTrends(r.Context(), id, value, &trends, reset)
					if err != nil {
						return false
					}
				}
				if q.view != "" {
					value = projectMetricView(value, q.view)
					frame.Items[id] = metricDelta(value, previous[id])
					cached := value
					cached.MetricTrends = nil
					if cached.Telemetry != nil {
						t := *cached.Telemetry
						t.Points = nil
						cached.Telemetry = &t
					}
					previous[id] = cached
				} else {
					frame.Items[id] = value
				}
			}
		}
		if q.node == "" {
			return streamJSON(w, "metrics", summary)
		}
		return streamJSON(w, "metrics", frame)
	}
	ids := map[string]bool{}
	for id := range states {
		ids[id] = true
	}
	if !a.streamAccess(r) {
		return
	}
	scopeIDs := func() []string {
		out := make([]string, 0, len(states))
		for id := range states {
			out = append(out, id)
		}
		return out
	}
	demand, err := a.Gateway.SubscribeTelemetry(scopeIDs())
	if err != nil {
		problem(w, err)
		return
	}
	defer func() { demand.Close(time.Now()) }()
	if !send(ids, true, []string{}) {
		return
	}
	// Drain invalidations promptly while a non-sliding window collects node IDs.
	// A nil timer channel keeps idle streams asleep; access changes bypass batching.
	interval := 100 * time.Millisecond
	if q.node == "" || q.view != "" {
		interval = 5 * time.Second
	}
	if q.view == "live" {
		interval = 2 * time.Second
	}
	var batch *time.Timer
	var batchReady <-chan time.Time
	defer func() {
		if batch != nil {
			batch.Stop()
		}
	}()
	pending := map[string]bool{} // true means node metadata must also be re-read
	pendingReset := false
	heartbeat := time.NewTicker(15 * time.Second)
	defer heartbeat.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-a.Shutdown.Done():
			return
		case <-heartbeat.C:
			if !a.streamAccess(r) {
				streamJSON(w, "closed", struct{}{})
				return
			}
			if !streamFrame(w, ": heartbeat\n\n") {
				return
			}
		case <-sub.Wake:
			changes, reset := sub.Drain()
			pendingReset = pendingReset || reset
			checkAccess := reset
			for _, c := range changes {
				switch c.Kind {
				case "access", "settings":
					checkAccess = true
					if c.Kind == "settings" && q.node == "" {
						pendingReset = true
					}
				case "nodes":
					pendingReset = true
				case "node", "metrics", "history":
					if _, ok := states[c.NodeID]; ok {
						pending[c.NodeID] = pending[c.NodeID] || c.Kind == "node"
					} else if c.Kind == "node" {
						pendingReset = true
					}
				}
			}
			if checkAccess && !a.streamAccess(r) {
				streamJSON(w, "closed", struct{}{})
				return
			}
			if batchReady == nil && (len(pending) > 0 || pendingReset) {
				batch = time.NewTimer(interval)
				batchReady = batch.C
			}
		case <-batchReady:
			batchReady = nil
			if !a.streamAccess(r) {
				streamJSON(w, "closed", struct{}{})
				return
			}
			reset := pendingReset
			pendingReset = false
			ids := map[string]bool{}
			removed := []string{}
			var metadata []string
			for id, readNode := range pending {
				ids[id] = true
				if readNode && !reset {
					metadata = append(metadata, id)
				}
			}
			if len(metadata) > 0 {
				members, err := a.metricNodes(r.Context(), metricScope{ids: metadata})
				if err != nil {
					return
				}
				reset = len(members) != len(metadata)
				for _, n := range members {
					states[n.ID] = n.State
				}
			}
			clear(pending)
			if reset {
				nodes, err := a.metricNodes(r.Context(), q)
				if err == auth.ErrNotFound {
					streamJSON(w, "metrics", MetricFrame{Reset: true, Items: map[string]monitoring.LiveSnapshot{}, RemovedIDs: []string{q.node}})
					return
				}
				if err != nil {
					return
				}
				next := map[string]string{}
				for _, node := range nodes {
					next[node.ID] = node.State
					ids[node.ID] = true
				}
				for id := range states {
					if _, ok := next[id]; !ok {
						removed = append(removed, id)
						delete(ids, id)
						delete(cursors, id)
					}
				}
				states = next
			}
			if err := demand.Update(scopeIDs(), time.Now()); err != nil {
				streamJSON(w, "closed", struct{}{})
				return
			}
			if len(ids) > 0 || reset {
				if !send(ids, reset, removed) {
					return
				}
			}
		}
	}
}

type metricScope struct {
	node, through, view string
	ids                 []string // sorted, distinct list visible in the browser
}

func (q metricScope) contains(id string) bool {
	if q.node != "" {
		return id == q.node
	}
	if len(q.ids) > 0 {
		_, found := slices.BinarySearch(q.ids, id)
		return found
	}
	return q.through != "" && id <= q.through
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
	if len(q) != 1 && !(len(q) == 2 && q.Get("node") != "" && q.Get("view") != "") {
		return metricScope{}, auth.ErrInvalid
	}
	for key, values := range q {
		if (key != "node" && key != "through" && key != "view") || len(values) != 1 || len(values[0]) == 0 || len(values[0]) > 128 {
			return metricScope{}, auth.ErrInvalid
		}
	}
	view := q.Get("view")
	if view != "" && (q.Get("node") == "" || (view != "overview" && view != "live" && view != "history" && view != "settings")) {
		return metricScope{}, auth.ErrInvalid
	}
	return metricScope{node: q.Get("node"), through: q.Get("through"), view: view}, nil
}
func (a *api) metricNodes(ctx context.Context, q metricScope) ([]inventory.NodeState, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	ids := q.ids
	if q.node != "" {
		ids = []string{q.node}
	}
	nodes, err := a.Nodes.MetricNodeStates(ctx, q.through, ids)
	if err == nil && q.node != "" && len(nodes) == 0 {
		return nil, auth.ErrNotFound
	}
	return nodes, err
}
