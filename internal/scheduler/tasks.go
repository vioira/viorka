package scheduler

import (
	"context"
	"encoding/json"
	"strings"
	"time"
	"unicode"

	"github.com/vioira/viorka/internal/agentupdate"
	"github.com/vioira/viorka/internal/auth"
	v1 "github.com/vioira/viorka/protocol/v1"
)

// TaskAttemptEvent records a transition committed by the Panel, not the
// Agent's local clock. Only task details include per-attempt history.
type TaskAttemptEvent struct {
	Attempt    uint64 `json:"attempt"`
	State      string `json:"state" enum:"dispatched,accepted,running"`
	RecordedAt string `json:"recorded_at"`
}

// TaskRelayProbe describes the check separately from the engine.inspect wire operation.
type TaskRelayProbe struct {
	Source string `json:"source" enum:"auto,manual,legacy,legacy_auto" doc:"legacy_auto is inferred from pre-upgrade scheduling metadata. legacy has no confirmed source."`
	Listen string `json:"listen,omitempty"`
	Dial   string `json:"dial,omitempty"`
}

type Task struct {
	RelayProbe      *TaskRelayProbe       `json:"relay_probe,omitempty"`
	AttemptEvents   []TaskAttemptEvent    `json:"attempt_events,omitempty"`
	InspectEngineID string                `json:"inspect_engine_id,omitempty"`
	BlockedReason   string                `json:"blocked_reason,omitempty"`
	AgentUpdate     *agentupdate.TaskInfo `json:"agent_update,omitempty"`
	ID              string                `json:"id"`
	NodeID          string                `json:"node_id"`
	Operation       string                `json:"operation"`
	IdempotencyKey  string                `json:"idempotency_key"`
	State           string                `json:"state"`
	Attempt         uint64                `json:"attempt"`
	DeadlineAt      string                `json:"deadline_at"`
	Result          json.RawMessage       `json:"result"`
	NodeName        string                `json:"node_name"`
	MaxAttempts     uint64                `json:"max_attempts"`
	CreatedAt       string                `json:"created_at"`
	UpdatedAt       string                `json:"updated_at"`
	ErrorCode       string                `json:"error_code"`
}
type Repository interface {
	Tasks(context.Context, string, int, string) ([]Task, error)
	TaskPageFiltered(context.Context, int, int, string, TaskFilter) (Page, error)
	TaskSummary(context.Context) (Summary, error)
	CreateTask(context.Context, string, string, string) (Task, error)
	Task(context.Context, string) (Task, error)
	Claim(context.Context, string) (*v1.TaskDispatch, error)
	Reply(context.Context, string, string, v1.TaskReply) error
}
type Service struct{ repo Repository }

func New(repo Repository) *Service { return &Service{repo} }
func (s *Service) Create(ctx context.Context, actor, node, operation, key string) (Task, error) {
	if operation != "node.inspect" || len(key) < 1 || len(key) > 128 {
		return Task{}, auth.ErrInvalid
	}
	return s.repo.CreateTask(ctx, actor, node, key)
}
func (s *Service) Get(ctx context.Context, id string) (Task, error) { return s.repo.Task(ctx, id) }

func (s *Service) List(ctx context.Context, node string, limit int, after string) ([]Task, error) {
	if limit < 1 || limit > 100 || len(after) > 128 {
		return nil, auth.ErrInvalid
	}
	return s.repo.Tasks(ctx, node, limit, after)
}

// Page is ordered by creation time and ID descending.
type Page struct {
	Items []Task `json:"items"`
	Total int    `json:"total"`
	// Oldest match across all pages, for expiring a moving lower bound.
	OldestCreatedAt time.Time `json:"-"`
}

// Summary counts tasks created in [Since, Until]; Active spans all creation times.
// Retries remain one task. SuccessRate excludes pending and canceled tasks.
type Summary struct {
	NextChange  time.Time `json:"-"`
	Since       string    `json:"since"`
	Until       string    `json:"until"`
	Total       uint64    `json:"total"`
	Succeeded   uint64    `json:"succeeded"`
	Failed      uint64    `json:"failed"`
	Active      uint64    `json:"active"`
	SuccessRate *float64  `json:"success_rate"`
}

type TaskFilter struct {
	NodeID    string
	Operation string
	Query     string
	Since     string
	Until     string
}

func printableFilterText(v string, max int) bool {
	if len(v) > max {
		return false
	}
	for _, r := range v {
		if unicode.IsControl(r) {
			return false
		}
	}
	return true
}

func parseFilterTime(raw string) (string, time.Time, error) {
	if raw == "" {
		return "", time.Time{}, nil
	}
	t, err := time.Parse(time.RFC3339Nano, raw)
	if err != nil {
		return "", time.Time{}, auth.ErrInvalid
	}
	utc := t.UTC()
	return utc.Format("2006-01-02T15:04:05.000000000Z"), utc, nil
}

func ValidateTaskFilter(f TaskFilter) (TaskFilter, error) {
	f.NodeID = strings.TrimSpace(f.NodeID)
	f.Operation = strings.TrimSpace(f.Operation)
	f.Query = strings.TrimSpace(f.Query)
	f.Since = strings.TrimSpace(f.Since)
	f.Until = strings.TrimSpace(f.Until)
	if !printableFilterText(f.NodeID, 128) || !printableFilterText(f.Operation, 64) || !printableFilterText(f.Query, 128) {
		return TaskFilter{}, auth.ErrInvalid
	}
	var sinceTime, untilTime time.Time
	var err error
	if f.Since, sinceTime, err = parseFilterTime(f.Since); err != nil {
		return TaskFilter{}, err
	}
	if f.Until, untilTime, err = parseFilterTime(f.Until); err != nil {
		return TaskFilter{}, err
	}
	if !sinceTime.IsZero() && !untilTime.IsZero() && untilTime.Before(sinceTime) {
		return TaskFilter{}, auth.ErrInvalid
	}
	return f, nil
}

func (s *Service) Page(ctx context.Context, limit, offset int, state string) (Page, error) {
	return s.PageFiltered(ctx, limit, offset, state, TaskFilter{})
}

func (s *Service) PageFiltered(ctx context.Context, limit, offset int, state string, f TaskFilter) (Page, error) {
	if limit < 1 || limit > 100 || offset < 0 {
		return Page{}, auth.ErrInvalid
	}
	switch state {
	case "all", "queued", "dispatched", "accepted", "running", "succeeded", "failed", "cancelled", "rolled_back":
	default:
		return Page{}, auth.ErrInvalid
	}
	clean, err := ValidateTaskFilter(f)
	if err != nil {
		return Page{}, err
	}
	return s.repo.TaskPageFiltered(ctx, limit, offset, state, clean)
}
func (s *Service) Summary(ctx context.Context) (Summary, error) { return s.repo.TaskSummary(ctx) }
