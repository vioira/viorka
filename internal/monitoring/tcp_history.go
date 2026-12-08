package monitoring

import (
	"context"
	"errors"
	"time"

	v1 "github.com/vioira/viorka/protocol/v1"
)

// TCPHistoryPoint is a window snapshot, never an aggregate of overlapping windows.
type TCPHistoryPoint struct {
	recorderVersion uint64                     // Set only for points pending persistence.
	BucketStart     int64                      `json:"bucket_start"`
	FirstSample     time.Time                  `json:"-"`
	Extrema         map[string]TCPProbeExtrema `json:"extrema,omitempty"`
	v1.TelemetryTCPProbeBatch
}

// Extrema describe the observed windows, without summing overlapping probes.
type TCPProbeExtrema struct {
	MinPing *float64 `json:"min_ping,omitempty"`
	MaxPing *float64 `json:"max_ping,omitempty"`
	MaxLoss uint64   `json:"max_loss"`
}

func (p *TCPHistoryPoint) AddMinute(batch v1.TelemetryTCPProbeBatch) {
	if p.FirstSample.IsZero() || batch.SampledAt.Before(p.FirstSample) {
		p.FirstSample = batch.SampledAt
	}
	if p.SampledAt.IsZero() || batch.SampledAt.After(p.SampledAt) {
		p.TelemetryTCPProbeBatch = batch
	}
	if p.Extrema == nil {
		p.Extrema = make(map[string]TCPProbeExtrema)
	}
	for _, target := range batch.Targets {
		ext := p.Extrema[target.Target]
		if target.Ping >= 0 {
			if ext.MinPing == nil || target.Ping < *ext.MinPing {
				ext.MinPing = &target.Ping
			}
			if ext.MaxPing == nil || target.Ping > *ext.MaxPing {
				ext.MaxPing = &target.Ping
			}
		}
		ext.MaxLoss = max(ext.MaxLoss, target.Loss)
		p.Extrema[target.Target] = ext
	}
}

type TCPHistory struct {
	Start         time.Time         `json:"start"`
	End           time.Time         `json:"end"`
	PeriodSeconds int               `json:"period_seconds"`
	Points        []TCPHistoryPoint `json:"points"`
}
type TCPHistoryRepository interface {
	TCPProbeHistories(context.Context, map[string][]string, time.Time, time.Time, time.Time, int) (map[string]TCPHistory, error)
	TCPProbeHistory(context.Context, string, []string, time.Time, time.Time, time.Time, int) (TCPHistory, error)
}

var ErrTCPHistoryRange = errors.New("invalid TCP history range")

func ValidateTCPHistoryRange(start, end, now time.Time, period int) error {
	switch period {
	case 60, 300, 900, 3600:
	default:
		return ErrTCPHistoryRange
	}
	if start.Unix() < 0 || !end.After(start) || end.Sub(start) > 168*time.Hour || start.Before(now.Add(-168*time.Hour)) || end.After(now.Add(time.Minute)) {
		return ErrTCPHistoryRange
	}
	// Include partial first/last display buckets in the response budget.
	if (end.Add(-time.Nanosecond).Unix()/int64(period))-(start.Unix()/int64(period))+1 > 240 {
		return ErrTCPHistoryRange
	}
	return nil
}

func addTCPHistory(n *NodeHistory, batch *v1.TelemetryTCPProbeBatch, version uint64) {
	point := TCPHistoryPoint{recorderVersion: version, BucketStart: batch.SampledAt.UTC().Truncate(time.Minute).Unix(), TelemetryTCPProbeBatch: *batch}
	point.Targets = make([]*v1.TelemetryTCPProbe, len(batch.Targets))
	for i, probe := range batch.Targets {
		copy := *probe
		point.Targets[i] = &copy
	}
	for i, old := range n.TCPProbes {
		if old.BucketStart == point.BucketStart {
			if point.SampledAt.After(old.SampledAt) {
				n.TCPProbes[i] = point
			}
			return
		}
	}
	n.TCPProbes = append(n.TCPProbes, point)
}
