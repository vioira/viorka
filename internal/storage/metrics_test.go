package storage

import (
	"slices"
	"testing"
	"time"

	"github.com/vioira/viorka/internal/inventory"
	v1 "github.com/vioira/viorka/protocol/v1"
)

func metricNode(t testing.TB, s *Store, id string) {
	t.Helper()
	if _, err := s.db.Exec(`INSERT INTO nodes(id,name,kind,created_at) VALUES(?,?,'vps',?)`, id, id, now()); err != nil {
		t.Fatal(err)
	}
}

func TestMetricListScopeAndCurrentDays(t *testing.T) {
	s := testStore(t)
	ctx := t.Context()
	for _, id := range []string{"a", "b", "c"} {
		metricNode(t, s, id)
	}
	if _, err := s.db.ExecContext(ctx, "UPDATE nodes SET state='disabled' WHERE id='b'"); err != nil {
		t.Fatal(err)
	}
	for _, scope := range []struct {
		through string
		ids     []string
	}{
		{"", []string{"b", "missing", "a"}},
		{"b", nil},
	} {
		rows, err := s.MetricNodeStates(ctx, scope.through, scope.ids)
		if err != nil {
			t.Fatal(err)
		}
		want := []inventory.NodeState{{ID: "a", State: "pending"}, {ID: "b", State: "disabled"}}
		if !slices.Equal(rows, want) {
			t.Fatal(rows)
		}
	}
	local := time.FixedZone("UTC+8", 8*60*60)
	midnight := time.Date(2026, 11, 14, 0, 0, 0, 0, local)
	day := &v1.TelemetryDailyTraffic{DayStart: midnight, DayEnd: midnight.Add(24 * time.Hour), SampledAt: midnight.Add(time.Hour), Revision: 1, RXBytes: "20", TXBytes: "0"}
	for _, id := range []string{"a", "c"} {
		if _, err := s.SaveDailyTraffic(ctx, id, []*v1.TelemetryDailyTraffic{day}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.db.ExecContext(ctx, "UPDATE nodes SET enrollment_used_at=? WHERE id='a'", now()); err != nil {
		t.Fatal(err)
	}
	replacement := *day
	replacement.RXBytes = "1"
	if _, err := s.SaveDailyTraffic(ctx, "a", []*v1.TelemetryDailyTraffic{&replacement}); err != nil {
		t.Fatal(err)
	}
	for _, at := range []time.Time{midnight.Add(-time.Millisecond), midnight, midnight.UTC().Add(6 * time.Hour), day.DayEnd} {
		result, err := s.CurrentDailyTraffic(ctx, []string{"a", "b", "c", "missing"}, at)
		if err != nil {
			t.Fatal(err)
		}
		if at.Before(midnight) || !at.Before(day.DayEnd) {
			if len(result) != 0 {
				t.Fatal("day boundary", at, result)
			}
		} else if len(result) != 2 || result["a"] == nil || result["a"].RXBytes != "1" || result["c"] == nil || result["c"].RXBytes != "20" {
			t.Fatal("scoped current day", at, result)
		}
	}
}
