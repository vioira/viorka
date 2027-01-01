package storage

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/vioira/viorka/internal/auth"
	"github.com/vioira/viorka/internal/monitoring"
	v1 "github.com/vioira/viorka/protocol/v1"
)

func TestDailyTrafficDurabilityAndConflict(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "daily.db")
	s, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { s.Close() }()
	metricNode(t, s, "n")
	start := time.Date(2026, 11, 13, 0, 0, 0, 0, time.UTC)
	d := v1.TelemetryDailyTraffic{DayStart: start, DayEnd: start.AddDate(0, 0, 1), RXBytes: "100", TXBytes: "200", SampledAt: start.Add(time.Hour), Revision: 1}
	save := func(d v1.TelemetryDailyTraffic) error {
		acks, err := s.SaveDailyTraffic(ctx, "n", []*v1.TelemetryDailyTraffic{&d})
		if err == nil && (len(acks) != 1 || acks[0].Revision != d.Revision) {
			t.Fatal("missing durable acknowledgement")
		}
		return err
	}
	if err = save(d); err != nil {
		t.Fatal(err)
	}
	d.Revision = 2
	d.RXBytes = "300"
	d.SampledAt = d.SampledAt.Add(time.Minute)
	if err = save(d); err != nil {
		t.Fatal(err)
	}
	if err = save(d); err != nil {
		t.Fatal(err)
	}
	stale := d
	stale.Revision = 1
	stale.RXBytes = "100"
	if err = save(stale); err != nil {
		t.Fatal(err)
	}
	conflict := d
	conflict.RXBytes = "400"
	if err = save(conflict); !errors.Is(err, monitoring.ErrDailyTrafficConflict) {
		t.Fatal(err)
	}
	conflict = d
	conflict.Revision++
	conflict.RXBytes = "200"
	if err = save(conflict); !errors.Is(err, monitoring.ErrDailyTrafficConflict) {
		t.Fatal(err)
	}
	// A later failure must roll back the earlier update and produce no acknowledgements.
	next := d
	next.Revision++
	next.RXBytes = "500"
	bad := d
	bad.DayStart = d.DayStart.Add(time.Hour)
	if acks, err := s.SaveDailyTraffic(ctx, "n", []*v1.TelemetryDailyTraffic{&next, &bad}); err == nil || acks != nil {
		t.Fatal("partial commit", acks, err)
	}
	backup := filepath.Join(t.TempDir(), "backup.db")
	if err = s.Backup(ctx, backup); err != nil {
		t.Fatal(err)
	}
	if err = ValidateSnapshot(ctx, backup); err != nil {
		t.Fatal(err)
	}
	s.Close()
	s, err = Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	rows, err := s.DailyTraffic(ctx, "n", start, start.AddDate(0, 0, 1))
	if err != nil || len(rows) != 1 || rows[0].RXBytes != "300" || rows[0].Revision != 2 {
		t.Fatal(rows, err)
	}
	if err = s.RotateTelemetryHistory(ctx, start.AddDate(0, 1, 0)); err != nil {
		t.Fatal(err)
	}
	rows, err = s.DailyTraffic(ctx, "n", start, start.AddDate(0, 0, 1))
	if err != nil || len(rows) != 1 {
		t.Fatal("daily history rotated away", err)
	}
}

func TestDailyTrafficReenrollmentStartsIndependentLedger(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	agents := auth.NewAgents(s)
	e, err := agents.CreateEnrollment(ctx, "admin", "daily", "vps")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Enroll(ctx, auth.Hash(e.Token), "old-daily-key"); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	start := now.Truncate(24 * time.Hour)
	old := v1.TelemetryDailyTraffic{DayStart: start, DayEnd: start.Add(24 * time.Hour), SampledAt: now, RXBytes: "1342834751", TXBytes: "1313089455", Revision: 425, Quality: 2}
	save := func(d v1.TelemetryDailyTraffic) error {
		_, err := s.SaveDailyTraffic(ctx, e.ID, []*v1.TelemetryDailyTraffic{&d})
		return err
	}
	if err := save(old); err != nil {
		t.Fatal(err)
	}
	reset, err := agents.ResetEnrollment(ctx, "admin", e.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Enroll(ctx, auth.Hash(reset.Token), "new-daily-key"); err != nil {
		t.Fatal(err)
	}
	current := old
	current.RXBytes = "804501489"
	current.TXBytes = "806454481"
	current.Revision = 482
	current.Quality = 1
	if err := save(current); err != nil {
		t.Fatal("new registration blocked by old ledger:", err)
	}
	if err := save(current); err != nil {
		t.Fatal("duplicate:", err)
	}
	rows, err := s.DailyTraffic(ctx, e.ID, start, start.Add(24*time.Hour))
	if err != nil || len(rows) != 1 || rows[0].RXBytes != current.RXBytes || rows[0].Quality != 1 {
		t.Fatal(rows, err)
	}
	batch, err := s.CurrentDailyTraffic(ctx, []string{e.ID, "missing"}, now)
	if err != nil || len(batch) != 1 || batch[e.ID] == nil || batch[e.ID].RXBytes != current.RXBytes {
		t.Fatal("current day mixed registrations", batch, err)
	}
	batch, err = s.CurrentDailyTraffic(ctx, []string{e.ID}, old.DayEnd)
	if err != nil || len(batch) != 0 {
		t.Fatal("ending day remained current", batch, err)
	}
	var count int
	if err := s.db.QueryRow(`SELECT count(*) FROM node_daily_traffic WHERE node_id=?`, e.ID).Scan(&count); err != nil || count != 2 {
		t.Fatal("old ledger not preserved", count, err)
	}
	overview, err := s.OverviewTraffic(ctx, 1, time.UTC, now)
	if err != nil || len(overview.Points) != 1 || (overview.Points[0].RX == nil || *overview.Points[0].RX != current.RXBytes) {
		t.Fatal("old and new ledgers counted together", overview, err)
	}
	regressed := current
	regressed.Revision++
	regressed.RXBytes = "1"
	if err := save(regressed); !errors.Is(err, monitoring.ErrDailyTrafficConflict) {
		t.Fatal("same registration regression accepted", err)
	}
	backup := filepath.Join(t.TempDir(), "generations.db")
	if err := s.Backup(ctx, backup); err != nil {
		t.Fatal(err)
	}
	if err := ValidateSnapshot(ctx, backup); err != nil {
		t.Fatal(err)
	}
	restored, err := Open(ctx, backup)
	if err != nil {
		t.Fatal(err)
	}
	defer restored.Close()
	rows, err = restored.DailyTraffic(ctx, e.ID, start, start.Add(24*time.Hour))
	if err != nil || len(rows) != 1 || rows[0].RXBytes != current.RXBytes {
		t.Fatal(rows, err)
	}
}

func TestDailyTrafficReconciliation(t *testing.T) {
	s := testStore(t)
	metricNode(t, s, "ldc")
	ctx := t.Context()
	start := time.Date(2026, 12, 9, 0, 0, 0, 0, time.UTC)
	old := v1.TelemetryDailyTraffic{DayStart: start, DayEnd: start.AddDate(0, 0, 1), SampledAt: start.Add(20 * time.Hour), RXBytes: "49097001", TXBytes: "1578006", Revision: 10, Quality: v1.DailyTrafficPartial}
	if _, err := s.SaveDailyTraffic(ctx, "ldc", []*v1.TelemetryDailyTraffic{&old}); err != nil {
		t.Fatal(err)
	}
	report := old
	report.RXBytes, report.TXBytes, report.Revision, report.Quality, report.SampledAt = "49095749", "1575914", 11, 0, old.DayEnd
	next := report
	next.DayStart, next.DayEnd, next.SampledAt = old.DayEnd, old.DayEnd.AddDate(0, 0, 1), old.DayEnd
	overlap := report
	overlap.DayStart = start.Add(time.Hour)
	save := func(recs ...*v1.TelemetryDailyTraffic) []*v1.TelemetryDailyTrafficAck {
		t.Helper()
		got, err := s.ReconcileDailyTraffic(ctx, "ldc", recs)
		if err != nil || len(got) != len(recs) {
			t.Fatal(got, err)
		}
		for i, a := range got {
			if !a.Matches(recs[i], true) {
				t.Fatalf("invalid receipt %+v", a)
			}
		}
		return got
	}
	for range 2 {
		result := save(&report, &overlap, &next)
		corrected := result[0].Correction
		if corrected == nil || corrected.RXBytes != old.RXBytes || corrected.TXBytes != old.TXBytes || corrected.Revision != report.Revision || corrected.Quality != old.Quality || result[1].Conflict != "overlapping_interval" || result[2].Correction != nil || result[2].Conflict != "" {
			t.Fatal(result)
		}
	}
	// A lost receipt with one newer direction neither loses TX nor adds snapshots.
	report.Revision++
	report.TXBytes = "1579001"
	for range 2 {
		got := save(&report)[0].Correction
		if got == nil || got.RXBytes != old.RXBytes || got.TXBytes != report.TXBytes || got.Revision != report.Revision {
			t.Fatal(got)
		}
	}
	rows, err := s.DailyTraffic(ctx, "ldc", start, next.DayEnd)
	if err != nil || len(rows) != 2 || rows[0].RXBytes != old.RXBytes || rows[0].TXBytes != report.TXBytes || rows[1].Revision != next.Revision {
		t.Fatal(rows, err)
	}
}

func TestDailyTrafficIntervalWindow(t *testing.T) {
	s := testStore(t)
	ctx := t.Context()
	metricNode(t, s, "n")
	start := time.Date(2025, 12, 31, 0, 0, 0, 0, time.UTC)
	cursor := start
	var records []*v1.TelemetryDailyTraffic
	for i := 0; i <= maxDailyTrafficIntervals; i++ {
		step := time.Hour
		if i < 368 {
			step = 24 * time.Hour
		}
		switch i {
		case 11, 110:
			step = 16 * time.Hour
		case 58, 159:
			step = 8 * time.Hour
		case 0:
			step = 26 * time.Hour
		case 1:
			step = 22 * time.Hour
		}
		end := cursor.Add(step)
		records = append(records, &v1.TelemetryDailyTraffic{DayStart: cursor, DayEnd: end, SampledAt: end, RXBytes: "100", TXBytes: "200", Revision: 1})
		cursor = end
	}
	for i := 0; i < len(records); i += 16 {
		if _, err := s.SaveDailyTraffic(ctx, "n", records[i:min(i+16, len(records))]); err != nil {
			t.Fatal(err)
		}
	}
	firstEnd := records[0].DayEnd
	for _, tc := range []struct {
		end   time.Time
		count int
	}{
		{firstEnd, 1}, {firstEnd.Add(time.Nanosecond), 2}, {start.Add(366 * 24 * time.Hour), 368}, {records[maxDailyTrafficIntervals-1].DayEnd, maxDailyTrafficIntervals},
	} {
		got, err := s.DailyTraffic(ctx, "n", start, tc.end)
		if err != nil || len(got) != tc.count || !got[tc.count-1].DayEnd.Equal(records[tc.count-1].DayEnd) {
			t.Fatalf("end %v: got %d intervals, want %d, err=%v", tc.end, len(got), tc.count, err)
		}
	}
	if items, err := s.DailyTraffic(ctx, "n", start, cursor); items != nil || !errors.Is(err, monitoring.ErrDailyTrafficRange) {
		t.Fatalf("over limit returned %d intervals, %v", len(items), err)
	}
	for _, at := range []time.Time{firstEnd.Add(-time.Nanosecond), firstEnd} {
		current, err := s.CurrentDailyTraffic(ctx, []string{"n"}, at)
		if err != nil || current["n"] == nil || current["n"].DayStart.Equal(start) != at.Before(firstEnd) {
			t.Fatalf("current at %v: %v, %v", at, current, err)
		}
		earlier, err := s.DailyTraffic(ctx, "n", at, firstEnd.Add(time.Second))
		if err != nil || len(earlier) == 0 || !earlier[0].DayStart.Equal(current["n"].DayStart) {
			t.Fatalf("history at %v: %v, %v", at, earlier, err)
		}
	}
}

func TestDailyTrafficRegistrationBoundary(t *testing.T) {
	s := testStore(t)
	ctx := t.Context()
	at := time.Date(2026, 12, 29, 16, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		node              string
		overlap           time.Duration
		wantRX, currentRX string
		wantCalendar      int
	}{
		{"adjacent", 0, "30", "10", 1},
		{"overlap", time.Millisecond, "20", "20", 0},
	} {
		metricNode(t, s, tc.node)
		newEnd := at.Add(tc.overlap)
		_, err := s.db.ExecContext(ctx, `INSERT INTO node_daily_traffic
			(node_id, registration_at, day_start, day_end, rx_bytes, tx_bytes, sampled_at, revision, quality)
			VALUES (?, 'a', ?, ?, 10, 0, ?, 1, 0), (?, 'b', ?, ?, 20, 0, ?, 1, 0)`,
			tc.node, at.UnixMilli(), at.Add(24*time.Hour).UnixMilli(), at.UnixMilli(),
			tc.node, newEnd.Add(-26*time.Hour).UnixMilli(), newEnd.UnixMilli(), newEnd.UnixMilli())
		if err != nil {
			t.Fatal(err)
		}
		total, err := s.StatusLifetime(ctx, tc.node, at)
		if err != nil || total == nil || total.RX != tc.wantRX {
			t.Fatalf("%s lifetime %+v, %v", tc.node, total, err)
		}
		current, err := s.CurrentDailyTraffic(ctx, []string{tc.node}, at)
		if err != nil || current[tc.node] == nil || current[tc.node].RXBytes != tc.currentRX {
			t.Fatalf("%s current %+v, %v", tc.node, current, err)
		}
		history, err := s.DailyTraffic(ctx, tc.node, at, at.Add(time.Second))
		if err != nil || len(history) != 1 || history[0].RXBytes != current[tc.node].RXBytes {
			t.Fatalf("%s history %+v, %v", tc.node, history, err)
		}
		// The newer interval starts yesterday. It can hide today's older
		// interval on overlap, but cannot itself appear in today's calendar.
		day := at.Truncate(24 * time.Hour)
		calendar, err := s.DailyTrafficByDate(ctx, tc.node, day, day.AddDate(0, 0, 1), time.UTC)
		if err != nil || len(calendar) != tc.wantCalendar || (len(calendar) > 0 && !calendar[0].DayStart.Equal(at)) {
			t.Fatalf("%s calendar %+v, want %d intervals, %v", tc.node, calendar, tc.wantCalendar, err)
		}
	}
}

func TestDailyTrafficDateBoundaries(t *testing.T) {
	s := testStore(t)
	for _, tc := range []struct{ zone, date string }{
		{"Asia/Shanghai", "2026-12-30"},
		{"America/Asuncion", "2023-10-01"}, // skipped midnight
		{"America/St_Johns", "2009-11-01"}, // clock moved back to the preceding day
		{"Pacific/Apia", "2011-12-30"},     // skipped date
	} {
		t.Run(tc.zone, func(t *testing.T) {
			loc, err := time.LoadLocation(tc.zone)
			if err != nil {
				t.Fatal(err)
			}
			day, err := time.Parse(time.DateOnly, tc.date)
			if err != nil {
				t.Fatal(err)
			}
			metricNode(t, s, tc.date)
			var want []time.Time
			var batch []*v1.TelemetryDailyTraffic
			for i := -48; i < 96; i++ {
				at := day.Add(time.Duration(i) * 30 * time.Minute)
				if at.In(loc).Format(time.DateOnly) == tc.date {
					want = append(want, at)
				}
				batch = append(batch, &v1.TelemetryDailyTraffic{DayStart: at, DayEnd: at.Add(30 * time.Minute), SampledAt: at, RXBytes: "10", TXBytes: "20", Revision: 1})
				if len(batch) == 16 {
					if _, err := s.SaveDailyTraffic(t.Context(), tc.date, batch); err != nil {
						t.Fatal(err)
					}
					batch = nil
				}
			}
			got, err := s.DailyTrafficByDate(t.Context(), tc.date, day, day.AddDate(0, 0, 1), loc)
			if err != nil || got == nil || len(got) != len(want) {
				t.Fatalf("got %d starts for %s, want %d: %v", len(got), tc.date, len(want), err)
			}
			for i, d := range got {
				if !d.DayStart.Equal(want[i]) {
					t.Fatalf("start %d is %v, want %v", i, d.DayStart, want[i])
				}
			}
		})
	}
}
