package storage

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/vioira/viorka/internal/auth"
	"github.com/vioira/viorka/internal/inventory"
	"github.com/vioira/viorka/internal/proxy"
	"github.com/vioira/viorka/internal/scheduler"
	"github.com/vioira/viorka/migrations"
	v1 "github.com/vioira/viorka/protocol/v1"
)

func TestRelayProbeTaskVisibility(t *testing.T) {
	ctx := t.Context()
	s, route := scheduledRelayFixture(t)
	before, err := s.TaskPage(ctx, 1, 0, "all")
	if err != nil || len(before.Items) != 1 {
		t.Fatal(before, err)
	}
	if err := s.ScheduleRelayProbes(ctx, time.Now()); err != nil {
		t.Fatal(err)
	}
	probes := scheduler.TaskFilter{Operation: "relay.probe"}
	queued, err := s.TaskPageFiltered(ctx, 1, 0, "all", probes)
	if err != nil || queued.Total != 1 || len(queued.Items) != 1 || queued.Items[0].RelayProbe == nil || queued.Items[0].RelayProbe.Source != "auto" {
		t.Fatal(queued, err)
	}
	id := queued.Items[0].ID
	checkHidden := func() {
		t.Helper()
		page, err := s.TaskPage(ctx, 1, 0, "all")
		if err != nil || page.Total != before.Total || len(page.Items) != 1 || page.Items[0].ID != before.Items[0].ID {
			t.Fatal("hidden probe affected paging", page, err)
		}
		node, err := s.TaskPageFiltered(ctx, 1, 0, "all", scheduler.TaskFilter{NodeID: "other", Since: before.Items[0].CreatedAt})
		if err != nil || node.Total != 1 || len(node.Items) != 1 || node.Items[0].ID != before.Items[0].ID || at(node.OldestCreatedAt) != before.Items[0].CreatedAt {
			t.Fatal("hidden probe affected filtered page", node, err)
		}
		var ov inventory.Overview
		if err := s.overviewRecentTasks(ctx, &ov); err != nil || len(ov.RecentTasks) == 0 || ov.RecentTasks[0].ID == id {
			t.Fatal(ov.RecentTasks, err)
		}
	}
	checkHidden()
	report := func(taskID, dial string) {
		t.Helper()
		d, err := s.ClaimEngineCapabilities(ctx, "other", []string{v1.EngineCapability, v1.RelayProbeCapability}, false)
		if err != nil || d == nil || d.TaskID != taskID || d.Operation != "engine.inspect" || d.Engine.RelayProbe == nil {
			t.Fatal(d, err)
		}
		reply := v1.TaskReply{TaskID: d.TaskID, ResourceID: d.ResourceID, Attempt: *d.Attempt, State: "succeeded",
			Engine: &v1.EngineResult{Name: "realm", Status: "running", Version: d.Engine.Version, Revision: d.Engine.Revision,
				RelayProbe: &v1.RelayProbeResult{RuleID: route.ID, AppliedRevision: uint64(route.ObservedRevision), Listen: "passed", Dial: dial}}}
		if err := s.ReplyEngine(ctx, "other", "task.result", reply); err != nil {
			t.Fatal(err)
		}
	}
	report(id, "passed")
	checkHidden()
	detail, err := s.Task(ctx, id)
	if err != nil || detail.RelayProbe == nil || detail.RelayProbe.Dial != "passed" || detail.RelayProbe.Listen != "passed" {
		t.Fatal(detail, err)
	}
	history, err := s.TaskPageFiltered(ctx, 1, 0, "succeeded", probes)
	if err != nil || history.Total != 1 || len(history.Items) != 1 || history.Items[0].ID != id {
		t.Fatal(history, err)
	}
	// A request key that looks like the scheduler's must not change an API call's source.
	if _, err := s.db.Exec(`UPDATE tasks SET created_at=? WHERE id=?`, at(time.Now().Add(-2*time.Minute)), id); err != nil {
		t.Fatal(err)
	}
	manual, err := s.ProbeRelay(ctx, "admin", route.ID, proxy.RelayAction{Version: route.TargetRevision, RequestKey: auth.Random()})
	if err != nil || manual.RelayProbe == nil || manual.RelayProbe.Source != "manual" {
		t.Fatal(manual, err)
	}
	report(manual.ID, "passed")
	if _, err := s.db.Exec(`UPDATE tasks SET created_at=? WHERE id=?`, at(time.Now().Add(-time.Minute)), manual.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.ScheduleRelayProbes(ctx, time.Now().Add(31*time.Minute)); err != nil {
		t.Fatal(err)
	}
	next, err := s.TaskPageFiltered(ctx, 1, 0, "queued", probes)
	if err != nil || len(next.Items) != 1 {
		t.Fatal(next, err)
	}
	bad := next.Items[0].ID
	report(bad, "timeout")
	for i, expected := range []string{bad, manual.ID} {
		page, err := s.TaskPageFiltered(ctx, 1, i, "all", scheduler.TaskFilter{Query: "中转线路探测"})
		if err != nil || page.Total != 2 || len(page.Items) != 1 || page.Items[0].ID != expected {
			t.Fatal(page, err)
		}
	}
	var ov inventory.Overview
	if err := s.overviewRecentTasks(ctx, &ov); err != nil || len(ov.RecentTasks) == 0 || ov.RecentTasks[0].RelayProbe == nil || ov.RecentTasks[0].RelayProbe.Dial != "timeout" {
		t.Fatal(ov.RecentTasks, err)
	}
	inspection, err := s.EngineAction(ctx, "admin", "realm", proxy.Action{Operation: "engine.inspect", Confirm: true, IdempotencyKey: "probe-ordinary"})
	if err != nil {
		t.Fatal(err)
	}
	ordinary, err := s.TaskPageFiltered(ctx, 1, 0, "all", scheduler.TaskFilter{Operation: "engine.inspect"})
	if err != nil || ordinary.Total != 1 || len(ordinary.Items) != 1 || ordinary.Items[0].ID != inspection.ID || ordinary.Items[0].RelayProbe != nil {
		t.Fatal(ordinary, err)
	}
	for _, tc := range []struct{ state, result string }{
		{"succeeded", `{"engine":{"relay_probe":{"listen":"refused","dial":"passed"}}}`},
		{"succeeded", `{"engine":{"relay_probe":{"listen":"passed"}}}`},
		{"failed", "{}"}, {"cancelled", "{}"},
	} {
		if _, err := s.db.Exec(`UPDATE tasks SET state=?,result_json=? WHERE id=?`, tc.state, tc.result, bad); err != nil {
			t.Fatal(err)
		}
		page, err := s.TaskPageFiltered(ctx, 1, 0, "all", scheduler.TaskFilter{Query: bad})
		if err != nil || page.Total != 1 {
			t.Fatal(tc, page, err)
		}
	}
}

func TestRelayProbeTaskMigration(t *testing.T) {
	ctx := t.Context()
	s, route := scheduledRelayFixture(t)
	if err := s.ScheduleRelayProbes(ctx, time.Now()); err != nil {
		t.Fatal(err)
	}
	const passed = `{"engine":{"relay_probe":{"listen":"passed","dial":"passed"}}}`
	if _, err := s.db.Exec(`UPDATE tasks SET state='succeeded',result_json=? WHERE relay_probe_source='auto'`, passed); err != nil {
		t.Fatal(err)
	}
	for i, key := range []string{"manual-key", auth.Random()} {
		created := at(time.Now().Add(time.Duration(i+1) * time.Minute))
		if _, err := s.db.Exec(`INSERT INTO tasks(id,node_id,task_type,idempotency_key,state,created_at,updated_at,result_json) VALUES(?,'other','engine.inspect',?,'succeeded',?,?,?)`, key, key, created, created, passed); err != nil {
			t.Fatal(err)
		}
		if _, err := s.db.Exec(`INSERT INTO relay_probe_tasks(task_id,route_id,revision,requested_by,request_key) VALUES(?,?,?,'admin',?)`, key, route.ID, route.TargetRevision, key); err != nil {
			t.Fatal(err)
		}
	}
	files, prefix := migrations.Files, ""
	if s.postgres {
		files, prefix = migrations.PostgresFiles, "postgres/"
	}
	raw, err := files.ReadFile(prefix + "0039_relay_probe_tasks.up.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.Exec(`DROP INDEX tasks_visible_created_id; ALTER TABLE tasks DROP COLUMN relay_probe_source;` + string(raw)); err != nil {
		t.Fatal(err)
	}
	page, err := s.TaskPageFiltered(ctx, 10, 0, "all", scheduler.TaskFilter{Operation: "relay.probe"})
	if err != nil || len(page.Items) != 3 || page.Items[2].RelayProbe.Source != "legacy_auto" {
		t.Fatal(page, err)
	}
	visible, err := s.TaskPageFiltered(ctx, 10, 0, "all", scheduler.TaskFilter{Query: "relay.probe"})
	if err != nil || len(visible.Items) != 2 || visible.Items[0].RelayProbe.Source != "legacy" || visible.Items[1].RelayProbe.Source != "legacy" {
		t.Fatal(visible, err)
	}
	if _, err := s.db.Exec(`UPDATE tasks SET relay_probe_source='auto' WHERE task_type='engine.apply'`); err == nil {
		t.Fatal("accepted an automatic probe tag on an apply task")
	}
	path := filepath.Join(t.TempDir(), "snapshot")
	if err := s.Backup(ctx, path); err != nil {
		t.Fatal(err)
	}
	if err := ValidateSnapshot(ctx, path); err != nil {
		t.Fatal(err)
	}
}
