package settings

import (
	"context"
	"slices"
	"strings"

	"github.com/vioira/viorka/internal/auth"
	v1 "github.com/vioira/viorka/protocol/v1"
)

type Config struct {
	TCPProbeConcurrency            int      `json:"tcp_probe_concurrency" required:"false" minimum:"1" maximum:"30" default:"8" doc:"Maximum parallel probes per node. Omit to keep the current setting."`
	TCPProbeLowResourceConcurrency int      `json:"tcp_probe_low_resource_concurrency" required:"false" minimum:"1" maximum:"30" default:"2" doc:"Maximum parallel probes per node in low-resource mode. Omit to keep the current setting."`
	TCPProbeDisplayTargets         []string `json:"tcp_probe_display_targets" required:"false" maxItems:"8" doc:"Null follows the first three targets. An array selects global target addresses for node lists."`
	TCPProbeNames                  []string `json:"tcp_probe_names,omitempty" maxItems:"30"`
	TCPProbeTargets                []string `json:"tcp_probe_targets,omitempty" maxItems:"30"`
	Revision                       int      `json:"revision"`
	PanelName                      string   `json:"panel_name"`
	PublicOrigin                   string   `json:"public_origin"`
	HeartbeatTimeoutSeconds        int      `json:"heartbeat_timeout_seconds" minimum:"60" maximum:"3600" default:"60"`
	RealtimeUpdates                bool     `json:"realtime_updates"`
	OfflineAlertMinutes            int      `json:"offline_alert_minutes" enum:"0,5,6,7,8,9,10,15,20,25,30,60"`
	SubscriptionPortalHeader       bool     `json:"subscription_portal_header" required:"false"`
	AutoBackup                     bool     `json:"auto_backup"`
}
type Notification struct {
	NodeName  string `json:"node_name"`
	Title     string `json:"title"`
	EventKind string `json:"event_kind" enum:"trigger,repeat,recovery,engine,backup,quota,security,rental"`
	ID        string `json:"id"`
	NodeID    string `json:"node_id"`
	CreatedAt string `json:"created_at"`
	Message   string `json:"message"`
	Read      bool   `json:"read"`
}
type Repository interface {
	AgentUserAgentPolicy(context.Context) (AgentUserAgentPolicy, error)
	AgentUserAgentStats(context.Context, AgentUserAgentPolicy) (AgentUserAgentStats, error)
	SaveAgentUserAgent(context.Context, string, AgentUserAgentEdit) error
	Turnstile(context.Context) (TurnstileConfig, error)
	SaveTurnstile(context.Context, string, TurnstileConfig, string) (TurnstileConfig, error)
	RealtimeUpdates(context.Context) (bool, error)
	TCPProbeDisplayTargets(context.Context) ([]string, error)
	InitSettings(context.Context, string) error
	Settings(context.Context) (Config, error)
	SaveSettings(context.Context, string, Config) error
	Notifications(context.Context, string) ([]Notification, error)
	SetNotificationRead(context.Context, string, string, bool) error
	MarkNotificationsRead(context.Context, string, []string) error
}
type Service struct{ repo Repository }

func New(repo Repository) *Service                         { return &Service{repo: repo} }
func (s *Service) Get(ctx context.Context) (Config, error) { return s.repo.Settings(ctx) }
func (s *Service) RealtimeUpdates(ctx context.Context) (bool, error) {
	return s.repo.RealtimeUpdates(ctx)
}
func (s *Service) TCPProbeDisplayTargets(ctx context.Context) ([]string, error) {
	return s.repo.TCPProbeDisplayTargets(ctx)
}
func (s *Service) Notifications(ctx context.Context, user string) ([]Notification, error) {
	return s.repo.Notifications(ctx, user)
}

// NormalizeOrigin additionally allows loopback HTTP for local Panel development.
// Such addresses must never be offered to the Agent or the installer.
func NormalizeOrigin(origin string) (string, bool) {
	if strings.HasPrefix(origin, "http://") {
		return v1.LoopbackOrigin(origin)
	}
	return v1.PanelOrigin(origin)
}

func ValidOrigin(origin string) bool {
	_, ok := NormalizeOrigin(origin)
	return ok
}

func (s *Service) Save(ctx context.Context, actor string, v Config) (Config, error) {
	if !v.ValidProbeConcurrency() || !v.ValidTCPProbes() {
		return Config{}, auth.ErrInvalid
	}
	switch v.OfflineAlertMinutes {
	case 0, 5, 6, 7, 8, 9, 10, 15, 20, 25, 30, 60:
	default:
		return Config{}, auth.ErrInvalid
	}
	v.PanelName = strings.TrimSpace(v.PanelName)
	origin, ok := NormalizeOrigin(v.PublicOrigin)
	if v.Revision < 1 || len(v.PanelName) < 1 || len(v.PanelName) > 128 || !ok || (v.HeartbeatTimeoutSeconds < 60 || v.HeartbeatTimeoutSeconds > 3600) {
		return Config{}, auth.ErrInvalid
	}
	v.PublicOrigin = origin
	if err := s.repo.SaveSettings(ctx, actor, v); err != nil {
		return Config{}, err
	}
	v.Revision++
	return v, nil
}

func (v Config) ValidProbeConcurrency() bool {
	return v.TCPProbeConcurrency >= 1 && v.TCPProbeConcurrency <= v1.MaxTCPProbeConcurrency &&
		v.TCPProbeLowResourceConcurrency >= 1 && v.TCPProbeLowResourceConcurrency <= v1.MaxTCPProbeConcurrency
}

func (s *Service) SetNotificationRead(ctx context.Context, user, id string, read bool) error {
	if id == "" || len(id) > 128 {
		return auth.ErrInvalid
	}
	return s.repo.SetNotificationRead(ctx, user, id, read)
}

func (s *Service) MarkNotificationsRead(ctx context.Context, user string, ids []string) error {
	if len(ids) == 0 || len(ids) > 100 {
		return auth.ErrInvalid
	}
	seen := make(map[string]bool, len(ids))
	for _, id := range ids {
		if id == "" || len(id) > 128 || seen[id] {
			return auth.ErrInvalid
		}
		seen[id] = true
	}
	return s.repo.MarkNotificationsRead(ctx, user, ids)
}

// ValidTCPProbes validates both the managed targets and the optional list selection.
func (v Config) ValidTCPProbes() bool {
	if v1.ValidateTCPProbeTargets(v.TCPProbeTargets) != nil || v1.ValidateTCPProbeNames(v.TCPProbeTargets, v.TCPProbeNames) != nil || len(v.TCPProbeDisplayTargets) > 8 || v1.ValidateTCPProbeTargets(v.TCPProbeDisplayTargets) != nil {
		return false
	}
	for _, target := range v.TCPProbeDisplayTargets {
		if !slices.ContainsFunc(v.TCPProbeTargets, func(address string) bool { return v1.SameProbeTarget(address, target) }) {
			return false
		}
	}
	return true
}
