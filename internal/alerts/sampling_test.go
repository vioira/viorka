package alerts

import (
	"testing"
	"time"

	v1 "github.com/vioira/viorka/protocol/v1"
)

func TestSamplingAdviceMatchesInclusiveDiskWindow(t *testing.T) {
	for _, tc := range []struct {
		interval                      uint64
		jitter                        time.Duration
		minutes, decisions, suggested int
	}{
		{60, 0, 1, 9, 2},
		{60, 10 * time.Millisecond, 1, 0, 2},
		{60, 10 * time.Millisecond, 2, 8, 0},
		{180, 0, 1, 0, 4},
		{180, 0, 2, 0, 4},
		{180, 0, 3, 9, 4},
		{180, 10 * time.Millisecond, 4, 8, 0},
	} {
		c := v1.DefaultTelemetrySettings()
		c.HttpReportSeconds = tc.interval
		r := Rule{ID: "disk", Metric: "disk", WindowMinutes: tc.minutes, Enabled: true, Mode: "all", Threshold: 85}
		risk, warn := r.SamplingRisk("n", "node", c)
		if warn != (tc.suggested != 0) || risk.SuggestedMinutes != tc.suggested {
			t.Errorf("%+v: unexpected advice %+v", tc, risk)
		}
		var w Windows
		count := 0
		for i := range 10 {
			at := time.Unix(1800000000, 0).Add(time.Duration(i) * (time.Duration(tc.interval)*time.Second + tc.jitter))
			full := &v1.TelemetryFull{Sequence: uint64(i + 1), SampledAt: at, DiskUsed: new(uint64(90)), DiskAvailable: new(uint64(10))}
			b := v1.TelemetryBatch{RunID: "run", NodeID: "n", Full: []*v1.TelemetryFull{full}}
			count += len(w.Evaluate([]Rule{r}, b, c, true, [3]uint64{}, at))
		}
		if count != tc.decisions {
			t.Errorf("%+v: got %d decisions", tc, count)
		}
	}
}

func TestSamplingByMetric(t *testing.T) {
	c := v1.DefaultTelemetrySettings()
	c.HttpReportSeconds = 30
	c.CollectionSeconds = 60
	for _, metric := range []string{"cpu", "memory", "upload", "download"} {
		if samplingSeconds(metric, c) != 60 {
			t.Error(metric)
		}
	}
	for _, metric := range []string{"probe_latency", "probe_loss"} {
		for _, tc := range []struct{ report, minutes, gap, suggested int }{
			{30, 1, 0, 0}, {40, 1, 0, 0}, {45, 1, 60, 2}, {60, 1, 60, 2},
			{119, 2, 120, 3}, {120, 3, 0, 0}, {180, 2, 180, 4},
		} {
			c.HttpReportSeconds = uint64(tc.report)
			r := Rule{Metric: metric, WindowMinutes: tc.minutes}
			if risk, ok := r.SamplingRisk("n", "node", c); ok != (tc.gap != 0) || risk.SnapshotGapSeconds != tc.gap || risk.SuggestedMinutes != tc.suggested {
				t.Error(metric, tc, risk)
			}
		}
	}
	c.HttpReportSeconds = 125
	for _, metric := range []string{"disk", "probe_latency", "probe_loss"} {
		r := Rule{Metric: metric, WindowMinutes: 2}
		if risk, ok := r.SamplingRisk("n", "node", c); !ok || risk.IntervalSeconds != 125 || risk.SuggestedMinutes != 3 {
			t.Error(metric, risk)
		}
	}
	for _, metric := range []string{"offline", "monthly"} {
		if _, ok := (Rule{Metric: metric}).SamplingRisk("n", "node", c); ok {
			t.Error(metric)
		}
	}
}
