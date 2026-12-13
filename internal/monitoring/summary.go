package monitoring

import (
	"slices"
	"strconv"
	"strings"
	"time"

	v1 "github.com/vioira/viorka/protocol/v1"
)

// MetricSummary is the list wire projection; nil values mean unavailable, never zero.
type MetricSummary struct {
	RAMUsed            *string                   `json:"ram_used,omitempty"`
	RAMTotal           *string                   `json:"ram_total,omitempty"`
	Load1              *float64                  `json:"load_1,omitempty"`
	Load5              *float64                  `json:"load_5,omitempty"`
	Load15             *float64                  `json:"load_15,omitempty"`
	DiskUsed           *string                   `json:"disk_used,omitempty"`
	DiskAvailable      *string                   `json:"disk_available,omitempty"`
	DiskTotal          *string                   `json:"disk_total,omitempty"`
	FullExpiresAt      *time.Time                `json:"full_expires_at,omitempty"`
	IPv4               string                    `json:"ipv4,omitempty"`
	IPv6               string                    `json:"ipv6,omitempty"`
	IPExpiresAt        *time.Time                `json:"ip_expires_at,omitempty"`
	QuotaBytes         string                    `json:"quota_bytes,omitempty"`
	PeriodRXBytes      *string                   `json:"period_rx_bytes,omitempty"`
	PeriodTXBytes      *string                   `json:"period_tx_bytes,omitempty"`
	DailyTraffic       *v1.TelemetryDailyTraffic `json:"daily_traffic"`
	TCPProbes          *TCPProbeSummary          `json:"tcp_probes"`
	TrafficBillingMode string                    `json:"traffic_billing_mode"`
	TrafficExpiresAt   *time.Time                `json:"traffic_expires_at"`
	ReceivedAt         time.Time                 `json:"received_at"`
	ExpiresAt          time.Time                 `json:"expires_at"`
	CPU                *float64                  `json:"cpu"`
	Memory             *float64                  `json:"memory"`
}

type TCPProbeSummary struct {
	SampledAt time.Time            `json:"sampled_at"`
	ExpiresAt time.Time            `json:"expires_at"`
	Targets   []TCPProbeTargetView `json:"targets" nullable:"false" minItems:"1" maxItems:"30"`
}

type TCPProbeTargetView struct {
	v1.TelemetryTCPProbe
	Name string `json:"name"`
}

func summarizeTCPProbes(batch *v1.TelemetryTCPProbeBatch, expiresAt time.Time, settings *v1.TelemetryTCPProbeSettings) *TCPProbeSummary {
	out := TCPProbeSummary{SampledAt: batch.SampledAt, ExpiresAt: expiresAt}
	probes := batch.Targets
	var targets ProbeTargetIndex
	if settings != nil {
		targets = IndexProbeTargets(settings.Targets)
		probes = targets.Match(probes)
	}
	for _, probe := range probes {
		name := probe.Target
		if settings != nil {
			index := targets.Index(probe.Target)
			if index < len(settings.Names) {
				if configuredName := strings.TrimSpace(settings.Names[index]); configuredName != "" {
					name = configuredName
				}
			}
		}
		out.Targets = append(out.Targets, TCPProbeTargetView{TelemetryTCPProbe: *probe, Name: name})
	}
	if len(out.Targets) == 0 {
		return nil
	}
	return &out
}

func fastTTL(settings v1.TelemetrySettings, realtime bool) time.Duration {
	collection, report := settings.CollectionSeconds, settings.HttpReportSeconds
	if realtime {
		collection = settings.WssReportSeconds
		report = collection
	}
	return time.Duration(max(uint64(90), 3*collection, 3*report)) * time.Second
}

func Summarize(s Snapshot) MetricSummary {
	out := MetricSummary{ReceivedAt: s.ReceivedAt.UTC()}
	t := s.Telemetry
	if t == nil {
		return out
	}
	settings := v1.DefaultTelemetrySettings()
	if t.Settings != nil {
		settings = *t.Settings
	}
	out.DailyTraffic = t.DailyTraffic
	out.TCPProbes = t.TCPProbes
	if t.Settings != nil {
		out.TrafficBillingMode = "both"
		out.QuotaBytes = "0"
		if t.Settings.Traffic != nil {
			out.TrafficBillingMode = t.Settings.Traffic.BillingMode
			out.QuotaBytes = t.Settings.Traffic.QuotaBytes
		}
		if t.DailyTraffic != nil {
			expires := t.DailyTraffic.SampledAt.Add(time.Duration(settings.HttpReportSeconds+settings.CollectionSeconds+15) * time.Second).UTC()
			out.TrafficExpiresAt = &expires
		}
	}
	if f := t.Full; f != nil {
		if !slices.Contains(f.Errors, "load_unavailable") {
			out.Load1, out.Load5, out.Load15 = f.Load1, f.Load5, f.Load15
		}
		if !slices.Contains(f.Errors, "disk_unavailable") {
			out.DiskUsed, out.DiskAvailable, out.DiskTotal = f.DiskUsed, f.DiskAvailable, f.DiskTotal
		}
		if out.Load1 != nil || out.DiskUsed != nil {
			out.FullExpiresAt = &t.FullExpiresAt
		}
	}
	if ip := t.PublicIP; ip != nil && (ip.Ipv4 != "" || ip.Ipv6 != "") {
		out.IPv4, out.IPv6 = ip.Ipv4, ip.Ipv6
		expires := sampleExpiry(ip.SampledAt, t.PublicIPReceivedAt, publicIPTTL)
		out.IPExpiresAt = &expires
	}
	if t.Fast == nil {
		return out
	}
	ttl := fastTTL(settings, s.TelemetryControl != nil && s.TelemetryControl.Mode == "realtime")
	out.ExpiresAt = sampleExpiry(t.Fast.SampledAt, t.FastReceivedAt, ttl)
	if tr := t.Fast.Traffic; tr != nil && !slices.Contains(t.Fast.Errors, "traffic_unavailable") {
		out.PeriodRXBytes, out.PeriodTXBytes = tr.RXBytes, tr.TXBytes
	}
	if !slices.Contains(t.Fast.Errors, "cpu_unavailable") {
		out.CPU = t.Fast.CPUPercent
	}
	if !slices.Contains(t.Fast.Errors, "memory_unavailable") && t.Fast.RamUsed != nil && t.Fast.RamTotal != nil {
		out.RAMUsed, out.RAMTotal = t.Fast.RamUsed, t.Fast.RamTotal
		used, err := strconv.ParseUint(*t.Fast.RamUsed, 10, 64)
		total, totalErr := strconv.ParseUint(*t.Fast.RamTotal, 10, 64)
		if err == nil && totalErr == nil && total > 0 {
			value := min(100, float64(used)/float64(total)*100)
			out.Memory = &value
		}
	}
	return out
}
