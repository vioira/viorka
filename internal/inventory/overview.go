package inventory

import (
	"slices"
	"time"

	"github.com/vioira/viorka/internal/scheduler"
)

type OverviewAttention struct {
	NodeID     string `json:"node_id"`
	Title      string `json:"title"`
	Detail     string `json:"detail"`
	Tone       string `json:"tone"`
	Category   string `json:"category,omitempty"`
	Route      string `json:"route,omitempty"`
	OccurredAt string `json:"occurred_at,omitempty"`
}

type OverviewLiveNode struct{ ID, Name, State string }

type OverviewThroughput struct {
	RXBytesPerSecond *float64 `json:"rx_bytes_per_second,omitempty"`
	TXBytesPerSecond *float64 `json:"tx_bytes_per_second,omitempty"`
	ReportingNodes   int      `json:"reporting_nodes"`
	OnlineNodes      int      `json:"online_nodes"`
}

type OverviewProtocolCount struct {
	Protocol string `json:"protocol"`
	Count    int    `json:"count"`
}

type OverviewRelaySummary struct {
	Total   int    `json:"total"`
	Passed  int    `json:"passed"`
	Failed  int    `json:"failed"`
	Pending int    `json:"pending"`
	Stopped int    `json:"stopped"`
	Note    string `json:"note,omitempty"`
}

type OverviewCertificateSummary struct {
	Total          int    `json:"total"`
	ExpiringSoon   int    `json:"expiring_soon"`
	Expired        int    `json:"expired"`
	NearestName    string `json:"nearest_name,omitempty"`
	NearestDays    *int64 `json:"nearest_days,omitempty"`
	ScanErrorCount int    `json:"scan_error_count"`
}

type OverviewAgentSummary struct {
	Total         int    `json:"total"`
	UpToDate      int    `json:"up_to_date"`
	Updatable     int    `json:"updatable"`
	LatestVersion string `json:"latest_version,omitempty"`
}

type OverviewBillingSummary struct {
	TrackedNodes int `json:"tracked_nodes"`
	Expiring7d   int `json:"expiring_7d"`
	Expired      int `json:"expired"`
}

type OverviewClientFormatCount struct {
	Format string `json:"format"`
	Count  int    `json:"count"`
}

type OverviewMemberQuotaItem struct {
	ID         string `json:"id"`
	Username   string `json:"username"`
	UsedBytes  int64  `json:"used_bytes"`
	LimitBytes int64  `json:"limit_bytes"`
	Status     string `json:"status"`
	Kind       string `json:"kind"`
}

type OverviewMemberSummary struct {
	Total             int                         `json:"total"`
	Healthy           int                         `json:"healthy"`
	Quota             int                         `json:"quota"`
	Attention         int                         `json:"attention"`
	Inactive          int                         `json:"inactive"`
	TotalUsed         int64                       `json:"total_used_bytes"`
	Fetches24h        int                         `json:"fetches_24h"`
	Fetches24hPartial bool                        `json:"fetches_24h_partial,omitempty" doc:"升级或恢复后，24 小时窗口可能包含无法回补的时间段"`
	Clients           []OverviewClientFormatCount `json:"clients"`
	TopMembers        []OverviewMemberQuotaItem   `json:"top_members"`
}

type OverviewTaskItem struct {
	RelayProbe    *scheduler.TaskRelayProbe `json:"relay_probe,omitempty"`
	ID            string                    `json:"id"`
	NodeID        string                    `json:"node_id"`
	NodeName      string                    `json:"node_name"`
	Operation     string                    `json:"operation"`
	OperationName string                    `json:"operation_name"`
	State         string                    `json:"state"`
	UpdatedAt     string                    `json:"updated_at"`
}

type OverviewAuditItem struct {
	ID           string `json:"id"`
	Actor        string `json:"actor"`
	Action       string `json:"action"`
	ActionLabel  string `json:"action_label"`
	ResourceType string `json:"resource_type"`
	ResourceID   string `json:"resource_id"`
	CreatedAt    string `json:"created_at"`
}

type Overview struct {
	NextChange      time.Time                  `json:"-"`
	Nodes           int                        `json:"nodes"`
	Online          int                        `json:"online"`
	Offline         int                        `json:"offline"`
	Pending         int                        `json:"pending"`
	Disabled        int                        `json:"disabled"`
	Services        int                        `json:"services"`
	Synced          int                        `json:"synced"`
	PendingServices int                        `json:"pending_services"`
	FailedServices  int                        `json:"failed_services"`
	Tasks           scheduler.Summary          `json:"tasks"`
	Attention       []OverviewAttention        `json:"attention"`
	Throughput      *OverviewThroughput        `json:"throughput,omitempty"`
	Protocols       []OverviewProtocolCount    `json:"protocols"`
	Relays          OverviewRelaySummary       `json:"relays"`
	Certificates    OverviewCertificateSummary `json:"certificates"`
	Agents          OverviewAgentSummary       `json:"agents"`
	Billing         OverviewBillingSummary     `json:"billing"`
	Members         *OverviewMemberSummary     `json:"members,omitempty"`
	RecentTasks     []OverviewTaskItem         `json:"recent_tasks"`
	RecentAudit     []OverviewAuditItem        `json:"recent_audit,omitempty"`
}

const overviewAttentionLimit = 20

// AddAttention keeps the most severe items, preserving collection order within a severity.
func (o *Overview) AddAttention(item OverviewAttention) {
	if len(o.Attention) == overviewAttentionLimit {
		if item.Tone != "danger" || o.Attention[overviewAttentionLimit-1].Tone == "danger" {
			return
		}
		o.Attention = o.Attention[:overviewAttentionLimit-1]
	}
	if item.Tone == "danger" {
		for i, existing := range o.Attention {
			if existing.Tone != "danger" {
				o.Attention = slices.Insert(o.Attention, i, item)
				return
			}
		}
	}
	o.Attention = append(o.Attention, item)
}

func scheduleOverviewChange(next *time.Time, now, deadline time.Time) {
	if deadline.After(now) && (next.IsZero() || deadline.Before(*next)) {
		*next = deadline
	}
}

func (o *Overview) ScheduleChange(now, deadline time.Time) {
	scheduleOverviewChange(&o.NextChange, now, deadline)
}

type OverviewTrafficPoint struct {
	Date           string  `json:"date"`
	RX             *string `json:"rx_bytes"`
	TX             *string `json:"tx_bytes"`
	ReportingNodes int     `json:"reporting_nodes"`
	Partial        bool    `json:"partial"`
	SampledAt      string  `json:"sampled_at"`
}

type OverviewTrafficNode struct {
	NodeID          string   `json:"node_id"`
	Name            string   `json:"name"`
	CountryCode     string   `json:"country_code,omitempty"`
	State           string   `json:"state"`
	RX              string   `json:"rx_bytes"`
	TX              string   `json:"tx_bytes"`
	QuotaUsedBytes  *string  `json:"quota_used_bytes,omitempty" doc:"本计费周期已采样的用量，缺失时用量未知"`
	QuotaLimitBytes *string  `json:"quota_limit_bytes,omitempty" doc:"已配置的额度，0 表示未配置额度，缺失时配置未知"`
	QuotaQuality    []string `json:"quota_quality,omitempty" doc:"本周期用量的采样质量标记，沿用 Agent 的 traffic.quality，仅在已知用量存在质量标记时返回"`
	QuotaEstimated  bool     `json:"quota_estimated,omitempty" doc:"兼容旧客户端，表示本周期用量存在质量标记，具体原因见 quota_quality"`
}

type OverviewTraffic struct {
	NextChange    time.Time              `json:"-"`
	Start         string                 `json:"start"`
	End           string                 `json:"end"`
	Timezone      string                 `json:"timezone"`
	ExpectedNodes int                    `json:"expected_nodes"`
	RX            *string                `json:"rx_bytes"`
	TX            *string                `json:"tx_bytes"`
	Partial       bool                   `json:"partial"`
	Points        []OverviewTrafficPoint `json:"points"`
	TopNodes      []OverviewTrafficNode  `json:"top_nodes"`
}

func (o *OverviewTraffic) ScheduleChange(now, deadline time.Time) {
	scheduleOverviewChange(&o.NextChange, now, deadline)
}
