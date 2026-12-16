package inventory

import (
	"context"
	"errors"

	"github.com/vioira/viorka/internal/monitoring"
	v1 "github.com/vioira/viorka/protocol/v1"
)

var (
	ErrNodeBusy         = errors.New("node has unfinished tasks")
	ErrNodeReferenced   = errors.New("node has configuration dependencies")
	ErrNodeConnected    = errors.New("node is not offline or disabled with management disconnected")
	ErrNodeRelayLanding = errors.New("node is a relay landing for another node")
)

type EngineSummary struct {
	VerificationPending bool   `json:"verification_pending,omitempty"`
	Name                string `json:"name"`
	Version             string `json:"version"`
}

type Node struct {
	NodeMetadata
	Monitoring *monitoring.Snapshot `json:"monitoring,omitempty"`
}

type NodeMetadata struct {
	EngineProfile       string            `json:"engine_profile,omitempty" enum:"realm,sing-box,xray" doc:"当前管理连接声明的单引擎限制。engine_capable 为 true 且省略此字段时未声明限制。"`
	EngineCapable       *bool             `json:"engine_capable,omitempty" doc:"当前管理连接是否支持引擎管理。尚未握手或管理连接断开时省略。"`
	RecoveryState       string            `json:"engine_recovery_state" enum:"unsupported,disconnected,ready" doc:"节点执行托管引擎恢复的可用状态"`
	CertificateCapable  bool              `json:"certificate_capable"`
	SingboxUsersCapable bool              `json:"singbox_users_capable"`
	CPUCores            *int              `json:"cpu_cores,omitempty" minimum:"1" maximum:"65536"`
	Categories          []NodeCategory    `json:"categories,omitempty"`
	UptimeSeconds       *float64          `json:"uptime_seconds,omitempty"`
	UptimeSampledAt     *string           `json:"uptime_sampled_at,omitempty" format:"date-time"`
	Billing             Billing           `json:"billing"`
	OriginMigration     string            `json:"origin_migration,omitempty" enum:"pending,confirmed,upgrade_required"`
	Engines             *[]EngineSummary  `json:"engines,omitempty"`
	Location            Location          `json:"location"`
	Inventory           *v1.NodeInventory `json:"inventory,omitempty"`
	ID                  string            `json:"id"`
	Domain              string            `json:"domain,omitempty" maxLength:"253"`
	Name                string            `json:"name"`
	Kind                string            `json:"kind"`
	State               string            `json:"state"`
	LastSeenAt          string            `json:"last_seen_at"`
	OS                  string            `json:"os"`
	Arch                string            `json:"arch"`
	AgentVersion        string            `json:"agent_version"`
}
type NodeState struct {
	ID, State string
}

type NodeOption struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type NodeOptions struct {
	Items []NodeOption `json:"items"`
	Total int          `json:"total"`
}

type Repository interface {
	OverviewLiveNodes(context.Context, int, string) ([]OverviewLiveNode, error)
	MetricNodeStates(context.Context, []string) ([]NodeState, error)
	ProbeSettingsForNodes(context.Context, []string) (map[string]*v1.TelemetryTCPProbeSettings, error)
	SaveNodeBilling(context.Context, string, string, BillingUpdate) (Billing, error)
	RenameNode(context.Context, string, string, string, string) error
	Nodes(context.Context, int, int) ([]Node, int, error)
	NodeOptions(context.Context, string, int, int) (NodeOptions, error)
	EngineSummaries(context.Context, string, []string) (map[string][]EngineSummary, error)
	Node(context.Context, string) (Node, error)
	DeleteNode(context.Context, string, string) error
	RetireOfflineNodes(context.Context, string, []string) error
}
