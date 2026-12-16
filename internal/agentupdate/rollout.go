package agentupdate

import (
	v1 "github.com/vioira/viorka/protocol/v1"
	"time"
)

type RolloutTarget struct {
	NodeID string         `json:"node_id" maxLength:"128"`
	Arch   string         `json:"arch" enum:"amd64,arm64"`
	Target v1.AgentUpdate `json:"target"`
	Canary bool           `json:"canary"`
}

type RolloutRequest struct {
	StartsAt    time.Time       `json:"starts_at"`
	EndsAt      time.Time       `json:"ends_at"`
	Concurrency int             `json:"concurrency" minimum:"1" maximum:"10"`
	Nodes       []RolloutTarget `json:"nodes" minItems:"1" maxItems:"100"`
}

type RolloutMember struct {
	RolloutTarget
	TaskID      string `json:"task_id,omitempty"`
	State       string `json:"state"`
	HeartbeatAt string `json:"heartbeat_at,omitempty"`
	TelemetryAt string `json:"telemetry_at,omitempty"`
	ErrorCode   string `json:"error_code,omitempty"`
}

type Rollout struct {
	ID          string          `json:"id"`
	StartsAt    string          `json:"starts_at"`
	EndsAt      string          `json:"ends_at"`
	Concurrency int             `json:"concurrency"`
	State       string          `json:"state" enum:"running,paused,completed,stopped"`
	Reason      string          `json:"reason,omitempty"`
	Nodes       []RolloutMember `json:"nodes"`
}

type RolloutStatus struct {
	Plan       *Rollout        `json:"plan,omitempty"`
	Candidates []RolloutTarget `json:"candidates"`
}

type RolloutControl struct {
	ID     string `json:"id" maxLength:"128"`
	Action string `json:"action" enum:"stop,resume"`
}

// Observe returns the current management heartbeat and a fresh fast sample,
// both from authenticated in-memory sessions. Neither is inferred from hello.
type Observe func(node string, now time.Time) (heartbeat, telemetry time.Time)
