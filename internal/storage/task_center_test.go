package storage

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/vioira/viorka/internal/auth"
	"github.com/vioira/viorka/internal/scheduler"
)

func TestNodeOptions(t *testing.T) {
	s, err := openRepositoryTestStore(t, filepath.Join(t.TempDir(), "db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	var args []any
	for i := 1; i <= 1000; i++ {
		name := "普通节点"
		if i == 1000 {
			name = "École 最后Edge_%!"
		}
		args = append(args, fmt.Sprintf("node-%04d", i), name)
	}
	values := strings.TrimSuffix(strings.Repeat("(?,?,'vps','offline','now'),", 1000), ",")
	if _, err = s.db.ExecContext(t.Context(), "INSERT INTO nodes(id,name,kind,state,created_at) VALUES "+values, args...); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		query               string
		offset, total, size int
		first               string
	}{
		{"", 0, 1000, 20, "node-0001"},
		{"节点", 20, 999, 20, "node-0021"},
		{"  最后EDGE  ", 0, 1, 1, "node-1000"},
		{"École", 0, 1, 1, "node-1000"},
		{"NODE-1000", 0, 1, 1, "node-1000"},
		{"_%!", 0, 1, 1, "node-1000"},
		{"%", 0, 1, 1, "node-1000"},
		{"_", 0, 1, 1, "node-1000"},
		{"最后", 20, 1, 0, ""},
		{"missing", 0, 0, 0, ""},
	} {
		page, err := s.NodeOptions(t.Context(), tc.query, 20, tc.offset)
		if err != nil || page.Total != tc.total || page.Items == nil || len(page.Items) != tc.size ||
			(tc.size > 0 && page.Items[0].ID != tc.first) {
			t.Fatalf("query %q offset %d: %+v, %v", tc.query, tc.offset, page, err)
		}
	}
}

func TestTaskCenterPaginationMetadataAndSummary(t *testing.T) {
	ctx := context.Background()
	s, err := openRepositoryTestStore(t, filepath.Join(t.TempDir(), "db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	_, err = s.db.Exec(`INSERT INTO nodes(id,name,kind,state,created_at) VALUES('n1','First','vps','offline',?),('n2','Second','nat','offline',?)`, now(), now())
	if err != nil {
		t.Fatal(err)
	}
	empty, err := s.TaskSummary(ctx)
	if err != nil || empty.Total != 0 || empty.Active != 0 || empty.SuccessRate != nil {
		t.Fatalf("empty %+v %v", empty, err)
	}
	timestamp := at(time.Now().Add(-time.Hour))
	for _, v := range []struct {
		id, node, state, created string
		attempt                  int
	}{
		{"a", "n1", "queued", timestamp, 0},
		{"b", "n2", "failed", timestamp, 2},
		{"c", "n1", "failed", timestamp, 3},
		{"old", "n2", "queued", at(time.Now().Add(-25 * time.Hour)), 0},
	} {
		_, err = s.db.Exec(`INSERT INTO tasks(id,node_id,task_type,idempotency_key,state,attempt,last_error,payload_json,created_at,updated_at,deadline_at) VALUES(?,?,'node.inspect',?,?,?,'secret internal error','{"secret":"hidden payload"}',?,?,?)`, v.id, v.node, v.id+"-key", v.state, v.attempt, v.created, v.created, at(time.Now().Add(time.Minute)))
		if err != nil {
			t.Fatal(err)
		}
	}
	first, err := s.TaskPage(ctx, 2, 0, "all")
	if err != nil || len(first.Items) != 2 || first.Items[0].ID != "c" || first.Items[1].ID != "b" || first.Total != 4 {
		t.Fatalf("first %+v %v", first, err)
	}
	if first.Items[1].NodeName != "Second" || first.Items[1].Attempt != 2 || first.Items[1].MaxAttempts != 3 || first.Items[1].CreatedAt != timestamp {
		t.Fatalf("metadata %+v", first.Items[1])
	}
	b, _ := json.Marshal(first)
	if strings.Contains(string(b), "secret") || strings.Contains(string(b), "payload") {
		t.Fatal("private task data exposed", string(b))
	}
	// New pages include intervening inserts and state changes.
	_, err = s.db.Exec(`INSERT INTO tasks(id,node_id,task_type,idempotency_key,state,created_at,updated_at,deadline_at) VALUES('new','n1','node.inspect','new-key','queued',?,?,?)`, now(), now(), at(time.Now().Add(time.Minute)))
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.db.Exec(`UPDATE tasks SET state='succeeded' WHERE id='b'`)
	if err != nil {
		t.Fatal(err)
	}
	next, err := s.TaskPage(ctx, 2, 2, "all")
	if err != nil || len(next.Items) != 2 || next.Items[0].ID != "b" || next.Total != 5 {
		t.Fatalf("next %+v %v", next, err)
	}
	failed, err := s.TaskPage(ctx, 1, 0, "failed")
	if err != nil || len(failed.Items) != 1 || failed.Items[0].ID != "c" || failed.Total != 1 {
		t.Fatalf("failed %+v %v", failed, err)
	}
	if outside, err := s.TaskPage(ctx, 2, 100, "all"); err != nil || len(outside.Items) != 0 || outside.Total != 5 {
		t.Fatal(err)
	}
	summary, err := s.TaskSummary(ctx)
	if err != nil || summary.Total != 4 || summary.Succeeded != 1 || summary.Failed != 1 || summary.Active != 3 || summary.SuccessRate == nil || *summary.SuccessRate != 50 {
		t.Fatalf("summary %+v %v", summary, err)
	}
	// Known expiry codes are public; arbitrary errors stay private.
	_, err = s.db.Exec(`UPDATE tasks SET last_error='deadline_exceeded' WHERE id='c'`)
	if err != nil {
		t.Fatal(err)
	}
	task, err := s.Task(ctx, "c")
	if err != nil || task.ErrorCode != "deadline_exceeded" {
		t.Fatalf("error code %+v %v", task, err)
	}

	_, err = s.db.Exec(`UPDATE tasks SET result_json='{"state":"failed","error_code":"inspection_failed"}' WHERE id='c'`)
	if err != nil {
		t.Fatal(err)
	}
	task, err = s.Task(ctx, "c")
	if err != nil || task.ErrorCode != "inspection_failed" {
		t.Fatalf("Agent error code %+v %v", task, err)
	}
	s.Close()
	if _, err = s.TaskSummary(ctx); err == nil {
		t.Fatal("summary masked unavailable storage")
	}
	if _, err = s.TaskPage(ctx, 1, 0, "all"); err == nil {
		t.Fatal("list masked unavailable storage")
	}
}

func TestTaskPageFiltered(t *testing.T) {
	ctx := t.Context()
	s, err := openRepositoryTestStore(t, filepath.Join(t.TempDir(), "db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, err = s.db.Exec(`INSERT INTO nodes(id,name,kind,state,created_at) VALUES('n1','Tokyo-Edge','vps','online',?),('n2','Berlin-NAT','nat','online',?)`, now(), now()); err != nil {
		t.Fatal(err)
	}
	recent := at(time.Now().Add(-30 * time.Minute))
	older := at(time.Now().Add(-48 * time.Hour))
	rows := []struct{ id, node, op, state, created, lastErr string }{
		{"t1", "n1", "engine.apply", "succeeded", recent, ""},
		{"t2", "n1", "node.inspect", "failed", recent, "private_db_error_token"},
		{"t3", "n2", "engine.apply", "queued", older, ""},
	}
	for _, r := range rows {
		if _, err = s.db.Exec(`INSERT INTO tasks(id,node_id,task_type,idempotency_key,state,last_error,payload_json,created_at,updated_at,deadline_at) VALUES(?,?,?,?,?,?,'{"secret":"never_searchable"}',?,?,?)`, r.id, r.node, r.op, r.id+"-k", r.state, r.lastErr, r.created, r.created, at(time.Now().Add(time.Minute))); err != nil {
			t.Fatal(err)
		}
	}

	byNode, err := s.TaskPageFiltered(ctx, 10, 0, "all", scheduler.TaskFilter{NodeID: "n1"})
	if err != nil || len(byNode.Items) != 2 || byNode.Items[0].ID != "t2" || byNode.Items[1].ID != "t1" {
		t.Fatalf("node filter unexpected: %+v %v", byNode, err)
	}
	for _, tc := range []struct{ node, want string }{{"", older}, {"n1", recent}, {"missing", ""}} {
		page, err := s.TaskPageFiltered(ctx, 1, 0, "all", scheduler.TaskFilter{NodeID: tc.node, Since: older})
		if err != nil || tc.want == "" && !page.OldestCreatedAt.IsZero() || tc.want != "" && at(page.OldestCreatedAt) != tc.want {
			t.Fatalf("oldest match across pages for node %q: %v, %v", tc.node, page.OldestCreatedAt, err)
		}
	}

	byOp, err := s.TaskPageFiltered(ctx, 10, 0, "all", scheduler.TaskFilter{Operation: "engine.apply"})
	if err != nil || len(byOp.Items) != 2 || byOp.Items[0].ID != "t1" || byOp.Items[1].ID != "t3" {
		t.Fatalf("operation filter unexpected: %+v %v", byOp, err)
	}

	byQuery, err := s.TaskPageFiltered(ctx, 10, 0, "all", scheduler.TaskFilter{Query: "tokyo"})
	if err != nil || len(byQuery.Items) != 2 {
		t.Fatalf("query filter unexpected: %+v %v", byQuery, err)
	}

	// Private last_error / payload_json strings must never be searchable via Query.
	noSecret, err := s.TaskPageFiltered(ctx, 10, 0, "all", scheduler.TaskFilter{Query: "private_db_error_token"})
	if err != nil || len(noSecret.Items) != 0 {
		t.Fatalf("last_error leaked in query filter: %+v %v", noSecret, err)
	}
	noPayload, err := s.TaskPageFiltered(ctx, 10, 0, "all", scheduler.TaskFilter{Query: "never_searchable"})
	if err != nil || len(noPayload.Items) != 0 {
		t.Fatalf("payload_json leaked in query filter: %+v %v", noPayload, err)
	}

	since := at(time.Now().Add(-2 * time.Hour))
	byWindow, err := s.TaskPageFiltered(ctx, 10, 0, "all", scheduler.TaskFilter{Since: since})
	if err != nil || len(byWindow.Items) != 2 || byWindow.Items[0].ID != "t2" {
		t.Fatalf("since filter unexpected: %+v %v", byWindow, err)
	}

	if _, err = s.TaskPageFiltered(ctx, 10, 0, "all", scheduler.TaskFilter{
		Since: at(time.Now()),
		Until: at(time.Now().Add(-time.Hour)),
	}); !errors.Is(err, auth.ErrInvalid) {
		t.Fatalf("expected ErrInvalid for reversed time window, got %v", err)
	}

	// An inclusive upper bound matches every task via the filtered join.
	// Compare across a tied timestamp, an empty page and a cascading delete.
	checkPages := func(ids ...string) {
		t.Helper()
		for offset := 0; offset <= len(ids); offset++ {
			page, err := s.TaskPage(ctx, 1, offset, "all")
			if err != nil || page.Total != len(ids) || page.Items == nil {
				t.Fatalf("offset %d: %+v %v", offset, page, err)
			}
			if offset == len(ids) {
				if len(page.Items) != 0 {
					t.Fatalf("expected empty page at %d", offset)
				}
			} else if len(page.Items) != 1 || page.Items[0].ID != ids[offset] {
				t.Fatalf("expected %s at %d, got %+v", ids[offset], offset, page)
			}
			filtered, err := s.TaskPageFiltered(ctx, 1, offset, "all", scheduler.TaskFilter{Until: recent})
			if err != nil || !reflect.DeepEqual(page, filtered) {
				t.Fatalf("filtered page mismatch at %d: %+v %v", offset, filtered, err)
			}
		}
	}
	checkPages("t2", "t1", "t3")
	if _, err = s.db.Exec(`DELETE FROM nodes WHERE id='n1'`); err != nil {
		t.Fatal(err)
	}
	checkPages("t3")
}
