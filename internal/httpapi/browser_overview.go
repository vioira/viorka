package httpapi

import (
	"context"
	"reflect"
	"slices"
	"sync/atomic"
	"time"

	"github.com/vioira/viorka/internal/inventory"
	"github.com/vioira/viorka/internal/realtime"
)

type browserOverviewSubscription struct {
	Generation        uint64 `json:"generation"`
	TrafficGeneration uint64 `json:"traffic_generation"`
	Range             string `json:"range"`
	Timezone          string `json:"timezone"`
}

// next limits queries, while expires covers time-dependent results without a write.
type overviewFeed struct {
	dirty         bool
	next, expires time.Time
	previous      any
}

func (f overviewFeed) due(now time.Time) bool {
	return !now.Before(f.next) && (f.dirty || (!f.expires.IsZero() && !now.Before(f.expires)))
}

type browserOverview struct {
	sub                   browserOverviewSubscription
	loc                   *time.Location
	stats, live           overviewFeed
	trafficStats, traffic overviewFeed
	statsBase             *inventory.Overview
	trafficBase           *inventory.OverviewTraffic
	refreshLive           bool
}

func (o *browserOverview) reset() {
	*o = browserOverview{sub: o.sub, loc: o.loc}
	o.refresh()
}

func (o *browserOverview) refresh() {
	o.stats.dirty, o.live.dirty = true, true
	o.trafficStats.dirty, o.traffic.dirty = true, true
}

func (o *browserOverview) set(s *browserOverviewSubscription) bool {
	if s == nil {
		*o = browserOverview{}
		return true
	}
	if s.Generation == 0 || s.TrafficGeneration == 0 || overviewDays[s.Range] == 0 || s.Timezone == "" || s.Timezone == "Local" || len(s.Timezone) > 255 {
		return false
	}
	if *s == o.sub {
		return true
	}
	loc, err := time.LoadLocation(s.Timezone)
	if err != nil {
		return false
	}
	if s.Generation != o.sub.Generation {
		o.refreshLive = o.sub.Generation != 0
		o.stats, o.live = overviewFeed{dirty: true}, overviewFeed{dirty: true}
		o.statsBase = nil
	}
	if s.TrafficGeneration != o.sub.TrafficGeneration || s.Range != o.sub.Range || s.Timezone != o.sub.Timezone {
		o.trafficStats, o.traffic = overviewFeed{dirty: true}, overviewFeed{dirty: true}
		o.trafficBase = nil
	}
	o.sub, o.loc = *s, loc
	return true
}

func (o *browserOverview) change(c realtime.Change) {
	switch c.Kind {
	case "nodes", "node":
		o.refresh()
	case "metrics", "telemetry_settings", "telemetry_settings_result":
		o.live.dirty = true
		if rankedOverviewNode(o.trafficBase, c.NodeID) {
			o.traffic.dirty = true
		}
	case "tasks", "engines", "certificate.updated", "certificate.scan.completed", "certificate.alerts.updated", "notifications", "settings", "subscription.access", "agent.releases":
		o.stats.dirty = true
	case "history":
		if c.DailyTraffic {
			o.trafficStats.dirty = true
		}
	}
}

func (o *browserOverview) due(now time.Time) bool {
	return o.loc != nil && (o.stats.due(now) || o.statsBase != nil && o.live.due(now) ||
		o.trafficStats.due(now) || o.trafficBase != nil && o.traffic.due(now))
}

func rankedOverviewNode(base *inventory.OverviewTraffic, node string) bool {
	return base == nil || node == "" || slices.ContainsFunc(base.TopNodes, func(ranked inventory.OverviewTrafficNode) bool {
		return ranked.NodeID == node
	})
}

type browserOverviewSignals struct {
	wanted, live, traffic, daily, access atomic.Bool
	ranking                              atomic.Pointer[inventory.OverviewTraffic]
}

// Telemetry updates only invalidate overview projections. Keeping them out of
// the Hub's per-subscriber queue avoids unnecessary auth reads and overflow.
func (s *browserOverviewSignals) markMetrics(node string) {
	if s.wanted.Load() {
		s.live.Store(true)
		if rankedOverviewNode(s.ranking.Load(), node) {
			s.traffic.Store(true)
		}
	}
}

func (f *overviewFeed) publish(send func(browserFrame) bool, event string, generation uint64, data, comparable any, err error) bool {
	frame := browserFrame{Type: "event", Event: event, Generation: generation, Data: data}
	if err != nil {
		frame.Event += "_error"
		frame.Status = 503
		frame.Data = ErrorResponse{Code: "overview_unavailable", Message: "总览数据读取失败，请刷新重试"}
		f.previous = nil
	} else {
		if reflect.DeepEqual(f.previous, comparable) {
			return true
		}
		f.previous = comparable
	}
	return send(frame)
}

func (o *browserOverview) send(ctx context.Context, a *api, actor string, send func(browserFrame) bool, now time.Time, initialOnly bool) bool {
	if o.loc == nil {
		return true
	}
	readStats := o.stats.due(now) && (!initialOnly || o.stats.next.IsZero())
	readLive := o.statsBase != nil && o.live.due(now) && !initialOnly
	if readStats || readLive {
		query, cancel := context.WithTimeout(ctx, 5*time.Second)
		data, err := o.readStats(query, a, actor, now, readStats)
		cancel()
		value := data
		value.NextChange = time.Time{}
		value.Tasks.Since, value.Tasks.Until = "", ""
		if !o.stats.publish(send, "overview", o.sub.Generation, data, value, err) {
			return false
		}
	}
	readTrafficStats := o.trafficStats.due(now) && (!initialOnly || o.trafficStats.next.IsZero())
	readTrafficLive := o.trafficBase != nil && o.traffic.due(now) && !initialOnly
	if readTrafficStats || readTrafficLive {
		query, cancel := context.WithTimeout(ctx, 5*time.Second)
		data, err := o.readTraffic(query, a, now, readTrafficStats)
		cancel()
		value := data
		value.NextChange, value.End = time.Time{}, ""
		return o.traffic.publish(send, "overview_traffic", o.sub.TrafficGeneration, data, value, err)
	}
	return true
}

func (o *browserOverview) readStats(ctx context.Context, a *api, actor string, now time.Time, reload bool) (inventory.Overview, error) {
	if reload {
		data, err := a.readOverviewStats(ctx, actor)
		o.stats.dirty, o.stats.next, o.stats.expires = false, now.Add(overviewLiveInterval), now.Add(time.Minute)
		// Some audit-only writes do not emit overview invalidations.
		if next := data.NextChange; !next.IsZero() && next.Before(o.stats.expires) {
			o.stats.expires = next
		}
		if err != nil {
			o.statsBase = nil
			return data, err
		}
		o.statsBase = &data
	}
	data := *o.statsBase
	if a.Gateway == nil {
		o.live = overviewFeed{}
		return data, nil
	}
	var after time.Time
	if o.refreshLive {
		after = now.Add(-time.Nanosecond)
	}
	live, at, until, err := a.cachedOverviewLive(ctx, now, after)
	o.live.dirty, o.live.next, o.live.expires = false, now.Add(overviewLiveInterval), live.NextChange
	if err != nil {
		o.live.expires = o.live.next
		return data, err
	}
	// A just-arrived sample may not yet be represented in a shared cache hit.
	// Read once after the cache window to deliver the trailing update.
	if at.Before(now) && (o.live.expires.IsZero() || until.Before(o.live.expires)) {
		o.live.expires = until
	}
	o.refreshLive = false
	combineOverviewLive(&data, live, now)
	return data, nil
}

func (o *browserOverview) readTraffic(ctx context.Context, a *api, now time.Time, reload bool) (inventory.OverviewTraffic, error) {
	if reload {
		data, err := a.readOverviewTrafficStats(ctx, overviewDays[o.sub.Range], o.loc, now)
		o.trafficStats.dirty, o.trafficStats.next, o.trafficStats.expires = false, now.Add(time.Minute), data.NextChange
		if err != nil {
			o.trafficBase = nil
			o.trafficStats.expires = o.trafficStats.next
			return data, err
		}
		o.trafficBase = &data
	}
	data := *o.trafficBase
	data.TopNodes = slices.Clone(data.TopNodes)
	err := a.enrichOverviewTraffic(ctx, &data, now)
	o.traffic.dirty, o.traffic.next, o.traffic.expires = false, now.Add(time.Minute), data.NextChange
	if err != nil {
		o.traffic.expires = o.traffic.next
	}
	return data, err
}
