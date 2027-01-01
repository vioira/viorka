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
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/vioira/viorka/internal/auth"
	"github.com/vioira/viorka/internal/monitoring"
	"github.com/vioira/viorka/internal/scheduler"
	v1 "github.com/vioira/viorka/protocol/v1"
)

// Opt-in cross-repository test: build the real Agent CLI and supply its absolute
// path. No module replacement or test-only Agent implementation is used.
func TestTelemetryAgentProcess(t *testing.T)                 { testTelemetryAgentProcess(t, false, 0) }
func TestTelemetryAgentProcessManagementOutage(t *testing.T) { testTelemetryAgentProcess(t, true, 0) }
func TestTelemetryAgentProcessProbeOnly(t *testing.T) {
	testTelemetryAgentProcessFault(t, false, 0, processFault{probeOnly: true})
}
func TestTelemetryAgentProcessTrafficSchedule(t *testing.T) {
	testTelemetryAgentProcessFault(t, false, 0, processFault{probeOnly: true, trafficSchedule: true})
}
func TestTelemetryAgentProcessSingleWebSocket(t *testing.T) {
	testTelemetryAgentProcessFault(t, false, 0, processFault{singleWebSocket: true})
}
func TestTelemetryAgentProcessHandshakeRetry(t *testing.T) {
	testTelemetryAgentProcessFault(t, false, 0, processFault{singleWebSocket: true, rateLimitFirst: true})
}

func testTelemetryAgentProcess(t *testing.T, outage bool, soak time.Duration) {
	testTelemetryAgentProcessFault(t, outage, soak, processFault{})
}
func TestTelemetryAgentProcessRefusalsAndTasks(t *testing.T) {
	testTelemetryAgentProcessFault(t, false, 0, processFault{refuseUploads: true})
}

func TestTelemetryAgentProcessThirtyPointBatch(t *testing.T) {
	testTelemetryAgentProcessFault(t, false, 0, processFault{steadyBatch: true})
}

func TestTelemetryAgentProcessLostWSSReceipt(t *testing.T) {
	testTelemetryAgentProcessFault(t, false, 0, processFault{loseWSSReceipt: true})
}

func TestTelemetryAgentProcessExpandedProbes(t *testing.T) {
	testTelemetryAgentProcessFault(t, false, 0, processFault{expandedProbes: true})
}

func TestTelemetryAgentProcessICMPProbes(t *testing.T) {
	testTelemetryAgentProcessFault(t, false, 0, processFault{icmpProbes: true})
}

type probePolicyCase struct {
	profile, source    string
	local, independent bool
	count              int
}

func TestTelemetryAgentProcessProbePolicy(t *testing.T) {
	if os.Getenv("VIORKA_TEST_REQUIRE_PROBE_STATUS") != "1" {
		t.Skip("set VIORKA_TEST_REQUIRE_PROBE_STATUS=1 with a current Agent binary")
	}
	_, probeOnly := agentProcessCLI(t)
	for _, tc := range []probePolicyCase{
		{source: "global", count: 1},
		{profile: "probe", source: "global", count: 1},
		{profile: "realm", source: "local"},
		{profile: "realm", source: "node", independent: true, count: 1},
		{profile: "sing-box", source: "local", local: true, count: 1},
		{profile: "xray", source: "local"},
	} {
		name := tc.profile
		if name == "" {
			name = "managed"
		}
		t.Run(name+"_"+tc.source, func(t *testing.T) {
			if probeOnly && tc.profile != "probe" {
				t.Skip("requires a managed Linux host")
			}
			t.Parallel()
			testTelemetryAgentProcessFault(t, false, 0, processFault{policy: &tc, probeOnly: tc.profile == "probe"})
		})
	}
}

type processFault struct {
	trafficSchedule                                                                                                    bool
	rateLimitFirst                                                                                                     bool
	refuseUploads, steadyBatch, loseWSSReceipt, expandedProbes, icmpProbes, singleWebSocket, dailyReconcile, probeOnly bool
	policy                                                                                                             *probePolicyCase
}

func testTelemetryAgentProcessFault(t *testing.T, outage bool, soak time.Duration, fault processFault) {
	binary, probeOnly := agentProcessCLI(t)
	fault.probeOnly = fault.probeOnly || probeOnly
	ctx, cancel := context.WithTimeout(context.Background(), soak+8*time.Minute)
	defer cancel()
	type acceptedFrame struct {
		batch   v1.TelemetryBatch
		receipt v1.TelemetryReceipt
		at      time.Time
	}
	accepted := make(chan acceptedFrame, 64)
	var posts atomic.Uint64
	var sessionsIssued, handshakes atomic.Uint64
	var renewals atomic.Uint64
	var refusing atomic.Bool
	refusals := make(chan time.Time, 4)
	var refusalCount atomic.Uint64
	var blocked atomic.Bool
	var denied atomic.Uint64
	var socketMu sync.Mutex
	var closeSocket context.CancelFunc
	var observedMu sync.Mutex
	observed := map[uint64]time.Time{}
	observe := func(batch v1.TelemetryBatch, receipt v1.TelemetryReceipt) {
		if fault.steadyBatch || fault.loseWSSReceipt || fault.dailyReconcile {
			select {
			case accepted <- acceptedFrame{batch, receipt, time.Now()}:
			default:
			}
		}
		if !fault.loseWSSReceipt {
			return
		}
		observedMu.Lock()
		defer observedMu.Unlock()
		for _, sample := range batch.Fast {
			if old, exists := observed[sample.Sequence]; exists && !old.Equal(sample.SampledAt) {
				t.Error("reused fast identity changed sampled_at")
			}
			if len(observed) >= 4096 {
				t.Error("test observation limit exceeded")
				return
			}
			observed[sample.Sequence] = sample.SampledAt
		}
	}
	relay := fault.dailyReconcile || fault.loseWSSReceipt || fault.steadyBatch || fault.refuseUploads || fault.singleWebSocket
	receiptProxy := &telemetryReceiptProxy{lost: make(chan lostTelemetryReceipt, 1), accepted: observe}
	if fault.singleWebSocket {
		receiptProxy.panelFrame = func(e v1.Envelope) {
			if e.Type == v1.SessionRenewedType {
				renewals.Add(1)
			}
		}
	}
	if fault.refuseUploads {
		receiptProxy.rejectMetrics = func(v1.TelemetryBatch) string {
			if !refusing.Load() {
				return ""
			}
			refusalCount.Add(1)
			select {
			case refusals <- time.Now():
			default:
			}
			return "overloaded"
		}
	}
	var f *fixture
	f = setupConfiguredMiddleware(t, "admin", true, func(next http.Handler) http.Handler {
		if relay {
			next = receiptProxy.wrap(t, next)
		}
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/api/v1/agents/metrics" {
				posts.Add(1)
			}
			if (fault.singleWebSocket || soak > 0) && r.URL.Path == "/api/v1/agents/session" {
				response := httptest.NewRecorder()
				next.ServeHTTP(response, r)
				if response.Code != 200 {
					t.Error("session fixture failed", response.Code)
					w.WriteHeader(response.Code)
					return
				}
				var result map[string]any
				if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil {
					t.Error(err)
					w.WriteHeader(500)
					return
				}
				issued := sessionsIssued.Add(1)
				if issued == 1 && fault.singleWebSocket {
					// Set a short real expiry in the isolated SQLite fixture so both
					// ends exercise renewal before the ordinary reporting interval.
					expiry := time.Now().Add(45 * time.Second).UTC().Format(time.RFC3339Nano)
					token, ok := result["token"].(string)
					if !ok || shortenSessionFixture(r.Context(), f.dbPath, token, expiry) != nil {
						t.Error("could not shorten initial fixture session")
						w.WriteHeader(http.StatusInternalServerError)
						return
					}
					result["expires_at"] = expiry
				}
				for k, values := range response.Header() {
					w.Header()[k] = values
				}
				_ = json.NewEncoder(w).Encode(result)
				return
			}
			if r.URL.Path != "/api/v1/agents/ws" {
				next.ServeHTTP(w, r)
				return
			}
			if fault.rateLimitFirst && handshakes.Add(1) == 1 {
				// Simulate a saturated entrypoint before upgrading. The retry must
				// reuse the same HTTPS session and still renew in place.
				w.Header().Set("Retry-After", "1")
				fail(w, http.StatusTooManyRequests, "rate_limited", "握手请求过于频繁，请稍后重试")
				return
			}
			socketMu.Lock()
			if blocked.Load() {
				socketMu.Unlock()
				denied.Add(1)
				http.Error(w, "test management outage", http.StatusServiceUnavailable)
				return
			}
			requestCtx, stop := context.WithCancel(r.Context())
			closeSocket = stop
			socketMu.Unlock()
			defer stop()
			next.ServeHTTP(w, r.WithContext(requestCtx))
		})
	})
	if soak > 0 {
		flushCtx, stopFlush := context.WithCancel(ctx)
		flushDone := make(chan struct{})
		go func() { defer close(flushDone); f.recorder.Run(flushCtx) }()
		defer func() { stopFlush(); <-flushDone }()
	}
	if fault.expandedProbes || fault.policy != nil {
		// Include non-default limits in a full-size round. Delivery requires
		// the real Agent to negotiate and acknowledge the new capability.
		if err := f.store.InitSettings(ctx, f.server.URL); err != nil {
			t.Fatal(err)
		}
		global, err := f.store.Settings(ctx)
		if err != nil {
			t.Fatal(err)
		}
		global.TCPProbeConcurrency, global.TCPProbeLowResourceConcurrency = 7, 3
		if fault.policy != nil {
			global.TCPProbeTargets = []string{"icmp:localhost."}
			global.TCPProbeNames = []string{"loopback"}
		}
		if err := f.store.SaveSettings(ctx, "user", global); err != nil {
			t.Fatal(err)
		}
	}
	enrollment, err := f.agents.CreateEnrollment(ctx, "user", "process-fixture", "nat")
	if err != nil {
		t.Fatal(err)
	}
	settings := v1.DefaultTelemetrySettings()
	settings.CollectionSeconds = 2
	settings.HttpReportSeconds = 30
	settings.WssReportSeconds = 1
	loopback := "lo"
	if runtime.GOOS == "darwin" || runtime.GOOS == "freebsd" {
		loopback = "lo0"
	}
	if fault.steadyBatch {
		// A local include adds to the defaults. Select exactly one interface
		// so a large host NIC inventory cannot split this batch by byte size.
		traffic := settings.TrafficSettings()
		traffic.Interfaces = loopback
		settings.Traffic = &traffic
		settings.HttpReportSeconds = 60
	}
	if soak > 0 {
		settings = v1.DefaultTelemetrySettings()
	}
	if fault.expandedProbes {
		// Use a local loopback listener plus 29 localhost ports to exercise a full
		// 30-target round without contacting external services.
		listener, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = listener.Close() })
		go func() {
			for {
				conn, err := listener.Accept()
				if err != nil {
					return
				}
				_ = conn.Close()
			}
		}()
		settings.TcpProbe = &v1.TelemetryTCPProbeSettings{Targets: []string{listener.Addr().String()}}
		for i := 1; i < v1.MaxTCPProbeTargets; i++ {
			settings.TcpProbe.Targets = append(settings.TcpProbe.Targets, fmt.Sprintf("localhost.:%d", 8000+i))
		}
	}
	if fault.icmpProbes || fault.policy != nil && fault.policy.independent {
		settings.TcpProbe = &v1.TelemetryTCPProbeSettings{Targets: []string{"icmp:localhost."}}
	}
	if _, err = f.store.SaveTelemetrySettings(ctx, "user", enrollment.ID, settings); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	ca := filepath.Join(dir, "ca.pem")
	if err = os.WriteFile(ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: f.server.Certificate().Raw}), 0600); err != nil {
		t.Fatal(err)
	}
	cfg := filepath.Join(dir, "agent.json")
	bootstrap := map[string]any{"panel_url": f.server.URL, "node_name": "process-fixture", "state_dir": filepath.Join(dir, "state"), "ca_file": ca, "telemetry_v3": true}
	if fault.singleWebSocket && !fault.probeOnly {
		bootstrap["engine"] = "realm"
	}
	if fault.probeOnly {
		bootstrap["probe_only"] = true
	} else if tc := fault.policy; tc != nil && tc.profile != "" {
		bootstrap["engine"] = tc.profile
		if tc.local {
			bootstrap["tcp_probe"] = map[string]any{"targets": []string{"localhost.:12345"}, "timeout_ms": 500}
		}
	}
	raw, _ := json.Marshal(bootstrap)
	if err = os.WriteFile(cfg, raw, 0600); err != nil {
		t.Fatal(err)
	}
	enroll := exec.CommandContext(ctx, binary, "register", "--config", cfg, "--token-stdin")
	enroll.Stdin = strings.NewReader(enrollment.Token + "\n")
	if output, err := enroll.CombinedOutput(); err != nil {
		t.Fatalf("enrollment: %v: %s", err, output)
	}
	var closedDay time.Time
	if fault.dailyReconcile {
		closedDay = seedDailyProcessLedger(t, f, enrollment.ID, filepath.Join(dir, "state", "traffic.dat"))
	}
	command := exec.CommandContext(ctx, binary, "run", "--config", cfg)
	command.WaitDelay = 5 * time.Second
	// Do not pipe unlimited process logs into test memory.
	logPath := filepath.Join(dir, "agent.log")
	if soak > 0 {
		// Preserve bounded diagnostics after TempDir cleanup, including failures.
		logPath = os.Getenv("VIORKA_TEST_SOAK_OUTPUT") + ".agent.log"
	}
	log, err := os.OpenFile(logPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		t.Fatal(err)
	}
	defer log.Close()
	boundedLog := &telemetryTestLog{file: log, remaining: 8 << 20}
	command.Stdout = boundedLog
	command.Stderr = boundedLog
	if err = command.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- command.Wait() }()
	stopped := false
	defer func() {
		if !stopped {
			command.Process.Kill()
			<-done
		}
	}()
	read := func() monitoring.LiveSnapshot {
		value, err := f.gate.ReadMetrics(enrollment.ID, monitoring.Cursor{}, false)
		if err != nil {
			t.Fatal(err)
		}
		return value
	}
	await := func(label string, check func(monitoring.LiveSnapshot) bool) monitoring.LiveSnapshot {
		t.Helper()
		tick := time.NewTicker(50 * time.Millisecond)
		defer tick.Stop()
		for {
			value := read()
			if check(value) {
				return value
			}
			select {
			case err := <-done:
				stopped = true
				t.Fatalf("Agent exited before %s: %v", label, err)
			case <-ctx.Done():
				t.Fatalf("timeout awaiting %s", label)
			case <-tick.C:
			}
		}
	}
	ordinarySnapshot := await("ordinary observation without viewers", func(v monitoring.LiveSnapshot) bool {
		return v.Telemetry != nil && v.Telemetry.Fast != nil && v.TelemetryControl.Mode == "http"
	})
	if expected := os.Getenv("VIORKA_TEST_CGROUP_MEMORY_MAX"); expected != "" {
		await("negotiated Linux node memory budget", func(v monitoring.LiveSnapshot) bool {
			if v.Telemetry == nil || v.Telemetry.Full == nil || v.Telemetry.Full.Resources == nil {
				return false
			}
			resources := v.Telemetry.Full.Resources
			memory := resources.NodeMemory
			if memory == nil {
				memory = resources.Memory
			}
			if resources.AgentRSSBytes == nil || *resources.AgentRSSBytes == "0" || memory == nil || memory.Scope != "node" || memory.Max == nil || *memory.Max != expected {
				t.Fatalf("expected node memory.max=%s and Agent RSS, got %+v, memory %+v", expected, resources, memory)
			}
			t.Logf("negotiated Linux resources: RSS=%s bytes, node memory.max=%s bytes", *resources.AgentRSSBytes, *memory.Max)
			return true
		})
	}
	run := ordinarySnapshot.Telemetry.RunID
	if run == "" || ordinarySnapshot.Telemetry.Settings.CollectionSeconds != settings.CollectionSeconds {
		t.Fatal("missing negotiated settings/run")
	}
	if tc := fault.policy; tc != nil {
		node, err := f.store.Node(ctx, enrollment.ID)
		if err != nil || node.EngineCapable == nil || *node.EngineCapable == fault.probeOnly ||
			!fault.probeOnly && node.EngineProfile != tc.profile {
			t.Fatalf("unexpected profile for %s: %q, %v", tc.profile, node.EngineProfile, err)
		}
		report := ordinarySnapshot.TelemetryControl.ProbeStatus
		if report == nil || report.Source != tc.source || report.Count != uint64(tc.count) {
			t.Fatalf("unexpected applied target policy: %+v", report)
		}
		snapshot := await("third full sample", func(s monitoring.LiveSnapshot) bool {
			if s.Telemetry == nil || s.Telemetry.Full == nil {
				return false
			}
			n, err := strconv.ParseUint(s.Telemetry.Full.Sequence, 10, 64)
			return err == nil && n >= 3
		})
		// The presence of a result does not imply a successful ping.
		round := snapshot.Telemetry.Full.TcpProbes
		last := snapshot.Telemetry.LastProbe
		if tc.count == 0 {
			if round != nil || last != nil {
				t.Fatal("unconfigured local targets produced a measurement")
			}
		} else if round == nil || len(round.Targets) != tc.count || last == nil || last.Count != tc.count || !last.SampledAt.Equal(round.SampledAt) {
			t.Fatalf("missing target observations for %s in full sample %s at %s: round=%+v last=%+v", tc.source, snapshot.Telemetry.Full.Sequence, snapshot.Telemetry.Full.SampledAt, round, last)
		}
		return
	}
	if fault.expandedProbes {
		p := ordinarySnapshot.Telemetry.Settings.TcpProbe
		if p == nil || p.Concurrency != 7 || p.LowResourceConcurrency != 3 {
			t.Fatalf("unexpected negotiated probe limits: %+v", p)
		}
	}
	if fault.probeOnly {
		node, err := f.store.Node(ctx, enrollment.ID)
		if err != nil {
			t.Fatal(err)
		}
		if node.State != "online" || node.EngineCapable == nil || *node.EngineCapable ||
			node.CertificateCapable || node.SingboxUsersCapable || node.RecoveryState != "unsupported" || f.gate.ProbeOnline(enrollment.ID) {
			t.Fatal("probe-only Agent must be online without engine, recovery, certificate, user metering or REALITY capabilities")
		}
	}
	if fault.dailyReconcile {
		demand, err := f.gate.SubscribeTelemetry([]string{enrollment.ID})
		if err != nil {
			t.Fatal(err)
		}
		defer demand.Close(time.Now())
		sawCorrection := false
		deadline := time.After(65 * time.Second)
		for {
			select {
			case frame := <-accepted:
				if sawCorrection && len(frame.batch.DailyTraffic) > 0 {
					for _, d := range frame.batch.DailyTraffic {
						if d.DayStart.Equal(closedDay) {
							t.Fatal("settled day was retransmitted", d)
						}
					}
					checkSettledProcessLedger(t, filepath.Join(dir, "state", "traffic.dat"), closedDay)
					return
				}
				for i, d := range frame.batch.DailyTraffic {
					if !d.DayStart.Equal(closedDay) {
						continue
					}
					ack := frame.receipt.DailyTrafficAcks[i]
					if !ack.Matches(d, true) || ack.Correction == nil || ack.Correction.RXBytes != "49097001" || ack.Correction.TXBytes != "1578006" || frame.receipt.AcceptedCount == 0 {
						t.Fatal(ack, frame.receipt)
					}
					sawCorrection = true
				}
			case <-deadline:
				t.Fatal("missing real Agent daily report")
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}
		}
	}
	if fault.expandedProbes || fault.icmpProbes {
		snapshot := await("complete probe round", func(s monitoring.LiveSnapshot) bool {
			return s.Telemetry != nil && s.Telemetry.Full != nil && s.Telemetry.Full.TcpProbes != nil
		})
		probes := snapshot.Telemetry.Full.TcpProbes
		round := snapshot.Telemetry.LastProbe
		if round == nil || !round.SampledAt.Equal(probes.SampledAt) || round.Count != len(probes.Targets) || round.Expired {
			t.Fatalf("latest probe round metadata differs from the received round: %+v", round)
		}
		report := snapshot.TelemetryControl.ProbeStatus
		if report == nil && os.Getenv("VIORKA_TEST_REQUIRE_PROBE_STATUS") == "1" {
			t.Fatal("expected a negotiated probe status")
		}
		if report != nil && (report.Source != "node" || report.Count != uint64(len(settings.TcpProbe.Targets))) {
			t.Fatalf("unexpected effective probe policy: %+v", report)
		}
		if len(probes.Targets) != len(settings.TcpProbe.Targets) {
			t.Fatalf("received %d probe results", len(probes.Targets))
		}
		for i, p := range probes.Targets {
			if p.Target != settings.TcpProbe.Targets[i] {
				t.Fatal(i, p)
			}
			if (fault.icmpProbes || i == 0) && (p.Ping < 0 || p.Loss != 0) {
				t.Fatalf("expected loopback probe %d (%s) to succeed: %+v", i, p.Target, p)
			}
		}
		now := time.Now().UTC()
		if err := f.recorder.Flush(ctx, now, true); err != nil {
			t.Fatal(err)
		}
		last := len(settings.TcpProbe.Targets) - 1
		h, err := f.store.TCPProbeHistory(ctx, enrollment.ID, settings.TcpProbe.Targets[last:], now.Add(-time.Hour), now, now, 60)
		if err != nil || len(h.Points) == 0 || len(h.Points[0].Targets) != 1 || h.Points[0].Targets[0].Target != settings.TcpProbe.Targets[last] {
			t.Fatal(h, err)
		}
		return
	}
	if fault.steadyBatch {
		var first acceptedFrame
		select {
		case first = <-accepted:
		case <-ctx.Done():
			t.Fatal("missing accepted steady batch")
		}
		want := 31 // Includes a cold-start reading at 1s.
		if len(first.batch.Fast) != want {
			t.Fatalf("C2/R60 first batch: got %d points, want %d", len(first.batch.Fast), want)
		}
		{
			var measured bool
			for _, iface := range first.batch.Fast[1].Interfaces {
				if iface.Name == loopback && iface.RXBytesPerSecond != nil && iface.TXBytesPerSecond != nil {
					measured = true
				}
			}
			if !measured {
				t.Fatal("cold-start follow-up did not measure loopback rates")
			}
		}
		counts := map[int64]uint64{}
		for i, sample := range first.batch.Fast {
			counts[sample.SampledAt.Unix()/30*30]++
			if i > 0 {
				previous := first.batch.Fast[i-1]
				gap := sample.SampledAt.Sub(previous.SampledAt)
				interval := 2 * time.Second
				if i <= 2 {
					interval = time.Second
				}
				if sample.Sequence <= previous.Sequence || gap < interval-500*time.Millisecond || gap > interval+500*time.Millisecond {
					t.Fatalf("sample identity/cadence lost: %d gap=%s", i, gap)
				}
			}
		}
		if len(counts) < 2 || len(counts) > 3 {
			t.Fatal("sample timestamps did not span real UTC buckets", counts)
		}
		if err := f.recorder.Flush(ctx, time.Now(), true); err != nil {
			t.Fatal(err)
		}
		now := time.Now()
		rows, err := f.store.TelemetryHistory(ctx, enrollment.ID, now.Add(-5*time.Minute), now.Add(time.Minute), now, 30)
		if err != nil {
			t.Fatal(err)
		}
		var total uint64
		for _, row := range rows {
			if counts[row.Start] == 0 {
				t.Fatalf("UTC bucket mismatch: %+v expected=%v", row, counts)
			}
			total += counts[row.Start]
		}
		if total != uint64(want) {
			t.Fatal("batch samples lost or duplicated at persistence", total)
		}
		t.Logf("C2/R60: %d original samples across %d persisted UTC buckets", total, len(counts))
	}
	if fault.refuseUploads {
		refusing.Store(true)
		tasks := scheduler.New(f.store)
		var previousRefusal time.Time
		for attempt := 0; attempt < 3; attempt++ {
			var at time.Time
			select {
			case at = <-refusals:
			case <-ctx.Done():
				t.Fatal("missing refusal", ctx.Err())
			}
			if !previousRefusal.IsZero() && at.Sub(previousRefusal) < 29*time.Second {
				t.Fatal("refusal bypassed R")
			}
			previousRefusal = at
			task, err := tasks.Create(ctx, "user", enrollment.ID, "node.inspect", fmt.Sprintf("during-refusal-%d", attempt))
			if err != nil {
				t.Fatal(err)
			}
			await("task completes during metric refusal", func(v monitoring.LiveSnapshot) bool {
				result, err := tasks.Get(ctx, task.ID)
				if err != nil {
					t.Fatal(err)
				}
				if result.State == "failed" {
					t.Fatal("task failed during refusal", result.ErrorCode)
				}
				if v.Sequence != ordinarySnapshot.Sequence {
					t.Fatal("refused metrics unexpectedly accepted")
				}
				return result.State == "succeeded" && len(result.Result) > 0
			})
		}
		health := f.gate.AgentHealth(enrollment.ID)
		if !health.DiagnosticsEnabled && os.Getenv("VIORKA_TEST_REQUIRE_DIAGNOSTICS") == "1" {
			t.Fatal("Agent diagnostics not negotiated")
		}
		if health.DiagnosticsEnabled {
			await("management heartbeat shows rejected telemetry", func(_ monitoring.LiveSnapshot) bool {
				current := f.gate.AgentHealth(enrollment.ID)
				d := current.Diagnostics
				return current.HeartbeatAt != nil && current.HeartbeatAt.After(previousRefusal) && d != nil && d.Mode == "degraded" && d.Refusals == 3 && d.SendError == "overloaded" && d.PendingSamples > 0 && d.BaseWaitSeconds > 0
			})
		}
		refusing.Store(false)
		recovered := await("metrics recover after third refusal backoff", func(v monitoring.LiveSnapshot) bool {
			return v.Telemetry != nil && v.Sequence > ordinarySnapshot.Sequence
		})
		elapsed := time.Since(previousRefusal)
		if elapsed < 119*time.Second || refusalCount.Load() != 3 || recovered.Telemetry.RunID != run {
			t.Fatal("refusal ladder/reset/run invariant", elapsed, refusalCount.Load())
		}
		t.Logf("three WSS refusals with three successful tasks; third-refusal recovery after %s, sequence %d -> %d", elapsed, ordinarySnapshot.Sequence, recovered.Sequence)
		if health.DiagnosticsEnabled {
			await("heartbeat confirms telemetry recovered", func(_ monitoring.LiveSnapshot) bool {
				d := f.gate.AgentHealth(enrollment.ID).Diagnostics
				return d != nil && d.Refusals == 0 && d.SendError == "" && d.AcceptedAt != nil && *d.AcceptedAt >= uint64(previousRefusal.Unix())
			})
		}
		ordinarySnapshot = recovered
	}
	demand, err := f.gate.SubscribeTelemetry([]string{enrollment.ID})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { demand.Close(time.Now()) }()
	realtime := await("acknowledged realtime with new sample", func(v monitoring.LiveSnapshot) bool {
		return v.Telemetry != nil && v.TelemetryControl.Mode == "realtime" && v.Sequence > ordinarySnapshot.Sequence
	})
	if realtime.Telemetry.RunID != run {
		t.Fatal("mode switch reset run")
	}
	if fault.trafficSchedule {
		if realtime.Telemetry.Fast == nil || realtime.Telemetry.Fast.Traffic == nil {
			t.Fatal("missing initial UTC ledger")
		}
		flow := v1.DefaultTrafficSettings()
		flow.Timezone, flow.ResetDay = "Asia/Shanghai", 30
		settings.Revision = realtime.Telemetry.Settings.Revision
		settings.Traffic = &flow
		saved := decodeResponse[v1.TelemetrySettings](t, f.request("PUT", "/api/v1/nodes/"+enrollment.ID+"/telemetry-settings", settings, true), http.StatusOK)
		deadline := time.Now().Add(15 * time.Second)
		await("applied traffic schedule and matching observation", func(v monitoring.LiveSnapshot) bool {
			if time.Now().After(deadline) {
				t.Fatal("Agent did not switch to the configured Shanghai period")
			}
			data := v.Telemetry
			if data == nil || data.Settings == nil || data.Settings.Revision < saved.Revision || data.Fast == nil || data.Fast.Traffic == nil {
				return false
			}
			start, end := flow.Period(data.Fast.SampledAt)
			tr := data.Fast.Traffic
			return data.RunID == run && data.Settings.TrafficSettings() == flow && tr.MonthStart.Equal(start) && tr.PeriodEnd.Equal(end) && tr.RXBytes != nil && tr.TXBytes != nil
		})
		return
	}
	if runtime.GOOS != "linux" {
		await("native host and traffic counters", func(v monitoring.LiveSnapshot) bool {
			if v.Telemetry == nil || v.Telemetry.Fast == nil || v.Telemetry.Full == nil {
				return false
			}
			fast, full := v.Telemetry.Fast, v.Telemetry.Full
			return fast.RamTotal != nil && fast.CPUPercent != nil && fast.Traffic != nil && len(fast.Interfaces) > 0 && fast.Interfaces[0].RXBytesPerSecond != nil && full.OSID == runtime.GOOS && full.DiskTotal != nil && full.Processes != nil
		})
	}
	if ordinarySnapshot.Telemetry.Fast.UptimeSeconds == nil {
		await("persisted host uptime after mode switch", func(v monitoring.LiveSnapshot) bool {
			asset, err := f.store.Node(ctx, enrollment.ID)
			if err != nil {
				t.Fatal(err)
			}
			return asset.UptimeSeconds != nil && *asset.UptimeSeconds > 0 && asset.UptimeSampledAt != nil
		})
		t.Log("read host uptime after realtime starts")
	}
	if fault.loseWSSReceipt {
		receiptProxy.armed.Store(true)
	}
	tasks := scheduler.New(f.store)
	task, err := tasks.Create(ctx, "user", enrollment.ID, "node.inspect", "while-realtime")
	if err != nil {
		t.Fatal(err)
	}
	await("read-only task result while realtime active", func(v monitoring.LiveSnapshot) bool {
		result, err := tasks.Get(ctx, task.ID)
		if err != nil {
			t.Fatal(err)
		}
		if result.State == "failed" {
			t.Fatalf("inspection failed: %s", result.ErrorCode)
		}
		return result.State == "succeeded" && len(result.Result) > 0 && v.TelemetryControl.Mode == "realtime"
	})
	duplicate, err := tasks.Create(ctx, "user", enrollment.ID, "node.inspect", "while-realtime")
	if err != nil || duplicate.ID != task.ID {
		t.Fatal("task idempotency changed during telemetry")
	}
	if fault.singleWebSocket {
		if fault.rateLimitFirst && handshakes.Load() != 2 {
			t.Fatalf("expected one retry after 429, got %d attempts", handshakes.Load())
		}
		if posts.Load() != 0 || receiptProxy.connections.Load() != 1 || sessionsIssued.Load() != 1 || renewals.Load() != 1 {
			t.Fatalf("expected one WSS, one HTTPS bootstrap, one in-place renewal and no HTTP uploads: upgrades=%d bootstrap=%d renewals=%d uploads=%d", receiptProxy.connections.Load(), sessionsIssued.Load(), renewals.Load(), posts.Load())
		}
		if runtime.GOOS == "linux" {
			stats, err := readSoakProcess(command.Process.Pid)
			if err != nil {
				t.Fatal(err)
			}
			t.Logf("Agent after renewal: RSS=%d bytes, FDs=%d, socket FDs=%d", stats.RSSBytes, stats.FDs, stats.SocketFDs)
		}
		return
	}
	if fault.loseWSSReceipt {
		var lost lostTelemetryReceipt
		select {
		case lost = <-receiptProxy.lost:
		case <-ctx.Done():
			t.Fatal("no accepted WSS receipt dropped")
		}
		if len(lost.batch.Fast) == 0 {
			t.Fatal("dropped frame did not contain fast samples")
		}
		first := lost.batch.Fast[0]
		var replay acceptedFrame
		for replay.batch.BatchID == "" {
			select {
			case candidate := <-accepted:
				if candidate.at.Before(lost.at) || candidate.receipt.DuplicateCount == 0 || len(candidate.batch.Fast) == 0 || candidate.batch.Fast[0].Sequence != first.Sequence {
					continue
				}
				replay = candidate
			case <-ctx.Done():
				t.Fatal("missing original prefix on WSS after the receipt was lost")
			}
		}
		if replay.batch.RunID != lost.batch.RunID || !replay.batch.Fast[0].SampledAt.Equal(first.SampledAt) || replay.receipt.DuplicateCount < uint64(len(lost.batch.Fast)) {
			t.Fatal("WSS replay changed identity or counted a frame twice", replay.receipt)
		}
		await("fresh metrics on WSS after replay", func(v monitoring.LiveSnapshot) bool {
			if v.Telemetry == nil || v.Telemetry.Fast == nil {
				return false
			}
			seq, err := strconv.ParseUint(v.Telemetry.Fast.Sequence, 10, 64)
			return err == nil && seq > lost.batch.Fast[len(lost.batch.Fast)-1].Sequence
		})
	}
	if outage {
		socketMu.Lock()
		blocked.Store(true)
		if closeSocket == nil {
			socketMu.Unlock()
			t.Fatal("no management socket to interrupt")
		}
		closeSocket()
		socketMu.Unlock()
		disconnected := await("management connection fails during outage", func(v monitoring.LiveSnapshot) bool {
			return denied.Load() > 0 && v.TelemetryControl != nil && v.TelemetryControl.Mode != "realtime"
		})
		beforeOutage := disconnected.Sequence
		select {
		case <-time.After(5 * time.Second):
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
		if snapshot := read(); snapshot.Sequence != beforeOutage || posts.Load() != 0 {
			t.Fatal("independent metrics transport active during outage", snapshot.Sequence, beforeOutage, posts.Load())
		}
		blocked.Store(false)
		recovered := await("management reconnect restores existing viewer demand", func(v monitoring.LiveSnapshot) bool {
			return v.Telemetry != nil && v.TelemetryControl.Mode == "realtime" && v.Sequence > beforeOutage
		})
		if recovered.Telemetry.RunID != run {
			t.Fatal("management reconnect reset run")
		}
		reconnectedTask, err := tasks.Create(ctx, "user", enrollment.ID, "node.inspect", "after-reconnect")
		if err != nil {
			t.Fatal(err)
		}
		await("read-only task after management reconnect", func(v monitoring.LiveSnapshot) bool {
			result, err := tasks.Get(ctx, reconnectedTask.ID)
			if err != nil {
				t.Fatal(err)
			}
			if result.State == "failed" {
				t.Fatalf("reconnected inspection failed: %s", result.ErrorCode)
			}
			return result.State == "succeeded" && len(result.Result) > 0
		})
		t.Logf("management outage: last sequence %d, recovered WSS sequence %d, rejected reconnect attempts %d", beforeOutage, recovered.Sequence, denied.Load())
	}
	demand.Close(time.Now())
	graceEnded := await("last viewer grace expires", func(v monitoring.LiveSnapshot) bool {
		return v.TelemetryControl != nil && v.TelemetryControl.Mode == "http"
	})
	after := await("ordinary reports resume on WSS", func(v monitoring.LiveSnapshot) bool {
		return v.Telemetry != nil && v.Sequence > graceEnded.Sequence && v.TelemetryControl.Mode == "http"
	})
	if after.Telemetry.RunID != run {
		t.Fatal("ordinary reporting reset run")
	}
	if soak > 0 {
		runTelemetrySoak(t, ctx, f, enrollment.ID, run, command.Process.Pid, soak, sessionsIssued.Load)
	}
	if err = command.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	select {
	case err = <-done:
		stopped = true
		if err != nil {
			t.Fatalf("Agent shutdown: %v", err)
		}
	case <-ctx.Done():
		t.Fatal("Agent shutdown timed out")
	}
	// The relay only forwards data frames; it drops close codes.
	if !relay {
		// Wait only for the Panel handler to commit, well below the heartbeat timeout.
		stopDeadline := time.Now().Add(3 * time.Second)
		for {
			n, err := f.store.Node(ctx, enrollment.ID)
			if err != nil {
				t.Fatal(err)
			}
			if n.State == "offline" {
				if fault.probeOnly && n.EngineCapable != nil {
					t.Fatal("offline node retained live engine capability")
				}
				break
			}
			if time.Now().After(stopDeadline) {
				t.Fatalf("node still %s after SIGTERM", n.State)
			}
			time.Sleep(10 * time.Millisecond)
		}

	}

	if usage, ok := command.ProcessState.SysUsage().(*syscall.Rusage); ok {
		rss := usage.Maxrss
		if runtime.GOOS == "linux" {
			rss *= 1024
		}
		t.Logf("Agent process resource evidence: os=%s arch=%s peak_rss_bytes=%d user_cpu=%s system_cpu=%s", runtime.GOOS, runtime.GOARCH, rss, command.ProcessState.UserTime(), command.ProcessState.SystemTime())
	}
	if fault.loseWSSReceipt {
		if err := f.recorder.Flush(ctx, time.Now(), true); err != nil {
			t.Fatal(err)
		}
		now := time.Now()
		rows, err := f.store.TelemetryHistory(ctx, enrollment.ID, now.Add(-10*time.Minute), now.Add(time.Minute), now, 30)
		if err != nil {
			t.Fatal(err)
		}
		observedMu.Lock()
		defer observedMu.Unlock()
		counts := map[int64]uint64{}
		for _, at := range observed {
			counts[at.Unix()/30*30]++
		}
		var total uint64
		for _, row := range rows {
			if counts[row.Start] == 0 {
				t.Fatalf("WSS SQLite bucket count=%d want=%d at=%d", uint64(0), counts[row.Start], row.Start)
			}
			total += counts[row.Start]
		}
		if total != uint64(len(observed)) {
			t.Fatalf("WSS SQLite total=%d unique accepted fast=%d", total, len(observed))
		}
		t.Logf("WSS accepted unique fast identities=%d; SQLite bucket membership matches after shutdown", total)
	}
	if posts.Load() != 0 {
		t.Fatal("Agent attempted retired HTTP upload", posts.Load())
	}
	t.Logf("real Agent process: ordinary -> realtime -> ordinary, run stable, sequences %d < %d < %d", ordinarySnapshot.Sequence, realtime.Sequence, after.Sequence)
}

func shortenSessionFixture(ctx context.Context, database, token, expiry string) error {
	db, err := sql.Open("sqlite", database+"?_pragma=busy_timeout(3000)")
	if err != nil {
		return err
	}
	defer db.Close()
	result, err := db.ExecContext(ctx, "UPDATE agent_sessions SET expires_at=? WHERE token_hash=?", expiry, auth.Hash(token))
	if err != nil {
		return err
	}
	changed, err := result.RowsAffected()
	if err != nil || changed != 1 {
		return fmt.Errorf("session fixture update count %d: %v", changed, err)
	}
	return nil
}
