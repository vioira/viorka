package monitoring

import (
	"time"

	v1 "github.com/vioira/viorka/protocol/v1"
)

const MaxNodes = 1024

type Point struct {
	At     time.Time `json:"at"`
	CPU    *float64  `json:"cpu,omitempty"`
	Memory *float64  `json:"memory,omitempty"`
	RX     *float64  `json:"rx,omitempty"`
	TX     *float64  `json:"tx,omitempty"`
}
type AgentHealth struct {
	ServiceMeter       string                   `json:"service_meter,omitempty"`
	ConnectedAt        *time.Time               `json:"connected_at,omitempty"`
	HeartbeatAt        *time.Time               `json:"heartbeat_at,omitempty"`
	DiagnosticsEnabled bool                     `json:"diagnostics_enabled"`
	Capabilities       []string                 `json:"capabilities,omitempty"`
	Diagnostics        *v1.TelemetryDiagnostics `json:"diagnostics,omitempty"`
}

type Snapshot struct {
	AgentHealth      *AgentHealth            `json:"agent_health,omitempty"`
	MetricTrends     MetricTrends            `json:"metric_trends,omitempty"`
	ManagementOnline bool                    `json:"management_online"`
	Telemetry        *TelemetryLiveSnapshot  `json:"telemetry,omitempty"`
	TelemetryControl *TelemetryControlStatus `json:"telemetry_control,omitempty"`
	ReceivedAt       time.Time               `json:"received_at"`
	Stale            bool                    `json:"stale"`
	History          []Point                 `json:"history"`
}

func ptr(n float64) *float64 { return &n }
