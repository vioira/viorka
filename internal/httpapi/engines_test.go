package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/vioira/viorka/internal/proxy"
	"github.com/vioira/viorka/internal/scheduler"
	v1 "github.com/vioira/viorka/protocol/v1"
)

func TestEngineActionConflictReasons(t *testing.T) {
	for _, tc := range []struct {
		err        error
		code, hint string
	}{
		{proxy.ErrEngineTaskActive, "engine_task_active", "任务"},
		{proxy.ErrEngineDraftChanged, "engine_draft_changed", "最新草稿"},
		{proxy.ErrEngineTargetPending, "engine_target_pending", "同步状态"},
		{proxy.ErrSingboxUsersUnavailable, "singbox_users_unavailable", "重新检测"},
		{proxy.ErrSingboxAdmissionPending, "singbox_admission_pending", "配额保护"},
		{proxy.ErrSingboxSyncPending, "singbox_user_sync_pending", "授权同步"},
		{proxy.ErrSingboxServiceInUse, "singbox_service_in_use", "客户授权"},
		{proxy.ErrSingboxWithdrawalPending, "singbox_withdrawal_pending", "结算"},
	} {
		w := httptest.NewRecorder()
		problem(w, fmt.Errorf("private context: %w", tc.err))
		got := decodeResponse[ErrorResponse](t, w.Result(), http.StatusConflict)
		if got.Code != tc.code || !strings.Contains(got.Message, tc.hint) || strings.Contains(got.Message, "private context") {
			t.Errorf("%s: %+v", tc.code, got)
		}
	}
}

func TestEngineHTTPAuthorizationAndTypedExecution(t *testing.T) {
	f := setup(t, "admin")
	node, _ := f.enroll()
	for _, tc := range []struct {
		method, path string
		body         any
		auth         bool
		status       int
	}{
		{"GET", "/api/v1/nodes/" + node + "/engines", nil, false, 401},
		{"POST", "/api/v1/nodes/" + node + "/engines", map[string]any{"name": "realm", "idempotency_key": "offline", "confirm": true}, true, 409},
		{"POST", "/api/v1/nodes/" + node + "/engines", map[string]any{"name": "realm", "idempotency_key": "url", "confirm": true, "url": "https://evil.example/binary"}, true, 400},
	} {
		r := f.request(tc.method, tc.path, tc.body, tc.auth)
		if r.StatusCode != tc.status {
			t.Errorf("%s %d %s", tc.path, r.StatusCode, read(r))
		}
		r.Body.Close()
	}
	if err := f.store.Online(context.Background(), node, v1.Hello{OS: "linux", Arch: "amd64", Capabilities: []string{v1.EngineCapability}}); err != nil {
		t.Fatal(err)
	}
	r := f.request(http.MethodPost, "/api/v1/nodes/"+node+"/engines", InstallEngineRequest{Name: "realm", IdempotencyKey: "install", Confirm: true}, true)
	if r.StatusCode != 202 {
		t.Fatal(r.StatusCode, read(r))
	}
	var task scheduler.Task
	if err := json.NewDecoder(r.Body).Decode(&task); err != nil {
		t.Fatal(err)
	}
	r.Body.Close()
	if task.State != "queued" {
		t.Fatal("false immediate success")
	}
	summary := decodeResponse[map[string][]map[string]any](t, f.request("GET", "/api/v1/nodes/"+node+"/engines", nil, true), 200)
	if len(summary["items"]) != 1 || summary["items"][0]["draft"] != nil || summary["items"][0]["draft_version"] == nil || summary["items"][0]["service_count"] == nil {
		t.Fatal("list did not return summary", summary)
	}

	d, err := f.store.ClaimEngineCapabilities(context.Background(), node, []string{v1.EngineCapability}, false)
	if err != nil || d == nil {
		t.Fatal(err)
	}
	if d.Operation != "engine.install" || d.Engine.Name != "realm" || d.ResourceKind != "engine" {
		t.Fatal("not typed")
	}
	r = f.request("GET", "/api/v1/engines/"+d.ResourceID, nil, true)
	if r.StatusCode != 200 {
		t.Fatal(read(r))
	}
	var engine map[string]any
	json.NewDecoder(r.Body).Decode(&engine)
	r.Body.Close()
	if engine["status"] != "not_installed" || engine["observed_revision"] != float64(0) {
		t.Fatal("desired became observed", engine)
	}
}
func TestEngineOutboundIPModeHTTPAndDispatch(t *testing.T) {
	f := setup(t, "admin")
	node, key := f.enroll()
	ctx := t.Context()
	caps := []string{v1.EngineCapability}
	if err := f.store.Online(ctx, node, v1.Hello{OS: "linux", Arch: "amd64", Capabilities: caps}); err != nil {
		t.Fatal(err)
	}
	listPath := "/api/v1/nodes/" + node + "/engines"
	expectStatus(t, f.request("POST", listPath, InstallEngineRequest{Name: "xray", IdempotencyKey: "install-xray", Confirm: true}, true), 202)
	d, err := f.store.ClaimEngineCapabilities(ctx, node, caps, false)
	if err != nil || d == nil {
		t.Fatal("claim install", err)
	}
	if err = f.store.Reply(ctx, node, "task.result", v1.TaskReply{
		TaskID: d.TaskID, ResourceID: d.ResourceID, Attempt: *d.Attempt, State: "succeeded",
		Engine: &v1.EngineResult{Name: "xray", Version: d.Engine.Version, Revision: d.Engine.Revision, Status: "installed"},
	}); err != nil {
		t.Fatal(err)
	}

	path := "/api/v1/engines/" + d.ResourceID
	draft := EngineDraftRequest{Services: []proxy.Service{}, OutboundIPMode: "prefer_ipv4"}
	expectStatus(t, f.request("PUT", path+"/draft", draft, true), 400)
	draft.OutboundIPMode = v1.OutboundIPv4Only
	if problem := decodeResponse[ErrorResponse](t, f.request("PUT", path+"/draft", draft, true), 409); problem.Code != "outbound_ip_mode_unavailable" {
		t.Fatal(problem)
	}
	// A full Linux Agent now advertises more than 40 capabilities.
	caps = append(caps, v1.EngineOutboundIPModeCapability)
	for len(caps) < 41 {
		caps = append(caps, fmt.Sprintf("extra.%d", len(caps)))
	}
	socket := f.socketWithCapabilities(node, f.token(node, key), caps...)
	summary := decodeResponse[EnginesResponse](t, f.request("GET", listPath, nil, true), 200)
	if len(summary.Items) != 1 || !summary.Items[0].OutboundIPModeCapable {
		t.Fatal("capability missing in engine list")
	}
	saved := decodeResponse[proxy.Draft](t, f.request("PUT", path+"/draft", draft, true), 200)
	engine := decodeResponse[proxy.Engine](t, f.request("GET", path, nil, true), 200)
	if !engine.OutboundIPModeCapable || saved.OutboundIPMode != v1.OutboundIPv4Only || engine.Draft.OutboundIPMode != saved.OutboundIPMode {
		t.Fatal("draft mode or capability missing")
	}
	review := decodeResponse[proxy.RelayImpactReview](t, f.request("GET", path+"/relay-impacts", nil, true), 200)
	action := proxy.Action{Operation: "engine.apply", Confirm: true, IdempotencyKey: "mode-only", DraftVersion: saved.Version, ImpactSnapshot: review.Snapshot}
	expectStatus(t, f.request("POST", path+"/actions", action, true), 202)
	msg := receive(t, socket)
	var apply v1.TaskDispatch
	if msg.Type != "task.dispatch" || v1.Decode(msg.Payload, &apply) != nil || apply.Operation != "engine.apply" || apply.Engine == nil || apply.Engine.OutboundIpMode != v1.OutboundIPv4Only {
		t.Fatal("missing IPv4-only apply")
	}
}

func TestEngineHTTPViewerHasNoImplicitNodeAccess(t *testing.T) {
	f := setup(t, "viewer")
	for _, tc := range []struct {
		method, path string
		body         any
	}{{"GET", "/api/v1/engines/other/relay-impacts", nil}, {"GET", "/api/v1/nodes/other/engines", nil}, {"POST", "/api/v1/nodes/other/engines", InstallEngineRequest{Name: "realm", Confirm: true, IdempotencyKey: "forbidden"}}, {"PUT", "/api/v1/engines/other/draft", EngineDraftRequest{}}} {
		r := f.request(tc.method, tc.path, tc.body, true)
		if r.StatusCode != 403 {
			t.Fatalf("%s %d %s", tc.path, r.StatusCode, read(r))
		}
		r.Body.Close()
	}
}

func TestNodeListAndBrowserEventsIncludeInstalledEngineSummary(t *testing.T) {
	f := setup(t, "admin")
	node, _ := f.enroll()
	ctx := context.Background()
	if err := f.store.Online(ctx, node, v1.Hello{OS: "linux", Arch: "amd64", Capabilities: []string{v1.EngineCapability}}); err != nil {
		t.Fatal(err)
	}
	expectStatus(t, f.request("POST", "/api/v1/nodes/"+node+"/engines", InstallEngineRequest{Name: "realm", IdempotencyKey: "summary-install", Confirm: true}, true), 202)
	d, err := f.store.ClaimEngineCapabilities(ctx, node, []string{v1.EngineCapability}, false)
	if err != nil || d == nil {
		t.Fatal(err)
	}
	c := browserTestSocket(t, f)
	browserSend(t, c, browserMessage{Type: "subscribe", Enabled: true,
		Changes: []browserChangeSubscription{{Kind: "node", NodeID: node}}})
	browserReceive(t, c, "updates", "")
	if err := f.store.Reply(ctx, node, "task.result", v1.TaskReply{TaskID: d.TaskID, ResourceID: d.ResourceID, Attempt: *d.Attempt, State: "succeeded", Engine: &v1.EngineResult{Name: d.Engine.Name, Version: d.Engine.Version, Revision: d.Engine.Revision, Status: "installed"}}); err != nil {
		t.Fatal(err)
	}
	found := false
	for range 4 {
		var change ResourceChange
		decodeBrowserData(t, browserReceive(t, c, "change", ""), &change)
		if change.Node != nil {
			if change.Node.Engines == nil || len(*change.Node.Engines) != 1 || (*change.Node.Engines)[0].Name != "realm" || (*change.Node.Engines)[0].Version != d.Engine.Version {
				t.Fatal(change)
			}
			found = true
			break
		}
	}
	if !found {
		t.Fatal("engine completion did not update node event")
	}
	nodes := decodeResponse[NodesResponse](t, f.request("GET", "/api/v1/nodes", nil, true), 200)
	if len(nodes.Items) != 1 || nodes.Items[0].Engines == nil || len(*nodes.Items[0].Engines) != 1 {
		t.Fatal(nodes)
	}
}

func TestLargeEngineDraftHTTPAndBrowserSocket(t *testing.T) {
	f := setup(t, "admin")
	node, _ := f.enroll()
	ctx := context.Background()
	if err := f.store.Online(ctx, node, v1.Hello{OS: "linux", Arch: "amd64", Capabilities: []string{v1.EngineCapability}}); err != nil {
		t.Fatal(err)
	}
	expectStatus(t, f.request("POST", "/api/v1/nodes/"+node+"/engines", InstallEngineRequest{Name: "sing-box", IdempotencyKey: "large-draft", Confirm: true}, true), 202)
	task, err := f.store.ClaimEngineCapabilities(ctx, node, []string{v1.EngineCapability}, false)
	if err != nil || task == nil {
		t.Fatal("claim install", err)
	}
	if err := f.store.Reply(ctx, node, "task.result", v1.TaskReply{TaskID: task.TaskID, ResourceID: task.ResourceID, Attempt: *task.Attempt, State: "succeeded", Engine: &v1.EngineResult{Name: task.Engine.Name, Version: task.Engine.Version, Revision: task.Engine.Revision, Status: "installed"}}); err != nil {
		t.Fatal(err)
	}
	engine := decodeResponse[proxy.Engine](t, f.request("GET", "/api/v1/engines/"+task.ResourceID, nil, true), 200)
	routing := &proxy.Routing{Final: "direct"}
	for i := range 128 {
		rule := &proxy.RouteRule{ID: fmt.Sprintf("rule-%d", i), Name: "规则", Enabled: true, Outbound: "direct"}
		for j := range 64 {
			rule.Domain = append(rule.Domain, fmt.Sprintf("domain-%d.example.com", j))
		}
		routing.Rules = append(routing.Rules, rule)
	}
	draft := EngineDraftRequest{Version: engine.Draft.Version, Services: engine.Draft.Services, Routing: routing}
	if err := proxy.ValidateDraft("sing-box", proxy.Draft{Version: draft.Version, Services: draft.Services, Routing: routing}); err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(draft)
	if len(body) <= 64<<10 {
		t.Fatal("fixture must exceed both old transport limits")
	}
	saved := decodeResponse[proxy.Draft](t, f.request("PUT", "/api/v1/engines/"+engine.ID+"/draft", draft, true), 200)
	if len(saved.Routing.Rules) != 128 {
		t.Fatal("rules lost")
	}
	draft.Version = saved.Version
	body, _ = json.Marshal(draft)
	c := browserTestSocket(t, f)
	c.SetReadLimit(engineDraftBodyLimit + (64 << 10))
	browserSend(t, c, browserMessage{Type: "request", ID: "large-draft", Method: "saveEngineDraft", Params: browserParams{ID: engine.ID, Body: body}})
	if frame := browserReceive(t, c, "", "large-draft"); frame.Status != 200 {
		t.Fatalf("save: %+v", frame)
	}
	path := "/api/v1/engines/" + engine.ID
	review := decodeResponse[proxy.RelayImpactReview](t, f.request("GET", path+"/relay-impacts", nil, true), 200)
	if len(review.Snapshot) != 64 || len(review.Items) != 0 || review.DraftVersion <= saved.Version {
		t.Fatal("invalid manual routing review")
	}
	expectStatus(t, f.request("GET", path+"/relay-impacts?unknown=1", nil, true), 400)
	browserSend(t, c, browserMessage{Type: "request", ID: "review", Method: "getRelayImpacts", Params: browserParams{ID: engine.ID}})
	frame := browserReceive(t, c, "", "review")
	data, _ := json.Marshal(frame.Data)
	var wsReview proxy.RelayImpactReview
	if frame.Status != 200 || json.Unmarshal(data, &wsReview) != nil || wsReview.Snapshot != review.Snapshot {
		t.Fatal("browser review mismatch", frame.Status)
	}
	action := proxy.Action{Operation: "engine.apply", Confirm: true, IdempotencyKey: "publish-rules", DraftVersion: review.DraftVersion}
	expectStatus(t, f.request("POST", path+"/actions", action, true), 409)
	action.ImpactSnapshot = strings.Repeat("f", 64)
	expectStatus(t, f.request("POST", path+"/actions", action, true), 409)
	action.ImpactSnapshot = review.Snapshot
	body, _ = json.Marshal(action)
	browserSend(t, c, browserMessage{Type: "request", ID: "publish", Method: "engineAction", Params: browserParams{ID: engine.ID, Body: body}})
	if accepted := browserReceive(t, c, "", "publish"); accepted.Status != 202 {
		t.Fatal("browser publish", accepted.Status)
	}
	expectStatus(t, f.request("PUT", "/api/v1/engines/"+engine.ID+"/draft", map[string]any{"version": saved.Version, "services": []any{}, "routing": strings.Repeat("x", engineDraftBodyLimit)}, true), 413)
}

func TestNodeEngineCatalogAndVersionSelection(t *testing.T) {
	f := setup(t, "admin")
	node, _ := f.enroll()
	ctx := context.Background()
	path := "/api/v1/nodes/" + node
	online := func(caps ...string) {
		t.Helper()
		if err := f.store.Online(ctx, node, v1.Hello{OS: "linux", Arch: "arm64", Capabilities: caps}); err != nil {
			t.Fatal(err)
		}
	}
	online()
	catalog := decodeResponse[proxy.NodeEngineCatalog](t, f.request("GET", path+"/engine-catalog", nil, true), 200)
	if len(catalog.Items) != 3 || len(catalog.Items[0].Versions) != 0 {
		t.Fatal(catalog)
	}
	req := InstallEngineRequest{Name: "sing-box", Version: "1.14.5", IdempotencyKey: "version-choice", Confirm: true}
	expectStatus(t, f.request("POST", path+"/engines", req, true), 409)
	online(v1.EngineCapability)
	catalog = decodeResponse[proxy.NodeEngineCatalog](t, f.request("GET", path+"/engine-catalog", nil, true), 200)
	if len(catalog.Items[0].Versions) != 1 || catalog.Items[0].Versions[0] != "1.14.5" {
		t.Fatal(catalog)
	}
	req.Version = "1.14.4"
	expectStatus(t, f.request("POST", path+"/engines", req, true), 400)
	req.Version = "1.14.5"
	expectStatus(t, f.request("POST", path+"/engines", req, true), 202)
	d, err := f.store.ClaimEngineCapabilities(ctx, node, []string{v1.EngineCapability}, false)
	if err != nil || d == nil || d.Engine.Version != req.Version || !v1.ValidEngineReleaseDigest(d.Engine.ReleaseSHA256) {
		t.Fatalf("selected release %v, %v", d, err)
	}
}

func TestEngineProfileCatalogAndAdmission(t *testing.T) {
	for _, profile := range []string{"realm", "xray", "sing-box"} {
		t.Run(profile, func(t *testing.T) {
			f := setup(t, "admin")
			node, _ := f.enroll()
			path := "/api/v1/nodes/" + node
			caps := []string{v1.EngineCapability, "engine.profile." + profile + ".v1"}
			if err := f.store.Online(t.Context(), node, v1.Hello{OS: "linux", Arch: "arm64", Capabilities: caps}); err != nil {
				t.Fatal(err)
			}
			got := decodeResponse[struct {
				Profile string `json:"engine_profile"`
			}](t, f.request("GET", path, nil, true), 200)
			catalog := decodeResponse[proxy.NodeEngineCatalog](t, f.request("GET", path+"/engine-catalog", nil, true), 200)
			if got.Profile != profile || catalog.EngineProfile != profile || len(catalog.Items) != 3 || catalog.Items[0].Name != profile || len(catalog.Items[0].Versions) == 0 {
				t.Fatal(got, catalog)
			}
			req := InstallEngineRequest{Confirm: true, IdempotencyKey: "allowed"}
			for _, item := range catalog.Items[1:] {
				if len(item.Versions) != 0 || item.BlockedReason != "engine_profile_mismatch" {
					t.Fatal(item)
				}
				req.Name = item.Name
				rejected := decodeResponse[map[string]string](t, f.request("POST", path+"/engines", req, true), 409)
				if rejected["code"] != "engine_profile_mismatch" || !strings.Contains(rejected["message"], profile) {
					t.Fatal(rejected)
				}
			}
			req.Name = profile
			task := decodeResponse[TaskResponse](t, f.request("POST", path+"/engines", req, true), 202)
			d, err := f.store.ClaimEngineCapabilities(t.Context(), node, caps, false)
			if err != nil || d == nil || d.TaskID != task.ID || d.Engine.Name != profile || *d.Attempt != 1 {
				t.Fatal(task, d, err)
			}
		})
	}
}
