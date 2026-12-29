package httpapi

import (
	"context"
	"fmt"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/vioira/viorka/internal/gateway"
	"github.com/vioira/viorka/internal/inventory"
	"github.com/vioira/viorka/internal/realtime"
	v1 "github.com/vioira/viorka/protocol/v1"
)

type countingOverview struct {
	inventory.Repository
	stats, traffic, nodes int
	quotaSettings         int
	liveQueries           atomic.Int64
	liveNodes             []inventory.OverviewLiveNode
	onLiveRead            func()
	top                   []inventory.OverviewTrafficNode
	trafficExpiry         time.Time
}

func (r *countingOverview) OverviewLiveNodes(_ context.Context, limit int, after string) ([]inventory.OverviewLiveNode, error) {
	r.liveQueries.Add(1)
	if r.onLiveRead != nil {
		r.onLiveRead()
	}
	start, _ := slices.BinarySearchFunc(r.liveNodes, after, func(node inventory.OverviewLiveNode, id string) int {
		if node.ID <= id {
			return -1
		}
		return 1
	})
	return r.liveNodes[start:min(start+limit, len(r.liveNodes))], nil
}

func (r *countingOverview) TrafficSettingsForNodes(context.Context, []string) (map[string]v1.TelemetryTrafficSettings, error) {
	r.quotaSettings++
	return nil, nil
}

func (r *countingOverview) Overview(context.Context, string) (inventory.Overview, error) {
	r.stats++
	return inventory.Overview{Nodes: r.nodes}, nil
}
func (r *countingOverview) OverviewTraffic(_ context.Context, days int, _ *time.Location, now time.Time) (inventory.OverviewTraffic, error) {
	r.traffic++
	return inventory.OverviewTraffic{ExpectedNodes: r.nodes, End: now.String(), Points: make([]inventory.OverviewTrafficPoint, days), TopNodes: r.top, NextChange: r.trafficExpiry}, nil
}

func TestOverviewTrafficRankingRefreshesOnRelevantTelemetryAndExpiry(t *testing.T) {
	start := time.Now()
	repo := &countingOverview{top: []inventory.OverviewTrafficNode{{NodeID: "ranked"}}, trafficExpiry: start.Add(3 * time.Minute)}
	a := &api{Dependencies: Dependencies{Nodes: repo}}
	var o browserOverview
	if !o.set(&browserOverviewSubscription{Generation: 1, TrafficGeneration: 1, Range: "week", Timezone: "UTC"}) {
		t.Fatal("subscribe")
	}
	send := func(at time.Duration, wantTrafficReads, wantQuotaReads int) {
		t.Helper()
		if !o.send(t.Context(), a, "viewer", func(browserFrame) bool { return true }, start.Add(at), false) || repo.traffic != wantTrafficReads || repo.quotaSettings != wantQuotaReads {
			t.Fatalf("at %v: got %d traffic and %d quota queries, want %d and %d", at, repo.traffic, repo.quotaSettings, wantTrafficReads, wantQuotaReads)
		}
	}
	send(0, 1, 1)
	o.change(realtime.Change{Kind: "metrics", NodeID: "other"})
	send(time.Minute, 1, 1)
	o.change(realtime.Change{Kind: "metrics", NodeID: "ranked"})
	send(time.Minute, 1, 2)
	o.change(realtime.Change{Kind: "telemetry_settings_result", NodeID: "ranked"})
	send(time.Minute+time.Second, 1, 2)
	send(2*time.Minute, 1, 3)
	send(3*time.Minute, 2, 4)
	for _, kind := range []string{"agent.releases", "subscription.access"} {
		o.stats.dirty, o.traffic.dirty = false, false
		o.change(realtime.Change{Kind: kind})
		if !o.stats.dirty || o.traffic.dirty {
			t.Errorf("%s should refresh stats only", kind)
		}
	}
}

func TestOverviewTrafficRefreshesOnUnrankedNodeSettings(t *testing.T) {
	now := time.Now()
	repo := &countingOverview{top: []inventory.OverviewTrafficNode{{NodeID: "ranked"}}}
	a := &api{Dependencies: Dependencies{Nodes: repo, Events: realtime.New()}}
	var o browserOverview
	if !o.set(&browserOverviewSubscription{Generation: 1, TrafficGeneration: 1, Range: "week", Timezone: "UTC"}) {
		t.Fatal("subscribe")
	}
	if _, err := o.readTraffic(t.Context(), a, now, true); err != nil {
		t.Fatal(err)
	}
	change := realtime.Change{Kind: "telemetry_settings", NodeID: "other"}
	a.Events.Publish(change)
	o.change(change)
	if !o.trafficStats.due(now.Add(time.Minute)) {
		t.Fatal("sampling settings did not invalidate daily coverage")
	}
	// A new subscriber within the shared cache lifetime must see the new interval.
	var next browserOverview
	next.set(&o.sub)
	if _, err := next.readTraffic(t.Context(), a, now.Add(time.Millisecond), true); err != nil || repo.traffic != 2 {
		t.Fatalf("ledger reads after settings change: %d, %v", repo.traffic, err)
	}
}

func TestOverviewTrafficQuotaSharedAcrossSubscribers(t *testing.T) {
	now := time.Now()
	repo := &countingOverview{top: []inventory.OverviewTrafficNode{{NodeID: "ranked", RX: "20"}}}
	a := &api{Dependencies: Dependencies{Nodes: repo, Events: realtime.New()}}
	subscribers := make([]browserOverview, 12)
	for i := range subscribers {
		o := &subscribers[i]
		r := "week"
		if i%2 == 1 {
			r = "month"
		}
		if !o.set(&browserOverviewSubscription{Generation: 1, TrafficGeneration: 1, Range: r, Timezone: "UTC"}) {
			t.Fatal("subscribe failed")
		}
		data, err := o.readTraffic(t.Context(), a, now, true)
		if err != nil || len(data.Points) != overviewDays[r] || data.TopNodes[0].RX != "20" {
			t.Fatalf("ranking changed: %+v, %v", data, err)
		}
	}
	if repo.traffic != 2 || repo.quotaSettings != 1 {
		t.Fatalf("ledger reads %d, quota reads %d", repo.traffic, repo.quotaSettings)
	}
	a.Events.Publish(realtime.Change{Kind: "metrics", NodeID: "ranked"})
	for i := range subscribers {
		if _, err := subscribers[i].readTraffic(t.Context(), a, now.Add(time.Millisecond), false); err != nil {
			t.Fatal(err)
		}
	}
	if repo.traffic != 2 || repo.quotaSettings != 2 {
		t.Fatalf("after metric update, ledger reads %d, quota reads %d", repo.traffic, repo.quotaSettings)
	}
}

func TestOverviewThrottlesQueriesAndDeliversTrailingChanges(t *testing.T) {
	var o browserOverview
	repo := &countingOverview{}
	a := &api{Dependencies: Dependencies{Nodes: repo}}
	start := time.Now()
	var frames []browserFrame
	send := func(frame browserFrame) bool { frames = append(frames, frame); return true }
	check := func(elapsed time.Duration, stats, traffic, sent int) {
		t.Helper()
		if !o.send(context.Background(), a, "viewer", send, start.Add(elapsed), false) || repo.stats != stats || repo.traffic != traffic || len(frames) != sent {
			t.Fatalf("at %v: queries %d / %d, frames %v", elapsed, repo.stats, repo.traffic, frames)
		}
	}
	s := browserOverviewSubscription{Generation: 1, TrafficGeneration: 1, Range: "week", Timezone: "UTC"}
	if !o.set(&s) {
		t.Fatal("subscribe")
	}
	check(0, 1, 1, 2)
	o.change(realtime.Change{Kind: "tasks"})
	o.change(realtime.Change{Kind: "history"}) // ordinary monitoring history
	check(4*time.Second, 1, 1, 2)
	check(5*time.Second, 2, 1, 2) // same values
	repo.nodes = 3
	for i := 0; i < 50; i++ {
		o.change(realtime.Change{Kind: "node"})
		o.change(realtime.Change{Kind: "history", DailyTraffic: true})
	}
	check(10*time.Second, 3, 1, 3)
	check(59*time.Second, 3, 1, 3)
	check(time.Minute, 3, 2, 4)
	check(2*time.Minute, 4, 2, 4) // periodic refresh for audit-only writes
	s.Range, s.TrafficGeneration = "day", 2
	o.set(&s)
	check(2*time.Minute, 4, 3, 5)
	if frames[4].Event != "overview_traffic" || frames[4].Generation != 2 {
		t.Fatal(frames[4])
	}
	o.set(nil)
	o.change(realtime.Change{Kind: "tasks"})
	check(3*time.Minute, 4, 3, 5)
}

func TestOverviewLiveProjectionSharedAcrossThirtySubscribers(t *testing.T) {
	repo := &countingOverview{}
	for i := range 500 {
		repo.liveNodes = append(repo.liveNodes, inventory.OverviewLiveNode{ID: fmt.Sprintf("node-%03d", i), State: "online"})
	}
	a := &api{Dependencies: Dependencies{Nodes: repo, Gateway: gateway.New(nil, nil)}}
	start := time.Now()
	subscribers := make([]browserOverview, 30)
	subscription := browserOverviewSubscription{Generation: 1, TrafficGeneration: 1, Range: "week", Timezone: "UTC"}
	for i := range subscribers {
		subscribers[i].set(&subscription)
	}
	for tick := range 12 {
		now := start.Add(time.Duration(tick) * overviewLiveInterval)
		for i := range subscribers {
			o := &subscribers[i]
			if tick != 0 {
				o.change(realtime.Change{Kind: "metrics", NodeID: "node-050"})
			}
			if !o.send(t.Context(), a, "viewer", func(browserFrame) bool { return true }, now, false) {
				t.Fatal("send failed")
			}
		}
	}
	// Six paginated reads per window for five full pages and the empty tail.
	if repo.stats != 1 || repo.traffic != 1 || repo.liveQueries.Load() != 12*6 {
		t.Fatalf("stats=%d traffic=%d live=%d", repo.stats, repo.traffic, repo.liveQueries.Load())
	}
}

func TestOverviewLiveCacheCoalescesConcurrentColdReads(t *testing.T) {
	repo := &countingOverview{}
	a := &api{Dependencies: Dependencies{Nodes: repo, Gateway: gateway.New(nil, nil)}}
	now := time.Now()
	var wg sync.WaitGroup
	for range 30 {
		wg.Go(func() {
			_, _, _, err := a.cachedOverviewLive(t.Context(), now, time.Time{})
			if err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if got := repo.liveQueries.Load(); got != 1 {
		t.Fatalf("got %d scans, want 1", got)
	}
}

func TestOverviewLiveCacheRebuildsAcrossNodeChanges(t *testing.T) {
	events := realtime.New()
	repo := &countingOverview{}
	var once sync.Once
	repo.onLiveRead = func() {
		once.Do(func() { events.Publish(realtime.Change{Kind: "node", NodeID: "changed-during-read"}) })
	}
	a := &api{Dependencies: Dependencies{Nodes: repo, Events: events, Gateway: gateway.New(nil, nil)}}
	now := time.Now()
	read := func(at time.Time, want int64) {
		t.Helper()
		if _, _, _, err := a.cachedOverviewLive(t.Context(), at, time.Time{}); err != nil || repo.liveQueries.Load() != want {
			t.Fatalf("got %d scans, want %d: %v", repo.liveQueries.Load(), want, err)
		}
	}
	read(now, 2)
	events.Publish(realtime.Change{Kind: "metrics", NodeID: "changed"})
	read(now.Add(time.Second), 2)
	events.Publish(realtime.Change{Kind: "nodes", NodeID: "removed"})
	read(now.Add(2*time.Second), 3)
}

func TestOverviewManualRefreshReadsLiveWithUpdatesDisabled(t *testing.T) {
	repo := &countingOverview{}
	a := &api{Dependencies: Dependencies{Nodes: repo, Gateway: gateway.New(nil, nil)}}
	start := time.Now()
	var overview browserOverview
	subscription := browserOverviewSubscription{Generation: 1, TrafficGeneration: 1, Range: "week", Timezone: "UTC"}
	overview.set(&subscription)
	send := func(browserFrame) bool { return true }
	overview.send(t.Context(), a, "viewer", send, start, true)
	subscription.TrafficGeneration++
	subscription.Range = "month"
	overview.set(&subscription)
	overview.send(t.Context(), a, "viewer", send, start.Add(time.Second), true)
	if repo.stats != 1 || repo.liveQueries.Load() != 1 || repo.traffic != 2 {
		t.Fatal("range change rebuilt the overview")
	}
	subscription.Generation++
	subscription.TrafficGeneration++
	overview.set(&subscription)
	overview.send(t.Context(), a, "viewer", send, start.Add(2*time.Second), true)
	if repo.stats != 2 || repo.liveQueries.Load() != 2 || repo.traffic != 3 {
		t.Fatal("manual refresh reused a previous live projection")
	}
}

func TestBrowserOverviewSnapshotsWithUpdatesDisabled(t *testing.T) {
	f := setup(t, "viewer")
	c := browserTestSocket(t, f)
	s := browserOverviewSubscription{Generation: 1, TrafficGeneration: 1, Range: "week", Timezone: "Asia/Shanghai"}
	browserSend(t, c, browserMessage{Type: "subscribe", Overview: &s})
	if frame := browserReceive(t, c, "overview", ""); frame.Generation != 1 {
		t.Fatal(frame)
	}
	frame := browserReceive(t, c, "overview_traffic", "")
	if data := frame.Data.(map[string]any); len(data["points"].([]any)) != 7 || data["timezone"] != s.Timezone {
		t.Fatal(data)
	}
	s.Range, s.TrafficGeneration = "month", 2
	browserSend(t, c, browserMessage{Type: "subscribe", Overview: &s})
	frame = browserReceive(t, c, "overview_traffic", "")
	if frame.Generation != 2 || len(frame.Data.(map[string]any)["points"].([]any)) != 30 {
		t.Fatal(frame)
	}
}

func TestOverviewSnapshotsRespectActorAndAccessGeneration(t *testing.T) {
	repo := &countingOverview{}
	a := &api{Dependencies: Dependencies{Nodes: repo, Events: realtime.New()}}
	start := time.Now()
	read := func(actor string, generation uint64, want int) {
		t.Helper()
		var o browserOverview
		o.set(&browserOverviewSubscription{Generation: 1, TrafficGeneration: 1, Range: "day", Timezone: "UTC"})
		o.accessVersion = generation
		if !o.send(t.Context(), a, actor, func(browserFrame) bool { return true }, start, false) || repo.stats != want {
			t.Fatalf("%s generation %d: %d reads, want %d", actor, generation, repo.stats, want)
		}
	}
	read("viewer", 1, 1)
	read("viewer", 1, 1)
	read("operator", 1, 2)
	// Revocation already fenced by the store, before notification delivery.
	read("viewer", 2, 3)
	a.Events.Publish(realtime.Change{Kind: "engines"})
	read("viewer", 2, 4)
}
