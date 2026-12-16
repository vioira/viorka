package monitoring

import (
	"slices"
	"time"

	v1 "github.com/vioira/viorka/protocol/v1"
)

// OverviewMetric projects the current traffic and network values without
// decoding the retained metric snapshot or replaying history.
type OverviewMetric struct {
	RXBytesPerSecond *float64
	TXBytesPerSecond *float64
	FastExpiresAt    time.Time
	TrafficSettings  *v1.TelemetryTrafficSettings
	QuotaUsedBytes   *uint64
	PeriodEnd        time.Time
	QuotaEstimated   bool
}

type overviewFastSample struct {
	sampledAt, receivedAt time.Time
	rx, tx                *float64
	traffic               *v1.TelemetryTraffic
	trafficSettings       v1.TelemetryTrafficSettings
}

func makeOverviewFastSample(sample *v1.TelemetryFast, settings v1.TelemetrySettings, received time.Time) overviewFastSample {
	out := overviewFastSample{sampledAt: sample.SampledAt, receivedAt: received, trafficSettings: settings.TrafficSettings()}
	if tr := sample.Traffic; tr != nil && !slices.Contains(sample.Errors, "traffic_unavailable") {
		traffic := *tr
		traffic.RXBytes, traffic.TXBytes = copyTelemetryValue(tr.RXBytes), copyTelemetryValue(tr.TXBytes)
		traffic.Quality = slices.Clone(tr.Quality)
		out.traffic = &traffic
	}
	if len(sample.Interfaces) == 0 || slices.Contains(sample.Errors, "network_unavailable") || slices.Contains(sample.Errors, "unsupported_platform") {
		return out
	}
	var rx, tx float64
	hasRX, hasTX := true, true
	for _, iface := range sample.Interfaces {
		if iface == nil || slices.Contains(iface.Quality, "unknown") || slices.Contains(iface.Quality, "partial") {
			return out
		}
		if iface.RXBytesPerSecond == nil {
			hasRX = false
		} else {
			rx += *iface.RXBytesPerSecond
		}
		if iface.TXBytesPerSecond == nil {
			hasTX = false
		} else {
			tx += *iface.TXBytesPerSecond
		}
	}
	if hasRX {
		out.rx = &rx
	}
	if hasTX {
		out.tx = &tx
	}
	return out
}

func (s *TelemetryIngress) OverviewMetric(node string, now time.Time, realtime bool) OverviewMetric {
	s.live.mu.RLock()
	entry, cached := s.live.entries[node]
	settings := entry.settings
	binding := s.bindings[node]
	if binding != nil {
		settings = binding.settings
	}
	s.live.mu.RUnlock()
	var out OverviewMetric
	if !cached && binding == nil {
		return out
	}
	applied := settings.TrafficSettings()
	out.TrafficSettings = &applied
	fast := entry.overviewFast
	expires := sampleExpiry(fast.sampledAt, fast.receivedAt, fastTTL(settings, realtime))
	if !expires.After(now) {
		return out
	}
	out.FastExpiresAt = expires
	out.RXBytesPerSecond, out.TXBytesPerSecond = copyTelemetryValue(fast.rx), copyTelemetryValue(fast.tx)
	traffic := fast.traffic
	if traffic == nil || traffic.RXBytes == nil || traffic.TXBytes == nil || applied.QuotaBytes == "0" {
		return out
	}
	// Billing direction and limit can be changed without changing the ledger.
	// A sample from an earlier interface set or cycle has a different basis.
	sampled := fast.trafficSettings
	sampled.QuotaBytes, sampled.BillingMode = applied.QuotaBytes, applied.BillingMode
	if sampled != applied {
		return out
	}
	// The Agent keeps the active ledger's boundaries when its reset schedule
	// changes. Infer the end from settings only for samples that omit it.
	start, end := traffic.MonthStart, traffic.PeriodEnd
	if end.IsZero() {
		var configuredStart time.Time
		configuredStart, end = applied.Period(now)
		if !start.Equal(configuredStart) {
			return out
		}
	}
	if start.IsZero() || end.Sub(start) > 63*24*time.Hour ||
		fast.sampledAt.Before(start) || !fast.sampledAt.Before(end) ||
		now.Before(start) || !now.Before(end) {
		return out
	}
	estimated := len(traffic.Quality) == 1 && traffic.Quality[0] == "boundary_estimated"
	if len(traffic.Quality) != 0 && !estimated {
		return out
	}
	var used uint64
	if applied.BillingMode != "outbound" {
		used += *traffic.RXBytes
	}
	if applied.BillingMode != "inbound" {
		used += *traffic.TXBytes
	}
	out.QuotaUsedBytes, out.PeriodEnd, out.QuotaEstimated = &used, end, estimated
	return out
}

// FreshFastAt only counts an observation in the currently negotiated run.
// Taking the earlier timestamp excludes both replay and pre-update receipts.
func (s *TelemetryIngress) FreshFastAt(node string, now time.Time) time.Time {
    s.live.mu.RLock()
    defer s.live.mu.RUnlock()
    b, e := s.bindings[node], s.live.entries[node]
    if b == nil || !b.expires.After(now) || b.run == "" || b.run != e.run {
        return time.Time{}
    }
    f := e.overviewFast
    if !sampleExpiry(f.sampledAt, f.receivedAt, fastTTL(b.settings, false)).After(now) {
        return time.Time{}
    }
    if f.receivedAt.Before(f.sampledAt) {
        return f.receivedAt
    }
    return f.sampledAt
}
