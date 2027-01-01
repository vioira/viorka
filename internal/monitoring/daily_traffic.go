package monitoring

import (
	"context"
	"errors"
	"log/slog"
	"time"

	v1 "github.com/vioira/viorka/protocol/v1"
)

var ErrDailyTrafficRange = errors.New("too many daily traffic intervals")
var ErrDailyTrafficConflict = errors.New("daily traffic revision conflict")

// DailyTrafficConflictError identifies a failed invariant without record values.
type DailyTrafficConflictError struct{ Reason string }

func (e *DailyTrafficConflictError) Error() string { return "daily traffic conflict: " + e.Reason }
func (e *DailyTrafficConflictError) Unwrap() error { return ErrDailyTrafficConflict }

type DailyTrafficRepository interface {
	CurrentDailyTraffic(context.Context, []string, time.Time) (map[string]*v1.TelemetryDailyTraffic, error)
	SaveDailyTraffic(context.Context, string, []*v1.TelemetryDailyTraffic) ([]*v1.TelemetryDailyTrafficAck, error)
	ReconcileDailyTraffic(context.Context, string, []*v1.TelemetryDailyTraffic) ([]*v1.TelemetryDailyTrafficAck, error)
	DailyTraffic(context.Context, string, time.Time, time.Time) ([]*v1.TelemetryDailyTraffic, error)
	DailyTrafficByDate(context.Context, string, time.Time, time.Time, *time.Location) ([]*v1.TelemetryDailyTraffic, error)
}

// Called with the node admission lock and only after the daily transaction commits.
func logDailyResults(ctx context.Context, node string, results []*v1.TelemetryDailyTrafficAck) bool {
	logged := false
	for _, r := range results {
		if r.Conflict != "" {
			slog.WarnContext(ctx, "Daily traffic record rejected", "node_id", node, "day_start", r.DayStart, "revision", r.Revision, "reason", r.Conflict)
			logged = true
		} else if c := r.Correction; c != nil {
			slog.InfoContext(ctx, "Daily traffic counters reconciled", "node_id", node, "day_start", r.DayStart, "reported_revision", r.Revision, "stored_revision", c.Revision, "rx_bytes", c.RXBytes, "tx_bytes", c.TXBytes)
			logged = true
		}
	}
	return logged
}
