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
