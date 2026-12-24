package alerts

import (
	"github.com/vioira/viorka/internal/auth"
	v1 "github.com/vioira/viorka/protocol/v1"
)

// Use ordinary sampling. A temporary realtime demand can make fast samples
// more frequent, but must not be required to sustain an alert window.
func samplingSeconds(metric string, c v1.TelemetrySettings) int {
	switch metric {
	case "cpu", "memory", "upload", "download":
		return int(c.CollectionSeconds)
	case "disk", "probe_latency", "probe_loss":
		return int(c.HttpReportSeconds)
	}
	return 0
}

type SamplingCheck struct {
	Rule *SamplingRule `json:"rule,omitempty"`
	Node *SamplingNode `json:"node,omitempty"`
}

type SamplingRule struct {
	Metric            string   `json:"metric" enum:"cpu,memory,upload,download,disk,probe_latency,probe_loss"`
	WindowMinutes     int      `json:"window_minutes" minimum:"1" maximum:"60"`
	Nodes             []string `json:"nodes,omitempty" maxItems:"512"`
	Categories        []string `json:"categories,omitempty" maxItems:"64"`
	ExcludeNodes      []string `json:"exclude_nodes,omitempty" maxItems:"512"`
	ExcludeCategories []string `json:"exclude_categories,omitempty" maxItems:"64"`
}

func (r SamplingRule) AsRule() Rule {
	return Rule{
		Metric: r.Metric, WindowMinutes: r.WindowMinutes, Nodes: r.Nodes, Categories: r.Categories,
		ExcludeNodes: r.ExcludeNodes, ExcludeCategories: r.ExcludeCategories,
	}
}

type SamplingNode struct {
	ID                string `json:"id"`
	CollectionSeconds uint64 `json:"collection_seconds" minimum:"1" maximum:"60"`
	HTTPReportSeconds uint64 `json:"http_report_seconds" minimum:"30" maximum:"180"`
	WSSReportSeconds  uint64 `json:"wss_report_seconds" minimum:"1" maximum:"5"`
}

func (n SamplingNode) Settings() v1.TelemetrySettings {
	c := v1.DefaultTelemetrySettings()
	c.CollectionSeconds, c.HttpReportSeconds, c.WssReportSeconds = n.CollectionSeconds, n.HTTPReportSeconds, n.WSSReportSeconds
	return c
}

func (q SamplingCheck) Validate() error {
	if (q.Rule == nil) == (q.Node == nil) {
		return auth.ErrInvalid
	}
	if n := q.Node; n != nil {
		if !safeID.MatchString(n.ID) || n.Settings().Validate() != nil {
			return auth.ErrInvalid
		}
		return nil
	}
	r := q.Rule.AsRule()
	if samplingSeconds(r.Metric, v1.DefaultTelemetrySettings()) == 0 || r.WindowMinutes < 1 || r.WindowMinutes > 60 || !r.validScope() {
		return auth.ErrInvalid
	}
	return nil
}

type SamplingPage struct {
	Items []SamplingRisk `json:"items"`
	Total int            `json:"total"`
}

type SamplingRisk struct {
	NodeID             string `json:"node_id"`
	NodeName           string `json:"node_name"`
	RuleID             string `json:"rule_id,omitempty"`
	RuleName           string `json:"rule_name,omitempty"`
	Metric             string `json:"metric"`
	WindowMinutes      int    `json:"window_minutes"`
	IntervalSeconds    int    `json:"interval_seconds"`
	SnapshotGapSeconds int    `json:"snapshot_gap_seconds,omitempty"`
	SuggestedMinutes   int    `json:"suggested_minutes"`
}

// Evaluate includes both endpoints. Exactly one interval fits two points
// only without positive jitter. Suggest the first longer whole minute.
func (r Rule) SamplingRisk(id, name string, settings v1.TelemetrySettings) (SamplingRisk, bool) {
	seconds := samplingSeconds(r.Metric, settings)
	var gap int
	if r.Metric == "probe_latency" || r.Metric == "probe_loss" {
		// TELEMETRY_V3.md: full reports reuse the latest completed round's
		// timestamp. With independent clocks, nominal gaps round up or down.
		const round = 20
		gap = (seconds + round - 1) / round * round
	}
	longest := max(seconds, gap)
	if seconds == 0 || r.WindowMinutes*60 > longest {
		return SamplingRisk{}, false
	}
	return SamplingRisk{
		NodeID: id, NodeName: name, RuleID: r.ID, RuleName: r.Name,
		Metric: r.Metric, WindowMinutes: r.WindowMinutes,
		IntervalSeconds: seconds, SnapshotGapSeconds: gap, SuggestedMinutes: longest/60 + 1,
	}, true
}
