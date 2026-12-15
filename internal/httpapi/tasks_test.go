package httpapi

import (
	"context"
	"reflect"
	"strings"
	"testing"

	"github.com/vioira/viorka/internal/scheduler"
)

func TestTaskNodeOptions(t *testing.T) {
	f := setup(t, "viewer")
	const path = "/api/v1/node-options"
	expectStatus(t, f.request("GET", path, nil, false), 401)
	for _, query := range []string{"q=one&q=two", "q=%00", "q=%FF", "q=" + strings.Repeat("a", 257), "metrics=false", "pageSize=21", "pageIndex=0"} {
		expectStatus(t, f.request("GET", path+"?"+query, nil, true), 400)
	}
	e, err := f.agents.CreateEnrollment(t.Context(), f.session.User.ID, "Browser node", "vps")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.agents.CreateEnrollment(t.Context(), f.session.User.ID, "Other", "nat"); err != nil {
		t.Fatal(err)
	}
	want := map[string]any{"items": []any{map[string]any{"id": e.ID, "name": "Browser node"}}, "total": float64(1)}
	page := decodeResponse[map[string]any](t, f.request("GET", path+"?q=browser&pageSize=1", nil, true), 200)
	if !reflect.DeepEqual(page, want) {
		t.Fatalf("unexpected fields or page: %+v", page)
	}
	c := browserTestSocket(t, f)
	for _, tc := range []struct {
		query  string
		status int
	}{{"browser", 200}, {e.ID, 200}, {"\n", 400}} {
		browserSend(t, c, browserMessage{Type: "request", ID: "options", Method: "listNodeOptions", Params: browserParams{Query: map[string]string{"q": tc.query, "pageSize": "1"}}})
		frame := browserReceive(t, c, "", "options")
		if frame.Status != tc.status || (tc.status == 200 && !reflect.DeepEqual(frame.Data, want)) {
			t.Fatalf("WS query %q: %+v", tc.query, frame)
		}
	}
}

func TestTaskCenterAPI(t *testing.T) {
	f := setup(t, "admin")
	for _, path := range []string{"/api/v1/tasks", "/api/v1/tasks/summary", "/api/v1/tasks/missing"} {
		expectStatus(t, f.request("GET", path, nil, false), 401)
	}
	empty := decodeResponse[TaskPageResponse](t, f.request("GET", "/api/v1/tasks", nil, true), 200)
	if empty.Items == nil || len(empty.Items) != 0 || empty.Total != 0 {
		t.Fatalf("empty %+v", empty)
	}
	n1, _ := f.enroll()
	n2, _ := f.enroll()
	first, err := f.store.CreateTask(context.Background(), "user", n1, "first")
	if err != nil {
		t.Fatal(err)
	}
	second, err := f.store.CreateTask(context.Background(), "user", n2, "second")
	if err != nil {
		t.Fatal(err)
	}
	page := decodeResponse[TaskPageResponse](t, f.request("GET", "/api/v1/tasks?pageSize=1", nil, true), 200)
	if len(page.Items) != 1 || page.Items[0].ID != second.ID || page.Items[0].OperationName != "检查节点" || page.Total != 2 {
		t.Fatalf("page %+v", page)
	}
	next := decodeResponse[TaskPageResponse](t, f.request("GET", "/api/v1/tasks?pageSize=1&pageIndex=2", nil, true), 200)
	if len(next.Items) != 1 || next.Items[0].ID != first.ID || next.Total != 2 {
		t.Fatalf("next %+v", next)
	}
	beyond := decodeResponse[TaskPageResponse](t, f.request("GET", "/api/v1/tasks?pageSize=1&pageIndex=3", nil, true), 200)
	if beyond.Items == nil || len(beyond.Items) != 0 || beyond.Total != 2 {
		t.Fatalf("beyond last page: %+v", beyond)
	}
	failed := decodeResponse[TaskPageResponse](t, f.request("GET", "/api/v1/tasks?state=failed", nil, true), 200)
	if len(failed.Items) != 0 || failed.Total != 0 {
		t.Fatal("state filter ignored")
	}
	detail := decodeResponse[TaskResponse](t, f.request("GET", "/api/v1/tasks/"+second.ID, nil, true), 200)
	if detail.ID != second.ID || detail.OperationName != "检查节点" || detail.CreatedAt == "" || detail.UpdatedAt == "" || detail.NodeName == "" || detail.MaxAttempts != 3 || string(detail.Result) != "null" {
		t.Fatalf("detail %+v", detail)
	}
	nodePage := decodeResponse[NodeTasksResponse](t, f.request("GET", "/api/v1/nodes/"+n2+"/tasks", nil, true), 200)
	if len(nodePage.Items) != 1 || nodePage.Items[0].OperationName != detail.OperationName {
		t.Fatalf("node task names differ: %+v", nodePage)
	}
	summary := decodeResponse[scheduler.Summary](t, f.request("GET", "/api/v1/tasks/summary", nil, true), 200)
	if summary.Total != 2 || summary.Active != 2 || summary.SuccessRate != nil {
		t.Fatalf("summary %+v", summary)
	}
	created := decodeResponse[TaskResponse](t, f.request("POST", "/api/v1/nodes/"+n1+"/tasks", TaskRequest{Operation: "node.inspect", IdempotencyKey: "display-name"}, true), 202)
	if created.OperationName != "检查节点" || created.Operation != "node.inspect" {
		t.Fatalf("created task name: %+v", created)
	}
	for _, query := range []string{"limit=10", "pageIndex=0", "pageIndex=1&pageIndex=2", "pageIndex=9223372036854775807&pageSize=2", "pageSize=0", "pageSize=101", "pageSize=no", "pageSize=", "after=missing", "state=invalid", "pageSize=1&pageSize=2", "state=all&state=failed", "sort=id", "after=" + strings.Repeat("a", 129)} {
		expectStatus(t, f.request("GET", "/api/v1/tasks?"+query, nil, true), 400)
	}
	expectStatus(t, f.request("GET", "/api/v1/tasks/summary?pageSize=1", nil, true), 400)
	expectStatus(t, f.request("GET", "/api/v1/tasks/missing", nil, true), 404)
	expectStatus(t, f.request("POST", "/api/v1/tasks/"+first.ID+"/cancel", CancelTaskRequest{}, true), 204)
	cancelled := decodeResponse[TaskResponse](t, f.request("GET", "/api/v1/tasks/"+first.ID, nil, true), 200)
	if cancelled.State != "cancelled" || cancelled.Attempt != 0 {
		t.Fatal(cancelled)
	}
	expectStatus(t, f.request("POST", "/api/v1/tasks/"+first.ID+"/cancel", CancelTaskRequest{}, true), 409)
	f.store.Close()
	for _, path := range []string{"/api/v1/tasks", "/api/v1/tasks/summary", "/api/v1/tasks/" + second.ID} {
		expectStatus(t, f.request("GET", path, nil, true), 503)
	}
}
func TestTaskCenterRoles(t *testing.T) {
	for _, role := range []string{"viewer", "operator"} {
		t.Run(role, func(t *testing.T) {
			f := setup(t, role)
			node, _ := f.enroll()
			task, err := f.store.CreateTask(context.Background(), "user", node, "key")
			if err != nil {
				t.Fatal(err)
			}
			for _, path := range []string{"/api/v1/tasks", "/api/v1/tasks/summary", "/api/v1/tasks/" + task.ID} {
				expectStatus(t, f.request("GET", path, nil, true), 200)
			}
			status := 202
			if role == "viewer" {
				status = 403
			}
			expectStatus(t, f.request("POST", "/api/v1/nodes/"+node+"/tasks", TaskRequest{Operation: "node.inspect", IdempotencyKey: "new-inspection"}, true), status)
		})
	}
}
