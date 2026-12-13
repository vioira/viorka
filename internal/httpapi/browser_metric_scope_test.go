package httpapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"

	"github.com/vioira/viorka/internal/monitoring"
	"github.com/vioira/viorka/internal/realtime"
	v1 "github.com/vioira/viorka/protocol/v1"
)

type countedDailyReads struct {
	monitoring.DailyTrafficRepository
	reads [][]string
}

func (d *countedDailyReads) CurrentDailyTraffic(ctx context.Context, ids []string, at time.Time) (map[string]*v1.TelemetryDailyTraffic, error) {
	d.reads = append(d.reads, slices.Sorted(slices.Values(ids)))
	return d.DailyTrafficRepository.CurrentDailyTraffic(ctx, ids, at)
}

func TestVisibleMetricScopeBatchesDirtyNodes(t *testing.T) {
	f := setup(t, "admin")
	ids := make([]string, 3)
	for i := range ids {
		ids[i], _ = f.enroll()
	}
	daily := &countedDailyReads{DailyTrafficRepository: f.store}
	ingress := monitoring.NewTelemetryIngress(nil)
	ingress.ConfigureDailyTraffic(daily)
	f.gate.ConfigureTelemetry(ingress)
	demand, err := f.gate.SubscribeTelemetry(nil)
	if err != nil {
		t.Fatal(err)
	}
	defer demand.Close(time.Now())
	m := browserMetrics{a: &api{Dependencies: Dependencies{Nodes: f.store, Gateway: f.gate}}, demand: demand}
	ctx := t.Context()
	if !m.set(ctx, "id="+ids[0]+"&id="+ids[2], 2, true) {
		t.Fatal("scope rejected")
	}
	var frame MetricSummaryFrame
	send := func(f browserFrame) bool { frame = f.Data.(MetricSummaryFrame); return true }
	if !m.send(ctx, send) || !frame.Reset || len(frame.Items) != 2 || len(daily.reads) != 1 || len(daily.reads[0]) != 2 {
		t.Fatal(frame, daily.reads)
	}
	if f.gate.TelemetryDemand(ids[1]).References != 0 {
		t.Fatal("invisible node acquired a lease")
	}
	m.change(realtime.Change{Kind: "metrics", NodeID: ids[1]})
	if m.due(time.Now().Add(time.Hour)) {
		t.Fatal("invisible change scheduled a read")
	}
	m.change(realtime.Change{Kind: "metrics", NodeID: ids[0]})
	m.change(realtime.Change{Kind: "history", NodeID: ids[0], DailyTraffic: true})
	if !m.send(ctx, send) || frame.Reset || len(frame.Items) != 1 || len(daily.reads) != 2 || !slices.Equal(daily.reads[1], ids[:1]) {
		t.Fatal(frame, daily.reads)
	}
	if err := f.store.DeleteNode(ctx, "user", ids[2]); err != nil {
		t.Fatal(err)
	}
	m.change(realtime.Change{Kind: "nodes", NodeID: ids[2]})
	if !m.send(ctx, send) || !slices.Equal(frame.RemovedIDs, ids[2:]) || len(frame.Items) != 0 || len(daily.reads) != 2 || f.gate.TelemetryDemand(ids[2]).References != 0 {
		t.Fatal(frame, daily.reads)
	}
	if !m.set(ctx, "id="+ids[1], 1, true) || f.gate.TelemetryDemand(ids[1]).References != 0 {
		t.Fatal("stale generation changed demand")
	}
}

func TestVisibleMetricScopeValidation(t *testing.T) {
	for _, query := range []string{"id=", "id=a&id=a", "id=a&node=b", "id=a&through=z", "id=a&view=live"} {
		if _, err := parseMetricScope(httptest.NewRequest("GET", "/?"+query, nil)); err == nil {
			t.Fatalf("accepted %s", query)
		}
	}
	q, err := parseMetricScope(httptest.NewRequest("GET", "/?id=c&id=a", nil))
	if err != nil || !q.contains("a") || !q.contains("c") || q.contains("b") {
		t.Fatal(q, err)
	}
}

func TestSharedMetricSummariesReuseSameNodeSet(t *testing.T) {
	f := setup(t, "admin")
	first, _ := f.enroll()
	second, _ := f.enroll()
	daily := &countedDailyReads{DailyTrafficRepository: f.store}
	ingress := monitoring.NewTelemetryIngress(nil)
	ingress.ConfigureDailyTraffic(daily)
	f.gate.ConfigureTelemetry(ingress)
	a := &api{Dependencies: Dependencies{Nodes: f.store, Gateway: f.gate, Events: f.store.Events()}}
	for _, ids := range [][]string{{first, second}, {second, first}} {
		if _, err := a.sharedMetricSummaries(t.Context(), ids); err != nil {
			t.Fatal(err)
		}
	}
	if len(daily.reads) != 1 {
		t.Fatalf("read same scope %d times", len(daily.reads))
	}
	a.Events.Publish(realtime.Change{Kind: "metrics", NodeID: first})
	if _, err := a.sharedMetricSummaries(t.Context(), []string{first, second}); err != nil || len(daily.reads) != 2 {
		t.Fatal("stale scope", err)
	}
}

func TestRESTAndSocketShareVisibleMetricReads(t *testing.T) {
	f := setup(t, "admin")
	node, _ := f.enroll()
	daily := &countedDailyReads{DailyTrafficRepository: f.store}
	ingress := monitoring.NewTelemetryIngress(nil)
	ingress.ConfigureDailyTraffic(daily)
	f.gate.ConfigureTelemetry(ingress)
	a := &api{Dependencies: Dependencies{Nodes: f.store, Gateway: f.gate, Auth: f.users, Events: f.store.Events()}}
	mux := http.NewServeMux()
	registerRoutes(a, mux, newOpenAPI())
	get := func(path string, authenticated bool) *http.Response {
		t.Helper()
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, path, nil)
		if authenticated {
			req.AddCookie(f.cookie)
		}
		mux.ServeHTTP(rec, req)
		return rec.Result()
	}
	demand, err := f.gate.SubscribeTelemetry(nil)
	if err != nil {
		t.Fatal(err)
	}
	defer demand.Close(time.Now())
	m := browserMetrics{a: a, demand: demand}
	ctx := t.Context()
	list := decodeResponse[NodesResponse](t, get("/api/v1/nodes", true), 200)
	if len(list.Items) != 1 || list.Items[0].Metrics != nil {
		t.Fatal("unavailable REST metrics", list)
	}
	var summary MetricSummaryFrame
	if !m.set(ctx, "id="+node, 1, true) || !m.send(ctx, func(f browserFrame) bool {
		summary = f.Data.(MetricSummaryFrame)
		return true
	}) {
		t.Fatal("summary subscription")
	}
	if item, ok := summary.Items[node]; !ok || item.TCPProbes != nil || item.CPU != nil || len(daily.reads) != 1 {
		t.Fatal("list baseline was not shared", summary, daily.reads)
	}
	path := "/api/v1/nodes/" + node + "/metrics"
	expectStatus(t, get(path, true), 200)
	expectStatus(t, get(path, false), 401)
	if !m.set(ctx, "node="+node+"&view=history", 2, true) || !m.send(ctx, func(f browserFrame) bool {
		return f.Data.(MetricFrame).Items[node].Telemetry == nil
	}) || len(daily.reads) != 2 {
		t.Fatal("detail baseline was not shared", daily.reads)
	}
	a.Events.Publish(realtime.Change{Kind: "access", UserID: f.session.User.ID})
	expectStatus(t, get(path, true), 200)
	if len(daily.reads) != 3 {
		t.Fatal("stale detail after access change", daily.reads)
	}
	if err := f.store.DeleteNode(ctx, f.session.User.ID, node); err != nil {
		t.Fatal(err)
	}
	expectStatus(t, get(path, true), 404)
	if len(daily.reads) != 3 {
		t.Fatal("read metrics before checking membership", daily.reads)
	}
}
