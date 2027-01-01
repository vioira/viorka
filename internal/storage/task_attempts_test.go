package storage

import (
	"errors"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/vioira/viorka/internal/auth"
	"github.com/vioira/viorka/internal/proxy"
	"github.com/vioira/viorka/internal/scheduler"
	v1 "github.com/vioira/viorka/protocol/v1"
)

const dropMemoryPercentagesSchema = `ALTER TABLE metrics_history DROP COLUMN swap_percent_count;
ALTER TABLE metrics_history DROP COLUMN swap_percent_sum;
ALTER TABLE metrics_history DROP COLUMN ram_percent_count;
ALTER TABLE metrics_history DROP COLUMN ram_percent_sum;
ALTER TABLE metrics_history_old DROP COLUMN swap_percent_count;
ALTER TABLE metrics_history_old DROP COLUMN swap_percent_sum;
ALTER TABLE metrics_history_old DROP COLUMN ram_percent_count;
ALTER TABLE metrics_history_old DROP COLUMN ram_percent_sum;
`
const dropHysteria2OptionsSchema = "ALTER TABLE nodes DROP COLUMN hysteria2_options_capable; ALTER TABLE engine_targets DROP COLUMN requires_hysteria2_options; ALTER TABLE engine_operations DROP COLUMN requires_hysteria2_options; "
const dropAgentUserAgentSchema = "DROP TABLE agent_user_agent_nodes; DROP TABLE agent_user_agent_settings; "
const dropHoppingSchema = "DROP TABLE engine_hopping_reservations; ALTER TABLE nodes DROP COLUMN hopping_capable; ALTER TABLE engine_targets DROP COLUMN requires_hopping; ALTER TABLE engine_operations DROP COLUMN requires_hopping; "

func dropTaskAttemptSchema(postgres bool) string {
	const later = dropMemoryPercentagesSchema + dropHysteria2OptionsSchema + dropAgentUserAgentSchema + dropHoppingSchema + "DROP TABLE node_registration_categories; DROP TABLE member_traffic_hourly; DROP TABLE member_traffic_coverage; " +
		"DROP INDEX tasks_visible_created_id; ALTER TABLE tasks DROP COLUMN relay_probe_source; ALTER TABLE status_publication DROP COLUMN daily_traffic_days; DROP TABLE singbox_admission_blocks; DROP TABLE singbox_admission; ALTER TABLE nodes DROP COLUMN singbox_admission_capable; ALTER TABLE singbox_grant_meters DROP COLUMN held_at_retirement;"
	if postgres {
		return later + "DROP TRIGGER task_attempt_transition ON tasks; DROP FUNCTION record_task_attempt_transition(); DROP TABLE task_attempt_events;"
	}
	return later + "DROP TRIGGER task_attempt_transition; DROP TABLE task_attempt_events;"
}

func TestTaskAttemptEvents(t *testing.T) {
	ctx, s := t.Context(), engineFixture(t)
	task, err := s.CreateTask(ctx, "admin", "node", "timeline")
	if err != nil || len(task.AttemptEvents) != 0 {
		t.Fatal(task, err)
	}
	expected := []scheduler.TaskAttemptEvent{}
	check := func(state string, attempt uint64) {
		t.Helper()
		got, err := s.Task(ctx, task.ID)
		if err != nil || got.State != state || got.Attempt != attempt {
			t.Fatal(got, err)
		}
		if state == "dispatched" || state == "accepted" {
			expected = append(expected, scheduler.TaskAttemptEvent{State: state, Attempt: attempt, RecordedAt: got.UpdatedAt})
		}
		if !reflect.DeepEqual(got.AttemptEvents, expected) {
			t.Fatalf("attempt events %+v, expected %+v", got.AttemptEvents, expected)
		}
	}
	for attempt := uint64(1); attempt <= 2; attempt++ {
		if d, err := s.Claim(ctx, "node"); err != nil || d == nil || d.TaskID != task.ID {
			t.Fatal(d, err)
		}
		check("dispatched", attempt)
		if attempt == 1 {
			if _, err := s.db.Exec(`UPDATE tasks SET lease_until=? WHERE id=?`, at(time.Now().Add(-time.Minute)), task.ID); err != nil {
				t.Fatal(err)
			}
		}
	}
	ack := v1.TaskReply{TaskID: task.ID, ResourceID: "node", State: "accepted", Attempt: 1}
	if err := s.Reply(ctx, "node", "task.ack", ack); !errors.Is(err, auth.ErrConflict) {
		t.Fatal("accepted stale attempt", err)
	}
	ack.Attempt = 2
	for range 2 {
		if err := s.Reply(ctx, "node", "task.ack", ack); err != nil {
			t.Fatal(err)
		}
	}
	check("accepted", 2)
	reply := v1.TaskReply{TaskID: task.ID, ResourceID: "node", Attempt: 2, State: "succeeded", Inspection: &v1.Inspection{OS: "linux"}}
	if err := s.Reply(ctx, "node", "task.result", reply); err != nil {
		t.Fatal(err)
	}
	check("succeeded", 2)
	page, err := s.TaskPage(ctx, 1, 0, "all")
	if err != nil || len(page.Items) != 1 || len(page.Items[0].AttemptEvents) != 0 {
		t.Fatal("page included detail history", page, err)
	}
	path := filepath.Join(t.TempDir(), "snapshot.db")
	if err := s.Backup(ctx, path); err != nil {
		t.Fatal(err)
	}
	if err := ValidateSnapshot(ctx, path); err != nil {
		t.Fatal(err)
	}
	db, err := snapshotDB(path, false)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec("DROP TRIGGER task_attempt_transition"); err != nil {
		t.Fatal(err)
	}
	if err := ValidateSnapshot(ctx, path); err == nil {
		t.Fatal("snapshot missing timeline trigger accepted")
	}
	if _, err := s.db.Exec("DELETE FROM tasks WHERE id=?", task.ID); err != nil {
		t.Fatal(err)
	}
	var count int
	if err := s.db.QueryRow("SELECT count(*) FROM task_attempt_events WHERE task_id=?", task.ID).Scan(&count); err != nil || count != 0 {
		t.Fatal("attempt history outlived task", count, err)
	}
}

func TestTaskEngineInspection(t *testing.T) {
	ctx, s := t.Context(), engineFixture(t)
	dispatched := actionEngine(t, s, "sing", "stop", "engine.stop", 0)
	if _, err := s.db.Exec("UPDATE tasks SET deadline_at=? WHERE id=?", at(time.Now().Add(-time.Minute)), dispatched.TaskID); err != nil {
		t.Fatal(err)
	}
	if err := s.Expire(ctx); err != nil {
		t.Fatal(err)
	}
	failed, err := s.Task(ctx, dispatched.TaskID)
	if err != nil || failed.InspectEngineID != "sing" || failed.State != "failed" || failed.Result != nil {
		t.Fatal(failed, err)
	}
	check := proxy.Action{Operation: "engine.inspect", Confirm: true, IdempotencyKey: "check"}
	if _, err := s.EngineAction(ctx, "operator", failed.InspectEngineID, check); !errors.Is(err, proxy.ErrForbidden) {
		t.Fatal("inspection bypassed node grant", err)
	}
	queued, err := s.EngineAction(ctx, "admin", failed.InspectEngineID, check)
	if err != nil || queued.Operation != "engine.inspect" || queued.ID == failed.ID || queued.InspectEngineID != "" {
		t.Fatal(queued, err)
	}
	if old, err := s.Task(ctx, failed.ID); err != nil || !reflect.DeepEqual(old, failed) {
		t.Fatal("original result overwritten", old, err)
	}
}

func TestTaskIdempotencyAcrossOperations(t *testing.T) {
	ctx, s := t.Context(), engineFixture(t)
	target := v1.TrafficCalibration{PeriodStart: time.Now().UTC().Add(-time.Hour), RXBytes: "110", TXBytes: "220"}
	type result struct {
		id  string
		err error
	}
	results := make(chan result, 8)
	for i := 0; i < cap(results); i++ {
		go func() {
			c := target
			if i%2 == 0 {
				c.PeriodStart = c.PeriodStart.In(time.FixedZone("UTC+8", 8*3600))
			}
			task, err := s.CreateTrafficCalibration(ctx, "admin", "node", "one", c)
			results <- result{task.ID, err}
		}()
	}
	var id string
	for range cap(results) {
		r := <-results
		if r.err != nil || r.id == "" || id != "" && id != r.id {
			t.Fatal("concurrent duplicate", r)
		}
		id = r.id
	}
	var audits int
	if err := s.db.QueryRow(`SELECT count(*) FROM audit_logs WHERE action='traffic.calibrate' AND resource_id=?`, id).Scan(&audits); err != nil || audits != 1 {
		t.Fatal("audits", audits, err)
	}
	changed := target
	changed.TXBytes = "221"
	if _, err := s.CreateTrafficCalibration(ctx, "admin", "node", "one", changed); !errors.Is(err, auth.ErrConflict) {
		t.Fatal("different target accepted", err)
	}
	if _, err := s.CreateTask(ctx, "admin", "node", "one"); !errors.Is(err, auth.ErrConflict) {
		t.Fatal("different operation accepted", err)
	}
	if _, err := s.EngineAction(ctx, "admin", "sing", proxy.Action{Operation: "engine.inspect", Confirm: true, IdempotencyKey: "one"}); !errors.Is(err, proxy.ErrConflict) {
		t.Fatal("engine reused calibration key", err)
	}
	if countTasks(t, s) != 1 {
		t.Fatal("created multiple tasks")
	}
	d, err := s.ClaimSupported(ctx, "node", true)
	if err != nil || d == nil || d.TaskID != id {
		t.Fatal(d, err)
	}
	reply := v1.TaskReply{TaskID: id, Attempt: *d.Attempt, ResourceID: "node", State: "succeeded", TrafficCalibration: &target, TrafficBefore: &changed}
	for i := range 2 {
		if i == 1 {
			zone := time.FixedZone("UTC-5", -5*3600)
			before, after := changed, target
			before.PeriodStart, after.PeriodStart = before.PeriodStart.In(zone), after.PeriodStart.In(zone)
			reply.TrafficBefore, reply.TrafficCalibration = &before, &after
		}
		if err := s.Reply(ctx, "node", "task.result", reply); err != nil {
			t.Fatal("identical result", err)
		}
	}
	reply.TrafficBefore = &target
	if err := s.Reply(ctx, "node", "task.result", reply); !errors.Is(err, auth.ErrConflict) {
		t.Fatal("different receipt accepted", err)
	}
	if again, err := s.CreateTrafficCalibration(ctx, "admin", "node", "one", target); err != nil || again.ID != id || again.State != "succeeded" {
		t.Fatal("recreated completed calibration", again, err)
	}
}

func TestTaskReplyRejectsMixedPayloads(t *testing.T) {
	ctx, s := t.Context(), engineFixture(t)
	task, err := s.CreateTask(ctx, "admin", "node", "receipt")
	if err != nil {
		t.Fatal(err)
	}
	d, err := s.Claim(ctx, "node")
	if err != nil || d == nil {
		t.Fatal(d, err)
	}
	base := v1.TaskReply{TaskID: task.ID, ResourceID: "node", Attempt: *d.Attempt, State: "accepted"}
	for _, kind := range []string{"task.ack", "task.result", "task.other"} {
		reply := base
		if kind == "task.result" {
			reply.State = "succeeded"
			reply.Inspection = &v1.Inspection{OS: "linux"}
		}
		if kind != "task.other" {
			reply.TrafficBefore = &v1.TrafficCalibration{PeriodStart: time.Now().UTC(), RXBytes: "0", TXBytes: "0"}
		}
		if err := s.Reply(ctx, "node", kind, reply); !errors.Is(err, auth.ErrInvalid) {
			t.Fatal(kind, err)
		}
	}
	if got, err := s.Task(ctx, task.ID); err != nil || got.State != "dispatched" || got.Result != nil {
		t.Fatal(got, err)
	}
}

func TestLateTaskReplies(t *testing.T) {
	for _, operation := range []string{"node.inspect", "engine.stop"} {
		for _, order := range []string{"result", "ack", "expiry"} {
			t.Run(operation+"/"+order, func(t *testing.T) {
				s := engineFixture(t)
				ctx := t.Context()
				var v v1.TaskReply
				if operation == "engine.stop" {
					d := actionEngine(t, s, "sing", "deadline", operation, 0)
					v = v1.TaskReply{TaskID: d.TaskID, ResourceID: d.ResourceID, Attempt: *d.Attempt, State: "succeeded", Engine: &v1.EngineResult{Name: d.Engine.Name, Version: d.Engine.Version, Revision: d.Engine.Revision, Status: "stopped"}}
				} else {
					task, err := s.CreateTask(ctx, "admin", "node", "deadline")
					if err != nil {
						t.Fatal(err)
					}
					d, err := s.Claim(ctx, "node")
					if err != nil || d == nil || d.TaskID != task.ID {
						t.Fatalf("claim = %v, %v", d, err)
					}
					v = v1.TaskReply{TaskID: task.ID, ResourceID: "node", Attempt: *d.Attempt, State: "succeeded", Inspection: &v1.Inspection{OS: "linux"}}
				}
				if _, err := s.db.ExecContext(ctx, "UPDATE tasks SET deadline_at=? WHERE id=?", at(time.Now().Add(-time.Second)), v.TaskID); err != nil {
					t.Fatal(err)
				}
				check := func() {
					t.Helper()
					task, err := s.Task(ctx, v.TaskID)
					if err != nil || task.State != "failed" || task.ErrorCode != "deadline_exceeded" {
						t.Fatalf("expired = %v, %v", task, err)
					}
					if operation == "engine.stop" && engineAt(t, s, "sing").Status != "unknown" {
						t.Fatal("late stop result changed observed status")
					}
				}
				switch order {
				case "expiry":
					if err := s.Expire(ctx); err != nil {
						t.Fatal(err)
					}
					check()
				case "ack":
					ack := v1.TaskReply{TaskID: v.TaskID, ResourceID: v.ResourceID, Attempt: v.Attempt, State: "accepted"}
					if err := s.Reply(ctx, "node", "task.ack", ack); err != nil {
						t.Fatal(err)
					}
					check()
				}
				err := s.Reply(ctx, "node", "task.result", v)
				if operation == "node.inspect" && !errors.Is(err, auth.ErrConflict) || operation == "engine.stop" && err != nil {
					t.Fatalf("late result = %v", err)
				}
				check()
				if err := s.Expire(ctx); err != nil {
					t.Fatal(err)
				}
				check()
			})
		}
	}
}
