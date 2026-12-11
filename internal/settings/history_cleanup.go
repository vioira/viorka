package settings

import (
	"context"
	"slices"
	"time"

	"github.com/vioira/viorka/internal/auth"
)

const TaskHistory = "tasks"
const AuditHistory = "audit-logs"

type CleanupPolicy struct {
	Revision      int64    `json:"revision" minimum:"1"`
	Enabled       bool     `json:"enabled"`
	RetentionDays int      `json:"retention_days" minimum:"1" maximum:"36500"`
	KeepCount     int      `json:"keep_count" minimum:"0" maximum:"2147483647" doc:"Minimum eligible records to retain across the selected scope. Zero disables the count limit."`
	Frequency     string   `json:"frequency" enum:"hourly,daily"`
	HourUTC       int      `json:"hour_utc" minimum:"0" maximum:"23"`
	Kinds         []string `json:"kinds" doc:"Task operations or audit origins according to the policy ID."`
	States        []string `json:"states,omitempty" doc:"Terminal task states. Omit for audit logs."`
}

type CleanupStatus struct {
	Policy      CleanupPolicy `json:"policy"`
	NextRun     *time.Time    `json:"next_run,omitempty"`
	LastRun     *time.Time    `json:"last_run,omitempty"`
	LastResult  string        `json:"last_result" enum:"never,succeeded,failed"`
	LastDeleted int64         `json:"last_deleted"`
}

type CleanupPreview struct {
	Cutoff   time.Time `json:"cutoff"`
	Expired  int64     `json:"expired"`
	Eligible int64     `json:"eligible" doc:"All expired records removable after applying the minimum count, before the per-run batch limit."`
}

type CleanupRepository interface {
	CleanupStatus(context.Context, string) (CleanupStatus, error)
	SaveCleanupPolicy(context.Context, string, string, CleanupPolicy) (CleanupStatus, error)
	PreviewCleanup(context.Context, string, CleanupPolicy) (CleanupPreview, error)
}

func validSelection(values []string, allowed ...string) bool {
	if len(values) == 0 || len(values) > len(allowed) {
		return false
	}
	for i, v := range values {
		if !slices.Contains(allowed, v) || slices.Contains(values[:i], v) {
			return false
		}
	}
	return true
}

func (p CleanupPolicy) Validate(scope string) error {
	if p.Revision < 1 || p.RetentionDays < 1 || p.RetentionDays > 36500 || p.KeepCount < 0 || p.KeepCount > 2147483647 ||
		(p.Frequency != "hourly" && p.Frequency != "daily") || p.HourUTC < 0 || p.HourUTC > 23 {
		return auth.ErrInvalid
	}
	switch scope {
	case TaskHistory:
		if validSelection(p.Kinds, "node.inspect", "traffic.calibrate", "agent.update") && validSelection(p.States, "succeeded", "failed", "cancelled", "rolled_back") {
			return nil
		}
	case AuditHistory:
		if validSelection(p.Kinds, "system", "user") && len(p.States) == 0 {
			return nil
		}
	}
	return auth.ErrInvalid
}

func (p CleanupPolicy) Next(after time.Time) int64 {
	if !p.Enabled {
		return 0
	}
	hour := after.UTC().Truncate(time.Hour)
	if p.Frequency == "hourly" {
		return hour.Add(time.Hour).Unix()
	}
	next := hour.Truncate(24 * time.Hour).Add(time.Duration(p.HourUTC) * time.Hour)
	if !next.After(after) {
		next = next.Add(24 * time.Hour)
	}
	return next.Unix()
}
