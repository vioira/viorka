package httpapi

import (
	"context"
	"database/sql"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/vioira/viorka/internal/auth"
	"github.com/vioira/viorka/internal/proxy"
	"github.com/vioira/viorka/internal/subscription"
	v1 "github.com/vioira/viorka/protocol/v1"
)

// This fixture owns the entire engine root in a throwaway network namespace.
// Never point an integration test at a pre-existing managed installation.
func TestDedicatedServiceMeterDocker(t *testing.T) {
	expected := os.Getenv("VIORKA_TEST_SERVICE_METER")
	if expected == "" {
		t.Skip("requires a disposable, loopback-only Docker container")
	}
	agent, binary := os.Getenv("VIORKA_TEST_AGENT_BINARY"), os.Getenv("VIORKA_TEST_SINGBOX")
	nics, err := net.Interfaces()
	_, dockerErr := os.Stat("/.dockerenv")
	if err != nil || dockerErr != nil || len(nics) != 1 || nics[0].Name != "lo" || !filepath.IsAbs(agent) || !filepath.IsAbs(binary) || (expected != v1.ServiceMeterReady && expected != v1.ServiceMeterDenied) {
		t.Fatal("invalid isolated service meter fixture")
	}
	ctx, stop := context.WithTimeout(t.Context(), 150*time.Second)
	defer stop()
	versionText, err := exec.CommandContext(ctx, binary, "version").Output()
	first, _, _ := strings.Cut(string(versionText), "\n")
	version, ok := strings.CutPrefix(first, "sing-box version ")
	if err != nil || !ok || !v1.EngineVersionSupported("sing-box", version) {
		t.Fatal("requires a supported sing-box binary")
	}
	var lose atomic.Bool
	var inspected atomic.Uint64
	lost := make(chan uint64, 1)
	relay := &telemetryReceiptProxy{
		panelFrame: func(env v1.Envelope) {
			var d v1.TaskDispatch
			if env.Type == "task.dispatch" && json.Unmarshal(env.Payload, &d) == nil && d.Engine != nil && d.Engine.SingboxAdmission != nil && d.Engine.SingboxAdmission.Inspect {
				inspected.Store(d.Engine.SingboxAdmission.Sequence)
			}
		},
		agentFrame: func(env v1.Envelope) bool {
			var r v1.TaskReply
			if env.Type == "task.result" && json.Unmarshal(env.Payload, &r) == nil && r.Engine != nil && r.Engine.SingboxAdmission != nil && r.Engine.SingboxAdmission.State == "applied" && lose.CompareAndSwap(true, false) {
				lost <- r.Engine.SingboxAdmission.Sequence
				return true
			}
			return false
		},
	}
	f := setupConfiguredMiddleware(t, "admin", true, func(next http.Handler) http.Handler { return relay.wrap(t, next) })
	enrollment, err := f.agents.CreateEnrollment(ctx, "user", "meter test", "vps")
	if err != nil {
		t.Fatal(err)
	}
	telemetry := v1.DefaultTelemetrySettings()
	telemetry.CollectionSeconds, telemetry.HttpReportSeconds, telemetry.WssReportSeconds = 1, 30, 1
	if _, err = f.store.SaveTelemetrySettings(ctx, "user", enrollment.ID, telemetry); err != nil {
		t.Fatal(err)
	}
	const id = "dedicated-e2e"
	const dir = "/var/lib/viorka-engines/sing-box"
	config := registerSingboxE2EAgent(t, ctx, agent, f, enrollment.Token)
	seedInstalledSingbox(t, binary, id, version)
	marker := []byte("# Managed exclusively by Viorka Agent\ncontainer " + dir + "/sing-box run -C " + dir + "/conf.d\n")
	if err = os.WriteFile(dir+"/.container-service", marker, 0644); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", f.dbPath+"?_pragma=busy_timeout(3000)")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err = db.ExecContext(ctx, `INSERT INTO engines(id,node_id,name,version,ownership,status,run_intent,desired_revision,observed_revision)
        VALUES(?,?,'sing-box',?,'managed','installed','running',1,1)`, id, enrollment.ID, version); err != nil {
		t.Fatal(err)
	}
	port := freeSingboxE2EPort(t)
	service := proxy.Service{ID: "dedicated", Name: "Dedicated", Protocol: "socks5", Enabled: true, ListenHost: "127.0.0.1", ListenPort: port, PublicHost: "127.0.0.1", PublicPort: port}
	var material proxy.CertificateMaterial
	protocol := os.Getenv("VIORKA_TEST_QUOTA_PROTOCOL")
	if os.Getenv("VIORKA_TEST_REALITY") == "1" || protocol == "vless" {
		target := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(200) }))
		target.EnableHTTP2 = true
		target.StartTLS()
		defer target.Close()
		ca := filepath.Join(t.TempDir(), "target.pem")
		if err = os.WriteFile(ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: target.Certificate().Raw}), 0600); err != nil {
			t.Fatal(err)
		}
		t.Setenv("SSL_CERT_FILE", ca)
		service.Protocol, service.TargetHost, service.TargetPort, service.ServerName = "", "127.0.0.1", target.Listener.Addr().(*net.TCPAddr).Port, "example.com"
	}
	if protocol != "" {
		if expected != v1.ServiceMeterReady {
			t.Fatal("expected a metered node")
		}
		switch protocol {
		case "vless":
		case "http":
			service.Protocol = "http"
		case "shadowsocks":
			service.Protocol, service.Method = "shadowsocks", "aes-128-gcm"
		case "tuic", "hysteria2":
			material = setupQuotaTLS(t)
			service.Protocol, service.CertificateSource, service.ServerName = protocol, "panel", quotaSNI
		default:
			t.Fatal("invalid quota test protocol")
		}
	}
	stopAgent := startSingboxE2EAgent(t, ctx, agent, config)
	defer func() { stopAgent() }()
	await := func(label string, check func() bool) {
		t.Helper()
		timer := time.NewTimer(60 * time.Second)
		defer timer.Stop()
		ticker := time.NewTicker(150 * time.Millisecond)
		defer ticker.Stop()
		for !check() {
			select {
			case <-ctx.Done():
				t.Fatalf("timeout waiting for %s", label)
			case <-timer.C:
				var phase, code, task, state string
				_ = db.QueryRow("SELECT a.phase,a.last_error,k.task_type,k.state FROM singbox_admission a JOIN tasks k ON a.task_id=k.id WHERE a.engine_id=?", id).Scan(&phase, &code, &task, &state)
				t.Fatalf("timeout waiting for %s (phase=%q code=%q task=%s state=%s)", label, phase, code, task, state)
			case <-ticker.C:
			}
		}
	}
	await("meter capability", func() bool {
		return slices.Contains(f.gate.AgentHealth(enrollment.ID).Capabilities, v1.EngineServiceMeterCapability)
	})
	demand, err := f.gate.SubscribeTelemetry([]string{enrollment.ID})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { demand.Close(time.Now()) }()
	path := "/api/v1/engines/" + id
	engine := func() proxy.Engine {
		e, err := f.store.Engine(ctx, "user", id)
		if err != nil {
			t.Fatal(err)
		}
		return e
	}
	if protocol != "" {
		if v1.IsQUICInbound(protocol) {
			await("certificate capability", func() bool { return engine().CertificateCapable })
			cert, err := f.store.CreateCertificate(ctx, "user", "quota", []string{enrollment.ID}, material)
			if err != nil {
				t.Fatal(err)
			}
			service.CertificateID = cert.Certificate.ID
		}
		runQuotaTransport(t, ctx, f, binary, id, enrollment.ID, protocol, service, engine, await)
		return
	}
	draft := decodeResponse[proxy.Draft](t, f.request("PUT", path+"/draft", EngineDraftRequest{Version: engine().Draft.Version, Services: []proxy.Service{service}}, true), 200)
	act := func(op, key string) {
		t.Helper()
		action := proxy.Action{Operation: op, IdempotencyKey: key, Confirm: true}
		if op == "engine.apply" {
			action.DraftVersion = draft.Version
			action.ImpactSnapshot = decodeResponse[proxy.RelayImpactReview](t, f.request("GET", path+"/relay-impacts", nil, true), 200).Snapshot
		}
		task := decodeResponse[TaskResponse](t, f.request("POST", path+"/actions", action, true), 202)
		await(op, func() bool {
			task, err := f.store.Task(ctx, task.ID)
			if err == nil && (task.State == "failed" || task.State == "rolled_back") {
				t.Fatalf("%s failed: %s", op, task.ErrorCode)
			}
			return err == nil && task.State == "succeeded"
		})
	}
	act("engine.apply", "publish-dedicated")
	pid := func() string { return quotaProcessID(t) }
	initial := engine()
	process := pid()
	if initial.Status != "running" || process == "" {
		t.Fatal("initial engine is not running")
	}
	connect := func() bool {
		c, err := net.DialTimeout("tcp4", fmt.Sprintf("127.0.0.1:%d", port), time.Second)
		if err != nil {
			return false
		}
		_ = c.Close()
		return true
	}
	if !connect() {
		t.Fatal("initial listener is closed")
	}
	ref := subscription.ServiceRef{NodeID: enrollment.ID, EngineID: id, ServiceID: service.ID}
	req := subscription.MemberOnboardRequest{Username: "metered", RelayQuota: auth.QuotaConfig{ResetDay: 1}, SubscriptionQuota: auth.QuotaConfig{LimitBytes: 1024, ResetDay: 1}, Subscription: &subscription.MemberOnboardSubscription{Activate: true, Services: []subscription.ServiceRef{ref}}}
	res := f.request("POST", "/api/v1/members", req, true)
	conflict := func(res *http.Response, code string) {
		t.Helper()
		body := read(res)
		if res.StatusCode != 409 || !strings.Contains(body, code) {
			t.Fatalf("expected 409 %s, got %d", code, res.StatusCode)
		}
	}
	if expected == v1.ServiceMeterDenied {
		conflict(res, "service_meter_permission_denied")
		req.SubscriptionQuota.LimitBytes = 0
		existing := decodeResponse[subscription.MemberOnboardResponse](t, f.request("POST", "/api/v1/members", req, true), 201)
		edit := auth.MemberEdit{Version: existing.Member.Version, AllocationInput: auth.AllocationInput{RelayQuota: req.RelayQuota, SubscriptionQuota: auth.QuotaConfig{LimitBytes: 1024, ResetDay: 1}}}
		conflict(f.request("PUT", "/api/v1/members/"+existing.Member.ID+"/allocation", edit, true), "service_meter_permission_denied")
		detail, err := f.store.MemberDetail(ctx, "user", existing.Member.ID)
		if err != nil || detail.SubscriptionQuota.LimitBytes != 0 || len(detail.Subscription.Services) != 1 {
			t.Fatal("permission denial changed existing allocation")
		}
		if _, ok := singboxE2ESubscription(t, f, existing.FormatURLs[subscription.Generic]); !ok {
			t.Fatal("unlimited service no longer exportable")
		}
		if pid() != process || engine().DesiredRevision != initial.DesiredRevision || !connect() {
			t.Fatal("permission denial interrupted engine")
		}
		await("permission diagnosis", func() bool { return f.gate.AgentHealth(enrollment.ID).ServiceMeter == expected })
		t.Logf("sing-box %s, no NET_ADMIN: both finite writes rejected (409), unlimited export OK, PID %s and revision %d unchanged", version, process, initial.ObservedRevision)
		// A previous Panel may already have persisted a finite assignment
		// without a baseline. Protect that assignment even before the mask
		// is confirmed, and allow the admin to maintain the existing cap.
		if _, err := db.ExecContext(ctx, `UPDATE user_quotas SET limit_bytes=2048 WHERE user_id=? AND kind='subscription'`, existing.Member.ID); err != nil {
			t.Fatal(err)
		}
		if _, ok := singboxE2ESubscription(t, f, existing.FormatURLs[subscription.Generic]); ok {
			t.Fatal("legacy assignment without a baseline was exported")
		}
		decodeResponse[auth.MemberAllocation](t, f.request("PUT", "/api/v1/members/"+existing.Member.ID+"/allocation", edit, true), 200)
		await("legacy quota protection", func() bool {
			e := engine()
			return e.Status == "stopped" && e.QuotaPaused && !e.QuotaSyncPending && e.QuotaPauses[service.ID] == expected && pid() == ""
		})
		conflict(f.request("POST", path+"/actions", proxy.Action{Operation: "engine.start", IdempotencyKey: "legacy-start-denied", Confirm: true}, true), "engine_quota_paused")
		page, err := f.store.NodeMeterHealth(ctx, "user", enrollment.ID, 10, 0)
		if err != nil || page.AffectedUsers != 1 || page.AffectedLines != 1 || len(page.Items) != 1 ||
			page.Items[0].Reason != expected || page.Items[0].SampledAt != nil || connect() {
			t.Fatal("missing meter not reflected in listener state and health")
		}
		t.Log("legacy finite fixture: no baseline, export and start blocked, listener closed, permission diagnosis visible")
		return
	}
	member := decodeResponse[subscription.MemberOnboardResponse](t, res, 201)
	client, ok := singboxE2ESubscription(t, f, member.FormatURLs[subscription.Generic])
	if !ok || member.Member.SubscriptionQuota.UsedBytes != 0 || member.Member.Subscription.Services[0].MeterSampledAt == "" {
		t.Fatal("fresh baseline missing at activation")
	}
	if pid() != process || engine().DesiredRevision != initial.DesiredRevision {
		t.Fatal("meter activation restarted engine")
	}
	t.Logf("sing-box %s, %s: baseline committed with link, immediate export OK, same PID %s and revision %d", version, client.Protocol, process, initial.ObservedRevision)
	if client.Protocol == "vless" {
		client = quotaTCPClient(t, ctx, binary, client)
	}
	if err := singboxE2EProxy(ctx, client, startSingboxE2EEcho(t)); err != nil {
		t.Fatal(err)
	}
	t.Log("authenticated proxy round trip to loopback echo OK")
	if !initial.SingboxAdmissionCapable {
		t.Fatal("online quota protection not negotiated")
	}
	stable := func(want string, revision int64) proxy.Engine {
		t.Helper()
		e := engine()
		if e.Status != "running" || e.RunIntent != "running" || e.ObservedRevision != revision || e.DesiredRevision != revision || pid() != want || e.QuotaAdmissionError != "" {
			t.Fatalf("unexpected engine state after quota change: status=%q intent=%q revisions=%d/%d process=%s want=%s error=%q", e.Status, e.RunIntent, e.ObservedRevision, e.DesiredRevision, pid(), want, e.QuotaAdmissionError)
		}
		return e
	}
	await("all listeners held", func() bool {
		e := stable(process, initial.ObservedRevision)
		return e.QuotaPaused && !e.QuotaSyncPending && !connect()
	})
	detail, err := f.store.MemberDetail(ctx, "user", member.Member.ID)
	if err != nil || detail.SubscriptionQuota.UsedBytes < 1024 || connect() {
		t.Fatal("traffic did not enforce quota")
	}
	assertMeterHistory(t, db, member.Member.ID, "subscription", false)
	if _, ok := singboxE2ESubscription(t, f, member.FormatURLs[subscription.Generic]); ok {
		t.Fatal("exhausted subscription exported")
	}
	conflict(f.request("POST", path+"/actions", proxy.Action{Operation: "engine.start", IdempotencyKey: "invalid-start", Confirm: true}, true), "engine_quota_paused")
	t.Logf("measured %d bytes, all users paused with original PID and start time %s, export blocked and engine.start rejected (409)", detail.SubscriptionQuota.UsedBytes, process)
	update := func(limit int64) {
		t.Helper()
		current, err := f.store.MemberDetail(ctx, "user", member.Member.ID)
		if err != nil {
			t.Fatal(err)
		}
		edit := auth.MemberEdit{Version: current.Version, AllocationInput: auth.AllocationInput{RelayQuota: req.RelayQuota, SubscriptionQuota: auth.QuotaConfig{LimitBytes: limit, ResetDay: 1}}}
		decodeResponse[auth.MemberAllocation](t, f.request("PUT", "/api/v1/members/"+member.Member.ID+"/allocation", edit, true), 200)
	}
	update(1 << 30)
	await("automatic resume", func() bool {
		e := stable(process, initial.ObservedRevision)
		return !e.QuotaPaused && !e.QuotaSyncPending && connect()
	})
	if singboxE2EProxy(ctx, client, startSingboxE2EEcho(t)) != nil {
		t.Fatal("original credential did not resume")
	}
	// A manual stop must win over subsequent quota changes.
	update(1)
	await("pause before manual stop", func() bool {
		e := stable(process, initial.ObservedRevision)
		return e.QuotaPaused && !e.QuotaSyncPending && e.SyncState == "synced" && !connect()
	})
	act("engine.stop", "manual-stop")
	stopped := engine()
	if stopped.RunIntent != "stopped" || stopped.Status != "stopped" || pid() != "" {
		t.Fatal("manual stop not confirmed")
	}
	for i := range 3 {
		if i > 0 {
			update(1)
			await("mask while stopped", func() bool {
				e := engine()
				return e.ObservedRevision == stopped.ObservedRevision && e.SyncState == "synced" && e.Status == "stopped" && e.QuotaPaused && !e.QuotaSyncPending
			})
		}
		masked := engine()
		update(1 << 30)
		await("unmask while stopped", func() bool {
			e := engine()
			return e.ObservedRevision == masked.ObservedRevision && !e.QuotaSyncPending && len(e.QuotaPauses) == 0 && !e.QuotaPaused && e.ObservedRevision == e.DesiredRevision && e.SyncState == "synced"
		})
		stopped = engine()
		currentPID, open := pid(), connect()
		if stopped.RunIntent != "stopped" || stopped.Status != "stopped" || currentPID != "" || open {
			t.Fatalf("after recovery: intent=%s status=%s revision=%d pid=%q listening=%v", stopped.RunIntent, stopped.Status, stopped.ObservedRevision, currentPID, open)
		}
		t.Logf("manual stop preserved for confirmed revisions %d -> %d, no PID or listener", masked.ObservedRevision, stopped.ObservedRevision)
	}
	act("engine.start", "manual-start")
	if pid() == "" || !connect() {
		t.Fatal("manual restart after unmask failed")
	}
	t.Log("automatic resume OK, manual stop persisted across quota pause and recovery, explicit restart OK")

	secondPort := freeSingboxE2EPort(t)
	second := proxy.Service{ID: "second", Name: "Second", Protocol: "socks5", Enabled: true, ListenHost: "127.0.0.1", ListenPort: secondPort, PublicHost: "127.0.0.1", PublicPort: secondPort}
	draft = decodeResponse[proxy.Draft](t, f.request("PUT", path+"/draft", EngineDraftRequest{Version: engine().Draft.Version, Services: []proxy.Service{service, second}}, true), 200)
	act("engine.apply", "publish-second-listener")
	before, beforePID := engine(), pid()
	req.Username, req.SubscriptionQuota.LimitBytes = "second-user", 0
	req.Subscription.Services = []subscription.ServiceRef{{NodeID: enrollment.ID, EngineID: id, ServiceID: second.ID}}
	other := decodeResponse[subscription.MemberOnboardResponse](t, f.request("POST", "/api/v1/members", req, true), 201)
	edit := auth.MemberEdit{Version: other.Member.Version, AllocationInput: auth.AllocationInput{RelayQuota: req.RelayQuota, SubscriptionQuota: auth.QuotaConfig{LimitBytes: 1 << 30, ResetDay: 1}}}
	allocation := decodeResponse[auth.MemberAllocation](t, f.request("PUT", "/api/v1/members/"+other.Member.ID+"/allocation", edit, true), 200)
	if allocation.SubscriptionQuota.LimitBytes != 1<<30 {
		t.Fatal("unlimited-to-finite change not committed")
	}
	otherClient, ok := singboxE2ESubscription(t, f, other.FormatURLs[subscription.Generic])
	if !ok || otherClient.Port != secondPort || beforePID == "" || pid() != beforePID || engine().DesiredRevision != before.DesiredRevision {
		t.Fatal("second activation restarted the engine or returned the wrong endpoint")
	}
	t.Log("second user's unlimited-to-finite change committed without a restart")
	original, ok := singboxE2ESubscription(t, f, member.FormatURLs[subscription.Generic])
	if !ok {
		t.Fatal("missing original subscription after publish")
	}
	if original.Protocol == "vless" {
		original = quotaTCPClient(t, ctx, binary, original)
	}
	upstream := startSingboxE2EEchoWithTimeout(t, 90*time.Second)
	reconnect := true
	exerciseSingboxIsolation(t, ctx, original, otherClient, func(paused bool) {
		if paused && reconnect {
			lose.Store(true)
		}
		if paused {
			update(1)
		} else {
			update(1 << 30)
		}
		if paused && reconnect {
			reconnect = false
			var seq uint64
			select {
			case seq = <-lost:
			case <-time.After(10 * time.Second):
				t.Fatal("expected a dropped quota receipt")
			}
			stopAgent()
			await("Agent disconnect", func() bool { return f.gate.AgentHealth(enrollment.ID).ConnectedAt == nil })
			if connect() || pid() != beforePID || !engine().QuotaSyncPending {
				t.Fatal("lost result failed to keep local hold or Panel uncertainty")
			}
			stopAgent = startSingboxE2EAgent(t, ctx, agent, config)
			await("read-only quota reconciliation", func() bool { return inspected.Load() == seq })
			t.Log("interrupted Agent after dropping the quota receipt, reconciled the original sequence by inspection")
		}
		await("partial quota transition", func() bool {
			e := stable(beforePID, before.ObservedRevision)
			return !e.QuotaPaused && !e.QuotaSyncPending && (e.QuotaPauses[service.ID] == "exhausted") == paused && connect() != paused
		})
		if _, ready := singboxE2ESubscription(t, f, member.FormatURLs[subscription.Generic]); ready == paused {
			t.Fatal("quota export fence")
		}
		if paused {
			held, err := f.store.MemberDetail(ctx, "user", member.Member.ID)
			if err != nil {
				t.Fatal(err)
			}
			for range 5 {
				if connect() {
					t.Fatal("paused TCP listener accepted a connection")
				}
			}
			time.Sleep(1200 * time.Millisecond)
			after, err := f.store.MemberDetail(ctx, "user", member.Member.ID)
			if err != nil || after.SubscriptionQuota.UsedBytes != held.SubscriptionQuota.UsedBytes {
				t.Fatal("charged during quota hold")
			}
		}
	}, upstream)
	t.Logf("unchanged PID:start_ticks %s and revision %d through all partial holds and releases", beforePID, before.ObservedRevision)
	otherClient, ok = singboxE2ESubscription(t, f, other.FormatURLs[subscription.Generic])
	if !ok || otherClient.Port != secondPort || singboxE2EProxy(ctx, otherClient, startSingboxE2EEcho(t)) != nil {
		t.Fatal("the other user's subscription or proxy stopped working")
	}
	t.Log("partial quota hold preserved B export and authentication")
	act("engine.stop", "finish-test")
}

// The echo target is loopback. Use a single explicit outbound so a
// client's usual private-address bypass cannot accidentally pass the test.
func quotaTCPClient(t *testing.T, ctx context.Context, binary string, node subscription.ClientNode) subscription.ClientNode {
	t.Helper()
	local := subscription.ClientNode{Host: "127.0.0.1", Port: freeSingboxE2EPort(t), Username: "test", Password: auth.Random()}
	out := map[string]any{"type": node.Protocol, "server": node.Host, "server_port": node.Port}
	switch node.Protocol {
	case "vless":
		out["uuid"], out["flow"], out["network"] = node.UUID, "xtls-rprx-vision", "tcp"
		out["tls"] = map[string]any{"enabled": true, "server_name": node.ServerName, "utls": map[string]any{"enabled": true, "fingerprint": "chrome"}, "reality": map[string]any{"enabled": true, "public_key": node.PublicKey, "short_id": node.ShortID}}
	case "shadowsocks":
		out["method"], out["password"], out["network"] = node.Method, node.Password, "tcp"
	case "http":
		out["username"], out["password"] = node.Username, node.Password
	default:
		t.Fatal("unexpected TCP client protocol")
	}
	config := map[string]any{
		"inbounds":  []any{map[string]any{"type": "socks", "listen": local.Host, "listen_port": local.Port, "users": []any{map[string]string{"username": local.Username, "password": local.Password}}}},
		"outbounds": []any{out},
	}
	raw, err := json.Marshal(config)
	if err != nil {
		t.Fatal(err)
	}
	startQuotaClient(t, ctx, binary, raw, local.Port)
	return local
}

func startQuotaClient(t *testing.T, ctx context.Context, binary string, raw []byte, port int) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "client.json")
	if err := os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	child, stop := context.WithCancel(ctx)
	cmd := exec.CommandContext(child, binary, "run", "-c", path)
	if err := cmd.Start(); err != nil {
		stop()
		t.Fatal(err)
	}
	t.Cleanup(func() { stop(); _ = cmd.Wait() })
	for range 40 {
		c, err := net.DialTimeout("tcp4", fmt.Sprintf("127.0.0.1:%d", port), 100*time.Millisecond)
		if err == nil {
			c.Close()
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("local sing-box test client did not start")
}

// Keep two original sockets open without any reconnect code. One transmits
// continuously while the other remains idle until after the transitions.
func exerciseSingboxIsolation(t *testing.T, ctx context.Context, a, b subscription.ClientNode, transition func(bool), upstream string) {
	t.Helper()
	tunnel := func(client subscription.ClientNode, fn func(net.Conn)) {
		t.Helper()
		if err := singboxE2ETunnel(ctx, client, upstream, func(c net.Conn) error {
			if err := singboxE2ERoundTrip(c); err != nil {
				return err
			}
			if err := c.SetDeadline(time.Time{}); err != nil {
				return err
			}
			fn(c)
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	tunnel(b, func(idle net.Conn) {
		tunnel(b, func(live net.Conn) {
			done := make(chan struct{})
			result := make(chan error, 1)
			count := 0
			go func() {
				for {
					select {
					case <-done:
						result <- nil
						return
					case <-time.After(50 * time.Millisecond):
					}
					if err := live.SetDeadline(time.Now().Add(2 * time.Second)); err != nil {
						result <- err
						return
					}
					if err := singboxE2ERoundTrip(live); err != nil {
						result <- err
						return
					}
					count++
				}
			}()
			defer func() {
				close(done)
				if err := <-result; err != nil || count < 2 {
					t.Errorf("original live connection failed after %d echoes: %v", count, err)
				}
				if !t.Failed() {
					t.Logf("unrelated active socket completed %d echoes, idle socket survived; 3 cycles blocked both active and idle target sockets", count)
				}
			}()
			for cycle := 0; cycle < 3; cycle++ {
				tunnel(a, func(quiet net.Conn) {
					tunnel(a, func(old net.Conn) {
						transition(true)
						if err := old.SetDeadline(time.Now().Add(time.Second)); err != nil {
							t.Fatal(err)
						}
						if singboxE2ERoundTrip(old) == nil || singboxE2EProxy(ctx, a, upstream) == nil {
							t.Fatal("held user could still relay")
						}
						if err := singboxE2EProxy(ctx, b, upstream); err != nil {
							t.Fatalf("unrelated user failed to connect: %v", err)
						}
						transition(false)
						if err := singboxE2EProxy(ctx, a, upstream); err != nil {
							t.Fatalf("existing credential failed on release: %v", err)
						}
						if err := old.SetDeadline(time.Now().Add(time.Second)); err != nil {
							t.Fatal(err)
						}
						if singboxE2ERoundTrip(old) == nil {
							t.Fatal("closed flow revived after release")
						}
					})
					// This target connection never sent a packet while held.
					if err := quiet.SetDeadline(time.Now().Add(time.Second)); err != nil {
						t.Fatal(err)
					}
					if singboxE2ERoundTrip(quiet) == nil {
						t.Fatal("idle target connection survived the hold")
					}
				})
			}
			if err := idle.SetDeadline(time.Now().Add(2 * time.Second)); err != nil {
				t.Fatal(err)
			}
			if err := singboxE2ERoundTrip(idle); err != nil {
				t.Fatalf("idle socket did not survive: %v", err)
			}
		})
	})
}
