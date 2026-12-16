package httpapi

import (
	"bytes"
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

	"github.com/vioira/viorka/internal/scheduler"
	v1 "github.com/vioira/viorka/protocol/v1"
)

// Drop the actual success frame after a durable calibration. A restarted (or
// rolled back) process must return the original before/after receipt with the
// new attempt, even alongside a negotiated failure from the first process.
func TestCalibrationAgentProcessReplay(t *testing.T) {
	binary, _ := agentProcessCLI(t)
	restart := os.Getenv("VIORKA_TEST_ROLLBACK_AGENT_BINARY")
	if restart == "" {
		restart = binary
	} else if !filepath.IsAbs(restart) {
		t.Fatal("rollback Agent binary must be absolute")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	lost := make(chan v1.TaskReply, 1)
	var dropped atomic.Bool
	relay := telemetryReceiptProxy{agentFrame: func(e v1.Envelope) bool {
		if e.Type != "task.result" {
			return false
		}
		var r v1.TaskReply
		if json.Unmarshal(e.Payload, &r) == nil && r.TrafficCalibration != nil && dropped.CompareAndSwap(false, true) {
			lost <- r
			return true
		}
		return false
	}}
	f := setupConfiguredMiddleware(t, "admin", true, func(next http.Handler) http.Handler {
		return relay.wrap(t, next)
	})
	enrollment, err := f.agents.CreateEnrollment(ctx, "user", "calibration", "nat")
	if err != nil {
		t.Fatal(err)
	}
	node := enrollment.ID
	dir := t.TempDir()
	stateDir, ca, cfg := filepath.Join(dir, "state"), filepath.Join(dir, "ca.pem"), filepath.Join(dir, "agent.json")
	if err := os.WriteFile(ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: f.server.Certificate().Raw}), 0600); err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(map[string]any{"panel_url": f.server.URL, "node_name": "calibration", "state_dir": stateDir, "ca_file": ca, "telemetry_v3": true, "probe_only": true})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cfg, raw, 0600); err != nil {
		t.Fatal(err)
	}
	register := exec.CommandContext(ctx, binary, "register", "--config", cfg, "--token-stdin")
	register.Stdin = strings.NewReader(enrollment.Token + "\n")
	if output, err := register.CombinedOutput(); err != nil {
		t.Fatalf("register: %v %s", err, output)
	}
	seedDailyProcessLedger(t, f, node, filepath.Join(stateDir, "traffic.dat"))
	start := func(path string) func() {
		t.Helper()
		run, stop := context.WithCancel(ctx)
		cmd := exec.CommandContext(run, path, "run", "--config", cfg)
		cmd.WaitDelay = 3 * time.Second
		if err := cmd.Start(); err != nil {
			stop()
			t.Fatal(err)
		}
		stopped := false
		finish := func() {
			if !stopped {
				stopped = true
				stop()
				_ = cmd.Wait()
			}
		}
		t.Cleanup(finish)
		return finish
	}
	wait := func(description string, ready func() bool) {
		t.Helper()
		tick := time.NewTicker(50 * time.Millisecond)
		defer tick.Stop()
		for !ready() {
			select {
			case <-ctx.Done():
				t.Fatalf("waiting for %s: %v", description, ctx.Err())
			case <-tick.C:
			}
		}
	}
	read := func(id string) scheduler.Task {
		t.Helper()
		task, err := f.store.Task(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		return task
	}
	stop := start(binary)
	wait("initial negotiation", func() bool { return agentProcessReady(t, f, node, true) })
	period, _ := v1.DefaultTrafficSettings().Period(time.Now())
	target := v1.TrafficCalibration{PeriodStart: period.AddDate(0, -2, 0), RXBytes: "101", TXBytes: "202"}
	refused, err := f.store.CreateTrafficCalibration(ctx, "user", node, "prior-period", target)
	if err != nil {
		t.Fatal(err)
	}
	wait("cycle refusal", func() bool { return read(refused.ID).State == "failed" })
	reason := read(refused.ID).ErrorCode
	if reason != "traffic_cycle_changed" && (reason != "traffic_period_changed" || os.Getenv("VIORKA_TEST_REQUIRE_DIAGNOSTICS") == "1") {
		t.Fatalf("unexpected cycle refusal %q", reason)
	}
	target.PeriodStart = period
	task, err := f.store.CreateTrafficCalibration(ctx, "user", node, "apply-once", target)
	if err != nil {
		t.Fatal(err)
	}
	var original v1.TaskReply
	select {
	case original = <-lost:
	case <-ctx.Done():
		t.Fatal("no calibration result")
	}
	if original.TaskID != task.ID || original.State != "succeeded" || original.Attempt != 1 || original.TrafficBefore == nil || *original.TrafficCalibration != target {
		t.Fatal("unexpected first result", original)
	}
	wait("ACK without result", func() bool { return read(task.ID).State == "accepted" })
	stop()
	wait("first management session to close", func() bool { return f.gate.AgentHealth(node).ConnectedAt == nil })
	journal := filepath.Join(stateDir, "tasks.json")
	before, err := os.ReadFile(journal)
	if err != nil || !bytes.Contains(before, []byte("traffic_period_changed")) || bytes.Contains(before, []byte("traffic_cycle_changed")) {
		t.Fatal("journal not compatible with rollback", err)
	}
	// Let the actual lease expire and the Gateway issue a second attempt.
	stopRestart := start(restart)
	defer stopRestart()
	wait("replayed result", func() bool { return read(task.ID).State == "succeeded" })
	got := read(task.ID)
	var replay v1.TaskReply
	if err := json.Unmarshal(got.Result, &replay); err != nil {
		t.Fatal(err)
	}
	if replay.TaskID != original.TaskID || replay.Attempt != 2 || replay.TrafficBefore == nil || *replay.TrafficBefore != *original.TrafficBefore ||
		replay.TrafficCalibration == nil || *replay.TrafficCalibration != target || len(got.AttemptEvents) != 4 {
		t.Fatal("lost original calibration receipt", replay, got.AttemptEvents)
	}
	if after, err := os.ReadFile(journal); err != nil || !bytes.Equal(before, after) {
		t.Fatal("replay rewrote journal", err)
	}
}
