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
	observe := func(_ string, now time.Time) (time.Time, time.Time) {
		if !observed {
			return now, time.Time{}
		}
		return now, now
	}
	s.ConfigureRolloutObserver(observe)
	advance := func() *agentupdate.Rollout {
		t.Helper()
		if err := s.AdvanceAgentRollout(ctx, observe); err != nil {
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
		if i == 0 {
			// The second wave is queued. Neither resume nor the first dispatch
			// may rely on the earlier successful observation of the canary.
			observed = false
			paused := advance()
			if paused.State != "paused" || paused.Reason != "health_lost" || paused.Nodes[1].State != "queued" {
				t.Fatal("missing canary telemetry did not pause the wave", paused)
			}
			resume := func() error {
				return s.ControlAgentRollout(ctx, "admin", agentupdate.RolloutControl{ID: paused.ID, Action: "resume"})
			}
			if err := resume(); !errors.Is(err, auth.ErrConflict) {
				t.Fatal("resumed before canary telemetry returned", err)
			}
			observed = true
			if err := resume(); err != nil {
				t.Fatal(err)
			}
			observed = false
			if d, err := s.ClaimNodeOperations(ctx, req.Nodes[1].NodeID, false, false, true, false); err != nil || d != nil {
				t.Fatal("dispatched after canary telemetry disappeared", d, err)
			}
			got, err := s.AgentRollout(ctx)
			if err != nil || got.Plan.State != "paused" || got.Plan.Reason != "health_lost" || got.Plan.Nodes[1].TaskID != paused.Nodes[1].TaskID {
				t.Fatal("lost the queued task or failed to pause", got, err)
			}
			task, err := s.Task(ctx, paused.Nodes[1].TaskID)
			if err != nil || task.State != "queued" || len(task.AttemptEvents) != 0 {
				t.Fatal("unhealthy claim consumed an attempt", task, err)
			}
			observed = true
			if err := resume(); err != nil {
				t.Fatal(err)
			}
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
					exec(`UPDATE nodes SET agent_version='2.0.0' WHERE id='node'`)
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
			if reason == "health_timeout" {
				control := agentupdate.RolloutControl{ID: got.Plan.ID, Action: "resume"}
				var heartbeat, sample time.Time
				s.ConfigureRolloutObserver(func(string, time.Time) (time.Time, time.Time) { return heartbeat, sample })
				now := time.Now()
				for _, pair := range [][2]time.Time{
					{time.Time{}, now}, {now.Add(-time.Hour), now}, {now, now.Add(-time.Hour)},
					{now.Add(time.Hour), now}, {now, now.Add(time.Hour)},
				} {
					heartbeat, sample = pair[0], pair[1]
					if err := s.ControlAgentRollout(ctx, "admin", control); !errors.Is(err, auth.ErrConflict) {
						t.Fatal("unverified recovery", pair, err)
					}
				}
				heartbeat, sample = now, now
				if err := s.ControlAgentRollout(ctx, "admin", control); err != nil {
					t.Fatal("could not resume after recovery", err)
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

func TestAgentRolloutImmediatePause(t *testing.T) {
	for _, reason := range []string{"update_rolled_back", "update_rollback_failed", "update_failed", "update_result_unknown", "cancel", "force"} {
		t.Run(reason, func(t *testing.T) {
			ctx := t.Context()
			s, req := rolloutFixture(t)
			req.Nodes[1].Canary = true
			if err := s.StartAgentRollout(ctx, "admin", req); err != nil {
				t.Fatal(err)
			}
			if err := s.AdvanceAgentRollout(ctx, nil); err != nil {
				t.Fatal(err)
			}
			status, err := s.AgentRollout(ctx)
			if err != nil || status.Plan == nil || status.Plan.Nodes[0].State != "queued" || status.Plan.Nodes[1].State != "queued" {
				t.Fatal(status, err)
			}
			first, second := status.Plan.Nodes[0], status.Plan.Nodes[1]
			want := reason
			if reason == "cancel" {
				want = "task_failed"
				if err := s.CancelTask(ctx, "admin", first.TaskID, false); err != nil {
					t.Fatal(err)
				}
			} else {
				d, err := s.ClaimNodeOperations(ctx, first.NodeID, false, false, true, false)
				if err != nil || d == nil || d.TaskID != first.TaskID {
					t.Fatal(d, err)
				}
				if reason == "update_result_unknown" || reason == "force" {
					want = "update_result_unknown"
					if _, err := s.db.Exec(`UPDATE tasks SET deadline_at=? WHERE id=?`, at(time.Now().Add(-25*time.Hour)), first.TaskID); err != nil {
						t.Fatal(err)
					}
					if reason == "force" {
						if err := s.ManagementDisconnected(ctx, first.NodeID); err != nil {
							t.Fatal(err)
						}
						if err := s.CancelTask(ctx, "admin", first.TaskID, true); err != nil {
							t.Fatal(err)
						}
					} else if err := s.Expire(ctx); err != nil {
						t.Fatal(err)
					}
				} else {
					r := v1.TaskReply{TaskID: first.TaskID, Attempt: *d.Attempt, ResourceID: first.NodeID, State: "failed", AgentUpdate: d.AgentUpdate, ErrorCode: reason}
					if err := s.Reply(ctx, first.NodeID, "task.result", r); err != nil {
						t.Fatal(err)
					}
					if err := s.Reply(ctx, first.NodeID, "task.result", r); !errors.Is(err, auth.ErrConflict) {
						t.Fatal("duplicate rollback", err)
					}
				}
			}
			// Deliberately do not run another scheduler pass.
			if d, err := s.ClaimNodeOperations(ctx, second.NodeID, false, false, true, false); err != nil || d != nil {
				t.Fatal("claimed queued sibling after failure", d, err)
			}
			status, err = s.AgentRollout(ctx)
			if err != nil || status.Plan.State != "paused" || status.Plan.Reason != want || status.Plan.Nodes[1].State != "queued" {
				t.Fatal(status.Plan, err)
			}
			if err := s.AdvanceAgentRollout(ctx, nil); err != nil {
				t.Fatal(err)
			}
			var n int
			if err := s.db.QueryRow(`SELECT count(*) FROM audit_logs WHERE action='agent.rollout.pause' AND resource_id=?`, status.Plan.ID).Scan(&n); err != nil || n != 1 {
				t.Fatal("pause audit count", n, err)
			}
		})
	}
}

func TestAgentRolloutDispatchFence(t *testing.T) {
	for _, tc := range []struct{ name, query, reason string }{
		{"catalog", `UPDATE agent_release_assets SET sha256=replace(sha256,'a','c') WHERE arch='amd64'`, "target_unavailable"},
		{"expired_catalog", `UPDATE agent_release_assets SET checked_at='2000-01-01T00:00:00Z'`, "target_unavailable"},
		{"version", `UPDATE nodes SET agent_version='1.5.0' WHERE id='node'`, "target_unavailable"},
		{"capability", `UPDATE nodes SET agent_update_capable=0 WHERE id='node'`, "target_unavailable"},
		{"identity", `UPDATE nodes SET enrollment_used_at='2099-01-01T00:00:00Z' WHERE id='node'`, "node_changed"},
		{"target", `UPDATE tasks SET payload_json=replace(payload_json,'v2.0.0','v9.0.0') WHERE task_type='agent.update'`, "task_failed"},
		{"removed_after_recovery", `DELETE FROM tasks WHERE task_type='agent.update'`, "task_failed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			s, req := rolloutFixture(t)
			if err := s.StartAgentRollout(ctx, "admin", req); err != nil {
				t.Fatal(err)
			}
			if err := s.AdvanceAgentRollout(ctx, nil); err != nil {
				t.Fatal(err)
			}
			if tc.name == "removed_after_recovery" {
				if _, err := s.db.Exec(`UPDATE agent_rollout_members SET recovered=1,heartbeat_at=?,telemetry_at=? WHERE node_id='node'`, now(), now()); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := s.db.Exec(tc.query); err != nil {
				t.Fatal(err)
			}
			if d, err := s.ClaimNodeOperations(ctx, "node", false, false, true, false); err != nil || d != nil {
				t.Fatal("dispatched changed target", d, err)
			}
			if err := s.AdvanceAgentRollout(ctx, nil); err != nil {
				t.Fatal(err)
			}
			status, err := s.AgentRollout(ctx)
			if err != nil || status.Plan.State != "paused" || status.Plan.Reason != tc.reason || status.Plan.Nodes[1].TaskID != "" {
				t.Fatal(status.Plan, err)
			}
			if err := s.ControlAgentRollout(ctx, "admin", agentupdate.RolloutControl{ID: status.Plan.ID, Action: "resume"}); !errors.Is(err, auth.ErrConflict) {
				t.Fatal("resumed changed task", err)
			}
		})
	}
}
