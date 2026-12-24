package httpapi

import (
	"fmt"
	"slices"
	"time"

	"github.com/vioira/viorka/internal/inventory"
	"github.com/vioira/viorka/internal/monitoring"
	v1 "github.com/vioira/viorka/protocol/v1"
)

type StatusFast struct {
	SampledAt      time.Time  `json:"sampled_at"`
	ReceivedAt     *time.Time `json:"received_at,omitempty"`
	ExpiresAt      time.Time  `json:"expires_at"`
	CPU            *float64   `json:"cpu"`
	RAMUsed        *string    `json:"ram_used"`
	RAMTotal       *string    `json:"ram_total"`
	SwapUsed       *string    `json:"swap_used,omitempty"`
	SwapTotal      *string    `json:"swap_total,omitempty"`
	RX             *float64   `json:"rx"`
	TX             *float64   `json:"tx"`
	TCPInuse       *string    `json:"tcp_inuse,omitempty"`
	UDPInuse       *string    `json:"udp_inuse,omitempty"`
	Quota          *string    `json:"quota"`
	PeriodRX       *string    `json:"period_rx"`
	PeriodTX       *string    `json:"period_tx"`
	PeriodStart    *time.Time `json:"period_start,omitempty"`
	PeriodEnd      *time.Time `json:"period_end"`
	BillingMode    string     `json:"billing_mode"`
	TrafficQuality []string   `json:"traffic_quality,omitempty"`
}
type StatusDiskIO struct {
	ReadBytesPerSecond  *float64 `json:"read_bytes_per_second,omitempty"`
	WriteBytesPerSecond *float64 `json:"write_bytes_per_second,omitempty"`
	ReadIops            *float64 `json:"read_iops,omitempty"`
	WriteIops           *float64 `json:"write_iops,omitempty"`
	AwaitMs             *float64 `json:"await_ms,omitempty"`
	UtilPercent         *float64 `json:"util_percent,omitempty"`
	Quality             []string `json:"quality"`
}
type StatusFull struct {
	ExpiresAt     time.Time     `json:"expires_at"`
	SampledAt     time.Time     `json:"sampled_at"`
	ReceivedAt    *time.Time    `json:"received_at,omitempty"`
	Stale         bool          `json:"stale"`
	Load1         *float64      `json:"load1"`
	Load5         *float64      `json:"load5"`
	Load15        *float64      `json:"load15"`
	Processes     *string       `json:"processes,omitempty"`
	DiskUsed      *string       `json:"disk_used"`
	DiskAvailable *string       `json:"disk_available"`
	DiskTotal     *string       `json:"disk_total"`
	DiskIO        *StatusDiskIO `json:"disk_io,omitempty"`
}
type StatusDailyTraffic struct {
	DayStart  time.Time `json:"day_start"`
	DayEnd    time.Time `json:"day_end"`
	RXBytes   string    `json:"rx_bytes"`
	TXBytes   string    `json:"tx_bytes"`
	SampledAt time.Time `json:"sampled_at"`
	Quality   uint64    `json:"quality"`
}

func statusDailyRecord(d *v1.TelemetryDailyTraffic) StatusDailyTraffic {
	return StatusDailyTraffic{
		DayStart: d.DayStart, DayEnd: d.DayEnd,
		RXBytes: d.RXBytes, TXBytes: d.TXBytes,
		SampledAt: d.SampledAt, Quality: d.Quality,
	}
}

type StatusProbePoint struct {
	At   time.Time `json:"at"`
	Ping float64   `json:"ping"`
	Loss uint64    `json:"loss"`
}
type StatusLine struct {
	Slot    int                `json:"slot"`
	Name    string             `json:"name"`
	History []StatusProbePoint `json:"history"`
	Latest  *StatusProbePoint  `json:"latest"`
}
type StatusSpeed struct {
	At time.Time `json:"at"`
	RX *float64  `json:"rx"`
	TX *float64  `json:"tx"`
}
type StatusNode struct {
	overviewLines    []StatusLine
	ClockSkewSeconds int64                   `json:"clock_skew_seconds,omitempty" doc:"Estimated node clock offset from the panel in seconds. Positive means ahead. Only reported for significant deviations."`
	MetricTrends     monitoring.MetricTrends `json:"metric_trends,omitempty"`
	CPUCores         *int                    `json:"cpu_cores,omitempty" minimum:"1" maximum:"65536"`
	inventory.PublishedNode
	Online      bool                       `json:"online"`
	Kind        string                     `json:"kind"`
	Country     string                     `json:"country"`
	Subdivision string                     `json:"subdivision,omitempty"`
	City        string                     `json:"city,omitempty"`
	OS          string                     `json:"os"`
	Arch        string                     `json:"arch,omitempty"`
	Group       string                     `json:"group"`
	Tags        []string                   `json:"tags"`
	IPv4        bool                       `json:"ipv4"`
	IPv6        bool                       `json:"ipv6"`
	IPAt        *time.Time                 `json:"ip_at"`
	LastSeenAt  string                     `json:"last_seen_at,omitempty"`
	Uptime      *float64                   `json:"uptime"`
	UptimeAt    *string                    `json:"uptime_at"`
	Price       *string                    `json:"price"`
	Currency    string                     `json:"currency"`
	Months      *int                       `json:"months"`
	Expires     *string                    `json:"expires"`
	Lifetime    *inventory.TrafficLifetime `json:"lifetime"`
	Daily       *StatusDailyTraffic        `json:"daily,omitempty"`
	Fast        *StatusFast                `json:"fast"`
	Full        *StatusFull                `json:"full"`
	Lines       []StatusLine               `json:"lines"`
	Speeds      []StatusSpeed              `json:"speeds"`
}

func statusLines(config *v1.TelemetryTCPProbeSettings, history monitoring.TCPHistory, live *v1.TelemetryTCPProbeBatch) []StatusLine {
	lines := []StatusLine{}
	if config == nil {
		return lines
	}
	for i, target := range config.Targets {
		name := fmt.Sprintf("线路 %d", i+1)
		if i < len(config.Names) && config.Names[i] != "" && !v1.SameProbeTarget(config.Names[i], target) {
			name = config.Names[i]
		}
		lines = append(lines, StatusLine{Slot: i + 1, Name: name, History: []StatusProbePoint{}})
	}
	index := monitoring.IndexProbeTargets(config.Targets)
	record := func(batch *v1.TelemetryTCPProbeBatch, historical bool) {
		for _, probe := range batch.Targets {
			if probe == nil {
				continue
			}
			i := index.Index(probe.Target)
			if i < 0 {
				continue
			}
			line := &lines[i]
			p := StatusProbePoint{At: batch.SampledAt, Ping: probe.Ping, Loss: probe.Loss}
			if historical {
				line.History = append(line.History, p)
			}
			if line.Latest == nil || !p.At.Before(line.Latest.At) {
				line.Latest = &p
			}
		}
	}
	for i := range history.Points {
		record(&history.Points[i].TelemetryTCPProbeBatch, true)
	}
	if live != nil {
		record(live, false)
	}
	return lines
}

type statusNodeSource struct {
	displayTargets []string
	base           StatusNode
	probes         *v1.TelemetryTCPProbeSettings
	history        monitoring.TCPHistory
}

func newStatusNodeSource(entry inventory.PublishedNode, data inventory.StatusNodeData, history monitoring.TCPHistory, displayTargets []string, showBilling bool) statusNodeSource {
	n := data.Node
	out := StatusNode{
		PublishedNode: entry, CPUCores: n.CPUCores, Online: n.State == "online", Kind: n.Kind, Country: n.Location.CountryCode,
		Subdivision: n.Location.Subdivision, City: n.Location.City,
		OS: n.OS, Arch: n.Arch, LastSeenAt: n.LastSeenAt, Tags: []string{}, Speeds: []StatusSpeed{},
		Uptime: n.UptimeSeconds, UptimeAt: n.UptimeSampledAt,
		Lifetime: data.Lifetime,
	}
	if showBilling {
		out.Price, out.Currency, out.Months, out.Expires = n.Billing.Price, n.Billing.Currency, n.Billing.PeriodMonths, n.Billing.ExpiresAt
	}
	for _, c := range n.Categories {
		if c.Shared {
			if c.Kind == "group" {
				out.Group = c.Name
			} else {
				out.Tags = append(out.Tags, c.Name)
			}
		}
	}
	if n.Inventory != nil {
		out.IPv4 = n.Inventory.PublicIpv4 != ""
		out.IPv6 = n.Inventory.PublicIpv6 != ""
		out.IPAt = &n.Inventory.SampledAt
		if n.Inventory.OSName != "" {
			out.OS = n.Inventory.OSName
		}
	}
	return statusNodeSource{base: out, probes: data.Probes, history: history, displayTargets: displayTargets}
}

func projectStatusNode(source statusNodeSource, snapshot monitoring.LiveSnapshot) StatusNode {
	out := source.base
	if control := snapshot.TelemetryControl; control != nil {
		out.ClockSkewSeconds = control.ClockSkewSeconds
	}
	var batch *v1.TelemetryTCPProbeBatch
	if t := snapshot.Telemetry; t != nil {
		if d := t.DailyTraffic; d != nil {
			daily := statusDailyRecord(d)
			out.Daily = &daily
		}
		if ip := t.PublicIP; ip != nil && (out.IPAt == nil || !ip.SampledAt.Before(*out.IPAt)) {
			out.IPv4, out.IPv6, out.IPAt = ip.Ipv4 != "", ip.Ipv6 != "", &ip.SampledAt
		}
		if f := t.Fast; f != nil {
			summary := monitoring.Summarize(snapshot.Snapshot)
			fast := &StatusFast{SampledAt: f.SampledAt, ExpiresAt: summary.ExpiresAt, CPU: summary.CPU}
			if !t.FastReceivedAt.IsZero() {
				fast.ReceivedAt = new(t.FastReceivedAt)
			}
			if summary.Memory != nil {
				fast.RAMUsed, fast.RAMTotal = f.RamUsed, f.RamTotal
			}
			if !slices.Contains(f.Errors, "memory_unavailable") {
				fast.SwapUsed, fast.SwapTotal = f.SwapUsed, f.SwapTotal
			}
			if !slices.Contains(f.Errors, "sockets_unavailable") {
				fast.TCPInuse, fast.UDPInuse = f.TcpInuse, f.UdpInuse
			}
			if len(f.Interfaces) > 0 {
				fast.RX, fast.TX = new(float64), new(float64)
				for _, nic := range f.Interfaces {
					if nic == nil {
						fast.RX, fast.TX = nil, nil
						break
					}
					if nic.RXBytesPerSecond == nil {
						fast.RX = nil
					} else if fast.RX != nil {
						*fast.RX += *nic.RXBytesPerSecond
					}
					if nic.TXBytesPerSecond == nil {
						fast.TX = nil
					} else if fast.TX != nil {
						*fast.TX += *nic.TXBytesPerSecond
					}
				}
			}
			if t.Settings != nil {
				fast.BillingMode = "both"
				quota := "0"
				fast.Quota = &quota
				if tr := t.Settings.Traffic; tr != nil {
					fast.BillingMode, fast.Quota = tr.BillingMode, &tr.QuotaBytes
				}
			}
			if tr := f.Traffic; tr != nil && !slices.Contains(f.Errors, "traffic_unavailable") {
				fast.PeriodStart = &tr.MonthStart
				fast.PeriodEnd = &tr.PeriodEnd
				fast.TrafficQuality = slices.Clone(tr.Quality)
				// Quality flags describe coverage. Unknown observations carry nil counters.
				fast.PeriodRX, fast.PeriodTX = tr.RXBytes, tr.TXBytes
			}
			out.Fast = fast
		}
		if f := t.Full; f != nil {
			full := &StatusFull{
				SampledAt: f.SampledAt, ExpiresAt: t.FullExpiresAt, Stale: t.FullStale,
				Load1: f.Load1, Load5: f.Load5, Load15: f.Load15,
				DiskUsed: f.DiskUsed, DiskAvailable: f.DiskAvailable, DiskTotal: f.DiskTotal,
			}
			if !t.FullReceivedAt.IsZero() {
				full.ReceivedAt = new(t.FullReceivedAt)
			}
			if !slices.Contains(f.Errors, "processes_unavailable") {
				full.Processes = f.Processes
			}
			if f.DiskIo != nil && !slices.Contains(f.Errors, "disk_io_unavailable") {
				quality := slices.Clone(f.DiskIo.Quality)
				if quality == nil {
					quality = []string{}
				}
				full.DiskIO = &StatusDiskIO{
					ReadBytesPerSecond:  f.DiskIo.ReadBytesPerSecond,
					WriteBytesPerSecond: f.DiskIo.WriteBytesPerSecond,
					ReadIops:            f.DiskIo.ReadIops,
					WriteIops:           f.DiskIo.WriteIops,
					AwaitMs:             f.DiskIo.AwaitMs,
					UtilPercent:         f.DiskIo.UtilPercent,
					Quality:             quality,
				}
			}
			out.Full = full
			batch = f.TcpProbes
			if f.OSName != "" {
				out.OS = f.OSName
			}
		}
		for _, p := range t.Points {
			if p.Group == "fast" {
				speed := StatusSpeed{At: p.At}
				if v, ok := p.Values["rx_bytes_per_second"]; ok {
					speed.RX = &v
				}
				if v, ok := p.Values["tx_bytes_per_second"]; ok {
					speed.TX = &v
				}
				out.Speeds = append(out.Speeds, speed)
			}
		}
	}
	out.Lines = statusLines(source.probes, source.history, batch)
	configured := configuredTCPProbeTargets(source.probes)
	visible := listProbeTargets(configured, source.displayTargets)
	out.overviewLines = make([]StatusLine, 0, len(visible))
	for i, line := range out.Lines {
		if slices.Contains(visible, configured[i]) {
			out.overviewLines = append(out.overviewLines, line)
		}
	}

	return out
}
