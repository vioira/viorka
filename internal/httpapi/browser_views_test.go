package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/vioira/viorka/internal/realtime"
	"github.com/vioira/viorka/internal/scheduler"
)

func TestBrowserTaskPageRollingWindow(t *testing.T) {
	f := setup(t, "admin")
	node, _ := f.enroll()
	task, err := f.store.CreateTask(t.Context(), f.session.User.ID, node, "first")
	if err != nil {
		t.Fatal(err)
	}
	created, err := time.Parse(time.RFC3339Nano, task.CreatedAt)
	if err != nil {
		t.Fatal(err)
	}
	a := &api{Dependencies: Dependencies{Auth: f.users, Tasks: scheduler.New(f.store), Origin: f.server.URL}}
	commands := map[string]browserCommand{}
	a.registerTaskCenter(routeRegistry{mux: http.NewServeMux(), doc: newOpenAPI(), commands: commands})
	r := httptest.NewRequest(http.MethodGet, f.server.URL+"/api/v1/ws", nil)
	r.AddCookie(f.cookie)
	views := browserViews{}
	// Even an empty second page must refresh when the total changes.
	views.set(map[string]browserView{"task_page": {Range: "1h", Generation: 1, PageIndex: new(2), PageSize: new(1)}})
	var totals []int
	send := func(frame browserFrame) bool {
		var page TaskPageResponse
		if frame.Event != "task_page" || json.Unmarshal(frame.Data.(json.RawMessage), &page) != nil || len(page.Items) != 0 {
			t.Fatalf("unexpected task page: %+v", frame)
		}
		totals = append(totals, page.Total)
		return true
	}
	read := func(now time.Time, initialOnly bool) {
		t.Helper()
		if !views.send(a, r, f.session.CSRF, commands, send, now, initialOnly) {
			t.Fatal("view send failed")
		}
	}
	read(created.Add(30*time.Minute), false)
	views.change(realtime.Change{Kind: "tasks"})
	read(created.Add(45*time.Minute), false)
	end := created.Add(time.Hour)
	if len(totals) != 1 || totals[0] != 1 || views.due(end) || !views.due(end.Add(time.Nanosecond)) {
		t.Fatalf("incorrect inclusive window or unchanged frame: %+v, totals %v", views["task_page"], totals)
	}
	read(end.Add(time.Second), true)
	if len(totals) != 1 {
		t.Fatal("disabled updates should not refresh the window")
	}
	read(end.Add(time.Second), false)
	if len(totals) != 2 || totals[1] != 0 || views.due(end.Add(time.Hour)) {
		t.Fatalf("expired task was retained or another read scheduled: %v", totals)
	}
	views.set(map[string]browserView{"task_page": {Since: task.CreatedAt, Until: task.CreatedAt, Generation: 2, PageIndex: new(2), PageSize: new(1)}})
	read(end.Add(time.Hour), false)
	if len(totals) != 3 || totals[2] != 1 || views.due(end.Add(2*time.Hour)) {
		t.Fatalf("absolute timestamps should stay fixed: %v", totals)
	}
}

func TestBrowserTaskPageAndScopedChanges(t *testing.T) {
	f := setup(t, "admin")
	node, _ := f.enroll()
	c := browserTestSocket(t, f)
	views := map[string]browserView{"task_page": {State: "all", Generation: 1}}
	browserSend(t, c, browserMessage{Type: "subscribe", Enabled: true, Views: views})
	page := browserReceive(t, c, "task_page", "")
	if page.Generation != 1 || len(page.Data.(map[string]any)["items"].([]any)) != 0 {
		t.Fatal(page)
	}
	task, err := f.store.CreateTask(context.Background(), f.session.User.ID, node, "first")
	if err != nil {
		t.Fatal(err)
	}
	page = browserReceive(t, c, "task_page", "")
	rows := page.Data.(map[string]any)["items"].([]any)
	if len(rows) != 1 || rows[0].(map[string]any)["id"] != task.ID {
		t.Fatal(page)
	}
	views["task_page"] = browserView{State: "failed", Generation: 2}
	browserSend(t, c, browserMessage{Type: "subscribe", Views: views})
	page = browserReceive(t, c, "task_page", "")
	if page.Generation != 2 || len(page.Data.(map[string]any)["items"].([]any)) != 0 {
		t.Fatal(page)
	}
	views["task_page"] = browserView{PageIndex: new(2), PageSize: new(1), Range: "1h", Generation: 3}
	browserSend(t, c, browserMessage{Type: "subscribe", Views: views})
	page = browserReceive(t, c, "task_page", "")
	data := page.Data.(map[string]any)
	if page.Generation != 3 || data["total"] != float64(1) || len(data["items"].([]any)) != 0 {
		t.Fatal(page)
	}
	for i, invalid := range []browserView{
		{State: "all", Query: strings.Repeat("节", 43)},
		{State: "all", PageIndex: new(0)},
		{State: "all", Node: "bad node"},
		{Range: "2h"},
		{Range: "1h", Since: task.CreatedAt},
		{Range: "7d", Until: task.CreatedAt},
	} {
		invalid.Generation = uint64(i + 4)
		views["task_page"] = invalid
		browserSend(t, c, browserMessage{Type: "subscribe", Views: views})
		failed := browserReceive(t, c, "task_page_error", "")
		if failed.Generation != invalid.Generation || failed.Status != 400 {
			t.Fatal(failed)
		}
	}
	views = map[string]browserView{"task_summary": {Generation: 3}}
	browserSend(t, c, browserMessage{Type: "subscribe", Views: views})
	stats := browserReceive(t, c, "task_summary", "")
	if stats.Data.(map[string]any)["active"] != float64(1) {
		t.Fatal(stats)
	}
	scope := []browserChangeSubscription{{Kind: "tasks", TaskID: task.ID}}
	if !validBrowserChanges(scope) || matchesBrowserChange(scope, realtime.Change{Kind: "tasks", TaskID: "other"}) || !matchesBrowserChange(scope, realtime.Change{Kind: "tasks", TaskID: task.ID}) {
		t.Fatal(scope)
	}
}

func TestBrowserHistoryViewClockAndDeltas(t *testing.T) {
	views := browserViews{}
	if !views.set(map[string]browserView{"minute_history": {Generation: 1, Node: "a", Range: "10m"}, "metric_trends": {Generation: 2, Node: "a", Range: "1h"}}) {
		t.Fatal("valid views")
	}
	now := time.Now()
	for _, v := range views {
		v.dirty = false
	}
	views.change(realtime.Change{Kind: "history", NodeID: "b"})
	views.change(realtime.Change{Kind: "history", NodeID: "a", DailyTraffic: true})
	if views.due(now) {
		t.Fatal("unrelated history invalidated views")
	}
	views.change(realtime.Change{Kind: "history", NodeID: "a"})
	minutes, trends := views["minute_history"], views["metric_trends"]
	minutes.next = now.Add(time.Minute)
	trends.next = now.Add(30 * time.Second)
	if views.due(now.Add(29*time.Second)) || !trends.due(now.Add(30*time.Second)) || minutes.due(now.Add(59*time.Second)) || !minutes.due(now.Add(time.Minute)) {
		t.Fatal("wrong cadence")
	}
	first := HistoryResponse{PeriodSeconds: 60, Points: []HistoryPoint{{Start: 60, LastSample: 1}, {Start: 120, LastSample: 2}}}
	if d := minutes.minuteDelta(first); !d.Reset || len(d.Points) != 2 {
		t.Fatal(d)
	}
	if d := minutes.minuteDelta(first); d.Reset || len(d.Points)+len(d.Removed) != 0 {
		t.Fatal(d)
	}
	next := HistoryResponse{PeriodSeconds: 60, Points: []HistoryPoint{{Start: 120, LastSample: 3}, {Start: 180, LastSample: 4}}}
	d := minutes.minuteDelta(next)
	if d.Reset || len(d.Points) != 2 || d.Points[0].LastSample != 3 || len(d.Removed) != 1 || d.Removed[0] != 60 {
		t.Fatal(d)
	}
	views.reset()
	if !views["minute_history"].minuteDelta(next).Reset {
		t.Fatal("missing resync snapshot")
	}
	views.set(nil)
	if len(views) != 0 {
		t.Fatal("views still subscribed")
	}
}

func TestBrowserConfigurationAndRecoveryRequireOperator(t *testing.T) {
	f := setup(t, "viewer")
	c := browserTestSocket(t, f)
	for _, method := range []string{"getEngineConfiguration", "listSubscriptionRecoveries", "getSubscriptionRecovery"} {
		browserSend(t, c, browserMessage{Type: "request", Method: method, ID: "check", Params: browserParams{ID: "engine", Task: "task"}})
		if frame := browserReceive(t, c, "", "check"); frame.Status != 403 {
			t.Fatal(frame)
		}
	}
}
