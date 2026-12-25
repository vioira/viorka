package storage

import (
	"math"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/vioira/viorka/internal/auth"
	v1 "github.com/vioira/viorka/protocol/v1"
)

func TestSplitMemberTraffic(t *testing.T) {
	midnight := time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)
	first, next := midnight.Add(-time.Hour).Unix(), midnight.Unix()
	for _, tc := range []struct {
		name       string
		start, end time.Duration
		source     trafficSource
		charge     trafficBytes
		want       []trafficPart
	}{
		{"one hour", -59 * time.Minute, -time.Minute, continuousCounter, trafficBytes{undirected: 71},
			[]trafficPart{{hour: first, trafficBytes: trafficBytes{undirected: 71}, observed: true}}},
		{"observed zero", -time.Minute, 0, continuousCounter, trafficBytes{}, []trafficPart{{hour: first, observed: true}}},
		{"ends at midnight", -time.Minute, 0, continuousCounter, trafficBytes{upload: 11},
			[]trafficPart{{hour: first, trafficBytes: trafficBytes{upload: 11}, observed: true}}},
		{"starts at midnight", 0, time.Minute, continuousCounter, trafficBytes{download: 9},
			[]trafficPart{{hour: next, trafficBytes: trafficBytes{download: 9}, observed: true}}},
		{"directions and remainder", -2 * time.Minute, 3 * time.Minute, continuousCounter, trafficBytes{1, 19, 100},
			[]trafficPart{{hour: first, trafficBytes: trafficBytes{0, 7, 40}, observed: true, estimated: true},
				{hour: next, trafficBytes: trafficBytes{1, 12, 60}, observed: true, estimated: true}}},
		{"one byte", -time.Nanosecond, time.Nanosecond, continuousCounter, trafficBytes{download: 1},
			[]trafficPart{{hour: first, observed: true, estimated: true},
				{hour: next, trafficBytes: trafficBytes{download: 1}, observed: true, estimated: true}}},
		{"ten minutes at max", -5 * time.Minute, 5 * time.Minute, continuousCounter, trafficBytes{upload: math.MaxInt64},
			[]trafficPart{{hour: first, trafficBytes: trafficBytes{upload: math.MaxInt64 / 2}, observed: true, estimated: true},
				{hour: next, trafficBytes: trafficBytes{upload: math.MaxInt64/2 + 1}, observed: true, estimated: true}}},
		{"late", -5 * time.Minute, 5*time.Minute + time.Nanosecond, continuousCounter, trafficBytes{undirected: 100},
			[]trafficPart{{hour: next, trafficBytes: trafficBytes{undirected: 100}, observed: true, delayed: true, gap: true}}},
		{"epoch", time.Minute, 2 * time.Minute, newCounterEpoch, trafficBytes{upload: 3},
			[]trafficPart{{hour: next, trafficBytes: trafficBytes{upload: 3}, observed: true, delayed: true, gap: true}}},
		{"tail without reliable end", time.Minute, time.Second, retiredCounter, trafficBytes{download: 8},
			[]trafficPart{{hour: next, trafficBytes: trafficBytes{download: 8}, observed: true, delayed: true, gap: true}}},
		{"missing", time.Minute, 2 * time.Minute, missingCounter, trafficBytes{}, []trafficPart{{hour: next, gap: true}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := splitMemberTraffic(midnight.Add(tc.start), midnight.Add(tc.end), tc.source, tc.charge)
			if !slices.Equal(got, tc.want) {
				t.Fatalf("got %+v, want %+v", got, tc.want)
			}
			var sum trafficBytes
			for _, part := range got {
				sum.upload += part.upload
				sum.download += part.download
				sum.undirected += part.undirected
			}
			if sum != tc.charge {
				t.Fatalf("split lost bytes: %+v != %+v", sum, tc.charge)
			}
		})
	}
}

func assertNoTraffic(t *testing.T, s *Store, user string) {
	t.Helper()
	var n int
	if err := s.db.QueryRowContext(t.Context(), `SELECT count(*) FROM member_traffic_hourly WHERE user_id=?`, user).Scan(&n); err != nil || n != 0 {
		t.Fatalf("unexpected traffic for %s: %d rows, %v", user, n, err)
	}
}

func assertTrafficBytes(t *testing.T, s *Store, user, kind string, want trafficBytes, delayed int64) {
	t.Helper()
	var got trafficBytes
	var late int64
	err := s.db.QueryRowContext(t.Context(), `SELECT sum(upload_bytes),sum(download_bytes),sum(undirected_bytes),sum(delayed_bytes)
        FROM member_traffic_hourly WHERE user_id=? AND kind=?`, user, kind).Scan(&got.upload, &got.download, &got.undirected, &late)
	if err != nil || got != want || late != delayed {
		t.Fatalf("%s/%s history %+v delayed %d, want %+v delayed %d: %v", user, kind, got, late, want, delayed, err)
	}
}

func writeMemberTraffic(t *testing.T, s *Store, user, kind string, start, end time.Time, source trafficSource, b trafficBytes) {
	t.Helper()
	ctx := t.Context()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if err = recordMemberTrafficTx(ctx, tx, user, kind, at(start), end, end, source, b); err != nil {
		t.Fatal(err)
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
}

func TestMemberTrafficStorage(t *testing.T) {
	ctx, s := t.Context(), testStore(t)
	_, _, err := createTestMember(ctx, s, "admin", "m", "member", auth.AllocationInput{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	hour := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
	enabled := hour.Add(-30 * time.Minute)
	liveQuotaSQL(t, s, `UPDATE member_traffic_coverage SET enabled_at_ms=?`, enabled.UnixMilli())
	// Upgrade over an existing balance never apportions the old balance.
	liveQuotaSQL(t, s, `UPDATE user_quotas SET used_bytes=999 WHERE user_id='m'`)
	writeMemberTraffic(t, s, "m", "subscription", enabled.Add(-time.Minute), enabled.Add(time.Minute), continuousCounter, trafficBytes{upload: 9})
	assertTrafficBytes(t, s, "m", "subscription", trafficBytes{upload: 9}, 9)
	// A repeated idle heartbeat must not change last_recorded_at.
	for i := 1; i < 4; i++ {
		writeMemberTraffic(t, s, "m", "relay", hour.Add(time.Duration(i-1)*time.Minute), hour.Add(time.Duration(i)*time.Minute), continuousCounter, trafficBytes{})
	}
	var last int64
	var gap, observed bool
	if err := s.db.QueryRowContext(ctx, `SELECT last_recorded_at,has_observation,has_gap FROM member_traffic_hourly WHERE kind='relay'`).Scan(&last, &observed, &gap); err != nil || last != hour.Unix()+60 || !observed || gap {
		t.Fatal(last, observed, gap, err)
	}
	writeMemberTraffic(t, s, "m", "relay", hour.Add(-time.Minute), hour.Add(2*time.Hour), continuousCounter, trafficBytes{undirected: 40})
	assertTrafficBytes(t, s, "m", "relay", trafficBytes{undirected: 40}, 40)
	if err := s.db.QueryRowContext(ctx, `SELECT has_gap FROM member_traffic_hourly WHERE kind='relay' AND hour_start=?`, hour.Unix()).Scan(&gap); err != nil || !gap {
		t.Fatal("other meter masked a gap", gap, err)
	}
	writeMemberTraffic(t, s, "m", "relay", hour.Add(2*time.Hour), hour.Add(3*time.Hour), missingCounter, trafficBytes{})
	if err := s.db.QueryRowContext(ctx, `SELECT has_observation,has_gap FROM member_traffic_hourly WHERE kind='relay' AND hour_start=?`, hour.Add(3*time.Hour).Unix()).Scan(&observed, &gap); err != nil || observed || !gap {
		t.Fatal("missing counter became a zero", observed, gap, err)
	}
	// A gap marker cannot suppress the first genuine idle observation from
	// another source. Preserve the partial-coverage flag in either order.
	idle := hour.Add(3 * time.Hour)
	writeMemberTraffic(t, s, "m", "relay", idle, idle.Add(time.Minute), continuousCounter, trafficBytes{})
	if err := s.db.QueryRowContext(ctx, `SELECT has_observation,has_gap,last_recorded_at FROM member_traffic_hourly WHERE kind='relay' AND hour_start=?`, idle.Unix()).Scan(&observed, &gap, &last); err != nil || !observed || !gap || last != idle.Unix()+60 {
		t.Fatal("gap hid a real zero", observed, gap, last, err)
	}
	for _, invalid := range []string{"upload_bytes=-1", "estimated_bytes=99", "delayed_bytes=10", "hour_start=4", "kind='other'", "has_gap=2", "has_observation=0", "preceding_gap_hours=-1", "download_bytes=9223372036854775807"} {
		if _, err = s.db.ExecContext(ctx, `UPDATE member_traffic_hourly SET `+invalid+` WHERE kind='subscription'`); err == nil {
			t.Fatalf("accepted invalid %s", invalid)
		}
	}
	// The boundary is inclusive of the oldest retained hour.
	if err := s.RotateTelemetryHistory(ctx, hour.Add((memberTrafficHours-1)*time.Hour)); err != nil {
		t.Fatal(err)
	}
	var count int
	if err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM member_traffic_hourly`).Scan(&count); err != nil || count != 3 {
		t.Fatal("unexpected retention or invented intervening hours", count, err)
	}
	// A sparse gap survives out-of-order delivery by *another* source.
	between := hour.Add(time.Hour)
	writeMemberTraffic(t, s, "m", "relay", between, between.Add(time.Minute), continuousCounter, trafficBytes{undirected: 6})
	if err := s.db.QueryRowContext(ctx, `SELECT has_observation,has_gap FROM member_traffic_hourly WHERE kind='relay' AND hour_start=?`, between.Unix()).Scan(&observed, &gap); err != nil || !observed || !gap {
		t.Fatal("late contribution hid an earlier gap", observed, gap, err)
	}
	assertTrafficBytes(t, s, "m", "relay", trafficBytes{undirected: 46}, 40)
	if err := s.SetMemberDisabled(ctx, "admin", "m", 1, true); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteDisabledMember(ctx, "admin", "m", 2); err != nil {
		t.Fatal(err)
	}
	writeMemberTraffic(t, s, "m", "subscription", hour, hour.Add(time.Minute), retiredCounter, trafficBytes{upload: 30})
	assertNoTraffic(t, s, "m")
}

func TestMemberTrafficConcurrency(t *testing.T) {
	ctx := t.Context()
	s, edit := publishedSubscriptionFixture(t)
	ref := edit.Services[0]
	if _, _, err := createTestMember(ctx, s, "admin", "m", "member", auth.AllocationInput{}, &edit); err != nil {
		t.Fatal(err)
	}
	recordDedicatedSample(t, s, ref, 100)
	assertNoTraffic(t, s, "m")
	rev := engineAt(t, s, ref.EngineID).ObservedRevision
	value := uint64(111)
	item := &v1.TelemetryEngineServiceActivity{EngineID: ref.EngineID, ServiceID: ref.ServiceID, Revision: uint64(rev), Bytes: &value, CounterEpoch: meterEpoch}
	samples := []*v1.TelemetryFull{{Sequence: 2, SampledAt: time.Now(), ServiceActivity: []*v1.TelemetryEngineServiceActivity{item}}}
	// Fail the history write after the quota update. The cursor must remain
	// replayable, and no partial charge may survive the failed transaction.
	liveQuotaSQL(t, s, `ALTER TABLE member_traffic_hourly RENAME TO unavailable_traffic`)
	if err := s.RecordServiceUsage(ctx, ref.NodeID, samples, 0); err == nil {
		t.Fatal("history failure ignored")
	}
	var used, cursor int64
	if err := s.db.QueryRowContext(ctx, `SELECT used_bytes,(SELECT total_bytes FROM service_quota_cursors WHERE user_id='m') FROM user_quotas WHERE user_id='m' AND kind='subscription'`).Scan(&used, &cursor); err != nil || used != 0 || cursor != 100 {
		t.Fatal("history failure leaked a charge", used, cursor, err)
	}
	liveQuotaSQL(t, s, `ALTER TABLE unavailable_traffic RENAME TO member_traffic_hourly`)
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			if err := s.RecordServiceUsage(ctx, ref.NodeID, samples, 0); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	assertTrafficBytes(t, s, "m", "subscription", trafficBytes{undirected: 11}, 0)
	next, err := s.UpdateMemberAllocation(ctx, "admin", "m", auth.MemberEdit{Version: 1, AllocationInput: auth.AllocationInput{SubscriptionQuota: auth.QuotaConfig{ResetDay: 19}, RelayQuota: auth.QuotaConfig{ResetDay: 5}}})
	if err != nil || next.SubscriptionQuota.UsedBytes != 11 {
		t.Fatal("reset day change recomputed usage", next.SubscriptionQuota, err)
	}
	assertTrafficBytes(t, s, "m", "subscription", trafficBytes{undirected: 11}, 0)
	liveQuotaSQL(t, s, `UPDATE user_quotas SET used_bytes=? WHERE user_id='m' AND kind='subscription'`, int64(math.MaxInt64-2))
	recordDedicatedSample(t, s, ref, 150)
	assertTrafficBytes(t, s, "m", "subscription", trafficBytes{undirected: 13}, 0)
}

func TestMemberTrafficSingboxCharges(t *testing.T) {
	ctx, s := t.Context(), testStore(t)
	if _, _, err := createTestMember(ctx, s, "admin", "m", "member", auth.AllocationInput{}, nil); err != nil {
		t.Fatal(err)
	}
	start := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	liveQuotaSQL(t, s, `UPDATE member_traffic_coverage SET enabled_at_ms=?`, start.Add(-time.Hour).UnixMilli())
	liveQuotaSQL(t, s, `UPDATE user_quotas SET reset_day=1,period_start='2026-11-01',used_bytes=99,upload_bytes=10 WHERE user_id='m' AND kind='subscription'`)
	charge := func(previous, when time.Time, held bool, up, down uint64, source trafficSource, used, uploaded int64) {
		t.Helper()
		tx, err := s.db.BeginTx(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback()
		p := singboxMeterPosition{user: "m", sampledAt: at(previous), held: held}
		reading := &v1.EngineSingboxCounter{Uplink: up, Downlink: down}
		if _, err := chargeSingboxDelta(ctx, tx, p, reading, when, when, source, nil); err != nil {
			t.Fatal(err)
		}
		var got, upload int64
		if err := tx.QueryRowContext(ctx, `SELECT used_bytes,upload_bytes FROM user_quotas WHERE user_id='m' AND kind='subscription'`).Scan(&got, &upload); err != nil || got != used || upload != uploaded {
			t.Fatalf("quota %d/%d, want %d/%d: %v", got, upload, used, uploaded, err)
		}
		if err := tx.Commit(); err != nil {
			t.Fatal(err)
		}
	}
	charge(start.Add(-time.Minute), start, false, 5, 12, continuousCounter, 0, 0)
	charge(start, start.Add(time.Minute), true, 5, 12, continuousCounter, 0, 0)
	assertNoTraffic(t, s, "m")
	charge(start.Add(time.Minute), start.Add(2*time.Minute), false, 0, 0, continuousCounter, 0, 0)
	assertTrafficBytes(t, s, "m", "subscription", trafficBytes{}, 0)
	liveQuotaSQL(t, s, `UPDATE user_quotas SET used_bytes=? WHERE user_id='m' AND kind='subscription'`, int64(math.MaxInt64-7))
	// A final settlement can exceed both the sum and quota int64 bounds.
	charge(start.Add(2*time.Minute), start.Add(3*time.Minute), false, 3, math.MaxInt64, retiredCounter, math.MaxInt64, 3)
	assertTrafficBytes(t, s, "m", "subscription", trafficBytes{upload: 3, download: 4}, 7)
	charge(start.Add(time.Hour), start.Add(time.Hour+time.Minute), false, 1, 1, continuousCounter, math.MaxInt64, 3)
	var n int
	if err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM member_traffic_hourly WHERE user_id='m'`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("saturated quota created a spurious observation: %d %v", n, err)
	}
}
