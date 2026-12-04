package httpapi

import (
	"context"
	"encoding/json"
	"encoding/pem"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/vioira/viorka/internal/auth"
	"github.com/vioira/viorka/internal/inventory"
	v1 "github.com/vioira/viorka/protocol/v1"
)

type singboxMeteringCheckResult struct {
	Capable *bool `json:"singbox_users_capable"`
}

func newSingboxMeteringCheckRequest(t *testing.T, ctx context.Context, f *fixture, node string) *http.Request {
	t.Helper()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, f.server.URL+"/api/v1/nodes/"+node+"/singbox-metering-check", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.AddCookie(f.cookie)
	req.Header.Set("Origin", f.server.URL)
	req.Header.Set("X-CSRF-Token", f.session.CSRF)
	return req
}

func postSingboxMeteringCheck(t *testing.T, f *fixture, node string) *http.Response {
	t.Helper()
	res, err := f.server.Client().Do(newSingboxMeteringCheckRequest(t, t.Context(), f, node))
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func waitForSingboxMeteringCheck(t *testing.T, ctx context.Context, condition string, ready func() bool) {
	t.Helper()
	tick := time.NewTicker(10 * time.Millisecond)
	defer tick.Stop()
	for !ready() {
		select {
		case <-ctx.Done():
			t.Fatalf("waiting for %s: %v", condition, ctx.Err())
		case <-tick.C:
		}
	}
}

func TestSingboxMeteringCheckWaitsForNewAgentHello(t *testing.T) {
	f := setup(t, "admin")
	node, key := f.enroll()
	conn := f.socket(node, f.token(node, key), v1.EngineCapability, v1.RealityProbeCapability, "node.cpu_cores.v1")
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	waitForSingboxMeteringCheck(t, ctx, "first management session", func() bool { return f.gate.ProbeOnline(node) })
	nodePath := "/api/v1/nodes/" + node
	if before := decodeResponse[inventory.Node](t, f.request("GET", nodePath, nil, true), 200); before.SingboxUsersCapable {
		t.Fatal("first hello unexpectedly declared shared sing-box metering")
	}

	type response struct {
		result *http.Response
		err    error
	}
	done := make(chan response, 1)
	req := newSingboxMeteringCheckRequest(t, ctx, f, node)
	go func() {
		res, err := f.server.Client().Do(req)
		done <- response{res, err}
	}()
	if _, _, err := conn.Read(ctx); websocket.CloseStatus(err) != websocket.StatusServiceRestart {
		t.Fatalf("management connection did not request a new handshake: %v", err)
	}
	waitForSingboxMeteringCheck(t, ctx, "old management session to finish", func() bool { return !f.gate.ProbeOnline(node) })

	other, otherKey := f.enroll()
	f.socket(other, f.token(other, otherKey), v1.EngineCapability, v1.EngineSingboxUserCapability)
	select {
	case result := <-done:
		if result.err != nil {
			t.Fatal(result.err)
		}
		t.Fatalf("recheck finished before the requested node reconnected: %d %s", result.result.StatusCode, read(result.result))
	default:
	}
	busy := decodeResponse[ErrorResponse](t, postSingboxMeteringCheck(t, f, node), http.StatusConflict)
	if busy.Code != "singbox_check_busy" {
		t.Fatalf("second concurrent check was not rejected as busy: %+v", busy)
	}
	f.socket(node, f.token(node, key), v1.EngineCapability, v1.EngineSingboxUserCapability)
	select {
	case result := <-done:
		if result.err != nil {
			t.Fatal(result.err)
		}
		reply := decodeResponse[singboxMeteringCheckResult](t, result.result, http.StatusOK)
		if reply.Capable == nil || !*reply.Capable {
			t.Fatal("recheck did not return the new hello's capability")
		}
	case <-ctx.Done():
		t.Fatalf("recheck did not finish after the node's new hello: %v", ctx.Err())
	}
	if after := decodeResponse[inventory.Node](t, f.request("GET", nodePath, nil, true), 200); !after.SingboxUsersCapable {
		t.Fatal("rechecked capability was not persisted")
	}
}

func TestSingboxMeteringCheckRefusesOfflineAndNonAdmin(t *testing.T) {
	t.Run("offline", func(t *testing.T) {
		f := setup(t, "admin")
		node, _ := f.enroll()
		reply := decodeResponse[ErrorResponse](t, postSingboxMeteringCheck(t, f, node), http.StatusConflict)
		if reply.Code != "singbox_check_offline" {
			t.Fatalf("wrong offline error: %+v", reply)
		}
		expectStatus(t, postSingboxMeteringCheck(t, f, "missing"), http.StatusNotFound)
	})
	t.Run("operator", func(t *testing.T) {
		f := setup(t, "operator")
		node, key := f.enroll()
		f.socket(node, f.token(node, key))
		expectStatus(t, postSingboxMeteringCheck(t, f, node), http.StatusForbidden)
	})
}

func TestSingboxMeteringCheckPreservesActiveTask(t *testing.T) {
	f := setup(t, "admin")
	node, key := f.enroll()
	conn := f.socket(node, f.token(node, key))
	task, err := f.store.CreateTask(t.Context(), "user", node, "inspect-during-metering-check")
	if err != nil {
		t.Fatal(err)
	}
	frame := receive(t, conn)
	var dispatch v1.TaskDispatch
	if frame.Type != "task.dispatch" || v1.Decode(frame.Payload, &dispatch) != nil || dispatch.TaskID != task.ID || dispatch.Attempt == nil {
		t.Fatalf("missing inspection dispatch: %+v", frame)
	}

	refusal := decodeResponse[ErrorResponse](t, postSingboxMeteringCheck(t, f, node), http.StatusConflict)
	if refusal.Code != "singbox_check_busy" {
		t.Fatalf("wrong active-task error: %+v", refusal)
	}
	reply := v1.TaskReply{
		TaskID: dispatch.TaskID, Attempt: *dispatch.Attempt, State: "succeeded", ResourceID: node,
		Inspection: &v1.Inspection{OS: "linux", Arch: "amd64", Hostname: "test"},
	}
	frame = v1.Message("task.result", node, auth.Random(), reply)
	frame.CorrelationID = dispatch.TaskID
	send(tWriter{t, conn}, frame)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	waitForSingboxMeteringCheck(t, ctx, "inspection result on the original connection", func() bool {
		result, err := f.store.Task(ctx, task.ID)
		if err != nil {
			t.Fatal(err)
		}
		return result.State == "succeeded"
	})
}

// Run an unchanged Agent CLI to exercise its ordinary WSS reconnect and handshake.
func TestSingboxMeteringCheckAgentProcess(t *testing.T) {
	binary := os.Getenv("VIORKA_TEST_AGENT_BINARY")
	if binary == "" {
		t.Skip("set VIORKA_TEST_AGENT_BINARY to a locally built Agent CLI")
	}
	if !filepath.IsAbs(binary) {
		t.Fatal("Agent binary must be absolute")
	}
	var sockets atomic.Int32
	f := setupConfiguredMiddleware(t, "admin", true, func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/api/v1/agents/ws" {
				sockets.Add(1)
			}
			next.ServeHTTP(w, r)
		})
	})
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	enrollment, err := f.agents.CreateEnrollment(ctx, "user", "sing-box metering check process", "vps")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	ca := filepath.Join(dir, "ca.pem")
	if err := os.WriteFile(ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: f.server.Certificate().Raw}), 0600); err != nil {
		t.Fatal(err)
	}
	config := filepath.Join(dir, "agent.json")
	raw, err := json.Marshal(map[string]string{
		"panel_url": f.server.URL, "node_name": "metering-check", "state_dir": filepath.Join(dir, "state"), "ca_file": ca,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(config, raw, 0600); err != nil {
		t.Fatal(err)
	}
	register := exec.CommandContext(ctx, binary, "register", "--config", config, "--token-stdin")
	register.Stdin = strings.NewReader(enrollment.Token + "\n")
	if output, err := register.CombinedOutput(); err != nil {
		t.Fatalf("register Agent: %v: %s", err, output)
	}
	command := exec.CommandContext(ctx, binary, "run", "--config", config)
	if err := command.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- command.Wait() }()
	t.Cleanup(func() {
		cancel()
		<-done
	})
	waitForSingboxMeteringCheck(t, ctx, "real Agent connection", func() bool { return f.gate.ProbeOnline(enrollment.ID) })
	before, err := f.store.Node(ctx, enrollment.ID)
	if err != nil {
		t.Fatal(err)
	}
	initialSockets := sockets.Load()
	reply := decodeResponse[singboxMeteringCheckResult](t, postSingboxMeteringCheck(t, f, enrollment.ID), http.StatusOK)
	if reply.Capable == nil || *reply.Capable != before.SingboxUsersCapable {
		t.Fatalf("reconnect changed the unchanged Agent's capability: %+v", reply)
	}
	if sockets.Load() <= initialSockets || !f.gate.ProbeOnline(enrollment.ID) {
		t.Fatal("the same Agent process did not establish a new management connection")
	}
}
