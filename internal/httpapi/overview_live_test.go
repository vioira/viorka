package httpapi

import (
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/vioira/viorka/internal/auth"
	"github.com/vioira/viorka/internal/gateway"
	"github.com/vioira/viorka/internal/inventory"
	"github.com/vioira/viorka/internal/monitoring"
	v1 "github.com/vioira/viorka/protocol/v1"
)

func overviewLiveFixture(t *testing.T, now time.Time) (*fixture, *api, *monitoring.TelemetryIngress) {
	t.Helper()
	store, err := openFixtureDB(t, t.Context(), filepath.Join(t.TempDir(), "db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	if err = store.Bootstrap(t.Context(), auth.User{ID: "user", Username: "admin", PasswordHash: "fixture", Role: "admin"}); err != nil {
		t.Fatal(err)
	}
	agents := auth.NewAgents(store)
	gate := gateway.New(store, agents)
	t.Cleanup(gate.Close)
	recorder, err := monitoring.NewTelemetryRecorder(t.Context(), store, now)
	if err != nil {
		t.Fatal(err)
	}
	ingress := monitoring.NewTelemetryIngress(recorder)
	gate.ConfigureTelemetry(ingress)
	return &fixture{t: t, store: store, agents: agents, gate: gate}, &api{Dependencies: Dependencies{Nodes: store, Gateway: gate}}, ingress
}

func receiveOverviewFast(t *testing.T, ingress *monitoring.TelemetryIngress, node string, settings v1.TelemetrySettings, sample *v1.TelemetryFast, now time.Time) {
	t.Helper()
	session := strings.Repeat("a", 64)
	if err := ingress.Activate(node, session, "overview", now.Add(time.Hour), settings, now); err != nil {
		t.Fatal(err)
	}
	batch := v1.TelemetryBatch{
		NodeID: node, RunID: "11111111-1111-4111-8111-111111111111", BatchID: "overview-1",
		Fast: []*v1.TelemetryFast{sample}, Full: []*v1.TelemetryFull{}, PublicIp: []*v1.TelemetryPublicIP{},
	}
	raw, err := json.Marshal(batch)
	if err != nil {
		t.Fatal(err)
	}
	receipt, err := ingress.ReceiveWebSocket(t.Context(), node, session, "overview", batch.BatchID, raw, false, now)
	if err != nil || receipt.AcceptedCount != 1 {
		t.Fatalf("fast ingress receipt: %+v, %v", receipt, err)
	}
}

func overviewFastSample(at time.Time) *v1.TelemetryFast {
	return &v1.TelemetryFast{
		Sequence: 1, SampledAt: at, ElapsedSeconds: 30, FilterRevision: strings.Repeat("a", 64),
		Interfaces: []*v1.TelemetryInterface{},
		Errors:     []string{"cpu_unavailable", "memory_unavailable", "uptime_unavailable", "sockets_unavailable", "traffic_unavailable"},
	}
}

func TestOverviewLiveThroughputUsesFreshCompleteNodes(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	f, a, ingress := overviewLiveFixture(t, now)
	for _, name := range []string{"fresh", "zero", "stale", "partial", "offline"} {
		node, _ := f.enroll()
		if name != "offline" {
			if err := f.store.Online(t.Context(), node, v1.Hello{}); err != nil {
				t.Fatal(err)
			}
		}
		at := now
		if name == "stale" {
			at = now.Add(-4 * time.Minute)
		}
		firstRX, firstTX := 123.0, 456.0
		if name == "zero" {
			firstRX, firstTX = 0, 0
		}
		sample := overviewFastSample(at)
		sample.Interfaces = append(sample.Interfaces, &v1.TelemetryInterface{
			Name: "eth0", Ifindex: 2, RXBytes: 2000, TXBytes: 3000,
			RXBytesPerSecond: &firstRX, TXBytesPerSecond: &firstTX, Quality: []string{},
		})
		if name == "partial" {
			sample.Interfaces = append(sample.Interfaces, &v1.TelemetryInterface{
				Name: "eth1", Ifindex: 3, RXBytes: 500, TXBytes: 600, Quality: []string{"partial"},
			})
		}
		receiveOverviewFast(t, ingress, node, v1.DefaultTelemetrySettings(), sample, now)
	}
	data, err := a.readOverview(t.Context(), "user")
	if err != nil {
		t.Fatal(err)
	}
	got := data.Throughput
	if got == nil || got.OnlineNodes != 4 || got.ReportingNodes != 2 || got.RXBytesPerSecond == nil || *got.RXBytesPerSecond != 123 || got.TXBytesPerSecond == nil || *got.TXBytesPerSecond != 456 {
		t.Fatalf("wanted two complete samples with total 123/456 B/s: %+v", got)
	}
	if !data.NextChange.Equal(now.Add(3 * time.Minute)) {
		t.Fatalf("overview should refresh at throughput expiry, got %v", data.NextChange)
	}
}

func TestOverviewTrafficQuotaSettingsFreshnessAndEstimation(t *testing.T) {
	for _, quality := range [][]string{{"identity_changed"}, {"boundary_estimated"}, {"identity_changed", "counter_reset"}} {
		t.Run(strings.Join(quality, "+"), func(t *testing.T) {
			testOverviewEstimatedQuota(t, quality)
		})
	}
}

func testOverviewEstimatedQuota(t *testing.T, quality []string) {
	now := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
	f, a, ingress := overviewLiveFixture(t, now)
	node, _ := f.enroll()
	settings := v1.DefaultTelemetrySettings()
	flow := v1.DefaultTrafficSettings()
	flow.QuotaBytes, flow.BillingMode = "100", "outbound"
	settings.Traffic = &flow
	settings, err := f.store.SaveTelemetrySettings(t.Context(), "user", node, settings)
	if err != nil {
		t.Fatal(err)
	}
	day := now.Truncate(24 * time.Hour)
	if _, err = f.store.SaveDailyTraffic(t.Context(), node, []*v1.TelemetryDailyTraffic{{
		DayStart: day, DayEnd: day.AddDate(0, 0, 1), SampledAt: now, Revision: 1, RXBytes: "30", TXBytes: "40",
	}}); err != nil {
		t.Fatal(err)
	}
	check := func(at time.Time, limit, used string, wantQuality []string) inventory.OverviewTraffic {
		t.Helper()
		data, err := a.readOverviewTraffic(t.Context(), 1, time.UTC, at)
		if err != nil || len(data.TopNodes) != 1 {
			t.Fatalf("traffic ranking: %+v, %v", data, err)
		}
		got := data.TopNodes[0]
		if got.QuotaLimitBytes == nil || *got.QuotaLimitBytes != limit || (got.QuotaUsedBytes != nil) != (used != "") || got.QuotaUsedBytes != nil && *got.QuotaUsedBytes != used ||
			!slices.Equal(got.QuotaQuality, wantQuality) || got.QuotaEstimated != (len(wantQuality) != 0) {
			t.Errorf("quota at %v: %+v, want limit=%q used=%q quality=%v", at, got, limit, used, wantQuality)
		}
		return data
	}
	check(now, "100", "", nil)
	month, _ := flow.Period(now)
	rx, tx := uint64(30), uint64(105)
	expires := now.Add(30 * time.Second)
	sample := overviewFastSample(now)
	sample.Errors = sample.Errors[:len(sample.Errors)-1]
	sample.Traffic = &v1.TelemetryTraffic{
		MonthStart: month, PeriodEnd: expires, FilterRevision: sample.FilterRevision,
		RXBytes: &rx, TXBytes: &tx, Quality: quality,
	}
	receiveOverviewFast(t, ingress, node, settings, sample, now)
	if data := check(now, "100", "105", quality); !data.NextChange.Equal(expires) {
		t.Errorf("traffic next change = %v, want %v", data.NextChange, expires)
	}
	var browser browserOverview
	if !browser.set(&browserOverviewSubscription{Generation: 1, TrafficGeneration: 1, Range: "day", Timezone: "UTC"}) {
		t.Fatal("subscribe")
	}
	ranking, err := browser.readTraffic(t.Context(), a, now, true)
	if err != nil || len(ranking.TopNodes) != 1 || !slices.Equal(ranking.TopNodes[0].QuotaQuality, quality) || !ranking.TopNodes[0].QuotaEstimated {
		t.Fatalf("browser ranking lost quota quality: %+v, %v", ranking.TopNodes, err)
	}
	var live inventory.Overview
	if err := a.overviewLive(t.Context(), &live, now); err != nil || len(live.Attention) != 0 {
		t.Fatalf("estimated quota must not trigger attention: %+v, %v", live.Attention, err)
	}
	check(expires, "100", "", nil)
	ranking, err = browser.readTraffic(t.Context(), a, expires, false)
	if err != nil || len(ranking.TopNodes) != 1 || len(ranking.TopNodes[0].QuotaQuality) != 0 || ranking.TopNodes[0].QuotaEstimated || ranking.TopNodes[0].QuotaUsedBytes != nil {
		t.Fatalf("browser ranking retained expired use or quality: %+v, %v", ranking.TopNodes, err)
	}
	flow.QuotaBytes = "200"
	settings.Traffic = &flow
	settings, err = f.store.SaveTelemetrySettings(t.Context(), "user", node, settings)
	if err != nil {
		t.Fatal(err)
	}
	check(now, "200", "", nil)
	flow.QuotaBytes = "0"
	settings.Traffic = &flow
	if _, err = f.store.SaveTelemetrySettings(t.Context(), "user", node, settings); err != nil {
		t.Fatal(err)
	}
	check(now, "0", "", nil)
}

func TestOverviewQuotaAcrossTimezoneChange(t *testing.T) {
	december := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	oldEnd := december.AddDate(0, 1, 0)
	shanghaiMidnight := oldEnd.Add(-8 * time.Hour)
	newEnd := shanghaiMidnight.AddDate(0, 1, 0)
	loc, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name                     string
		sampled, now, start, end time.Time
		known                    bool
	}{
		{"old UTC ledger", december.AddDate(0, 0, 7), december.AddDate(0, 0, 7), december, oldEnd, true},
		{"sample still valid at Shanghai midnight", shanghaiMidnight.Add(-time.Second), shanghaiMidnight, december, oldEnd, true},
		{"just before actual rollover", oldEnd.Add(-time.Second), oldEnd.Add(-time.Second), december, oldEnd, true},
		{"old sample expires at actual rollover", oldEnd.Add(-time.Second), oldEnd, december, oldEnd, false},
		{"first new ledger sample", oldEnd, oldEnd, oldEnd, newEnd, true},
		{"stale sample in active ledger", oldEnd, oldEnd.Add(time.Hour), oldEnd, newEnd, false},
		{"legacy matching start", shanghaiMidnight, shanghaiMidnight, shanghaiMidnight, time.Time{}, true},
		{"legacy mismatched start", oldEnd, oldEnd, oldEnd, time.Time{}, false},
		{"excessive reported duration", shanghaiMidnight, shanghaiMidnight, shanghaiMidnight, shanghaiMidnight.Add(63*24*time.Hour + time.Second), false},
		{"sample at reported end", shanghaiMidnight.Add(time.Second), shanghaiMidnight, shanghaiMidnight, shanghaiMidnight.Add(time.Second), false},
		{"reported start still in future", shanghaiMidnight.Add(time.Second), shanghaiMidnight, shanghaiMidnight.Add(time.Second), newEnd, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, a, ingress := overviewLiveFixture(t, tc.now)
			node, _ := f.enroll()
			settings := v1.DefaultTelemetrySettings()
			flow := v1.DefaultTrafficSettings()
			flow.Timezone, flow.QuotaBytes = loc.String(), "100"
			settings.Traffic = &flow
			settings, err := f.store.SaveTelemetrySettings(t.Context(), "user", node, settings)
			if err != nil {
				t.Fatal(err)
			}
			local := tc.now.In(loc)
			dayStart := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, loc)
			_, err = f.store.SaveDailyTraffic(t.Context(), node, []*v1.TelemetryDailyTraffic{{
				DayStart: dayStart, DayEnd: dayStart.AddDate(0, 0, 1), SampledAt: tc.now, Revision: 1, RXBytes: "1", TXBytes: "2",
			}})
			if err != nil {
				t.Fatal(err)
			}
			sample := overviewFastSample(tc.sampled)
			sample.Errors = sample.Errors[:len(sample.Errors)-1]
			rx, tx := uint64(60), uint64(35)
			sample.Traffic = &v1.TelemetryTraffic{MonthStart: tc.start, PeriodEnd: tc.end, FilterRevision: sample.FilterRevision, RXBytes: &rx, TXBytes: &tx, Quality: []string{}}
			received := tc.sampled
			if received.After(tc.now) {
				received = tc.now
			}
			receiveOverviewFast(t, ingress, node, settings, sample, received)

			ranking, err := a.readOverviewTraffic(t.Context(), 1, loc, tc.now)
			if err != nil || len(ranking.TopNodes) != 1 {
				t.Fatalf("ranking: %+v, %v", ranking, err)
			}
			got := ranking.TopNodes[0]
			if got.RX != "1" || got.TX != "2" {
				t.Errorf("daily traffic = %s/%s, want 1/2", got.RX, got.TX)
			}
			if (got.QuotaUsedBytes != nil) != tc.known {
				t.Errorf("quota known = %t, want %t", got.QuotaUsedBytes != nil, tc.known)
			} else if tc.known && *got.QuotaUsedBytes != "95" {
				t.Errorf("quota used = %s, want 95", *got.QuotaUsedBytes)
			}
			var live inventory.Overview
			if err := a.overviewLive(t.Context(), &live, tc.now); err != nil {
				t.Fatal(err)
			}
			if (len(live.Attention) > 0) != tc.known {
				t.Errorf("quota attention = %+v, known=%t", live.Attention, tc.known)
			}
			if tc.known && tc.now.Equal(oldEnd.Add(-time.Second)) && (!ranking.NextChange.Equal(oldEnd) || !live.NextChange.Equal(oldEnd)) {
				t.Errorf("ranking refresh %v and attention refresh %v should both follow ledger end %v", ranking.NextChange, live.NextChange, oldEnd)
			}
		})
	}
}
