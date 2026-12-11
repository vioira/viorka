package storage

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	auditlog "github.com/vioira/viorka/internal/audit"
	"github.com/vioira/viorka/internal/auth"
)

func TestAuditStablePaginationAndProjection(t *testing.T) {
	ctx := context.Background()
	s, err := Open(ctx, filepath.Join(t.TempDir(), "db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for _, id := range []string{"a", "b", "c"} {
		_, err = s.db.Exec(`INSERT INTO audit_logs(id,action,resource_type,summary_json,created_at) VALUES(?,'test','node','{"secret":"never exposed"}','2026-10-31T00:00:00Z')`, id)
		if err != nil {
			t.Fatal(err)
		}
	}
	first, _, err := s.AuditLogs(ctx, 2, 0, "system")
	if err != nil || len(first) != 2 || first[0].ID != "c" || first[1].ID != "b" {
		t.Fatalf("%+v %v", first, err)
	}
	// Each page reflects the current matching records.
	_, err = s.db.Exec(`INSERT INTO audit_logs(id,action,resource_type,created_at) VALUES('d','test','node','2026-10-31T00:00:01Z')`)
	if err != nil {
		t.Fatal(err)
	}
	second, _, err := s.AuditLogs(ctx, 2, 2, "all")
	if err != nil || len(second) != 2 || second[0].ID != "b" || second[1].ID != "a" || second[0].ActorID != "" || second[0].SourceIP != "" {
		t.Fatalf("%+v %v", second, err)
	}
	s.Close()
	if _, _, err = s.AuditLogs(ctx, 2, 0, "all"); err == nil {
		t.Fatal("storage failure hidden")
	}
}

func TestAuditSystemSourceIP(t *testing.T) {
	ctx := context.Background()
	s, err := Open(ctx, filepath.Join(t.TempDir(), "db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for _, tc := range []struct{ id, source string }{
		{"manual", "203.0.113.8"},
		{"automatic", ""},
	} {
		requestCtx := ctx
		if tc.source != "" {
			requestCtx = auditlog.WithSourceIP(ctx, tc.source)
		}
		if err := s.AuditSystem(requestCtx, "", "backup.create", tc.id); err != nil {
			t.Fatal(err)
		}
	}
	rows, _, err := s.AuditLogs(ctx, 10, 0, "system")
	if err != nil || len(rows) != 2 {
		t.Fatalf("rows=%+v err=%v", rows, err)
	}
	for _, row := range rows {
		want := ""
		if row.ResourceID == "manual" {
			want = "203.0.113.8"
		}
		if row.SourceIP != want {
			t.Fatalf("%s source=%q want=%q", row.ResourceID, row.SourceIP, want)
		}
	}
}

func TestAuditLogsFiltered(t *testing.T) {
	ctx := t.Context()
	s, err := openRepositoryTestStore(t, filepath.Join(t.TempDir(), "db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, err = s.db.Exec(`INSERT INTO users(id,username,password_hash,role,created_at) VALUES('actor-42','alice','hash','operator','now')`); err != nil {
		t.Fatal(err)
	}
	entries := []struct {
		id, actor, action, resourceType, resourceID, summary, created string
	}{
		{"a1", "actor-42", "node.create", "node", "edge-1.example", "{}", "2026-10-30T10:00:00Z"},
		{"a2", "actor-42", "node.rename", "node", "edge-2.example", "{}", "2026-10-31T10:00:00Z"},
		{"a3", "", "certificate.create", "certificate", "cert-edge", `{"secret":"hidden_summary"}`, "2026-10-31T12:00:00Z"},
	}
	for _, e := range entries {
		if _, err = s.db.Exec(`INSERT INTO audit_logs(id,actor_id,action,resource_type,resource_id,summary_json,created_at) VALUES(?,NULLIF(?,''),?,?,?,?,?)`, e.id, e.actor, e.action, e.resourceType, e.resourceID, e.summary, e.created); err != nil {
			t.Fatal(err)
		}
	}

	for _, filter := range []auditlog.Filter{{Actor: "ALICE"}, {Actor: "actor-42"}, {Query: "alice"}, {Query: "ACTOR-42"}} {
		byActor, _, err := s.AuditLogsFiltered(ctx, 10, 0, "all", filter)
		if err != nil || len(byActor) != 2 || byActor[0].ID != "a2" || byActor[1].ID != "a1" {
			t.Fatalf("actor filter %+v: %+v %v", filter, byActor, err)
		}
	}

	byPrefix, _, err := s.AuditLogsFiltered(ctx, 10, 0, "all", auditlog.Filter{Action: "node."})
	if err != nil || len(byPrefix) != 2 {
		t.Fatalf("action prefix filter unexpected: %+v %v", byPrefix, err)
	}

	byExactAction, _, err := s.AuditLogsFiltered(ctx, 10, 0, "all", auditlog.Filter{Action: "node.rename"})
	if err != nil || len(byExactAction) != 1 || byExactAction[0].ID != "a2" {
		t.Fatalf("exact action filter unexpected: %+v %v", byExactAction, err)
	}

	byResource, _, err := s.AuditLogsFiltered(ctx, 10, 0, "all", auditlog.Filter{ResourceType: "certificate"})
	if err != nil || len(byResource) != 1 || byResource[0].ID != "a3" {
		t.Fatalf("resource filter unexpected: %+v %v", byResource, err)
	}

	byQuery, _, err := s.AuditLogsFiltered(ctx, 10, 0, "all", auditlog.Filter{Query: "edge-2"})
	if err != nil || len(byQuery) != 1 || byQuery[0].ID != "a2" {
		t.Fatalf("query filter unexpected: %+v %v", byQuery, err)
	}

	noSecret, _, err := s.AuditLogsFiltered(ctx, 10, 0, "all", auditlog.Filter{Query: "hidden_summary"})
	if err != nil || len(noSecret) != 0 {
		t.Fatalf("summary_json leaked into query filter: %+v %v", noSecret, err)
	}

	sinceOnly, _, err := s.AuditLogsFiltered(ctx, 10, 0, "all", auditlog.Filter{Since: "2026-10-31T00:00:00Z", Until: "2026-10-31T11:00:00Z"})
	if err != nil || len(sinceOnly) != 1 || sinceOnly[0].ID != "a2" {
		t.Fatalf("window filter unexpected: %+v %v", sinceOnly, err)
	}

	if _, _, err = s.AuditLogsFiltered(ctx, 10, 0, "all", auditlog.Filter{Since: "2026-10-31T12:00:00Z", Until: "2026-10-30T12:00:00Z"}); !errors.Is(err, auth.ErrInvalid) {
		t.Fatalf("expected ErrInvalid for reversed time window, got %v", err)
	}
}
