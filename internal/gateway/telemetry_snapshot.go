package gateway

import (
	"context"
	"time"

	"github.com/vioira/viorka/internal/monitoring"
	"github.com/vioira/viorka/internal/realtime"
	v1 "github.com/vioira/viorka/protocol/v1"
)

type telemetryStatus struct {
	clockSkewSeconds int64
	probeStatus      *v1.TelemetryProbeStatus
	paused           bool
	pendingRevision  uint64
	mode             string
	expires          time.Time
}

func (g *Gateway) publishTelemetryStatus(node string, t *telemetrySession) {
	if !t.applied {
		return
	}
	status := telemetryStatus{probeStatus: t.probeStatus, mode: t.demand.mode, paused: t.reportingPaused}
	if t.clockSkewSeconds != 0 && time.Now().Before(t.clockSkewUntil) {
		status.clockSkewSeconds = t.clockSkewSeconds
	}
	if t.demand.pending != "" {
		status.pendingRevision = t.demand.revision
	}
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

type metricProjection uint8

const (
	metricDetail metricProjection = iota
	metricSummary
	metricStatus
)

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
	projection := metricDetail
	if summary {
		projection = metricSummary
	}
	return g.readMetrics(node, cursor, projection, now, daily)
}

// ReadMetricSummaries reads one database snapshot of today's intervals and projects only
// the requested live cache entries. List projections never require a replay cursor.
func (g *Gateway) ReadMetricSummaries(ctx context.Context, nodes []string) (map[string]monitoring.LiveSnapshot, error) {
	return g.readMetricBatch(ctx, nodes, metricSummary)
}

// ReadStatusMetrics reads the status feed's current daily traffic in one query
// and projects snapshots with only the speed samples used by public cards.
func (g *Gateway) ReadStatusMetrics(ctx context.Context, nodes []string) (map[string]monitoring.LiveSnapshot, error) {
	return g.readMetricBatch(ctx, nodes, metricStatus)
}

// ReadTrendSamples supplies the cursor and live samples for public charts.
// The shared status feed already publishes the persisted daily interval.
func (g *Gateway) ReadTrendSamples(node string, cursor monitoring.Cursor) (monitoring.LiveSnapshot, error) {
	return g.readMetrics(node, cursor, metricDetail, time.Now(), nil)
}

func (g *Gateway) readMetricBatch(ctx context.Context, nodes []string, projection metricProjection) (map[string]monitoring.LiveSnapshot, error) {
	if len(nodes) == 0 {
		return nil, nil
	}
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
		value, err := g.readMetrics(id, monitoring.Cursor{}, projection, now, daily[id])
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

func (g *Gateway) readMetrics(node string, cursor monitoring.Cursor, projection metricProjection, now time.Time, daily *v1.TelemetryDailyTraffic) (monitoring.LiveSnapshot, error) {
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
	var live monitoring.TelemetryLiveSnapshot
	var err error
	if projection == metricStatus {
		live, err = g.telemetry.LiveStatusWithDaily(node, now, mode == "realtime", daily)
	} else {
		live, err = g.telemetry.LiveWithDaily(node, now, liveCursor, mode == "realtime", projection == metricSummary, daily)
	}
	if err != nil {
		return monitoring.LiveSnapshot{}, err
	}
	if live.RunID == "" && !negotiated && live.Settings == nil && live.DailyTraffic == nil {
		return out, nil
	}
	scope := g.demands.State(node)
	control := &monitoring.TelemetryControlStatus{Mode: mode, ReportingPaused: status.paused, PendingRevision: status.pendingRevision, References: scope.References}
	control.ClockSkewSeconds = status.clockSkewSeconds
	if projection == metricDetail && status.probeStatus != nil {
		report := *status.probeStatus
		control.ProbeStatus = &report
	}
	if status.expires.After(now) {
		control.LeaseRemainingSeconds = uint64(status.expires.Sub(now).Seconds())
	}
	out = monitoring.LiveSnapshot{
		Snapshot: monitoring.Snapshot{Telemetry: &live, TelemetryControl: control, ReceivedAt: live.MetricsReceivedAt, Stale: live.FastStale, History: []monitoring.Point{}},
		Sequence: live.Sequence, Generation: live.Generation | telemetryGenerationBit, Reset: live.Reset, Points: []monitoring.LivePoint{},
	}
	return out, nil
}
