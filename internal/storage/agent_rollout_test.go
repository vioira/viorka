package storage

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/vioira/viorka/internal/agentupdate"
	"github.com/vioira/viorka/internal/auth"
	v1 "github.com/vioira/viorka/protocol/v1"
)

func rolloutFixture(t *testing.T) (*Store, agentupdate.RolloutRequest) {
	t.Helper()
	ctx, s := t.Context(), engineFixture(t)
	if err := s.InitSettings(ctx, "https://panel.test"); err != nil {
		t.Fatal(err)
	}
	assets := map[string]v1.AgentUpdate{"amd64": {Version: "v2.0.0", SHA256: strings.Repeat("a", 64)}, "arm64": {Version: "v2.0.0", SHA256: strings.Repeat("b", 64)}}
	if err := s.SaveAgentReleases(ctx, assets); err != nil {
		t.Fatal(err)
	}
	for node, arch := range map[string]string{"node": "amd64", "other": "arm64"} {
		if err := s.Online(ctx, node, v1.Hello{OS: "linux", Arch: arch, AgentVersion: "1.0.0", Capabilities: []string{v1.AgentUpdateCapability}}); err != nil {
			t.Fatal(err)
		}
		auto := true
		if err := s.SetAgentUpdatePolicy(ctx, "admin", node, &auto, nil); err != nil {
			t.Fatal(err)
		}
	}
	status, err := s.AgentRollout(ctx)
	if err != nil || len(status.Candidates) != 2 || status.Plan != nil {
		t.Fatal(status, err)
	}
	status.Candidates[0].Canary = true
	return s, agentupdate.RolloutRequest{StartsAt: time.Now(), EndsAt: time.Now().Add(time.Hour), Concurrency: 2, Nodes: status.Candidates}
}

func TestAgentRollout(t *testing.T) {
	s, req := rolloutFixture(t)
	ctx := t.Context()
	req.StartsAt = time.Now().Add(time.Minute)
	if err := s.StartAgentRollout(ctx, "operator", req); !errors.Is(err, auth.ErrUnauthorized) {
		t.Fatal(err)
	}
	forged := req
	forged.Nodes = append([]agentupdate.RolloutTarget(nil), req.Nodes...)
	forged.Nodes[1].Target.SHA256 = forged.Nodes[0].Target.SHA256
	if err := s.StartAgentRollout(ctx, "admin", forged); !errors.Is(err, auth.ErrConflict) {
		t.Fatal(err)
	}
	if err := s.StartAgentRollout(ctx, "admin", req); err != nil {
		t.Fatal(err)
	}
	if err := s.StartAgentRollout(ctx, "admin", req); !errors.Is(err, auth.ErrConflict) {
		t.Fatal("duplicate", err)
	}
	var observed bool
	advance := func() *agentupdate.Rollout {
		t.Helper()
		if err := s.AdvanceAgentRollout(ctx, func(_ string, now time.Time) (time.Time, time.Time) {
			if !observed {
				return now, time.Time{}
			}
			return now, now
		}); err != nil {
			t.Fatal(err)
		}
		status, err := s.AgentRollout(ctx)
		if err != nil || status.Plan == nil {
			t.Fatal(status, err)
		}
		return status.Plan
	}
	if p := advance(); p.Nodes[0].TaskID != "" {
		t.Fatal("early", p)
	}
	if _, err := s.QueueAgentUpdate(ctx, "admin", "node", req.Nodes[0].Target); !errors.Is(err, auth.ErrConflict) {
		t.Fatal("manual bypass", err)
	}
	if id, err := s.ScheduleAgentUpdate(ctx, ""); err != nil || id != "" {
		t.Fatal("auto bypass", id, err)
	}
	if _, err := s.db.Exec(`UPDATE agent_rollout SET starts_at=?`, at(time.Now().Add(-time.Minute))); err != nil {
		t.Fatal(err)
	}
	first := advance()
	if first.Nodes[0].TaskID == "" || first.Nodes[1].TaskID != "" {
		t.Fatal("canary", first)
	}
	for i, m := range req.Nodes {
		d, err := s.ClaimNodeOperations(ctx, m.NodeID, false, false, true, false)
		if err != nil || d == nil || *d.AgentUpdate != m.Target {
			t.Fatal(i, d, err)
		}
		if err := s.Online(ctx, m.NodeID, v1.Hello{OS: "linux", Arch: m.Arch, AgentVersion: "2.0.0", Capabilities: []string{v1.AgentUpdateCapability}}); err != nil {
			t.Fatal(err)
		}
		if err := s.Reply(ctx, m.NodeID, "task.result", v1.TaskReply{TaskID: d.TaskID, Attempt: *d.Attempt, ResourceID: m.NodeID, State: "succeeded", AgentUpdate: &m.Target}); err != nil {
			t.Fatal(err)
		}
		if p := advance(); p.Nodes[i].State != "observing" {
			t.Fatal("skipped observation", p)
		}
		if _, err = s.db.Exec(`UPDATE tasks SET updated_at=? WHERE id=?`, at(time.Now().Add(-2*time.Minute)), d.TaskID); err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			if p := advance(); p.Nodes[1].TaskID != "" || p.Nodes[0].HeartbeatAt == "" || p.Nodes[0].TelemetryAt != "" {
				t.Fatal("heartbeat alone", p)
			}
			observed = true
		}
		if p := advance(); p.Nodes[i].State != "recovered" || p.Nodes[i].TelemetryAt == "" {
			t.Fatal("recovery", p)
		}
	}
	if p := advance(); p.State != "completed" {
		t.Fatal(p)
	}
}

func TestAgentRolloutPause(t *testing.T) {
	for _, reason := range []string{"update_result_unknown", "update_rolled_back", "window_closed", "target_unavailable", "admin_changed", "health_timeout"} {
		t.Run(reason, func(t *testing.T) {
			s, req := rolloutFixture(t)
			ctx := t.Context()
			req.Concurrency = 1
			if err := s.StartAgentRollout(ctx, "admin", req); err != nil {
				t.Fatal(err)
			}
			exec := func(q string, args ...any) {
				t.Helper()
				if _, err := s.db.Exec(q, args...); err != nil {
					t.Fatal(err)
				}
			}
			switch reason {
			case "window_closed":
				exec(`UPDATE agent_rollout SET starts_at=?,ends_at=?`, at(time.Now().Add(-time.Hour)), at(time.Now().Add(-time.Minute)))
			case "admin_changed":
				exec(`UPDATE users SET disabled=1 WHERE id='admin'`)
			case "target_unavailable":
				exec(`UPDATE agent_release_assets SET version='v3.0.0'`)
			default:
				if err := s.AdvanceAgentRollout(ctx, nil); err != nil {
					t.Fatal(err)
				}
				d, err := s.ClaimNodeOperations(ctx, "node", false, false, true, false)
				if err != nil || d == nil {
					t.Fatal(err)
				}
				if reason == "update_result_unknown" {
					exec(`UPDATE tasks SET deadline_at=? WHERE id=?`, at(time.Now().Add(-25*time.Hour)), d.TaskID)
					if err := s.Expire(ctx); err != nil {
						t.Fatal(err)
					}
				} else if reason == "health_timeout" {
					exec(`UPDATE tasks SET state='succeeded',updated_at=? WHERE id=?`, at(time.Now().Add(-11*time.Minute)), d.TaskID)
				} else if err := s.Reply(ctx, "node", "task.result", v1.TaskReply{TaskID: d.TaskID, Attempt: *d.Attempt, State: "failed", ResourceID: "node", AgentUpdate: &req.Nodes[0].Target, ErrorCode: reason}); err != nil {
					t.Fatal(err)
				}
			}
			if err := s.AdvanceAgentRollout(ctx, nil); err != nil {
				t.Fatal(err)
			}
			got, err := s.AgentRollout(ctx)
			if err != nil || got.Plan == nil || got.Plan.State != "paused" || got.Plan.Reason != reason || got.Plan.Nodes[1].TaskID != "" {
				t.Fatal(got.Plan, err)
			}
			if node, err := s.ScheduleAgentUpdate(ctx, ""); err != nil || node != "" {
				t.Fatal("auto bypass", node, err)
			}
			if reason == "update_result_unknown" || reason == "update_rolled_back" {
				if err := s.ControlAgentRollout(ctx, "admin", agentupdate.RolloutControl{ID: got.Plan.ID, Action: "resume"}); !errors.Is(err, auth.ErrConflict) {
					t.Fatal("unsafe resume", err)
				}
			}
		})
	}
}

func TestAgentRolloutSnapshot(t *testing.T) {
	s, req := rolloutFixture(t)
	ctx := t.Context()
	for i := range req.Nodes {
		req.Nodes[i].Canary = true
	}
	req.Concurrency = 1
	if err := s.StartAgentRollout(ctx, "admin", req); err != nil {
		t.Fatal(err)
	}
	if err := s.AdvanceAgentRollout(ctx, nil); err != nil {
		t.Fatal(err)
	}
	p, err := s.AgentRollout(ctx)
	if err != nil || p.Plan.Nodes[0].TaskID == "" || p.Plan.Nodes[1].TaskID != "" {
		t.Fatal("concurrency", p, err)
	}
	path := filepath.Join(t.TempDir(), "snapshot")
	if err := s.Backup(ctx, path); err != nil {
		t.Fatal(err)
	}
	if err := ValidateBackupSnapshot(ctx, path); err != nil {
		t.Fatal(err)
	}
	if err := PrepareRestoredSnapshot(ctx, path); err != nil {
		t.Fatal(err)
	}
	db, err := snapshotDB(path, true)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var count int
	if err := db.QueryRow("SELECT count(*) FROM agent_rollout_members").Scan(&count); err != nil || count != 0 {
		t.Fatal("restored plan", count, err)
	}
	if err := s.ControlAgentRollout(ctx, "admin", agentupdate.RolloutControl{ID: p.Plan.ID, Action: "stop"}); err != nil {
		t.Fatal(err)
	}
	if d, err := s.ClaimNodeOperations(ctx, "node", false, false, true, false); err != nil || d != nil {
		t.Fatal("stopped task", d, err)
	}
	if id, err := s.ScheduleAgentUpdate(ctx, ""); err != nil || id != "" {
		t.Fatal("auto after stop", id, err)
	}
}

func TestAgentRolloutClaimAndResume(t *testing.T) {
	ctx := t.Context()
	s, req := rolloutFixture(t)
	if err := s.StartAgentRollout(ctx, "admin", req); err != nil {
		t.Fatal(err)
	}
	if err := s.AdvanceAgentRollout(ctx, nil); err != nil {
		t.Fatal(err)
	}
	if err := s.SuspendUnobservableRollout(ctx); err != nil {
		t.Fatal(err)
	}
	p, err := s.AgentRollout(ctx)
	if err != nil || p.Plan.State != "paused" || p.Plan.Reason != "telemetry_disabled" {
		t.Fatal(p, err)
	}
	if d, err := s.ClaimNodeOperations(ctx, "node", false, false, true, false); err != nil || d != nil {
		t.Fatal("paused claim", d, err)
	}
	if err := s.ControlAgentRollout(ctx, "admin", agentupdate.RolloutControl{ID: p.Plan.ID, Action: "resume"}); err != nil {
		t.Fatal(err)
	}
	if d, err := s.ClaimNodeOperations(ctx, "node", false, false, true, false); err != nil || d == nil || d.TaskID != p.Plan.Nodes[0].TaskID {
		t.Fatal("lost queued task", d, err)
	}
	if err := s.ControlAgentRollout(ctx, "admin", agentupdate.RolloutControl{ID: p.Plan.ID, Action: "stop"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`UPDATE tasks SET lease_until=NULL`); err != nil {
		t.Fatal(err)
	}
	if d, err := s.ClaimNodeOperations(ctx, "node", false, false, true, false); err != nil || d != nil {
		t.Fatal("redelivered stopped task before deadline", d, err)
	}
}

func TestAgentRolloutReenrollment(t *testing.T) {
	ctx := t.Context()
	s, req := rolloutFixture(t)
	if _, err := s.db.Exec(`INSERT INTO tasks(id,node_id,task_type,idempotency_key,state,created_at,updated_at,last_error,attempt,payload_json) VALUES('old','node','agent.update','old','failed',?,?,'update_result_unknown',1,'{"delivery":{"proxy":""}}')`, at(time.Now().Add(-time.Hour)), now()); err != nil {
		t.Fatal(err)
	}
	if err := s.StartAgentRollout(ctx, "admin", req); !errors.Is(err, auth.ErrConflict) {
		t.Fatal("ignored unknown update", err)
	}
	if _, err := s.db.Exec(`UPDATE nodes SET enrollment_used_at=? WHERE id='node'`, now()); err != nil {
		t.Fatal(err)
	}
	if task, err := s.AgentUpdateReceiptTask(ctx, "node"); err != nil || task != "" {
		t.Fatal("asked new identity for old receipt", task, err)
	}
	if err := s.StartAgentRollout(ctx, "admin", req); err != nil {
		t.Fatal(err)
	}
	if err := s.AdvanceAgentRollout(ctx, nil); err != nil {
		t.Fatal(err)
	}
	if d, err := s.ClaimNodeOperations(ctx, "node", false, false, true, false); err != nil || d == nil {
		t.Fatal("new Agent blocked", d, err)
	}
}
