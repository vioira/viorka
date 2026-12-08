package storage

import (
	"database/sql"
	"testing"
	"time"

	"github.com/vioira/viorka/internal/auth"
)

func TestSubscriptionFenceTracksRelayMeterAssignmentAndLastAppliedPath(t *testing.T) {
	s, r, edit := relayFixture(t)
	ctx := t.Context()
	sub, _, err := createTestMember(ctx, s, "admin", "alice", "alice", auth.AllocationInput{}, &edit)
	if err != nil {
		t.Fatal(err)
	}
	clock := time.Now()
	if _, err = s.db.ExecContext(ctx, `UPDATE relay_routes SET quota_user_id='alice', quota_assigned_at=? WHERE id=?`, at(clock.Add(-time.Hour)), r.ID); err != nil {
		t.Fatal(err)
	}
	read := func() [32]byte {
		t.Helper()
		tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback()
		value, err := s.subscriptionFingerprint(ctx, tx, sub.ID, clock)
		if err != nil {
			t.Fatal(err)
		}
		return value
	}
	before := read()
	if _, err = s.db.ExecContext(ctx, `UPDATE relay_routes SET quota_assigned_at=? WHERE id=?`, at(clock), r.ID); err != nil {
		t.Fatal(err)
	}
	if read() == before {
		t.Fatal("a replacement assignment kept the previous meter fence")
	}
	// After later failed or superseded publications the billing query still
	// includes the most recent successful path, independently of both pointers.
	if _, err = s.db.ExecContext(ctx, `UPDATE relay_routes SET target_revision=4,confirmed_revision=1 WHERE id=?`, r.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.ExecContext(ctx, `INSERT INTO tasks(id,node_id,task_type,idempotency_key,state,created_at,updated_at) VALUES('previous-apply','other','engine.apply','previous-apply','dispatched',?,?)`, at(clock), at(clock)); err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.ExecContext(ctx, `INSERT INTO relay_publications(route_id,revision,draft_version,path_json,task_id,operation,request_key)
        SELECT id,3,draft_version,draft_json,'previous-apply','publish','previous-apply' FROM relay_routes WHERE id=?`, r.ID); err != nil {
		t.Fatal(err)
	}
	before = read()
	if _, err = s.db.ExecContext(ctx, "UPDATE tasks SET state='succeeded' WHERE id='previous-apply'"); err != nil {
		t.Fatal(err)
	}
	if read() == before {
		t.Fatal("changing the last successful publication did not invalidate the export")
	}
}
