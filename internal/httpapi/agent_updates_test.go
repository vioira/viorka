package httpapi

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/vioira/viorka/internal/agentupdate"
	v1 "github.com/vioira/viorka/protocol/v1"
)

// A procd migration changes the advertised update capabilities, never the
// node identity, the saved proxy or the right to run proxy engines.
func TestProbeAgentUpdateCapabilityTransition(t *testing.T) {
	for _, arch := range []string{"arm64", "amd64"} {
		t.Run(arch, func(t *testing.T) {
			f := setup(t, "admin")
			node, _ := f.enroll()
			ctx := t.Context()
			path := "/api/v1/nodes/" + node + "/agent-update"
			const proxy = "https://mirror.example.com/github"
			enable := map[string]bool{"auto_update": true}
			hello := v1.Hello{OS: "linux", Arch: arch, AgentVersion: "0.6.0"}
			target := v1.AgentUpdate{Version: "v0.6.1", SHA256: strings.Repeat("a", 64)}
			save := func() {
				t.Helper()
				if err := f.store.SaveAgentReleases(ctx, map[string]v1.AgentUpdate{arch: target}); err != nil {
					t.Fatal(err)
				}
			}
			connect := func() {
				t.Helper()
				if err := f.store.Online(ctx, node, hello); err != nil {
					t.Fatal(err)
				}
				n, err := f.store.Node(ctx, node)
				if err != nil || n.EngineCapable == nil || *n.EngineCapable {
					t.Fatalf("probe lost its engine restriction: %v", err)
				}
			}
			connect()
			save()
			expectStatus(t, f.request("PUT", path, map[string]string{"proxy": proxy}, true), 200)
			expectStatus(t, f.request("PUT", path, enable, true), 409)
			expectStatus(t, f.request("POST", path, target, true), 409)

			hello.AgentVersion = "0.6.1"
			hello.Capabilities = []string{v1.AgentUpdateCapability, v1.UpdateDeliveryCapability}
			connect()
			s := decodeResponse[agentupdate.AgentUpdateStatus](t, f.request("PUT", path, enable, true), 200)
			if !s.Auto || !s.Capable || !s.DeliveryCapable || s.Proxy != proxy || s.Available {
				t.Fatalf("unexpected policy after migration: %+v", s)
			}
			if scheduled, err := f.store.ScheduleAgentUpdate(ctx, ""); err != nil || scheduled != "" {
				t.Fatal("scheduled same version", scheduled, err)
			}
			target = v1.AgentUpdate{Version: "v0.6.2", SHA256: strings.Repeat("b", 64)}
			save()
			if scheduled, err := f.store.ScheduleAgentUpdate(ctx, ""); err != nil || scheduled != node {
				t.Fatal("automatic update not scheduled", scheduled, err)
			}
			d, err := f.store.ClaimNodeOperations(ctx, node, false, false, true, true)
			if err != nil || d == nil || d.AgentUpdate == nil || *d.AgentUpdate != target || d.UpdateDelivery == nil || d.UpdateDelivery.Proxy != proxy {
				t.Fatal("incorrect delivery to probe", d, err)
			}
			reply := v1.TaskReply{TaskID: d.TaskID, Attempt: *d.Attempt, ResourceID: node, State: "failed",
				AgentUpdate: &target, ErrorCode: "update_rolled_back", UpdateDiagnostic: &v1.UpdateDiagnostic{Stage: "activate", Reason: "start"}}
			if err := f.store.Reply(ctx, node, "task.result", reply); err != nil {
				t.Fatal(err)
			}
			if scheduled, err := f.store.ScheduleAgentUpdate(ctx, ""); err != nil || scheduled != "" {
				t.Fatal("automatic retry loop after rollback", scheduled, err)
			}
			retry := decodeResponse[TaskResponse](t, f.request("POST", path, target, true), 202)
			if retry.ID == d.TaskID || retry.AgentUpdate == nil || retry.AgentUpdate.Source != "manual" || retry.AgentUpdate.From != hello.AgentVersion {
				t.Fatal("manual retry after rollback", retry.AgentUpdate)
			}
		})
	}
}

func TestAgentUpdatePolicyDispatchAndConfirmation(t *testing.T) {
	f := setup(t, "admin")
	node, _ := f.enroll()
	ctx := context.Background()
	path := "/api/v1/nodes/" + node + "/agent-update"
	readStatus := func() agentupdate.AgentUpdateStatus {
		return decodeResponse[agentupdate.AgentUpdateStatus](t, f.request("GET", path, nil, true), 200)
	}
	if s := readStatus(); s.Auto || s.Online || s.Available {
		t.Fatalf("unexpected defaults: %+v", s)
	}
	u := v1.AgentUpdate{Version: "v2.0.0", SHA256: strings.Repeat("a", 64)}
	if err := f.store.SaveAgentReleases(ctx, map[string]v1.AgentUpdate{"amd64": u}); err != nil {
		t.Fatal(err)
	}
	expectStatus(t, f.request("POST", path, u, true), 409)
	h := v1.Hello{OS: "linux", Arch: "amd64", AgentVersion: "1.0.0", Capabilities: []string{v1.AgentUpdateCapability}}
	if err := f.store.Online(ctx, node, h); err != nil {
		t.Fatal(err)
	}
	expectStatus(t, f.request("PUT", path, map[string]any{}, true), 400)
	expectStatus(t, f.request("GET", path, nil, false), 401)
	auto := func(enabled bool) {
		s := decodeResponse[agentupdate.AgentUpdateStatus](t, f.request("PUT", path, map[string]bool{"auto_update": enabled}, true), 200)
		if s.Auto != enabled {
			t.Fatal(s)
		}
	}
	schedule := func() {
		if _, err := f.store.ScheduleAgentUpdate(ctx, ""); err != nil {
			t.Fatal(err)
		}
	}
	schedule()
	if readStatus().ActiveTask != "" {
		t.Fatal("disabled policy created a task")
	}
	auto(true)
	schedule()
	id := readStatus().ActiveTask
	if id == "" {
		t.Fatal("no automatic update")
	}
	auto(false)
	cancelled, err := f.store.Task(ctx, id)
	if err != nil || cancelled.State != "cancelled" {
		t.Fatal(cancelled, err)
	}
	task := decodeResponse[TaskResponse](t, f.request("POST", path, u, true), 202)
	if task.AgentUpdate == nil || task.AgentUpdate.Source != "manual" || task.AgentUpdate.From != h.AgentVersion || task.AgentUpdate.Target != u {
		t.Fatal("missing pinned update details", task.AgentUpdate)
	}
	again := decodeResponse[TaskResponse](t, f.request("POST", path, u, true), 202)
	if again.ID != task.ID {
		t.Fatal("duplicate task")
	}
	if d, err := f.store.ClaimNodeOperations(ctx, node, true, false, false, false); err != nil || d != nil {
		t.Fatal("legacy delivery", d, err)
	}
	d, err := f.store.ClaimNodeOperations(ctx, node, false, false, true, false)
	if err != nil || d == nil || d.AgentUpdate == nil || *d.AgentUpdate != u {
		t.Fatal(d, err)
	}
	reply := v1.TaskReply{TaskID: d.TaskID, Attempt: *d.Attempt, ResourceID: node, State: "accepted"}
	if err = f.store.Reply(ctx, node, "task.ack", reply); err != nil {
		t.Fatal(err)
	}
	auto(false)
	if got, err := f.store.Task(ctx, task.ID); err != nil || got.State != "accepted" {
		t.Fatal(got, err)
	}
	reply.State = "succeeded"
	reply.AgentUpdate = &u
	if err = f.store.Reply(ctx, node, "task.result", reply); err == nil {
		t.Fatal("old agent completed update")
	}
	h.AgentVersion = "2.0.0"
	if err = f.store.Online(ctx, node, h); err != nil {
		t.Fatal(err)
	}
	if err = f.store.Reply(ctx, node, "task.result", reply); err != nil {
		t.Fatal(err)
	}
	if s := readStatus(); s.ActiveTask != "" || s.Available {
		t.Fatal(s)
	}
	result, err := f.store.Task(ctx, task.ID)
	if err != nil || result.State != "succeeded" {
		t.Fatal(result, err)
	}
}
func TestAgentUpdateRestrictedToAdmin(t *testing.T) {
	for _, role := range []string{"viewer", "operator"} {
		t.Run(role, func(t *testing.T) {
			f := setup(t, role)
			node, _ := f.enroll()
			path := "/api/v1/nodes/" + node + "/agent-update"
			expectStatus(t, f.request("GET", path, nil, true), 200)
			for _, method := range []string{"POST", "PUT"} {
				expectStatus(t, f.request(method, path, map[string]any{}, true), 403)
			}
		})
	}
}

func TestUpdateFailureFromReconnectedAgentToBrowser(t *testing.T) {
	f := setup(t, "admin")
	node, key := f.enroll()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	path := "/api/v1/nodes/" + node + "/agent-update"
	connect := func() (*websocket.Conn, v1.HelloAck) {
		c, _, err := websocket.Dial(ctx, "wss"+strings.TrimPrefix(f.server.URL, "https")+"/api/v1/agents/ws", &websocket.DialOptions{HTTPClient: f.server.Client(), HTTPHeader: http.Header{"Authorization": {"Bearer " + f.token(node, key)}}})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { c.CloseNow() })
		send(tWriter{t, c}, v1.Message("system.hello", node, "hello", v1.Hello{AgentVersion: "1.0.0", ProtocolVersions: []string{v1.Version}, Capabilities: []string{v1.AgentUpdateCapability, v1.UpdateDeliveryCapability}, OS: "linux", Arch: "amd64"}))
		msg := receive(t, c)
		var ack v1.HelloAck
		if msg.Type != "system.hello_ack" || v1.Decode(msg.Payload, &ack) != nil {
			t.Fatal(msg)
		}
		return c, ack
	}
	agent, _ := connect()
	browser := browserTestSocket(t, f)
	browserSend(t, browser, browserMessage{Type: "subscribe", Enabled: true, Changes: []browserChangeSubscription{{Kind: "agent_update_result", All: true}}})
	browserSend(t, browser, browserMessage{Type: "request", ID: "ready", Method: "getAgentUpdate", Params: browserParams{ID: node}})
	if frame := browserReceive(t, browser, "", "ready"); frame.Status != 200 {
		t.Fatal(frame)
	}
	target := v1.AgentUpdate{Version: "v2.0.0", SHA256: strings.Repeat("b", 64)}
	if err := f.store.SaveAgentReleases(ctx, map[string]v1.AgentUpdate{"amd64": target}); err != nil {
		t.Fatal(err)
	}
	expectStatus(t, f.request("PUT", path, map[string]string{"proxy": "https://mirror.example.com/github"}, true), 200)
	task := decodeResponse[TaskResponse](t, f.request("POST", path, target, true), 202)
	msg := receive(t, agent)
	var dispatch v1.TaskDispatch
	if msg.Type != "task.dispatch" || v1.Decode(msg.Payload, &dispatch) != nil || dispatch.TaskID != task.ID || dispatch.UpdateDelivery == nil || dispatch.UpdateDelivery.Proxy != "https://mirror.example.com/github" {
		t.Fatal(dispatch)
	}
	agent.CloseNow()
	for {
		status, err := f.store.AgentUpdateStatus(ctx, node)
		if err != nil {
			t.Fatal(err)
		}
		if !status.Online {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	agent, ack := connect()
	if ack.UpdateReceiptTask != task.ID {
		t.Fatal("missing receipt request", ack)
	}
	code := uint64(502)
	reply := v1.Message("task.result", node, "result", v1.TaskReply{State: "failed", Attempt: *dispatch.Attempt, TaskID: task.ID, ResourceID: node, ErrorCode: "update_failed", AgentUpdate: &target, UpdateDiagnostic: &v1.UpdateDiagnostic{Stage: "download_binary", Reason: "http", HttpStatus: &code}})
	reply.CorrelationID = task.ID
	send(tWriter{t, agent}, reply)
	frame := browserReceive(t, browser, "change", "")
	change := frame.Data.(map[string]any)
	result := change["task"].(map[string]any)["result"].(map[string]any)
	if change["task_id"] != task.ID || result["update_diagnostic"].(map[string]any)["http_status"] != float64(502) {
		t.Fatal(frame)
	}
	status := decodeResponse[agentupdate.AgentUpdateStatus](t, f.request("GET", path, nil, true), 200)
	if status.ActiveTask != "" || status.Recent == nil || status.Recent.ID != task.ID || status.Recent.Diagnostic.Stage != "download_binary" {
		t.Fatal(status)
	}
}
