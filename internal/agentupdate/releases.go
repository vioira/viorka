// Package agentupdate reads the official stable release and schedules node updates.
package agentupdate

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/vioira/viorka/internal/platform/githubrelease"
	v1 "github.com/vioira/viorka/protocol/v1"
)

// Probe-only releases also carry signatures. Only builds with an independent
// update supervisor can receive an update or reconcile a pending receipt.
var managedArchitectures = [...]string{"amd64", "arm64"}

func Supported(h v1.Hello) bool {
	return h.OS == "linux" && slices.Contains(managedArchitectures[:], h.Arch) && slices.Contains(h.Capabilities, v1.AgentUpdateCapability)
}

// TaskInfo is the immutable, public target recorded when the task is submitted.
type TaskInfo struct {
	Delivery *v1.UpdateDelivery `json:"delivery,omitempty"`
	Target   v1.AgentUpdate     `json:"target"`
	From     string             `json:"from"`
	Source   string             `json:"source" enum:"manual,auto,rollout"`
}

type RecentUpdate struct {
	ID         string               `json:"id"`
	Version    string               `json:"version"`
	State      string               `json:"state"`
	UpdatedAt  string               `json:"updated_at"`
	ErrorCode  string               `json:"error_code"`
	Diagnostic *v1.UpdateDiagnostic `json:"update_diagnostic,omitempty"`
}
type AgentUpdateStatus struct {
	Proxy           string          `json:"proxy"`
	DeliveryCapable bool            `json:"delivery_capable"`
	Recent          *RecentUpdate   `json:"recent,omitempty"`
	Auto            bool            `json:"auto_update"`
	Capable         bool            `json:"capable"`
	Online          bool            `json:"online"`
	Current         string          `json:"current_version"`
	Target          *v1.AgentUpdate `json:"target,omitempty"`
	CheckedAt       string          `json:"checked_at,omitempty"`
	Available       bool            `json:"available"`
	ActiveTask      string          `json:"active_task,omitempty"`
}

type repository interface {
	SaveAgentReleases(context.Context, map[string]v1.AgentUpdate) error
	ScheduleAgentUpdate(context.Context, string) (string, error)
	AdvanceAgentRollout(context.Context, Observe) error
}

func Run(ctx context.Context, repo repository, client *githubrelease.Client, observe Observe) {
	tick := time.NewTicker(15 * time.Second)
	defer tick.Stop()
	var next time.Time
	var cursor string
	for ctx.Err() == nil {
		if !time.Now().Before(next) {
			assets, err := fetch(ctx, client)
			if err == nil {
				err = repo.SaveAgentReleases(ctx, assets)
			}
			next = time.Now().Add(time.Hour)
			if err != nil && ctx.Err() == nil {
				slog.Warn("Agent release check failed", "error", err)
				next = time.Now().Add(5 * time.Minute)
			}
		}
		work, cancel := context.WithTimeout(ctx, 5*time.Second)
		if err := repo.AdvanceAgentRollout(work, observe); err != nil && ctx.Err() == nil {
            slog.Error("Agent rollout scheduling failed", "error", err)
        }
        cancel()
        work, cancel = context.WithTimeout(ctx, 5*time.Second)
        var err error
        cursor, err = repo.ScheduleAgentUpdate(work, cursor)
		cancel()
		if err != nil && ctx.Err() == nil {
			slog.Error("Agent update scheduling failed", "error", err)
		}
		select {
		case <-tick.C:
		case <-ctx.Done():
			return
		}
	}
}
func fetch(ctx context.Context, c *githubrelease.Client) (map[string]v1.AgentUpdate, error) {
	var r struct {
		Tag               string `json:"tag_name"`
		Draft, Prerelease bool
		Assets            []struct{ Name, Digest string }
	}
	if err := c.Get(ctx, "vioira/viorka-agent/releases/latest", 2<<20, &r); err != nil {
		return nil, err
	}
	if r.Draft || r.Prerelease {
		return nil, errors.New("unstable release")
	}
	digests := map[string]string{}
	for _, a := range r.Assets {
		digests[a.Name] = a.Digest
	}
	result := map[string]v1.AgentUpdate{}
	for _, arch := range managedArchitectures {
		name := "viorka-agent-linux-" + arch
		digest, ok := strings.CutPrefix(digests[name], "sha256:")
		target := v1.AgentUpdate{Version: r.Tag, SHA256: digest}
		if _, signed := digests[name+".sig"]; signed && ok && target.Valid() {
			result[arch] = target
		}
	}
	if len(result) == 0 {
		return nil, errors.New("no signed stable Agent release assets")
	}
	return result, nil
}
