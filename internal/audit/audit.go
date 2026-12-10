// Package audit defines the read-only audit log boundary.
package audit

import (
	"context"
	"errors"
	"strings"
	"time"
	"unicode"
)

var ErrInvalidFilter = errors.New("invalid audit filter")

type Record struct {
	ID           string
	ActorID      string
	Actor        string
	Action       string
	ResourceType string
	TargetUserID string
	ResourceID   string
	SourceIP     string
	CreatedAt    string
}

type Filter struct {
	Actor        string
	Action       string
	ResourceType string
	Query        string
	Since        string
	Until        string
}

type Repository interface {
	AuditLogs(context.Context, int, string, string) ([]Record, error)
}

type FilterRepository interface {
	AuditLogsFiltered(context.Context, int, string, string, Filter) ([]Record, error)
}

func printable(v string, max int) bool {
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

func parseTime(raw string) (string, time.Time, error) {
	if raw == "" {
		return "", time.Time{}, nil
	}
	t, err := time.Parse(time.RFC3339Nano, raw)
	if err != nil {
		return "", time.Time{}, ErrInvalidFilter
	}
	utc := t.UTC()
	return utc.Format("2006-01-02T15:04:05.000000000Z"), utc, nil
}

func ValidateFilter(f Filter) (Filter, error) {
	f.Actor = strings.TrimSpace(f.Actor)
	f.Action = strings.TrimSpace(f.Action)
	f.ResourceType = strings.TrimSpace(f.ResourceType)
	f.Query = strings.TrimSpace(f.Query)
	f.Since = strings.TrimSpace(f.Since)
	f.Until = strings.TrimSpace(f.Until)
	if !printable(f.Actor, 128) || !printable(f.Action, 128) || !printable(f.ResourceType, 64) || !printable(f.Query, 128) {
		return Filter{}, ErrInvalidFilter
	}
	var sinceTime, untilTime time.Time
	var err error
	if f.Since, sinceTime, err = parseTime(f.Since); err != nil {
		return Filter{}, err
	}
	if f.Until, untilTime, err = parseTime(f.Until); err != nil {
		return Filter{}, err
	}
	if !sinceTime.IsZero() && !untilTime.IsZero() && untilTime.Before(sinceTime) {
		return Filter{}, ErrInvalidFilter
	}
	return f, nil
}
