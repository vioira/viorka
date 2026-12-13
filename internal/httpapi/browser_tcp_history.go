package httpapi

import (
	"context"
	"errors"
	"maps"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/vioira/viorka/internal/auth"
	"github.com/vioira/viorka/internal/monitoring"
	"github.com/vioira/viorka/internal/realtime"
)

type browserTCPHistorySubscription struct {
	Node       string `json:"node"`
	Range      string `json:"range"`
	Generation uint64 `json:"generation"`
}
type tcpHistoryKey = int64
type browserTCPHistoryFrame struct {
	monitoring.TCPHistory
	Node    string   `json:"node_id"`
	Range   string   `json:"range"`
	Reset   bool     `json:"reset"`
	Targets []string `json:"targets"`
}

type probeHistoryKey struct {
	node, targets string
	period        int
	duration      time.Duration
	end           time.Time
}

// Only the immutable baseline is shared. A subscription keeps its own
// generation, pending changes and delta state. Fixed ranges (including bucket
// repairs) must never alias rolling windows of the same duration.
func (a *api) sharedTCPHistory(ctx context.Context, node string, targets []string, start, end, now time.Time, period int, rolling bool) (monitoring.TCPHistory, error) {
	if a.Events == nil {
		return a.TCPHistory.TCPProbeHistory(ctx, node, targets, start, end, now, period)
	}
	// Validated IP and DNS targets cannot contain NUL.
	key := probeHistoryKey{node: node, targets: strings.Join(targets, "\x00"), period: period, duration: end.Sub(start)}
	if !rolling {
		key.end = end.UTC()
	}
	return a.probeHistories.read(ctx, key, a.Events.TCPHistoryVersion(node), now, func() (monitoring.TCPHistory, time.Time, error) {
		data, err := a.TCPHistory.TCPProbeHistory(ctx, node, targets, start, end, now, period)
		var expiry time.Time
		if rolling && len(data.Points) > 0 {
			// A coarse bucket's extrema can change before its latest point expires.
			first := data.Points[0]
			expiry = first.FirstSample.Add(key.duration)
			if first.FirstSample.IsZero() {
				expiry = first.SampledAt.Add(key.duration)
			}
		}
		return data, expiry, err
	})
}

// A single selected history shares the layout's socket. Only committed changes
// enter pending. New minutes merge in memory; changed or expired observations
// in a coarse bucket can require a bounded read to recompute its extrema.
type browserTCPHistory struct {
	a                    *api
	subscription         browserTCPHistorySubscription
	duration             time.Duration
	period               int
	reset, dirty, failed bool
	configured           []string
	points               map[tcpHistoryKey]monitoring.TCPHistoryPoint
	previous             map[tcpHistoryKey]monitoring.TCPHistoryPoint
	pending              map[tcpHistoryKey]monitoring.TCPHistoryPoint
	next                 time.Time
}

func (h *browserTCPHistory) set(s *browserTCPHistorySubscription) bool {
	if s == nil {
		*h = browserTCPHistory{a: h.a}
		return true
	}
	if !browserID.MatchString(s.Node) || s.Generation == 0 {
		return false
	}
	duration, period, ok := tcpHistoryWindow(s.Range)
	if !ok {
		return false
	}
	if *s == h.subscription {
		return true
	}
	*h = browserTCPHistory{a: h.a, subscription: *s, duration: duration, period: period, reset: true, dirty: true, pending: map[tcpHistoryKey]monitoring.TCPHistoryPoint{}}
	return true
}
func (h *browserTCPHistory) change(c realtime.Change) {
	if h.failed || h.subscription.Node == "" || c.NodeID != h.subscription.Node || c.TCPProbe == nil {
		return
	}
	p := monitoring.TCPHistoryPoint{BucketStart: c.TCPProbe.SampledAt.Truncate(time.Minute).Unix(), TelemetryTCPProbeBatch: *c.TCPProbe}
	key := p.BucketStart
	if old, ok := h.pending[key]; !ok || p.SampledAt.After(old.SampledAt) {
		h.pending[key] = p
	}
	if len(h.pending) > 256 {
		clear(h.pending)
		h.reset = true
	}
	h.dirty = true
}
func (h *browserTCPHistory) due(now time.Time) bool {
	if h.failed || h.subscription.Node == "" || now.Before(h.next) {
		return false
	}
	if h.reset || h.dirty {
		return true
	}
	for _, p := range h.pending {
		if p.SampledAt.Before(now) {
			return true
		}
	}
	for _, p := range h.points {
		if p.SampledAt.Before(now.Add(-h.duration)) || (!p.FirstSample.IsZero() && p.FirstSample.Before(now.Add(-h.duration))) {
			return true
		}
	}
	return false
}
func (h *browserTCPHistory) send(ctx context.Context, send func(browserFrame) bool, now time.Time) bool {
	now = now.UTC().Truncate(time.Millisecond)
	queryCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	fail := func(code string, status int, message string) bool {
		h.reset = false
		h.dirty = false
		h.failed = true
		clear(h.pending)
		h.next = now.Add(5 * time.Second)
		return send(browserFrame{Type: "event", Event: "tcp_history_error", Generation: h.subscription.Generation, Status: status, Data: ErrorResponse{Code: code, Message: message}})
	}
	configured, err := h.a.currentTCPProbeTargets(queryCtx, h.subscription.Node)
	if err != nil {
		if errors.Is(err, auth.ErrNotFound) {
			return fail("not_found", 404, "节点不存在")
		}
		return fail("history_unavailable", 503, "TCP 历史读取失败，请刷新重试")
	}
	if !slices.Equal(configured, h.configured) {
		h.reset = true
	}
	h.configured = configured
	start := now.Add(-h.duration)
	targets := map[string]bool{}
	for _, p := range h.points {
		for _, probe := range p.Targets {
			targets[probe.Target] = true
		}
	}

	// Replacements of an older minute can lower or remove a previous peak.
	// Re-read just that interval; newly appended minutes merge in memory.
	repair := map[int64]bool{}
	for key, p := range h.points {
		if !p.FirstSample.IsZero() && p.FirstSample.Before(start) && !p.SampledAt.Before(start) {
			repair[key] = true
		}
	}
	for minute, p := range h.pending {
		if p.SampledAt.Before(start) || !p.SampledAt.Before(now) {
			continue
		}
		bucket := minute / int64(h.period) * int64(h.period)
		if old, ok := h.points[bucket]; ok && h.period > 60 && minute <= old.SampledAt.Truncate(time.Minute).Unix() && !p.SampledAt.Equal(old.SampledAt) {
			repair[bucket] = true
		}
		filtered := currentTCPProbes(&p.TelemetryTCPProbeBatch, configured)
		if filtered == nil {
			// An ineligible replacement of the selected minute can reveal an
			// earlier matching minute in the same display bucket.
			bucket := minute / int64(h.period) * int64(h.period)
			if old, ok := h.points[bucket]; ok && old.SampledAt.Truncate(time.Minute).Unix() == minute && p.SampledAt.After(old.SampledAt) {
				h.reset = true
			}
			delete(h.pending, minute)
			continue
		}
		p.TelemetryTCPProbeBatch = *filtered
		h.pending[minute] = p
		for _, probe := range p.Targets {
			if !targets[probe.Target] {
				h.reset = true
			}
		}
	}

	if len(repair) > 8 {
		h.reset = true
	}
	if h.reset {
		if h.a.TCPHistory == nil {
			return fail("history_unavailable", 503, "TCP 历史存储不可用，请稍后重试")
		}
		data, err := h.a.sharedTCPHistory(queryCtx, h.subscription.Node, configured, start, now, now, h.period, true)
		if err != nil {
			return fail("history_unavailable", 503, "TCP 历史读取失败，请刷新重试")
		}
		// Keep the actual read boundary so later pending minutes are not lost.
		start, now = data.Start, data.End
		h.points = map[tcpHistoryKey]monitoring.TCPHistoryPoint{}
		for _, p := range data.Points {
			h.points[p.BucketStart] = p
		}
	} else {
		for _, p := range h.pending {
			if p.SampledAt.Before(start) || !p.SampledAt.Before(now) {
				continue
			}
			p.BucketStart = p.SampledAt.Unix() / int64(h.period) * int64(h.period)
			key := p.BucketStart
			if repair[key] {
				continue
			}
			point := h.points[key]
			if h.period == 60 || point.SampledAt.IsZero() {
				point = monitoring.TCPHistoryPoint{BucketStart: key}
			} else {
				point.Extrema = maps.Clone(point.Extrema)
			}
			point.AddMinute(p.TelemetryTCPProbeBatch)
			h.points[key] = point
		}
		for key := range repair {
			from := time.Unix(key, 0).UTC()
			until := from.Add(time.Duration(h.period) * time.Second)
			if start.After(from) {
				from = start
			}
			if now.Before(until) {
				until = now
			}
			data, err := h.a.sharedTCPHistory(queryCtx, h.subscription.Node, configured, from, until, now, h.period, false)
			if err != nil {
				return fail("history_unavailable", 503, "TCP 历史读取失败，请刷新重试")
			}
			delete(h.points, key)
			for _, p := range data.Points {
				h.points[key] = p
			}
			// Clients must also replace a point with an unchanged latest timestamp.
			h.reset = true
		}
	}
	for key, p := range h.pending {
		if p.SampledAt.Before(now) {
			delete(h.pending, key)
		}
	}
	for key, p := range h.points {
		if p.SampledAt.Before(start) {
			delete(h.points, key)
		}
	}
	frame := browserTCPHistoryFrame{TCPHistory: monitoring.TCPHistory{Start: start.UTC(), End: now.UTC(), PeriodSeconds: h.period, Points: []monitoring.TCPHistoryPoint{}}, Node: h.subscription.Node, Range: h.subscription.Range, Reset: h.reset, Targets: []string{}}
	targets = map[string]bool{}
	for key, p := range h.points {
		for _, probe := range p.Targets {
			targets[probe.Target] = true
		}
		old, ok := h.previous[key]
		if h.reset || !ok || p.SampledAt.After(old.SampledAt) {
			frame.Points = append(frame.Points, p)
		}
	}
	for _, target := range configured {
		if targets[target] {
			frame.Targets = append(frame.Targets, target)
		}
	}
	sort.Slice(frame.Points, func(i, j int) bool { return frame.Points[i].BucketStart < frame.Points[j].BucketStart })
	changed := h.reset || len(frame.Points) > 0 || len(h.points) != len(h.previous)
	if changed && !send(browserFrame{Type: "event", Event: "tcp_history", Generation: h.subscription.Generation, Data: frame}) {
		return false
	}
	h.previous = make(map[tcpHistoryKey]monitoring.TCPHistoryPoint, len(h.points))
	for key, p := range h.points {
		h.previous[key] = p
	}
	h.reset = false
	h.dirty = false
	h.next = now.Add(time.Second)
	return true
}
