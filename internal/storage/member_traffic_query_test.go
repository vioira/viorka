package storage

import (
	"errors"
	"math"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/vioira/viorka/internal/auth"
	"github.com/vioira/viorka/internal/subscription"
)

func TestMemberTrafficCalendar(t *testing.T) {
	clock := time.Date(2026, 12, 20, 18, 23, 0, 0, time.UTC)
	earliest := time.Unix(memberTrafficCutoff(clock), 0)
	for _, tc := range []struct {
		q     subscription.MemberTrafficQuery
		first string
		count int
	}{
		{subscription.MemberTrafficQuery{}, "2026-12-14 00", 7},
		{subscription.MemberTrafficQuery{Range: "30d", TZ: "Asia/Shanghai"}, "2026-11-22 00", 30},
		{subscription.MemberTrafficQuery{Range: "month"}, "2026-12-01 00", 20},
		{subscription.MemberTrafficQuery{Range: "month", Month: "2026-10"}, "2026-10-01 00", 31},
		{subscription.MemberTrafficQuery{Range: "month", Month: "2026-09"}, "2026-09-21 00", 10},
		{subscription.MemberTrafficQuery{Granularity: "hour", Date: "2026-09-21"}, "2026-09-21 19", 5},
		{subscription.MemberTrafficQuery{Granularity: "hour", Date: "2026-12-21", TZ: "Asia/Shanghai"}, "2026-12-21 00", 3},
	} {
		window, err := memberTrafficWindow(tc.q, clock, earliest)
		if err != nil {
			t.Fatalf("%+v: %v", tc.q, err)
		}
		populateMemberTraffic(&window, nil)
		if len(window.Items) != tc.count || window.Start.Format("2006-01-02 15") != tc.first || window.TotalBytes != nil || window.End.Sub(window.Start) > 744*time.Hour || !window.Items[tc.count-1].End.Equal(window.End) {
			t.Errorf("calendar %+v: first %v, count %d, total %v", tc.q, window.Start, len(window.Items), window.TotalBytes)
		}
	}
	for _, q := range []subscription.MemberTrafficQuery{
		{Kind: "all"}, {Granularity: "week"}, {TZ: "Local"}, {Range: "90d"}, {Month: "2026-11"},
		{Range: "month", Month: "2027-01"}, {Range: "month", Month: "2026-08"}, {Range: "month", Month: "2026-13"},
		{Date: "2026-12-20"}, {Granularity: "hour"}, {Granularity: "hour", Date: "2026-12-21"},
		{Granularity: "hour", Date: "2026-09-20"}, {Granularity: "hour", Date: "2026-11-31"},
		{Granularity: "hour", Date: "2026-12-01", Range: "7d"}, {Granularity: "hour", Date: "2026-12-01", Month: "2026-12"},
	} {
		if _, err := memberTrafficWindow(q, clock, earliest); !errors.Is(err, subscription.ErrInvalid) {
			t.Errorf("accepted %+v: %v", q, err)
		}
	}
}

func TestMemberTrafficQuery(t *testing.T) {
	ctx, s := t.Context(), engineFixture(t)
	edit := subscription.Edit{Name: "personal", Port: 7890, RuleIDs: []string{"mihomo"}}
	_, token, err := createTestMember(ctx, s, "admin", "alice", "alice", auth.AllocationInput{SubscriptionQuota: auth.QuotaConfig{ExpiresAt: "2000-01-01"}}, &edit)
	if err != nil {
		t.Fatal(err)
	}
	_, other, err := createTestMember(ctx, s, "admin", "bob", "bob", auth.AllocationInput{}, &edit)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.MemberTraffic(ctx, "operator", "alice", subscription.MemberTrafficQuery{}); !errors.Is(err, subscription.ErrForbidden) {
		t.Fatal("non-admin could read member history", err)
	}
	if _, err := s.MemberTraffic(ctx, "admin", "viewer", subscription.MemberTrafficQuery{}); !errors.Is(err, subscription.ErrNotFound) {
		t.Fatal("console user has history", err)
	}
	clock := time.Now().UTC()
	yesterday := clock.Truncate(24*time.Hour).AddDate(0, 0, -1)
	liveQuotaSQL(t, s, `UPDATE member_traffic_coverage SET enabled_at_ms=?`, yesterday.Add(-48*time.Hour).UnixMilli())
	record := func(kind string, h int, source trafficSource, b trafficBytes) {
		start := yesterday.Add(time.Duration(h) * time.Hour)
		writeMemberTraffic(t, s, "alice", kind, start, start.Add(time.Second), source, b)
	}
	record("subscription", 7, continuousCounter, trafficBytes{})
	record("subscription", 10, missingCounter, trafficBytes{})
	record("subscription", 15, continuousCounter, trafficBytes{upload: math.MaxInt64})
	record("subscription", 16, continuousCounter, trafficBytes{download: math.MaxInt64})
	record("subscription", 17, retiredCounter, trafficBytes{undirected: 100})
	record("relay", 14, continuousCounter, trafficBytes{undirected: 5})
	q := subscription.MemberTrafficQuery{}
	admin, err := s.MemberTraffic(ctx, "admin", "alice", q)
	if err != nil {
		t.Fatal(err)
	}
	portal, err := s.PortalTraffic(ctx, token, q)
	if err != nil || !reflect.DeepEqual(admin.Items, portal.Items) || !slices.Equal(portal.AvailableKinds, []string{"subscription", "relay"}) {
		t.Fatal("admin and expired member disagree", err)
	}
	otherHistory, err := s.PortalTraffic(ctx, other, q)
	if err != nil || otherHistory.TotalBytes != nil || slices.Contains(otherHistory.AvailableKinds, "relay") {
		t.Fatal("data crossed users", err)
	}
	if *admin.TotalBytes != "18446744073709551714" || *admin.DelayedBytes != "100" || *admin.UndirectedBytes != "100" {
		t.Fatalf("range totals truncated: %s", *admin.TotalBytes)
	}
	day := admin.Items[len(admin.Items)-2]
	if *day.TotalBytes != *admin.TotalBytes || day.Current || !day.HasGap || day.ElapsedHours != 24 || day.ObservedHours != 4 {
		t.Fatalf("daily statistics %+v", day)
	}
	q = subscription.MemberTrafficQuery{Granularity: "hour", Date: yesterday.Format(time.DateOnly)}
	hourly, err := s.PortalTraffic(ctx, token, q)
	if err != nil || len(hourly.Items) != 24 || !reflect.DeepEqual(hourly.MemberTrafficAmounts, day.MemberTrafficAmounts) {
		t.Fatal("hour/day mismatch", err)
	}
	if h := hourly.Items; h[0].TotalBytes != nil || h[7].TotalBytes == nil || *h[7].TotalBytes != "0" || h[7].HasGap || !h[10].HasGap || h[10].TotalBytes != nil || *h[17].DelayedBytes != "100" {
		t.Fatal("missing, observed zero and late bytes indistinguishable")
	}
	q.TZ = "Asia/Shanghai"
	shanghai, err := s.PortalTraffic(ctx, token, q)
	if err != nil || *shanghai.TotalBytes != "9223372036854775807" || *shanghai.Items[23].UploadBytes != "9223372036854775807" {
		t.Fatal("incorrect local day", err)
	}
	q.Granularity, q.Date = "day", ""
	local, err := s.PortalTraffic(ctx, token, q)
	if err != nil || *local.Items[2].TotalBytes != *shanghai.TotalBytes || *local.Items[3].TotalBytes != "9223372036854775907" {
		t.Fatal("wrong Shanghai groups", err)
	}
	q.Kind = "relay"
	relay, err := s.PortalTraffic(ctx, token, q)
	if err != nil || *relay.TotalBytes != "5" || *relay.UndirectedBytes != "5" {
		t.Fatal("relay history without active binding", err)
	}
	if err := s.SetMemberDisabled(ctx, "admin", "alice", 1, true); err != nil {
		t.Fatal(err)
	}
	if _, err := s.PortalTraffic(ctx, token, q); !errors.Is(err, subscription.ErrNotFound) {
		t.Fatal("disabled portal", err)
	}
	if _, err := s.MemberTraffic(ctx, "admin", "alice", q); err != nil {
		t.Fatal("disabled member must be auditable", err)
	}
	if err := s.DeleteDisabledMember(ctx, "admin", "alice", 2); err != nil {
		t.Fatal(err)
	}
	if _, err := s.MemberTraffic(ctx, "admin", "alice", q); !errors.Is(err, subscription.ErrNotFound) {
		t.Fatal("deleted member returned", err)
	}
}

func TestMemberTrafficSnapshot(t *testing.T) {
	ctx, s := t.Context(), testStore(t)
	if _, _, err := createTestMember(ctx, s, "admin", "m", "member", auth.AllocationInput{}, nil); err != nil {
		t.Fatal(err)
	}
	var enabled int64
	if err := s.db.QueryRowContext(ctx, `SELECT enabled_at_ms FROM member_traffic_coverage`).Scan(&enabled); err != nil {
		t.Fatal(err)
	}
	start := time.UnixMilli(enabled)
	writeMemberTraffic(t, s, "m", "relay", start, start.Add(time.Second), continuousCounter, trafficBytes{undirected: 8})
	path := filepath.Join(t.TempDir(), "no-monitoring.db")
	if err := s.BackupWithoutHistory(ctx, path); err != nil {
		t.Fatal(err)
	}
	if err := PrepareRestoredSnapshot(ctx, path); err != nil {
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
	var restored, amount int64
	if err = db.QueryRowContext(ctx, `SELECT enabled_at_ms,(SELECT sum(undirected_bytes) FROM member_traffic_hourly) FROM member_traffic_coverage`).Scan(&restored, &amount); err != nil || enabled != restored || amount != 8 {
		t.Fatal("business history missing from snapshot", err)
	}
	if _, err = db.ExecContext(ctx, `UPDATE member_traffic_hourly SET user_id='admin'`); err != nil {
		t.Fatal(err)
	}
	if err = ValidateSnapshot(ctx, path); err == nil {
		t.Fatal("non-member history accepted")
	}
	if _, err = db.ExecContext(ctx, `UPDATE member_traffic_hourly SET user_id='m'; DROP INDEX member_traffic_expiry`); err != nil {
		t.Fatal(err)
	}
	if err = ValidateSnapshot(ctx, path); err == nil {
		t.Fatal("missing expiry index accepted")
	}
	if _, err = db.ExecContext(ctx, `CREATE INDEX member_traffic_expiry ON member_traffic_hourly(hour_start);
		ALTER TABLE member_traffic_coverage RENAME TO original_coverage;
		CREATE TABLE member_traffic_coverage (id INTEGER PRIMARY KEY,enabled_at_ms INTEGER) STRICT;
		INSERT INTO member_traffic_coverage SELECT * FROM original_coverage`); err != nil {
		t.Fatal(err)
	}
	if err = ValidateSnapshot(ctx, path); err == nil {
		t.Fatal("nullable coverage timestamp accepted")
	}
}

func TestMemberTrafficUpgrade(t *testing.T) {
	ctx, s := t.Context(), testStore(t)
	if _, _, err := createTestMember(ctx, s, "admin", "m", "member", auth.AllocationInput{}, nil); err != nil {
		t.Fatal(err)
	}
	const oldSchema = dropMemoryPercentagesSchema + dropHysteria2OptionsSchema + dropAgentUserAgentSchema + dropHoppingSchema + `DROP TABLE node_registration_categories; DROP TABLE member_traffic_hourly; DROP TABLE member_traffic_coverage;
		DELETE FROM schema_migrations WHERE version>='0040_member_traffic_hourly.up.sql';`
	liveQuotaSQL(t, s, `UPDATE user_quotas SET used_bytes=900,upload_bytes=123 WHERE user_id='m' AND kind='subscription'`)
	snapshot := filepath.Join(t.TempDir(), "legacy.db")
	if err := s.Backup(ctx, snapshot); err != nil {
		t.Fatal(err)
	}
	legacy, err := snapshotDB(snapshot, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := legacy.ExecContext(ctx, oldSchema); err != nil {
		legacy.Close()
		t.Fatal(err)
	}
	legacy.Close()
	if err := ValidateBackupSnapshot(ctx, snapshot); err != nil {
		t.Fatal(err)
	}
	if err := PrepareRestoredSnapshot(ctx, snapshot); err != nil {
		t.Fatal(err)
	}
	if err := ValidateSnapshot(ctx, snapshot); err != nil {
		t.Fatal(err)
	}
	check := func(store *Store) int64 {
		t.Helper()
		var enabled, used, up int64
		if err := store.db.QueryRowContext(ctx, `SELECT (SELECT enabled_at_ms FROM member_traffic_coverage WHERE id=1),used_bytes,upload_bytes
			FROM user_quotas WHERE user_id='m' AND kind='subscription'`).Scan(&enabled, &used, &up); err != nil || enabled <= 0 || used != 900 || up != 123 {
			t.Fatalf("upgrade lost quota or coverage: %d %d %d %v", enabled, used, up, err)
		}
		assertNoTraffic(t, store, "m")
		return enabled
	}
	restored, err := snapshotDB(snapshot, true)
	if err != nil {
		t.Fatal(err)
	}
	defer restored.Close()
	check(&Store{db: restored})

	// Exercise each database's own migration path, including a second startup.
	liveQuotaSQL(t, s, oldSchema)
	var enabled int64
	for range 2 {
		if s.postgres {
			err = s.migratePostgres(ctx)
		} else {
			err = s.migrate(ctx, "", false)
		}
		if err != nil {
			t.Fatal(err)
		}
		got := check(s)
		if enabled != 0 && got != enabled {
			t.Fatal("migration moved coverage on restart")
		}
		enabled = got
	}
	atUpgrade := time.UnixMilli(enabled)
	writeMemberTraffic(t, s, "m", "subscription", atUpgrade.Add(-time.Minute), atUpgrade.Add(time.Minute), continuousCounter, trafficBytes{upload: 2, download: 3})
	assertTrafficBytes(t, s, "m", "subscription", trafficBytes{upload: 2, download: 3}, 5)
}
