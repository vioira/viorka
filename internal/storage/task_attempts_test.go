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

func dropTaskAttemptSchema(postgres bool) string {
	if postgres {
		return "DROP TRIGGER task_attempt_transition ON tasks; DROP FUNCTION record_task_attempt_transition(); DROP TABLE task_attempt_events;"
	}
	return "DROP TRIGGER task_attempt_transition; DROP TABLE task_attempt_events;"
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
