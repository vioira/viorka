package subscription

import (
	"encoding/hex"
	"net/url"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/vioira/viorka/internal/auth"
)

const (
	MaxMemberTags        = 100
	MaxMemberTagNameLen  = 32
	MaxMemberTagsPerUser = 20
	MaxBatchTagMembers   = 200
)

var validMemberTagTones = []string{"neutral", "success", "info", "warning", "danger"}

type MemberTag struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Tone        string `json:"tone" enum:"neutral,success,info,warning,danger"`
	MemberCount int    `json:"member_count,omitempty"`
	CreatedAt   string `json:"created_at,omitempty"`
}

type MemberTagList struct {
	Items []MemberTag `json:"items"`
}

type MemberTagEdit struct {
	Name string `json:"name" minLength:"1" maxLength:"32"`
	Tone string `json:"tone" enum:"neutral,success,info,warning,danger"`
}

type MemberTagsUpdateRequest struct {
	TagIDs []string `json:"tag_ids" maxItems:"20"`
}

type MemberBatchTagsRequest struct {
	MemberIDs    []string `json:"member_ids" minItems:"1" maxItems:"200"`
	AddTagIDs    []string `json:"add_tag_ids,omitempty" maxItems:"20"`
	RemoveTagIDs []string `json:"remove_tag_ids,omitempty" maxItems:"20"`
}

type MemberBatchTagsResponse struct {
	UpdatedCount int `json:"updated_count"`
}

type MemberListQuery struct {
	Query    string
	Status   string
	TagIDs   []string
	TagMode  string
	Untagged bool
	After    string
	Limit    int
}

func ValidMemberTagTone(tone string) bool {
	return slices.Contains(validMemberTagTones, tone)
}

func ValidateMemberTagEdit(in MemberTagEdit) (string, string, error) {
	name := strings.TrimSpace(in.Name)
	runeCount := utf8.RuneCountInString(name)
	if runeCount < 1 || runeCount > MaxMemberTagNameLen || strings.IndexFunc(name, unicode.IsControl) >= 0 {
		return "", "", ErrInvalid
	}
	tone := strings.TrimSpace(in.Tone)
	if tone == "" {
		tone = "neutral"
	}
	if !ValidMemberTagTone(tone) {
		return "", "", ErrInvalid
	}
	return name, tone, nil
}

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
	OwnerRetired bool              `json:"owner_retired,omitempty"`
	ID           string            `json:"id"`
	Name         string            `json:"name"`
	Revoked      bool              `json:"revoked"`
	Port         int               `json:"mihomo_port"`
	Version      int64             `json:"version"`
	RuleIDs      []string          `json:"rule_ids"`
	CreatedAt    string            `json:"created_at"`
	UpdatedAt    string            `json:"updated_at"`
	LastAccess   *AccessSummary    `json:"last_access,omitempty"`
	Services     []MemberGrantView `json:"services"`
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
	Tags                []MemberTag      `json:"tags"`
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
	Tags              []MemberTag             `json:"tags"`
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
	TagIDs            []string                   `json:"tag_ids,omitempty" maxItems:"20"`
	Subscription      *MemberOnboardSubscription `json:"subscription,omitempty"`
}

type MemberOnboardResponse struct {
	Member     MemberDetail      `json:"member"`
	URL        string            `json:"url,omitempty"`
	FormatURLs map[string]string `json:"format_urls,omitempty"`
}

type MemberProfileRequest struct {
	Version  int64  `json:"version"`
	Username string `json:"username"`
	Email    string `json:"email"`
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
