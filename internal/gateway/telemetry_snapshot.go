package gateway

import (
	"context"
	"time"

	"github.com/vioira/viorka/internal/monitoring"
	"github.com/vioira/viorka/internal/realtime"
	v1 "github.com/vioira/viorka/protocol/v1"
)

type telemetryStatus struct {
	mode    string
	expires time.Time
}

func (g *Gateway) publishTelemetryStatus(node string, t *telemetrySession) {
	if !t.applied {
		return
	}
	status := telemetryStatus{mode: t.demand.mode}
	if status.mode == "" {
		status.mode = "http"
	}
	if t.demand.enabled {
		status.expires = t.demand.sentAt.Add(90 * time.Second)
	}
	g.mu.Lock()
	old, exists := g.telemetryStatus[node]
	g.telemetryStatus[node] = status
	g.mu.Unlock()
	if (!exists || old != status) && g.events != nil {
		g.events.Publish(realtime.Change{Kind: "metrics", NodeID: node})
	}
}

// ReadMetrics projects telemetry v3. Cache failures propagate to REST/SSE.
func (g *Gateway) ReadMetrics(node string, cursor monitoring.Cursor, summary bool) (monitoring.LiveSnapshot, error) {
	now := time.Now()
	var daily *v1.TelemetryDailyTraffic
	if g.telemetry != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		rows, err := g.telemetry.CurrentDailyTraffic(ctx, []string{node}, now)
		if err != nil {
			return monitoring.LiveSnapshot{}, err
		}
		daily = rows[node]
	}
	return g.readMetrics(node, cursor, summary, now, daily)
}

// ReadMetricSummaries reads one database snapshot of today's intervals and projects only
// the requested live cache entries. List projections never require a replay cursor.
func (g *Gateway) ReadMetricSummaries(ctx context.Context, nodes []string) (map[string]monitoring.LiveSnapshot, error) {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	now := time.Now()
	var daily map[string]*v1.TelemetryDailyTraffic
	if g.telemetry != nil {
		var err error
		daily, err = g.telemetry.CurrentDailyTraffic(ctx, nodes, now)
		if err != nil {
			return nil, err
		}
	}
	values := make(map[string]monitoring.LiveSnapshot, len(nodes))
	for _, id := range nodes {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		value, err := g.readMetrics(id, monitoring.Cursor{}, true, now, daily[id])
		if err != nil {
			return nil, err
		}
		values[id] = value
	}
	return values, nil
}

// ReadOverviewMetrics only uses current in-memory telemetry. The overview
// already reads persisted daily traffic through its own aggregate query.
func (g *Gateway) ReadOverviewMetrics(ctx context.Context, nodes []string, now time.Time) (map[string]monitoring.OverviewMetric, error) {
	if g.telemetry == nil {
		return nil, nil
	}
	values := make(map[string]monitoring.OverviewMetric, len(nodes))
	for _, id := range nodes {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		g.mu.Lock()
		realtime := g.telemetryStatus[id].mode == "realtime"
		g.mu.Unlock()
		values[id] = g.telemetry.OverviewMetric(id, now, realtime)
	}
	return values, nil
}

func (g *Gateway) readMetrics(node string, cursor monitoring.Cursor, summary bool, now time.Time, daily *v1.TelemetryDailyTraffic) (monitoring.LiveSnapshot, error) {
	out := monitoring.LiveSnapshot{Snapshot: monitoring.Snapshot{Stale: true, History: []monitoring.Point{}}, Reset: true, Points: []monitoring.LivePoint{}}
	if g.telemetry == nil {
		return out, nil
	}
	g.mu.Lock()
	status, negotiated := g.telemetryStatus[node]
	g.mu.Unlock()
	mode := status.mode
	if mode == "" {
		mode = "http"
	}
	// Preserve the deployed v3 cursor namespace across this retirement.
	const telemetryGenerationBit = uint64(1) << 63
	liveCursor := cursor
	if liveCursor.Generation&telemetryGenerationBit == 0 {
		liveCursor = monitoring.Cursor{}
	} else {
		liveCursor.Generation &^= telemetryGenerationBit
	}
	live, err := g.telemetry.LiveWithDaily(node, now, liveCursor, mode == "realtime", summary, daily)
	if err != nil {
		return monitoring.LiveSnapshot{}, err
	}
	if live.RunID == "" && !negotiated && live.Settings == nil && live.DailyTraffic == nil {
		return out, nil
	}
	scope := g.demands.State(node)
	control := &monitoring.TelemetryControlStatus{Mode: mode, References: scope.References}
	if status.expires.After(now) {
		control.LeaseRemainingSeconds = uint64(status.expires.Sub(now).Seconds())
	}
	out = monitoring.LiveSnapshot{
		Snapshot: monitoring.Snapshot{Telemetry: &live, TelemetryControl: control, ReceivedAt: live.MetricsReceivedAt, Stale: live.FastStale, History: []monitoring.Point{}},
		Sequence: live.Sequence, Generation: live.Generation | telemetryGenerationBit, Reset: live.Reset, Points: []monitoring.LivePoint{},
	}
	return out, nil
}
