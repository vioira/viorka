package httpapi

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/vioira/viorka/internal/auth"
	"github.com/vioira/viorka/internal/proxy"
	"github.com/vioira/viorka/internal/subscription"
	v1 "github.com/vioira/viorka/protocol/v1"
)

const singboxE2ESupervisor = "/run/viorka-test-supervisor"
const singboxE2EUnit = "viorka-engine-sing-box.service"

func TestSingboxSharedAcrossRepositories(t *testing.T) {
	agent, engineBinary := os.Getenv("VIORKA_TEST_AGENT_BINARY"), os.Getenv("VIORKA_TEST_SINGBOX")
	if os.Getenv("VIORKA_TEST_SINGBOX_E2E") != "1" {
		t.Skip("run the dual-repository probe in its disposable loopback-only Linux container")
	}
	nics, err := net.Interfaces()
	if err != nil || len(nics) != 1 || nics[0].Name != "lo" || !filepath.IsAbs(agent) || !filepath.IsAbs(engineBinary) {
		t.Fatal("requires a disposable namespace with only loopback and two absolute binary paths")
	}
	if _, err := os.Stat(filepath.Join(singboxE2ESupervisor, "isolated")); err != nil {
		t.Fatal("the isolated supervisor fixture is missing")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Minute)
	defer cancel()
	text, err := exec.CommandContext(ctx, engineBinary, "version").Output()
	first, _, _ := strings.Cut(string(text), "\n")
	version, found := strings.CutPrefix(first, "sing-box version ")
	if err != nil || !found || !v1.EngineVersionSupported("sing-box", version) {
		t.Fatalf("requires a supported sing-box binary: %v", err)
	}

	type dispatchRecord struct {
		batch, action string
		changes       int
		settled       int
	}
	frames := make(chan dispatchRecord, 128)
	dropped := make(chan string, 1)
	var dropSync atomic.Bool
	relay := &telemetryReceiptProxy{
		panelFrame: func(env v1.Envelope) {
			if env.Type != "task.dispatch" {
				return
			}
			var task v1.TaskDispatch
			if json.Unmarshal(env.Payload, &task) == nil && task.Engine != nil && task.Engine.SingboxUsers != nil {
				batch := task.Engine.SingboxUsers
				frames <- dispatchRecord{batch.BatchID, batch.Action, len(batch.Changes), len(batch.Settled)}
			}
		},
		agentFrame: func(env v1.Envelope) bool {
			if env.Type != "task.result" {
				return false
			}
			var reply v1.TaskReply
			if json.Unmarshal(env.Payload, &reply) != nil || reply.Engine == nil || reply.Engine.SingboxUsers == nil {
				return false
			}
			result := reply.Engine.SingboxUsers
			if result.State == "applied" && len(result.Grants) == 2 && dropSync.CompareAndSwap(true, false) {
				dropped <- result.BatchID
				return true
			}
			return false
		},
	}
	f := setupConfiguredMiddleware(t, "admin", true, func(next http.Handler) http.Handler { return relay.wrap(t, next) })
	enrollment, err := f.agents.CreateEnrollment(ctx, "user", "sing-box e2e", "vps")
	if err != nil {
		t.Fatal(err)
	}
	telemetry := v1.DefaultTelemetrySettings()
	telemetry.CollectionSeconds, telemetry.HttpReportSeconds, telemetry.WssReportSeconds = 1, 30, 1
	if _, err = f.store.SaveTelemetrySettings(ctx, "user", enrollment.ID, telemetry); err != nil {
		t.Fatal(err)
	}
	const engineID = "singbox-e2e"
	conf := registerSingboxE2EAgent(t, ctx, agent, f, enrollment.Token)
	seedSingboxE2E(t, engineBinary, engineID, version)
	controlDB, err := sql.Open("sqlite", f.dbPath+"?_pragma=busy_timeout(3000)")
	if err != nil {
		t.Fatal(err)
	}
	defer controlDB.Close()
	if _, err = controlDB.ExecContext(ctx, `INSERT INTO engines(id,node_id,name,version,ownership,status,run_intent,desired_revision,observed_revision)
		VALUES(?,?,'sing-box',?,'managed','installed','running',1,1)`, engineID, enrollment.ID, version); err != nil {
		t.Fatal(err)
	}
	stopAgent := startSingboxE2EAgent(t, ctx, agent, conf)
	defer func() { stopAgent() }()
	await := func(label string, condition func() bool) {
		t.Helper()
		tick := time.NewTicker(100 * time.Millisecond)
		defer tick.Stop()
		for !condition() {
			select {
			case <-ctx.Done():
				t.Fatalf("timeout waiting for %s", label)
			case <-tick.C:
			}
		}
	}
	connected := func() bool {
		var ready bool
		err := controlDB.QueryRowContext(ctx, `SELECT agent_management_connected=1 AND singbox_users_capable=1 FROM nodes WHERE id=?`, enrollment.ID).Scan(&ready)
		return err == nil && ready
	}
	await("Agent capability", connected)
	enginePath := "/api/v1/engines/" + engineID
	readEngine := func() proxy.Engine {
		return decodeResponse[proxy.Engine](t, f.request("GET", enginePath, nil, true), 200)
	}
	act := func(action proxy.Action) {
		t.Helper()
		action.Confirm = true
		if action.Operation == "engine.apply" {
			action.ImpactSnapshot = decodeResponse[proxy.RelayImpactReview](t, f.request("GET", enginePath+"/relay-impacts", nil, true), 200).Snapshot
		}
		task := decodeResponse[TaskResponse](t, f.request("POST", enginePath+"/actions", action, true), 202)
		await(action.Operation, func() bool {
			view, err := f.store.Task(ctx, task.ID)
			if err == nil && view.State == "failed" {
				t.Fatalf("%s failed: %s (%s)", action.Operation, view.ErrorCode, view.Result)
			}
			return err == nil && view.State == "succeeded"
		})
	}
	enabled := true
	act(proxy.Action{Operation: "engine.apply", IdempotencyKey: "meter-opt-in", DraftVersion: readEngine().Draft.Version, SingboxMetering: &enabled})
	listenPort := freeSingboxE2EPort(t)
	const serviceID = "shared-socks"
	svc := proxy.Service{ID: serviceID, Name: "Shared SOCKS", Protocol: "socks5", Enabled: true, SharedUsers: true,
		ListenHost: "127.0.0.1", ListenPort: listenPort, PublicHost: "127.0.0.1", PublicPort: listenPort}
	draft := decodeResponse[proxy.Draft](t, f.request("PUT", enginePath+"/draft", EngineDraftRequest{
		Version: readEngine().Draft.Version, Services: []proxy.Service{svc},
	}, true), 200)
	act(proxy.Action{Operation: "engine.apply", IdempotencyKey: "publish-shared", DraftVersion: draft.Version})
	if engine := readEngine(); engine.Status != "running" || engine.RunIntent != "running" {
		t.Fatal("publishing the first enabled shared service did not start the configured engine")
	}
	if err := exec.CommandContext(ctx, "/usr/sbin/nft", "list", "table", "inet", "viorka_singbox_meter").Run(); err == nil {
		t.Fatal("meter rules appeared before first grant")
	}
	if c, err := net.DialTimeout("tcp4", fmt.Sprintf("127.0.0.1:%d", listenPort), time.Second); err == nil {
		c.Close()
		t.Fatal("zero-grant SOCKS listener is open")
	}
	ref := subscription.ServiceRef{NodeID: enrollment.ID, EngineID: engineID, ServiceID: serviceID}
	onboard := func(name string) subscription.MemberOnboardResponse {
		return decodeResponse[subscription.MemberOnboardResponse](t, f.request("POST", "/api/v1/members", subscription.MemberOnboardRequest{
			Username: name, RelayQuota: auth.QuotaConfig{ResetDay: 1},
			SubscriptionQuota: auth.QuotaConfig{ResetDay: 1},
			Subscription:      &subscription.MemberOnboardSubscription{Activate: true, Services: []subscription.ServiceRef{ref}},
		}, true), 201)
	}
	// Submit both authorization changes while the management socket is absent.
	// The real proxy and its ordinary supervisor remain running independently.
	stopAgent()
	await("management disconnect", func() bool { return !connected() })
	alice, bob := onboard("alice"), onboard("bob")
	before := singboxE2ERestarts(t)
	if err := os.WriteFile(filepath.Join(singboxE2ESupervisor, "lose-next-restart-result"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	dropSync.Store(true)
	stopAgent = startSingboxE2EAgent(t, ctx, agent, conf)
	demand, err := f.gate.SubscribeTelemetry([]string{enrollment.ID})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { demand.Close(time.Now()) }()
	var lost string
	select {
	case lost = <-dropped:
	case <-ctx.Done():
		t.Fatal("the two grants were not applied as one batch")
	}
	if _, ready := singboxE2ESubscription(t, f, alice.FormatURLs[subscription.Generic]); ready {
		t.Fatal("subscriptions exported before the matching batch observation")
	}
	// Wait on the Panel's view. Polling both public links every 100 ms
	// exhausts their shared source IP budget before a lost reply recovers.
	exportable := func(id string) bool {
		member, err := f.store.MemberDetail(ctx, "user", id)
		if err != nil {
			t.Fatal(err)
		}
		return member.Subscription != nil && len(member.Subscription.Services) == 1 && member.Subscription.Services[0].Status == "available"
	}
	await("observed batch and both subscriptions", func() bool {
		return exportable(alice.Member.ID) && exportable(bob.Member.ID)
	})
	var clients [2]subscription.ClientNode
	for i, member := range []subscription.MemberOnboardResponse{alice, bob} {
		var ready bool
		clients[i], ready = singboxE2ESubscription(t, f, member.FormatURLs[subscription.Generic])
		if !ready {
			t.Fatal("observed shared grant was not exported")
		}
	}
	if singboxE2ERestarts(t)-before != 1 || clients[0].Username == clients[1].Username || clients[0].Password == clients[1].Password {
		t.Fatal("initial batch restarted more than once or shared personal credentials")
	}
	foundSync, foundInspect := false, false
	for len(frames) > 0 {
		frame := <-frames
		foundSync = foundSync || frame.batch == lost && frame.action == "sync" && frame.changes == 2
		foundInspect = foundInspect || frame.batch == lost && frame.action == "inspect"
	}
	if !foundSync || !foundInspect {
		t.Fatal("lost batch result was not recovered by read-only inspection")
	}
	upstream := startSingboxE2EEcho(t)
	for _, client := range clients {
		if err := singboxE2EProxy(ctx, client, upstream); err != nil {
			t.Fatalf("real authenticated proxy request failed: %v", err)
		}
	}
	usage := func(member string) int64 {
		var used int64
		_ = controlDB.QueryRowContext(ctx, `SELECT used_bytes FROM user_quotas WHERE user_id=? AND kind='subscription'`, member).Scan(&used)
		return used
	}
	await("two independent telemetry observations", func() bool { return usage(alice.Member.ID) >= 2048 && usage(bob.Member.ID) >= 2048 })
	assertMeterHistory(t, controlDB, alice.Member.ID, "subscription", true)
	assertMeterHistory(t, controlDB, bob.Member.ID, "subscription", true)
	t.Log("one shared batch restarted sing-box once despite the supervisor error and dropped WSS result")
	baseline := readEngine()
	if !baseline.SingboxAdmissionCapable {
		t.Fatal("missing shared quota capability")
	}
	restartCount, process := singboxE2ERestarts(t), quotaProcessID(t)
	if process == "" {
		t.Fatal("missing shared process identity")
	}
	var initialVersion, initialCredential int64
	if err := controlDB.QueryRowContext(ctx, "SELECT version,credential_version FROM shared_user_grants WHERE user_id=?", alice.Member.ID).Scan(&initialVersion, &initialCredential); err != nil {
		t.Fatal(err)
	}
	changeQuota := func(held bool) {
		t.Helper()
		current, err := f.store.MemberDetail(ctx, "user", alice.Member.ID)
		if err != nil {
			t.Fatal(err)
		}
		limit := int64(1 << 30)
		if held {
			limit = 1
		}
		edit := auth.MemberEdit{Version: current.Version, AllocationInput: auth.AllocationInput{RelayQuota: auth.QuotaConfig{ResetDay: 1}, SubscriptionQuota: auth.QuotaConfig{ResetDay: 1, LimitBytes: limit}}}
		decodeResponse[auth.MemberAllocation](t, f.request("PUT", "/api/v1/members/"+alice.Member.ID+"/allocation", edit, true), 200)
		await("shared quota decision", func() bool {
			e, err := f.store.Engine(ctx, "user", engineID)
			if err != nil {
				t.Fatal(err)
			}
			if e.QuotaAdmissionError != "" || e.Status != "running" || e.ObservedRevision != baseline.ObservedRevision || e.DesiredRevision != baseline.DesiredRevision || singboxE2ERestarts(t) != restartCount || quotaProcessID(t) != process {
				t.Fatalf("unexpected shared quota state: error=%q, status=%s revision=%d restarts=%d", e.QuotaAdmissionError, e.Status, e.ObservedRevision, singboxE2ERestarts(t))
			}
			return !e.QuotaSyncPending && (e.QuotaSharedPaused == 1) == held && exportable(alice.Member.ID) != held && exportable(bob.Member.ID)
		})
		var valid bool
		if err := controlDB.QueryRowContext(ctx, "SELECT version=? AND credential_version=? AND desired_present=1 AND observed_present=1 FROM shared_user_grants WHERE user_id=?", initialVersion, initialCredential, alice.Member.ID).Scan(&valid); err != nil || !valid {
			t.Fatal("temporary hold changed the shared grant")
		}
		if held {
			before := usage(alice.Member.ID)
			time.Sleep(1250 * time.Millisecond)
			if usage(alice.Member.ID) != before {
				t.Fatal("charged for held shared grant")
			}
		}
	}
	exerciseSingboxIsolation(t, ctx, clients[0], clients[1], changeQuota, startSingboxE2EEchoWithTimeout(t, 90*time.Second))
	t.Logf("three shared quota cycles at %s, same PID:start_ticks %s, unchanged grants, original credentials and B connections preserved", baseline.Version, process)

	// Separate intentional cold start, outside the connection continuity test.
	// No Agent or Panel can reinstall the policy before the first user dials.
	changeQuota(true)
	stopAgent()
	singboxE2ESupervisorCommand(t, ctx, "stop")
	if err := exec.CommandContext(ctx, "/usr/sbin/nft", "delete", "table", "inet", "viorka_singbox_admission").Run(); err != nil {
		t.Fatal(err)
	}
	coldStart := func() {
		t.Helper()
		// A supervisor accepting start is not a readiness signal. Probe
		// from the first dial. Only connection refusal while starting can
		// be retried for B. Successful A traffic always fails the test.
		started := time.Now()
		launch, stop := context.WithTimeout(ctx, 8*time.Second)
		defer stop()
		result := make(chan error, 1)
		go func() { result <- exec.CommandContext(launch, "/usr/bin/systemctl", "start", singboxE2EUnit).Run() }()
		refusals := 0
		for {
			if err := singboxE2EProxy(launch, clients[0], upstream); err == nil {
				t.Fatal("A forwarded during cold start")
			}
			err := singboxE2EProxy(launch, clients[1], upstream)
			if err == nil {
				break
			}
			if !errors.Is(err, syscall.ECONNREFUSED) || launch.Err() != nil {
				t.Fatalf("B failed during cold start after %d refusals: %v", refusals, err)
			}
			refusals++
			time.Sleep(10 * time.Millisecond)
		}
		latency := time.Since(started)
		if err := <-result; err != nil {
			t.Fatal(err)
		}
		if singboxE2EProxy(ctx, clients[0], upstream) == nil {
			t.Fatal("A forwarded once B was ready")
		}
		t.Logf("cold start verified A denied throughout, B ready in %v after %d pre-listen refusals", latency, refusals)
	}
	coldStart()
	if err := exec.CommandContext(ctx, "/usr/sbin/nft", "list", "set", "inet", "viorka_singbox_admission", "blocked_marks").Run(); err != nil {
		t.Fatalf("missing pre-start protection: %v", err)
	}
	newProcess := quotaProcessID(t)
	if newProcess == "" || newProcess == process {
		t.Fatal("fixture did not perform a cold start")
	}
	restartCount, process = singboxE2ERestarts(t), newProcess
	stopAgent = startSingboxE2EAgent(t, ctx, agent, conf)
	await("cold-start admission reconciliation", func() bool {
		e := readEngine()
		return e.QuotaAdmissionState == "blocked" && exportable(bob.Member.ID) && !exportable(alice.Member.ID)
	})
	changeQuota(false)
	t.Log("intentional cold start restored A's hold before Agent reconnect, B forwarded, release kept the new process")
	beforeTail := usage(alice.Member.ID)
	if err := singboxE2EProxy(ctx, clients[0], upstream); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(singboxE2ESupervisor, "fail-next-restart"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	revoked := f.request("DELETE", "/api/v1/members/"+alice.Member.ID+"/grants/"+engineID+"/"+serviceID, nil, true)
	if revoked.StatusCode != 200 {
		t.Fatalf("remove grant: %d %s", revoked.StatusCode, read(revoked))
	}
	revoked.Body.Close()
	settlement := false
	await("tail settlement and safe rollback", func() bool {
		for len(frames) > 0 {
			frame := <-frames
			settlement = settlement || frame.action == "settle" && frame.settled == 1
		}
		var committed bool
		_ = controlDB.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM singbox_grant_meters WHERE user_id=? AND final=1 AND settled=1 AND missing=0)`, alice.Member.ID).Scan(&committed)
		return settlement && committed && usage(alice.Member.ID) > beforeTail &&
			singboxE2EProxy(ctx, clients[0], upstream) != nil && singboxE2EProxy(ctx, clients[1], upstream) == nil
	})
	if _, ready := singboxE2ESubscription(t, f, alice.FormatURLs[subscription.Generic]); ready {
		t.Fatal("revoked credentials were exported during rollback")
	}
	assertMeterHistory(t, controlDB, alice.Member.ID, "subscription", true)
	var oldGeneration string
	if err := controlDB.QueryRowContext(ctx, `SELECT generation FROM singbox_grant_meters WHERE user_id=? AND active=1`, bob.Member.ID).Scan(&oldGeneration); err != nil {
		t.Fatal(err)
	}
	stopAgent()
	singboxE2ESupervisorCommand(t, ctx, "stop")
	if out, err := exec.CommandContext(ctx, "/usr/sbin/nft", "delete", "table", "inet", "viorka_singbox_meter").CombinedOutput(); err != nil {
		t.Fatalf("remove disposable meter table: %v %s", err, out)
	}
	coldStart()
	if out, err := exec.CommandContext(ctx, "/usr/sbin/nft", "list", "table", "inet", "viorka_singbox_meter").CombinedOutput(); err != nil || !bytes.Contains(out, []byte("counter")) {
		t.Fatalf("pre-start did not restore real counter rules: %v", err)
	}
	before = singboxE2ERestarts(t)
	stopAgent = startSingboxE2EAgent(t, ctx, agent, conf)
	await("cold-start epoch and usable subscription", func() bool {
		var generation string
		var gap bool
		err := controlDB.QueryRowContext(ctx, `SELECT generation,gap FROM singbox_grant_meters WHERE user_id=? AND active=1`, bob.Member.ID).Scan(&generation, &gap)
		return err == nil && generation != oldGeneration && gap && exportable(bob.Member.ID)
	})
	if _, ready := singboxE2ESubscription(t, f, bob.FormatURLs[subscription.Generic]); !ready {
		t.Fatal("cold-start generation did not restore subscription export")
	}
	if singboxE2ERestarts(t) != before {
		t.Fatal("confirming a cold-start generation restarted sing-box")
	}
	t.Log("startup failure preserved withdrawal, tail settlement committed, and cold start restored rules with Agent stopped")

	revoked = f.request("DELETE", "/api/v1/members/"+bob.Member.ID+"/grants/"+engineID+"/"+serviceID, nil, true)
	if revoked.StatusCode != 200 {
		t.Fatalf("remove the last grant: %d %s", revoked.StatusCode, read(revoked))
	}
	revoked.Body.Close()
	await("last grant and tail drained", func() bool { return readEngine().SingboxMeteringDrained })
	draft = readEngine().Draft
	draft.Services[0].Enabled = false
	draft = decodeResponse[proxy.Draft](t, f.request("PUT", enginePath+"/draft", EngineDraftRequest{
		Version: draft.Version, Services: draft.Services, Routing: draft.Routing,
	}, true), 200)
	act(proxy.Action{Operation: "engine.apply", IdempotencyKey: "pause-withdrawn-entry", DraftVersion: draft.Version})
	enabled = false
	act(proxy.Action{Operation: "engine.apply", IdempotencyKey: "meter-opt-out", DraftVersion: readEngine().Draft.Version, SingboxMetering: &enabled})
	if readEngine().SingboxMetering || exec.CommandContext(ctx, "/usr/sbin/nft", "list", "table", "inet", "viorka_singbox_meter").Run() == nil {
		t.Fatal("completed opt-out did not clear metering")
	}
	t.Log("the last grant drained before the opt-out removed the dedicated ruleset")
}

func seedInstalledSingbox(t *testing.T, binary, id, version string) {
	t.Helper()
	const parent = "/var/lib/viorka-engines"
	if err := os.Mkdir(parent, 0700); err != nil {
		t.Fatalf("refuse to use an existing managed engine root: %v", err)
	}
	dir := filepath.Join(parent, "sing-box")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(binary)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(dir, "sing-box"), data, 0700); err != nil {
		t.Fatal(err)
	}
	state, _ := json.Marshal(struct {
		ID        string           `json:"engine_id"`
		Installed bool             `json:"installed"`
		Command   v1.EngineCommand `json:"command"`
	}{id, true, v1.EngineCommand{Name: "sing-box", Version: version, Revision: 1, RunIntent: "running", Services: []*v1.EngineService{}}})
	if err := os.WriteFile(filepath.Join(dir, "state.json"), state, 0600); err != nil {
		t.Fatal(err)
	}
}

func seedSingboxE2E(t *testing.T, binary, id, version string) {
	t.Helper()
	seedInstalledSingbox(t, binary, id, version)
	// The Agent distinguishes container-native supervision from systemd
	// inside Docker by this socket. The isolated systemctl fixture
	// handles all service operations, including fault injection.
	manager, err := net.Listen("unix", "/run/systemd/private")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = manager.Close() })
	unit := []byte(`# Managed exclusively by Viorka Agent
[Unit]
Description=Viorka managed sing-box
After=network-online.target
Wants=network-online.target
StartLimitIntervalSec=120
StartLimitBurst=3
[Service]
Type=simple
ExecStart=/var/lib/viorka-engines/sing-box/sing-box run -C /var/lib/viorka-engines/sing-box/conf.d
Restart=on-failure
RestartSec=10
TimeoutStopSec=15
UMask=0077
NoNewPrivileges=true
LimitNOFILE=65536
StandardOutput=null
StandardError=null
[Install]
WantedBy=multi-user.target
`)
	if err := os.WriteFile(filepath.Join("/etc/systemd/system", singboxE2EUnit), unit, 0644); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = exec.Command("/usr/bin/systemctl", "stop", singboxE2EUnit).Run() })
}

func registerSingboxE2EAgent(t *testing.T, ctx context.Context, binary string, f *fixture, token string) string {
	t.Helper()
	dir := t.TempDir()
	ca, config := filepath.Join(dir, "ca.pem"), filepath.Join(dir, "agent.json")
	if err := os.WriteFile(ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: f.server.Certificate().Raw}), 0600); err != nil {
		t.Fatal(err)
	}
	data, _ := json.Marshal(map[string]any{"panel_url": f.server.URL, "node_name": "singbox-e2e", "state_dir": filepath.Join(dir, "state"), "ca_file": ca, "telemetry_v3": true})
	if err := os.WriteFile(config, data, 0600); err != nil {
		t.Fatal(err)
	}
	command := exec.CommandContext(ctx, binary, "register", "--config", config, "--token-stdin")
	command.Stdin = strings.NewReader(token + "\n")
	if out, err := command.CombinedOutput(); err != nil {
		t.Fatalf("Agent registration: %v: %s", err, out)
	}
	return config
}

func startSingboxE2EAgent(t *testing.T, ctx context.Context, binary, config string) func() {
	t.Helper()
	processContext, cancel := context.WithCancel(ctx)
	command := exec.CommandContext(processContext, binary, "run", "--config", config)
	log, err := os.Create(filepath.Join(t.TempDir(), "agent.log"))
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	bounded := &telemetryTestLog{file: log, remaining: 2 << 20}
	command.Stdout, command.Stderr = bounded, bounded
	if err := command.Start(); err != nil {
		log.Close()
		cancel()
		t.Fatal(err)
	}
	var once sync.Once
	return func() {
		once.Do(func() {
			cancel()
			_ = command.Wait()
			_ = log.Close()
			if t.Failed() {
				if data, err := os.ReadFile(log.Name()); err == nil {
					t.Logf("Agent diagnostics: %s", data)
				}
			}
		})
	}
}

func freeSingboxE2EPort(t *testing.T) int {
	t.Helper()
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port
}

func startSingboxE2EEcho(t *testing.T) string {
	t.Helper()
	return startSingboxE2EEchoWithTimeout(t, time.Second)
}

func startSingboxE2EEchoWithTimeout(t *testing.T, timeout time.Duration) string {
	t.Helper()
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	go func() {
		for {
			conn, err := l.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				_ = c.SetDeadline(time.Now().Add(timeout))
				_, _ = io.Copy(c, c)
			}(conn)
		}
	}()
	return l.Addr().String()
}

func singboxE2ESubscription(t *testing.T, f *fixture, url string) (subscription.ClientNode, bool) {
	t.Helper()
	if url == "" {
		t.Fatal("missing subscription URL")
	}
	res, err := f.server.Client().Get(url)
	if err != nil {
		t.Fatalf("subscription fetch failed (%T)", err)
	}
	status, body := res.StatusCode, read(res)
	if status != http.StatusOK {
		var problem struct {
			Code string `json:"code"`
		}
		if json.Unmarshal([]byte(body), &problem) != nil ||
			!(status == http.StatusConflict && problem.Code == "subscription_no_services" ||
				status == http.StatusForbidden && problem.Code == "subscription_forbidden") {
			t.Fatalf("unexpected subscription download failure (HTTP %d)", status)
		}
		return subscription.ClientNode{}, false
	}
	link, err := base64.StdEncoding.DecodeString(strings.TrimSpace(body))
	if err != nil {
		t.Fatal("invalid subscription body")
	}
	client, err := subscription.ParseClientLink(strings.TrimSpace(string(link)))
	if err != nil {
		t.Fatal("invalid published proxy link")
	}
	return client, true
}

func singboxE2EProxy(ctx context.Context, node subscription.ClientNode, target string) error {
	return singboxE2ETunnel(ctx, node, target, singboxE2ERoundTrip)
}

func singboxE2ETunnel(ctx context.Context, node subscription.ClientNode, target string, test func(net.Conn) error) error {
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	dialer := net.Dialer{Timeout: 400 * time.Millisecond}
	c, err := dialer.DialContext(ctx, "tcp4", fmt.Sprintf("%s:%d", node.Host, node.Port))
	if err != nil {
		return err
	}
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(time.Second))
	if err := socksE2EExchange(c, []byte{5, 1, 2}, []byte{5, 2}); err != nil {
		return err
	}
	if len(node.Username) > 255 || len(node.Password) > 255 {
		return fmt.Errorf("invalid credential length")
	}
	auth := append([]byte{1, byte(len(node.Username))}, node.Username...)
	auth = append(append(auth, byte(len(node.Password))), node.Password...)
	if err := socksE2EExchange(c, auth, []byte{1, 0}); err != nil {
		return err
	}
	address, err := netip.ParseAddrPort(target)
	if err != nil || !address.Addr().Is4() {
		return fmt.Errorf("invalid loopback echo endpoint")
	}
	addr := address.Addr().As4()
	request := append([]byte{5, 1, 0, 1}, addr[:]...)
	request = append(request, byte(address.Port()>>8), byte(address.Port()))
	if _, err := c.Write(request); err != nil {
		return err
	}
	var reply [4]byte
	if _, err := io.ReadFull(c, reply[:]); err != nil {
		return err
	}
	if reply[0] != 5 || reply[1] != 0 || reply[3] != 1 {
		return fmt.Errorf("IPv4 proxy connection was rejected")
	}
	if _, err := io.CopyN(io.Discard, c, 6); err != nil {
		return err
	}
	return test(c)
}

func singboxE2ERoundTrip(c net.Conn) error {
	payload := bytes.Repeat([]byte("abcdefgh"), 128)
	if _, err := c.Write(payload); err != nil {
		return err
	}
	echo := make([]byte, len(payload))
	if _, err := io.ReadFull(c, echo); err != nil {
		return err
	}
	if !bytes.Equal(payload, echo) {
		return fmt.Errorf("unexpected echo payload")
	}
	return nil
}

func socksE2EExchange(c net.Conn, request, expected []byte) error {
	if _, err := c.Write(request); err != nil {
		return err
	}
	reply := make([]byte, len(expected))
	if _, err := io.ReadFull(c, reply); err != nil {
		return err
	}
	if !bytes.Equal(reply, expected) {
		return fmt.Errorf("SOCKS authentication was rejected")
	}
	return nil
}

func singboxE2ERestarts(t *testing.T) int {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(singboxE2ESupervisor, "restarts"))
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return bytes.Count(data, []byte("restart\n"))
}

func singboxE2ESupervisorCommand(t *testing.T, ctx context.Context, op string) {
	t.Helper()
	if out, err := exec.CommandContext(ctx, "/usr/bin/systemctl", op, singboxE2EUnit).CombinedOutput(); err != nil {
		t.Fatalf("test supervisor %s: %v %s", op, err, out)
	}
}
