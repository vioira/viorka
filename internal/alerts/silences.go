package alerts

import (
	"time"

	"github.com/vioira/viorka/internal/auth"
)

type Silence struct {
	ID         string    `json:"id"`
	Name       string    `json:"name"`
	RuleID     string    `json:"rule_id,omitempty"`
	StartsAt   time.Time `json:"starts_at"`
	EndsAt     time.Time `json:"ends_at"`
	Recurrence string    `json:"recurrence" enum:"once,daily,weekly"`
}

func (s Silence) period() time.Duration {
	switch s.Recurrence {
	case "daily":
		return 24 * time.Hour
	case "weekly":
		return 7 * 24 * time.Hour
	}
	return 0
}
func validateSilences(silences []Silence, rules map[string]bool) error {
	seen := map[string]bool{}
	if len(silences) > 64 {
		return auth.ErrInvalid
	}
	for _, s := range silences {
		if !named(s.ID, s.Name) || seen[s.ID] || s.RuleID != "" && !rules[s.RuleID] || s.StartsAt.IsZero() || !s.EndsAt.After(s.StartsAt) {
			return auth.ErrInvalid
		}
		d := s.period()
		if d == 0 && s.Recurrence != "once" || d > 0 && s.EndsAt.Sub(s.StartsAt) > d {
			return auth.ErrInvalid
		}
		seen[s.ID] = true
	}
	return nil
}
func (c Config) Silenced(rule string, t time.Time) bool {
	for _, s := range c.Silences {
		if s.RuleID != "" && s.RuleID != rule || t.Before(s.StartsAt) {
			continue
		}
		elapsed := t.Sub(s.StartsAt)
		if p := s.period(); p != 0 {
			elapsed %= p
		}
		if elapsed < s.EndsAt.Sub(s.StartsAt) {
			return true
		}
	}
	return false
}
