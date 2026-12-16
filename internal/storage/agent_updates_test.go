package storage

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/vioira/viorka/internal/auth"
	v1 "github.com/vioira/viorka/protocol/v1"
)

func TestAgentUpdateReconcilesAfterDisconnect(t *testing.T) {
	s := engineFixture(t)
	ctx := context.Background()
	target := v1.AgentUpdate{Version: "v10.0.0", SHA256: strings.Repeat("b", 64)}
	hello := v1.Hello{OS: "linux", Arch: "amd64", AgentVersion: "2.0.0", Capabilities: []string{v1.AgentUpdateCapability}}
	if err := s.Online(ctx, "node", hello); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveAgentReleases(ctx, map[string]v1.AgentUpdate{"amd64": target}); err != nil {
		t.Fatal(err)
	}
	enabled := true
	if err := s.SetAgentUpdatePolicy(ctx, "admin", "node", &enabled, nil); err != nil {
		t.Fatal(err)
	}
	if err := s.ManagementDisconnected(ctx, "node"); err != nil {
		t.Fatal(err)
	}
	if id, err := s.ScheduleAgentUpdate(ctx, ""); err != nil || id != "" {
		t.Fatal("disconnected dispatch", id, err)
	}
	if err := s.Online(ctx, "node", hello); err != nil {
		t.Fatal(err)
	}
	if id, err := s.ScheduleAgentUpdate(ctx, ""); err != nil || id != "node" {
		t.Fatal(id, err)
	}
	d, err := s.ClaimNodeOperations(ctx, "node", false, false, true, false)
	if err != nil || d == nil {
		t.Fatal(d, err)
	}
	if _, err = s.CreateTask(ctx, "admin", "node", "inspection"); err != nil {
		t.Fatal(err)
	}
	// Expired execution deadline permits receipt reconciliation only. The Agent
	// independently checks the original deadline before starting new work.
	if _, err = s.db.Exec(`UPDATE tasks SET state='accepted',deadline_at=?,lease_until=? WHERE id=?`, at(time.Now().Add(-time.Minute)), at(time.Now().Add(-time.Minute)), d.TaskID); err != nil {
		t.Fatal(err)
	}
	if err = s.Expire(ctx); err != nil {
		t.Fatal(err)
	}
	if other, err := s.Claim(ctx, "node"); err != nil || other != nil {
		t.Fatal("inspection bypassed in-flight update", other, err)
	}
	again, err := s.ClaimNodeOperations(ctx, "node", false, false, true, false)
	if err != nil || again == nil || again.TaskID != d.TaskID || *again.Attempt != *d.Attempt {
		t.Fatal("lost receipt", again, err)
	}
	reply := v1.TaskReply{TaskID: d.TaskID, ResourceID: "node", Attempt: *d.Attempt, State: "failed", AgentUpdate: &target, ErrorCode: "update_rolled_back"}
	if err = s.Reply(ctx, "other", "task.result", reply); err == nil {
		t.Fatal("foreign reply accepted")
	}
	if err = s.Reply(ctx, "node", "task.result", reply); err != nil {
		t.Fatal(err)
	}
	result, err := s.Task(ctx, d.TaskID)
	if err != nil || result.ErrorCode != reply.ErrorCode {
		t.Fatal(result, err)
	}
	if id, err := s.ScheduleAgentUpdate(ctx, ""); err != nil || id != "" {
		t.Fatal("automatic retry after rollback", id, err)
	}
	if _, err = s.QueueAgentUpdate(ctx, "admin", "node", target); !errors.Is(err, auth.ErrConflict) {
		t.Fatal("queued inspection conflict", err)
	}
}

func TestAgentUpdateProxyAndFailure(t *testing.T) {
	s := engineFixture(t)
	ctx := context.Background()
	const node = "node"
	target := v1.AgentUpdate{Version: "v8.0.0", SHA256: strings.Repeat("d", 64)}
	proxy := "https://mirror.example.com/github"
	h := v1.Hello{OS: "linux", Arch: "amd64", AgentVersion: "1.2.3", Capabilities: []string{v1.AgentUpdateCapability}}
	if err := s.SaveAgentReleases(ctx, map[string]v1.AgentUpdate{"amd64": target}); err != nil {
		t.Fatal(err)
	}
	if err := s.Online(ctx, node, h); err != nil {
		t.Fatal(err)
	}
	if err := s.SetAgentUpdatePolicy(ctx, "admin", node, nil, &proxy); err != nil {
		t.Fatal(err)
	}
	if _, err := s.QueueAgentUpdate(ctx, "admin", node, target); !errors.Is(err, auth.ErrConflict) {
		t.Fatal("legacy proxy submission", err)
	}
	h.Capabilities = append(h.Capabilities, v1.UpdateDeliveryCapability)
	if err := s.Online(ctx, node, h); err != nil {
		t.Fatal(err)
	}
	auto := true
	if err := s.SetAgentUpdatePolicy(ctx, "admin", node, &auto, nil); err != nil {
		t.Fatal(err)
	}
	if id, err := s.ScheduleAgentUpdate(ctx, ""); id != node || err != nil {
		t.Fatal(id, err)
	}
	direct := ""
	if err := s.SetAgentUpdatePolicy(ctx, "admin", node, nil, &direct); err != nil {
		t.Fatal(err)
	}
	if d, err := s.ClaimNodeOperations(ctx, node, false, false, true, false); err != nil || d != nil {
		t.Fatal("unsupported session", d, err)
	}
	d, err := s.ClaimNodeOperations(ctx, node, false, false, true, true)
	if err != nil || d == nil || d.UpdateDelivery == nil || d.UpdateDelivery.Proxy != proxy {
		t.Fatal("pinned download policy", d, err)
	}
	if err = s.Online(ctx, node, h); err != nil {
		t.Fatal(err)
	}
	replay, err := s.ClaimNodeOperations(ctx, node, false, false, true, true)
	if err != nil || replay == nil || replay.TaskID != d.TaskID || *replay.Attempt != *d.Attempt || *replay.UpdateDelivery != *d.UpdateDelivery {
		t.Fatal("reconnect", replay, err)
	}
	status := uint64(502)
	reply := v1.TaskReply{State: "failed", TaskID: d.TaskID, Attempt: *d.Attempt, ResourceID: node, AgentUpdate: &target, ErrorCode: "update_failed", UpdateDiagnostic: &v1.UpdateDiagnostic{Stage: "download_binary", Reason: "http", HttpStatus: &status}}
	bad := reply
	bad.UpdateDiagnostic = &v1.UpdateDiagnostic{Stage: "download_binary", Reason: "untrusted remote body"}
	if err = s.Reply(ctx, node, "task.result", bad); !errors.Is(err, auth.ErrInvalid) {
		t.Fatal("arbitrary diagnostic", err)
	}
	if _, err = s.db.ExecContext(ctx, `UPDATE tasks SET deadline_at=? WHERE id=?`, at(time.Now().Add(-25*time.Hour)), d.TaskID); err != nil {
		t.Fatal(err)
	}
	if err = s.Expire(ctx); err != nil {
		t.Fatal(err)
	}
	if task, err := s.Task(ctx, d.TaskID); err != nil || task.ErrorCode != "update_result_unknown" {
		t.Fatal(task, err)
	}
	if id, err := s.AgentUpdateReceiptTask(ctx, node); err != nil || id != d.TaskID {
		t.Fatal(id, err)
	}
	if err = s.Reply(ctx, node, "task.result", reply); err != nil {
		t.Fatal(err)
	}
	if err = s.Reply(ctx, node, "task.result", reply); !errors.Is(err, auth.ErrConflict) {
		t.Fatal("duplicate result", err)
	}
	summary, err := s.AgentUpdateStatus(ctx, node)
	if err != nil || summary.Recent == nil || summary.ActiveTask != "" || summary.Proxy != "" || !summary.Auto || summary.Recent.ID != d.TaskID || summary.Recent.Diagnostic == nil || *summary.Recent.Diagnostic.HttpStatus != 502 {
		t.Fatal(summary, err)
	}
}

func TestProbePlatformsDoNotOfferManagedOperations(t *testing.T) {
	s := engineFixture(t)
	ctx := t.Context()
	target := v1.AgentUpdate{Version: "v10.0.0", SHA256: strings.Repeat("a", 64)}
	if err := s.SaveAgentReleases(ctx, map[string]v1.AgentUpdate{"amd64": target, "arm64": target}); err != nil {
		t.Fatal(err)
	}
	for _, arch := range []string{"armv6", "armv7", "mips", "mipsle", "mips64", "mips64le", "amd64", "arm64"} {
		t.Run(arch, func(t *testing.T) {
			h := v1.Hello{OS: "linux", Arch: arch, AgentVersion: "1.0.0", Capabilities: []string{v1.TelemetryCapability}}
			if arch != "amd64" && arch != "arm64" {
				// Even contradictory capabilities must not bypass the platform check.
				h.Capabilities = append(h.Capabilities, v1.AgentUpdateCapability, v1.UpdateDeliveryCapability, v1.EngineCapability)
			}
			if err := s.Online(ctx, "node", h); err != nil {
				t.Fatal(err)
			}
			var got string
			var engines bool
			if err := s.db.QueryRowContext(ctx, "SELECT arch,engine_capable FROM nodes WHERE id='node'").Scan(&got, &engines); err != nil || got != arch || engines {
				t.Fatal(got, engines, err)
			}
			status, err := s.AgentUpdateStatus(ctx, "node")
			if err != nil || !status.Online || status.Capable || status.DeliveryCapable || status.Available {
				t.Fatal(status, err)
			}
			if arch == "amd64" || arch == "arm64" {
				if status.Target == nil || *status.Target != target || status.CheckedAt == "" {
					t.Fatal("missing matching Linux release", status)
				}
			} else if status.Target != nil || status.CheckedAt != "" {
				t.Fatal("unexpected release for architecture", status)
			}
			yes := true
			if err = s.SetAgentUpdatePolicy(ctx, "admin", "node", &yes, nil); !errors.Is(err, auth.ErrConflict) {
				t.Fatal(err)
			}
		})
	}
}

func TestNativeProbesExcludeLinuxReleases(t *testing.T) {
	s := engineFixture(t)
	ctx := t.Context()
	target := v1.AgentUpdate{Version: "v10.0.0", SHA256: strings.Repeat("a", 64)}
	if err := s.SaveAgentReleases(ctx, map[string]v1.AgentUpdate{"amd64": target, "arm64": target}); err != nil {
		t.Fatal(err)
	}
	for _, osName := range []string{"freebsd", "darwin", "windows"} {
		for _, arch := range []string{"amd64", "arm64"} {
			t.Run(osName+"/"+arch, func(t *testing.T) {
				h := v1.Hello{OS: osName, Arch: arch, AgentVersion: "1.0.0", Capabilities: []string{v1.AgentUpdateCapability, v1.UpdateDeliveryCapability}}
				if err := s.Online(ctx, "node", h); err != nil {
					t.Fatal(err)
				}
				status, err := s.AgentUpdateStatus(ctx, "node")
				if err != nil || !status.Online || status.Current != h.AgentVersion || status.Target != nil || status.CheckedAt != "" || status.Available || status.Capable || status.DeliveryCapable {
					t.Fatal(status, err)
				}
				if _, err := s.QueueAgentUpdate(ctx, "admin", "node", target); !errors.Is(err, auth.ErrConflict) {
					t.Fatal("Linux update on native probe", err)
				}
			})
		}
	}
}

func TestAgentUpdateIdempotencyAndEnrollment(t *testing.T) {
	s, req := rolloutFixture(t)
	ctx := t.Context()
	const node = "node"
	if err := s.Online(ctx, node, v1.Hello{OS: "linux", Arch: "amd64", AgentVersion: "1.0.0", Capabilities: []string{v1.AgentUpdateCapability, v1.UpdateDeliveryCapability}}); err != nil {
		t.Fatal(err)
	}
	task, err := s.QueueAgentUpdate(ctx, "admin", node, req.Nodes[0].Target)
	if err != nil {
		t.Fatal(err)
	}
	if duplicate, err := s.QueueAgentUpdate(ctx, "admin", node, req.Nodes[0].Target); err != nil || duplicate.ID != task.ID {
		t.Fatal("duplicate request", duplicate, err)
	}
	if _, err := s.QueueAgentUpdate(ctx, "admin", node, req.Nodes[1].Target); !errors.Is(err, auth.ErrConflict) {
		t.Fatal("changed target", err)
	}
	d, err := s.ClaimNodeOperations(ctx, node, false, false, true, true)
	if err != nil || d == nil || d.UpdateDelivery == nil {
		t.Fatal(d, err)
	}
	checkTaskAckEvent(t, s, d)
	accepted, err := s.Task(ctx, d.TaskID)
	if err != nil || len(accepted.AttemptEvents) != 2 {
		t.Fatal(accepted, err)
	}
	if _, err := s.db.Exec(`UPDATE tasks SET lease_until=NULL WHERE id=?`, d.TaskID); err != nil {
		t.Fatal(err)
	}
	again, err := s.ClaimNodeOperations(ctx, node, false, false, true, true)
	if err != nil || again == nil || again.TaskID != d.TaskID || again.IdempotencyKey != d.IdempotencyKey || *again.Attempt != *d.Attempt || !again.DeadlineAt.Equal(d.DeadlineAt) {
		t.Fatal("identity changed", again, err)
	}
	if after, err := s.Task(ctx, d.TaskID); err != nil || after.UpdatedAt != accepted.UpdatedAt || len(after.AttemptEvents) != 2 {
		t.Fatal("receipt probe changed timeline", after, err)
	}
	if _, err := s.db.Exec(`UPDATE nodes SET enrollment_used_at=? WHERE id=?`, at(time.Now().Add(time.Minute)), node); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`UPDATE tasks SET lease_until=NULL,deadline_at=? WHERE id=?`, at(time.Now().Add(-time.Minute)), d.TaskID); err != nil {
		t.Fatal(err)
	}
	if probe, err := s.ClaimNodeOperations(ctx, node, false, false, true, true); err != nil || probe != nil {
		t.Fatal("new enrollment received old dispatch", probe, err)
	}
	if id, err := s.AgentUpdateReceiptTask(ctx, node); err != nil || id != "" {
		t.Fatal("new enrollment asked for old receipt", id, err)
	}
	ack := v1.TaskReply{TaskID: d.TaskID, Attempt: *d.Attempt, ResourceID: node, State: "accepted"}
	if err := s.Reply(ctx, node, "task.ack", ack); !errors.Is(err, auth.ErrConflict) {
		t.Fatal("new enrollment acknowledged old task", err)
	}
	r := v1.TaskReply{TaskID: d.TaskID, Attempt: *d.Attempt, ResourceID: node, State: "failed", AgentUpdate: d.AgentUpdate, ErrorCode: "update_rolled_back"}
	if err := s.Reply(ctx, node, "task.result", r); !errors.Is(err, auth.ErrConflict) {
		t.Fatal("accepted another enrollment's result", err)
	}
	if _, err := s.db.Exec(`UPDATE tasks SET state='failed',last_error='update_result_unknown' WHERE id=?`, d.TaskID); err != nil {
		t.Fatal(err)
	}
	if err := s.Reply(ctx, node, "task.result", r); !errors.Is(err, auth.ErrConflict) {
		t.Fatal("settled unknown on wrong enrollment", err)
	}
	if after, err := s.Task(ctx, d.TaskID); err != nil || after.ErrorCode != "update_result_unknown" || after.Result != nil {
		t.Fatal("changed old receipt", after, err)
	}
}
