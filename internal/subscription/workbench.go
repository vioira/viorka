package subscription

import (
	"encoding/hex"
	"net/url"

	"github.com/vioira/viorka/internal/auth"
)

type MemberCounts struct {
	All       int `json:"all"`
	Healthy   int `json:"healthy"`
	Attention int `json:"attention"`
	Quota     int `json:"quota"`
	Inactive  int `json:"inactive"`
}

type MemberGrantView struct {
	ServiceView
	ObservedVersion int64 `json:"observed_version,omitempty"`
	UsedBytes       int64 `json:"used_bytes"`
}

type MemberSubscriptionView struct {
	ID         string            `json:"id"`
	Name       string            `json:"name"`
	Revoked    bool              `json:"revoked"`
	Port       int               `json:"mihomo_port"`
	Version    int64             `json:"version"`
	RuleIDs    []string          `json:"rule_ids"`
	CreatedAt  string            `json:"created_at"`
	UpdatedAt  string            `json:"updated_at"`
	LastAccess *AccessSummary    `json:"last_access,omitempty"`
	Services   []MemberGrantView `json:"services"`
}

type MemberSummary struct {
	ID                  string           `json:"id"`
	Username            string           `json:"username"`
	Email               string           `json:"email"`
	Disabled            bool             `json:"disabled"`
	CreatedAt           string           `json:"created_at"`
	Version             int64            `json:"version"`
	Category            string           `json:"category" enum:"healthy,attention,quota,inactive"`
	RelayQuota          auth.MemberQuota `json:"relay_quota"`
	SubscriptionQuota   auth.MemberQuota `json:"subscription_quota"`
	RelayCount          int              `json:"relay_count"`
	HasSubscription     bool             `json:"has_subscription"`
	SubscriptionID      string           `json:"subscription_id,omitempty"`
	SubscriptionRevoked bool             `json:"subscription_revoked,omitempty"`
	ServiceTotal        int              `json:"service_total"`
	ServiceAvailable    int              `json:"service_available"`
	ServicePending      int              `json:"service_pending"`
	ServiceAttention    int              `json:"service_attention"`
	LastAccess          *AccessSummary   `json:"last_access,omitempty"`
}

type MemberList struct {
	Items      []MemberSummary `json:"items"`
	Counts     MemberCounts    `json:"counts"`
	NextCursor string          `json:"next_cursor"`
}

type MemberDetail struct {
	ID                string                  `json:"id"`
	Username          string                  `json:"username"`
	Email             string                  `json:"email"`
	Disabled          bool                    `json:"disabled"`
	CreatedAt         string                  `json:"created_at"`
	Version           int64                   `json:"version"`
	Category          string                  `json:"category" enum:"healthy,attention,quota,inactive"`
	RelayQuota        auth.MemberQuota        `json:"relay_quota"`
	SubscriptionQuota auth.MemberQuota        `json:"subscription_quota"`
	RelayRouteIDs     []string                `json:"relay_route_ids"`
	RelayRoutes       []auth.MemberRelay      `json:"relay_routes"`
	Subscription      *MemberSubscriptionView `json:"subscription,omitempty"`
}

type MemberOnboardSubscription struct {
	Activate bool         `json:"activate"`
	Name     string       `json:"name,omitempty" maxLength:"128"`
	Port     int          `json:"mihomo_port,omitempty" minimum:"0" maximum:"65535"`
	RuleIDs  []string     `json:"rule_ids,omitempty" maxItems:"100"`
	Services []ServiceRef `json:"services,omitempty" maxItems:"100"`
}

type MemberOnboardRequest struct {
	Username          string                     `json:"username" minLength:"1" maxLength:"64"`
	Email             string                     `json:"email,omitempty" maxLength:"254"`
	RelayQuota        auth.QuotaConfig           `json:"relay_quota"`
	SubscriptionQuota auth.QuotaConfig           `json:"subscription_quota"`
	RelayRouteIDs     []string                   `json:"relay_route_ids,omitempty" maxItems:"100"`
	Subscription      *MemberOnboardSubscription `json:"subscription,omitempty"`
}

type MemberOnboardResponse struct {
	Member     MemberDetail      `json:"member"`
	URL        string            `json:"url,omitempty"`
	FormatURLs map[string]string `json:"format_urls,omitempty"`
}

type MemberStatusRequest struct {
	Version  int64 `json:"version" minimum:"1"`
	Disabled bool  `json:"disabled"`
}

type MemberActivateSubscriptionRequest struct {
	Name     string       `json:"name,omitempty" maxLength:"128"`
	Port     int          `json:"mihomo_port,omitempty" minimum:"0" maximum:"65535"`
	RuleIDs  []string     `json:"rule_ids,omitempty" maxItems:"100"`
	Services []ServiceRef `json:"services,omitempty" maxItems:"100"`
}

type MemberGrantAddRequest struct {
	ServiceRef
}

type MemberLockdownRequest struct {
	Version int64 `json:"version" minimum:"1"`
}

type MemberLockdownResponse struct {
	Member       MemberDetail      `json:"member"`
	URL          string            `json:"url"`
	FormatURLs   map[string]string `json:"format_urls"`
	RotatedCount int               `json:"rotated_count"`
}

func ValidToken(token string) bool {
	if len(token) != 64 {
		return false
	}
	_, err := hex.DecodeString(token)
	return err == nil
}

// DownloadLinks returns relative links for the current enabled distribution rules.
func DownloadLinks(token string, rules []Rule) (string, map[string]string) {
	base := "/api/v1/subscription-links/" + token
	formats := make(map[string]string)
	for _, rule := range rules {
		if rule.Enabled {
			formats[rule.Format] = base + "?" + url.Values{"format": {rule.Format}}.Encode()
		}
	}
	return base, formats
}
