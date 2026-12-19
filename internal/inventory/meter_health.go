package inventory

import "time"

// MeterHealth describes the currently assigned counter. UsedBytes belongs to
// the user's whole quota bucket and must not be summed across services.
type MeterHealth struct {
	UserID    string     `json:"user_id"`
	Username  string     `json:"username"`
	EngineID  string     `json:"engine_id"`
	Engine    string     `json:"engine"`
	ServiceID string     `json:"service_id"`
	Kind      string     `json:"kind" enum:"subscription,relay"`
	Required  bool       `json:"required"`
	State     string     `json:"state" enum:"normal,waiting,expiring,expired,error"`
	Reason    string     `json:"reason,omitempty" enum:"restore_pending,grant_failed,meter_disabled,counter_gap,invalid_sample,period_changed,permission_denied,unsupported,table_error"`
	SampledAt *time.Time `json:"sampled_at,omitempty"`
	ExpiresAt *time.Time `json:"expires_at,omitempty"`
	UsedBytes string     `json:"used_bytes"`
}

type MeterHealthPage struct {
	CheckedAt     time.Time     `json:"checked_at"`
	NextChangeAt  *time.Time    `json:"next_change_at,omitempty"`
	Expiring      int           `json:"expiring"`
	Expired       int           `json:"expired"`
	AffectedUsers int           `json:"affected_users"`
	AffectedLines int           `json:"affected_lines"`
	Items         []MeterHealth `json:"items"`
	Total         int           `json:"total"`
}
