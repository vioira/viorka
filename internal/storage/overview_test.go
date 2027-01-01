package storage

import (
	"context"
	"github.com/vioira/viorka/internal/proxy"
	"github.com/vioira/viorka/internal/realtime"
	"github.com/vioira/viorka/internal/subscription"
	v1 "github.com/vioira/viorka/protocol/v1"
	"testing"
	"time"
)

func TestOverviewPermissionsAndSync(t *testing.T) {
	s := engineFixture(t)
	ctx := context.Background()
	d := saveEngine(t, s, "sing", proxy.Draft{Services: []proxy.Service{sampleService("svc", 443)}})
	summary, err := s.Overview(ctx, "admin")
	if err != nil || summary.Nodes != 2 || summary.Services != 1 || summary.PendingServices != 1 || summary.Tasks.SuccessRate != nil {
		t.Fatalf("summary: %+v %v", summary, err)
	}
	viewer, err := s.Overview(ctx, "viewer")
	if err != nil || viewer.Services != 0 || len(viewer.Attention) != 0 {
		t.Fatalf("private services leaked: %+v %v", viewer, err)
	}
	if _, err = s.db.Exec(`INSERT INTO engine_node_grants(user_id,node_id,can_manage) VALUES('viewer','node',0)`); err != nil {
		t.Fatal(err)
	}
	viewer, err = s.Overview(ctx, "viewer")
	if err != nil || viewer.Services != 1 {
		t.Fatalf("grant: %+v %v", viewer, err)
	}
	dispatch := actionEngine(t, s, "sing", "overview-apply", "engine.apply", d.Version)
	replyEngine(t, s, dispatch, "running")
	summary, err = s.Overview(ctx, "admin")
	if err != nil || summary.Synced != 1 || summary.PendingServices != 0 {
		t.Fatalf("synced: %+v %v", summary, err)
	}
}

func TestOverviewDailyTrafficAggregation(t *testing.T) {
	s := engineFixture(t)
	ctx := context.Background()
	now := time.Date(2026, 11, 13, 12, 0, 0, 0, time.UTC)
	start := now.Truncate(24 * time.Hour)
	if _, err := s.db.Exec(`UPDATE nodes SET enrollment_used_at=?`, at(start)); err != nil {
		t.Fatal(err)
	}
	save := func(node string, rx string, revision uint64) {
		t.Helper()
		_, err := s.SaveDailyTraffic(ctx, node, []*v1.TelemetryDailyTraffic{{DayStart: start, DayEnd: start.AddDate(0, 0, 1), SampledAt: now, Quality: v1.DailyTrafficPartial | v1.DailyTrafficBoundaryEstimated, Revision: revision, RXBytes: rx, TXBytes: "200"}})
		if err != nil {
			t.Fatal(err)
		}
	}
	save("node", "9007199254740993", 1)
	save("node", "9007199254740994", 2)
	result, err := s.OverviewTraffic(ctx, 7, time.UTC, now)
	if err != nil || result.RX == nil || *result.RX != "9007199254740994" || !result.Partial || result.Points[0].RX != nil || result.Points[6].ReportingNodes != 1 {
		t.Fatalf("partial: %+v %v", result, err)
	}
	save("other", "10", 1)
	result, err = s.OverviewTraffic(ctx, 1, time.UTC, now)
	if err != nil || result.Partial || *result.RX != "9007199254741004" || *result.TX != "400" {
		t.Fatalf("complete: %+v %v", result, err)
	}
	result, err = s.OverviewTraffic(ctx, 1, time.UTC, now.Add(6*time.Minute))
	if err != nil || !result.Partial {
		t.Fatalf("stale: %+v %v", result, err)
	}
}

func TestOverviewTrafficDayEndTolerance(t *testing.T) {
	day := time.Date(2026, 12, 28, 0, 0, 0, 0, time.UTC)
	end := day.AddDate(0, 0, 1)
	now := end.Add(time.Minute)
	for _, tc := range []struct {
		name        string
		seconds     uint64
		lag         time.Duration
		quality     uint64
		wantPartial bool
	}{
		{"normal rollover", 0, 28425 * time.Millisecond, v1.DailyTrafficBoundaryEstimated, false},
		{"default boundary", 0, 30 * time.Second, 0, false},
		{"past default", 0, 30*time.Second + time.Millisecond, 0, true},
		{"short interval", 5, 5*time.Second + time.Millisecond, 0, true},
		{"long interval", 60, time.Minute, 0, false},
		{"history gap", 60, time.Second, v1.DailyTrafficHistoryGap, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := engineFixture(t)
			ctx := t.Context()
			if _, err := s.db.ExecContext(ctx, `UPDATE nodes SET enrollment_used_at=?`, at(day)); err != nil {
				t.Fatal(err)
			}
			if tc.seconds != 0 {
				settings := v1.DefaultTelemetrySettings()
				settings.CollectionSeconds = tc.seconds
				if _, err := s.SaveTelemetrySettings(ctx, "admin", "node", settings); err != nil {
					t.Fatal(err)
				}
			}
			save := func(node string, sampled time.Time, quality uint64) {
				t.Helper()
				if _, err := s.SaveDailyTraffic(ctx, node, []*v1.TelemetryDailyTraffic{
					{DayStart: day, DayEnd: end, SampledAt: sampled, Quality: quality, Revision: 1, RXBytes: "10", TXBytes: "20"},
					{DayStart: end, DayEnd: end.AddDate(0, 0, 1), SampledAt: now, Revision: 1, RXBytes: "1", TXBytes: "2"},
				}); err != nil {
					t.Fatal(err)
				}
			}
			save("node", end.Add(-tc.lag), tc.quality)
			save("other", end, 0)
			result, err := s.OverviewTraffic(ctx, 7, time.FixedZone("Asia/Shanghai", 8*60*60), now)
			if err != nil {
				t.Fatal(err)
			}
			previous, today := result.Points[5], result.Points[6]
			if previous.ReportingNodes != 2 || previous.Partial != tc.wantPartial || today.Partial || result.Partial != tc.wantPartial {
				t.Fatalf("want partial=%t, got %+v", tc.wantPartial, result)
			}
			if result.RX == nil || *result.RX != "22" || result.TX == nil || *result.TX != "44" {
				t.Fatalf("unexpected totals: %+v", result)
			}
		})
	}
}

func TestDailyTrafficOverviewInvalidation(t *testing.T) {
	s := engineFixture(t)
	sub := s.Events().Subscribe(func(c realtime.Change) bool { return c.Kind == "history" })
	defer sub.Close()
	now := time.Now().UTC()
	start := now.Truncate(24 * time.Hour)
	record := &v1.TelemetryDailyTraffic{DayStart: start, DayEnd: start.Add(24 * time.Hour), SampledAt: now, Revision: 1, RXBytes: "10", TXBytes: "20"}
	for i := 0; i < 2; i++ {
		if _, err := s.SaveDailyTraffic(context.Background(), "node", []*v1.TelemetryDailyTraffic{record}); err != nil {
			t.Fatal(err)
		}
		changes, reset := sub.Drain()
		if reset || (i == 0 && (len(changes) != 1 || changes[0].NodeID != "node")) || (i == 1 && len(changes) != 0) {
			t.Fatalf("invalidation %d: %+v", i, changes)
		}
	}
}

func TestOverviewTrafficCoverageByRegistrationDay(t *testing.T) {
	s := engineFixture(t)
	ctx := context.Background()
	loc := time.FixedZone("Asia/Shanghai", 8*60*60)
	day := time.Date(2026, 11, 23, 0, 0, 0, 0, loc)
	register := func(node string, when time.Time) {
		t.Helper()
		if _, err := s.db.Exec(`UPDATE nodes SET enrollment_used_at=? WHERE id=?`, at(when), node); err != nil {
			t.Fatal(err)
		}
	}
	register("node", day.Add(time.Hour))
	register("other", day.AddDate(0, 0, 3))
	save := func(start time.Time) {
		t.Helper()
		end := start.AddDate(0, 0, 1)
		_, err := s.SaveDailyTraffic(ctx, "node", []*v1.TelemetryDailyTraffic{{
			DayStart: start, DayEnd: end, SampledAt: end, Revision: 1, RXBytes: "0", TXBytes: "0",
		}})
		if err != nil {
			t.Fatal(err)
		}
	}
	save(day)
	// The retained first generation still establishes coverage on Nov 24,
	// even after re-enrollment on Nov 25.
	register("node", day.AddDate(0, 0, 2))
	save(day.AddDate(0, 0, 2))
	result, err := s.OverviewTraffic(ctx, 5, loc, day.AddDate(0, 0, 3).Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if result.ExpectedNodes != 2 || !result.Partial {
		t.Fatalf("unexpected summary: %+v", result)
	}
	for i, wantPartial := range []bool{false, false, true, false, true} {
		point := result.Points[i]
		if point.Partial != wantPartial {
			t.Errorf("%s: partial=%t, want %t", point.Date, point.Partial, wantPartial)
		}
		if i == 1 || i == 3 {
			if point.RX == nil || *point.RX != "0" || point.ReportingNodes != 1 {
				t.Errorf("reported zero: %+v", point)
			}
		} else if point.RX != nil || point.ReportingNodes != 0 {
			t.Errorf("missing day: %+v", point)
		}
	}
}

func TestOverviewExtendedInsightsAndRBAC(t *testing.T) {
	s := engineFixture(t)
	ctx := context.Background()
	saveEngine(t, s, "sing", proxy.Draft{Services: []proxy.Service{sampleService("svc", 443)}})
	// Set billing expiry within 3 days and agent version older than latest release
	soon := at(time.Now().UTC().Add(72 * time.Hour))
	if _, err := s.db.Exec(`UPDATE nodes SET rental_expires_at=?, agent_version='v0.1.0', arch='amd64' WHERE id='node'`, soon); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveAgentReleases(ctx, map[string]v1.AgentUpdate{
		"amd64": {Version: "v0.2.0", SHA256: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},
		"arm64": {Version: "v0.2.0", SHA256: "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"},
	}); err != nil {
		t.Fatal(err)
	}
	// Add a member with near-limit quota
	if _, err := s.db.Exec(`INSERT INTO users(id,username,password_hash,role,created_at,email,disabled) VALUES('m1','alice',NULL,'member',?, '', 0)`, now()); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`INSERT INTO subscriptions(id,user_id,owner_id,name,token_hash,mihomo_port,version,created_at,updated_at,token_encrypted) VALUES('sub1','m1','admin','alice sub','0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef',7890,1,?,?,'enc')`, now(), now()); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`INSERT INTO user_quotas(user_id,kind,limit_bytes,used_bytes,reset_day,expires_at,period_start) VALUES('m1','subscription',1000,950,1,'',?)`, time.Now().UTC().Format("2006-01")+"-01"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`INSERT INTO subscription_fetch_counts(accessed_at,format,successes) VALUES(?,'mihomo',1)`, time.Now().Unix()); err != nil {
		t.Fatal(err)
	}

	adminView, err := s.Overview(ctx, "admin")
	if err != nil {
		t.Fatal(err)
	}
	if len(adminView.Protocols) != 1 || adminView.Protocols[0].Protocol != "vless" || adminView.Protocols[0].Count != 1 {
		t.Fatalf("protocols: %+v", adminView.Protocols)
	}
	if adminView.Billing.TrackedNodes != 1 || adminView.Billing.Expiring7d != 1 || adminView.Billing.Expired != 0 {
		t.Fatalf("billing: %+v", adminView.Billing)
	}
	if adminView.Agents.Total != 2 || adminView.Agents.Updatable != 1 || adminView.Agents.LatestVersion != "v0.2.0" {
		t.Fatalf("agents: %+v", adminView.Agents)
	}
	if adminView.Members == nil || adminView.Members.Total != 1 || adminView.Members.Fetches24h != 1 || len(adminView.Members.TopMembers) != 1 || adminView.Members.TopMembers[0].Username != "alice" {
		t.Fatalf("members: %+v", adminView.Members)
	}
	if adminView.RecentAudit == nil {
		t.Fatalf("expected recent_audit for admin")
	}

	// Viewer must NOT receive admin-only Members or RecentAudit
	viewerView, err := s.Overview(ctx, "viewer")
	if err != nil {
		t.Fatal(err)
	}
	if viewerView.Members != nil || viewerView.RecentAudit != nil {
		t.Fatalf("admin-only fields leaked to viewer: members=%+v audit=%+v", viewerView.Members, viewerView.RecentAudit)
	}
	if len(viewerView.Protocols) != 0 {
		t.Fatalf("ungranted protocols leaked to viewer: %+v", viewerView.Protocols)
	}
}

func TestOverviewTrafficTopNodes(t *testing.T) {
	s := engineFixture(t)
	ctx := context.Background()
	nowTime := time.Date(2026, 11, 13, 12, 0, 0, 0, time.UTC)
	start := nowTime.Truncate(24 * time.Hour)
	if _, err := s.db.Exec(`UPDATE nodes SET enrollment_used_at=?, geo_country_code='JP' WHERE id='node'`, at(start)); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`UPDATE nodes SET enrollment_used_at=?, geo_country_code='SG' WHERE id='other'`, at(start)); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SaveDailyTraffic(ctx, "node", []*v1.TelemetryDailyTraffic{{DayStart: start, DayEnd: start.AddDate(0, 0, 1), SampledAt: nowTime, Revision: 1, RXBytes: "100", TXBytes: "50"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SaveDailyTraffic(ctx, "other", []*v1.TelemetryDailyTraffic{{DayStart: start, DayEnd: start.AddDate(0, 0, 1), SampledAt: nowTime, Revision: 1, RXBytes: "500", TXBytes: "300"}}); err != nil {
		t.Fatal(err)
	}
	res, err := s.OverviewTraffic(ctx, 1, time.UTC, nowTime)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.TopNodes) != 2 || res.TopNodes[0].NodeID != "other" || res.TopNodes[0].CountryCode != "SG" || res.TopNodes[0].RX != "500" || res.TopNodes[1].NodeID != "node" {
		t.Fatalf("top nodes: %+v", res.TopNodes)
	}
}

func TestOverviewTrafficSampleTime(t *testing.T) {
	s := engineFixture(t)
	ctx := t.Context()
	start := time.UnixMilli(0).UTC()
	if _, err := s.db.ExecContext(ctx, `UPDATE nodes SET enrollment_used_at=?`, at(start)); err != nil {
		t.Fatal(err)
	}
	save := func(node string, day, sampled time.Time) {
		t.Helper()
		if _, err := s.SaveDailyTraffic(ctx, node, []*v1.TelemetryDailyTraffic{{
			DayStart: day, DayEnd: day.AddDate(0, 0, 1), SampledAt: sampled, Revision: 1,
			RXBytes: "9007199254740993", TXBytes: "0",
		}}); err != nil {
			t.Fatal(err)
		}
	}
	save("node", start, start)
	next := start.AddDate(0, 0, 1)
	later := next.Add(500 * time.Millisecond)
	save("node", next, later)
	save("other", next, next)
	result, err := s.OverviewTraffic(ctx, 3, time.UTC, later)
	if err != nil {
		t.Fatal(err)
	}
	for i, want := range []string{"", "1970-01-01T00:00:00Z", "1970-01-02T00:00:00.5Z"} {
		if got := result.Points[i].SampledAt; got != want {
			t.Errorf("point %d sampled at %q, want %q", i, got, want)
		}
	}
	if got := result.Points[2].RX; got == nil || *got != "18014398509481986" {
		t.Fatalf("incorrect traffic total: %+v", result.Points[2])
	}
}

func TestOverviewTrafficRegistrationOverlapBoundary(t *testing.T) {
	s := engineFixture(t)
	ctx := t.Context()
	day := time.Date(2026, 11, 13, 0, 0, 0, 0, time.UTC)
	save := func(node string, registration, start, end time.Time, rx string) {
		t.Helper()
		if _, err := s.db.ExecContext(ctx, `UPDATE nodes SET enrollment_used_at=? WHERE id=?`, at(registration), node); err != nil {
			t.Fatal(err)
		}
		if _, err := s.SaveDailyTraffic(ctx, node, []*v1.TelemetryDailyTraffic{{
			DayStart: start, DayEnd: end, SampledAt: end, RXBytes: rx, TXBytes: "0", Revision: 1,
		}}); err != nil {
			t.Fatal(err)
		}
	}
	old := day.AddDate(0, 0, -3)
	newer := old.AddDate(0, 0, 1)
	save("node", old, day, day.AddDate(0, 0, 1), "10")
	save("other", old, day, day.AddDate(0, 0, 1), "20")
	// Neither new interval starts within the requested day. Only the
	// second overlaps it, by exactly one millisecond.
	end := day.Add(time.Millisecond)
	save("node", newer, day.Add(-26*time.Hour), day, "1")
	save("other", newer, end.Add(-26*time.Hour), end, "2")
	result, err := s.OverviewTraffic(ctx, 1, time.UTC, day.Add(12*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if result.RX == nil || *result.RX != "10" || len(result.TopNodes) != 1 || result.TopNodes[0].NodeID != "node" {
		t.Fatalf("adjacent report lost or overlapping registration counted twice: %+v", result)
	}
}

func TestOverviewMemberServices(t *testing.T) {
	ctx := t.Context()
	s, edit := publishedSubscriptionFixture(t)
	sub, _, err := createTestSub(ctx, s, "admin", edit)
	if err != nil {
		t.Fatal(err)
	}
	check := func(category string) {
		t.Helper()
		home, err := s.Overview(ctx, "admin")
		if err != nil || home.Members == nil {
			t.Fatalf("overview: %v", err)
		}
		m := home.Members
		list, err := s.Members(ctx, "admin", subscription.MemberListQuery{Limit: 20})
		if err != nil || len(list.Items) != 1 {
			t.Fatalf("members: %v", err)
		}
		detail, err := s.MemberDetail(ctx, "admin", sub.UserID)
		if err != nil {
			t.Fatal(err)
		}
		if list.Items[0].Category != category || detail.Category != category || m.Healthy != list.Counts.Healthy || m.Attention != list.Counts.Attention || m.Inactive != list.Counts.Inactive || m.Total != list.Counts.All {
			t.Fatalf("want %s: overview=%+v list=%+v detail=%s", category, m, list.Counts, detail.Category)
		}
	}
	check("healthy")
	for _, state := range []string{"disabled", "enabled"} {
		draft := engineAt(t, s, "sing").Draft
		draft.Services[0].Enabled = state == "enabled"
		draft = saveEngine(t, s, "sing", draft)
		replyEngine(t, s, actionEngine(t, s, "sing", state, "engine.apply", draft.Version), "running")
		if state == "disabled" {
			check("attention")
		} else {
			check("healthy")
		}
	}
	if _, err := s.RotateMemberSubscription(ctx, "admin", sub.UserID, sub.Version, true); err != nil {
		t.Fatal(err)
	}
	check("inactive")
}
