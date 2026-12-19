package auth

import (
	"context"
	"strings"
	"time"
	"unicode"
)

type QuotaConfig struct {
	LimitBytes int64  `json:"limit_bytes" minimum:"0" maximum:"9007199254740991"`
	ResetDay   int    `json:"reset_day" minimum:"1" maximum:"31"`
	ExpiresAt  string `json:"expires_at" maxLength:"10"`
}

type MemberQuota struct {
	QuotaConfig
	UsedBytes int64  `json:"used_bytes"`
	Status    string `json:"status" enum:"active,exhausted,expired"`
}

type AllocationInput struct {
	RelayQuota        QuotaConfig `json:"relay_quota"`
	SubscriptionQuota QuotaConfig `json:"subscription_quota"`
	RelayRouteIDs     []string    `json:"relay_route_ids" maxItems:"100"`
}

type MemberEdit struct {
	Version int64 `json:"version" minimum:"1"`
	AllocationInput
}

type MemberAccessSummary struct {
	At     string `json:"at"`
	Format string `json:"format"`
	Result string `json:"result"`
}

// ServiceConnectivity describes observations, independently of export eligibility.
// A passed probe covers only the public transport, never user authentication.
type ServiceConnectivity struct {
	RuntimeStatus        string `json:"runtime_status,omitempty" doc:"引擎最近上报的运行状态，不代表公网连通性"`
	NodeOffline          bool   `json:"node_offline,omitempty"`
	ExternalConnectivity string `json:"external_connectivity,omitempty" enum:"unverified,pending,passed,stale,failed,unavailable" doc:"公网入口探测状态，仅验证 TCP 建连或 QUIC 响应"`
	VerifiedAt           string `json:"verified_at,omitempty" doc:"对应公网入口上次验证通过的时间"`
	ProbeDetail          string `json:"probe_detail,omitempty" doc:"公网检测失败或重试的原因代码"`
}

type MemberService struct {
	ServiceConnectivity
	EntryType           string   `json:"entry_type"`
	LandingName         string   `json:"landing_name,omitempty"`
	SharedUsers         bool     `json:"shared_users,omitempty"`
	EngineID            string   `json:"engine_id"`
	MeterSampledAt      string   `json:"meter_sampled_at,omitempty"`
	GrantVersion        int64    `json:"grant_version,omitempty"`
	ID                  string   `json:"id"`
	Name                string   `json:"name"`
	NodeName            string   `json:"node_name"`
	NodeCountryCode     string   `json:"node_country_code,omitempty"`
	Engine              string   `json:"engine,omitempty"`
	Protocol            string   `json:"protocol,omitempty"`
	PublicHost          string   `json:"public_host,omitempty"`
	PublicPort          int      `json:"public_port,omitempty"`
	UsedBytes           int64    `json:"used_bytes,omitempty"`
	IncompatibleFormats []string `json:"incompatible_formats,omitempty"`
	SingBoxMinVersion   string   `json:"sing_box_min_version,omitempty"`
	Status              string   `json:"status"`
	Reason              string   `json:"reason,omitempty"`
}

type MemberSubscription struct {
	Services   []MemberService      `json:"services"`
	ID         string               `json:"id"`
	Name       string               `json:"name"`
	Revoked    bool                 `json:"revoked,omitempty"`
	URL        string               `json:"url,omitempty"`
	FormatURLs map[string]string    `json:"format_urls,omitempty"`
	LastAccess *MemberAccessSummary `json:"last_access,omitempty"`
}
type MemberRelay struct {
	ServiceConnectivity
	EntryEngineID       string   `json:"-"`
	SharedLanding       bool     `json:"-"`
	ConnectionEngineID  string   `json:"connection_engine_id,omitempty"`
	ID                  string   `json:"id"`
	Name                string   `json:"name"`
	NodeName            string   `json:"node_name,omitempty"`
	NodeCountryCode     string   `json:"node_country_code,omitempty"`
	PublicHost          string   `json:"public_host"`
	PublicPort          int      `json:"public_port"`
	LandingName         string   `json:"landing_name,omitempty"`
	LandingNodeName     string   `json:"landing_node_name,omitempty"`
	LandingCountryCode  string   `json:"landing_country_code,omitempty"`
	LandingEngineID     string   `json:"-"`
	LandingServiceID    string   `json:"-"`
	Protocol            string   `json:"protocol,omitempty"`
	IncompatibleFormats []string `json:"incompatible_formats,omitempty"`
	SingBoxMinVersion   string   `json:"sing_box_min_version,omitempty"`
	MeterSampledAt      string   `json:"meter_sampled_at,omitempty"`
	Status              string   `json:"status,omitempty"`
	Reason              string   `json:"reason,omitempty"`
}
type MemberAllocation struct {
	Version           int64               `json:"version"`
	RelayQuota        MemberQuota         `json:"relay_quota"`
	SubscriptionQuota MemberQuota         `json:"subscription_quota"`
	RelayRouteIDs     []string            `json:"relay_route_ids"`
	RelayRoutes       []MemberRelay       `json:"relay_routes"`
	Subscription      *MemberSubscription `json:"subscription,omitempty"`
}

type MemberPortal struct {
	Username   string `json:"username"`
	ServerTime string `json:"server_time,omitempty"`
	MemberAllocation
}

func (v AllocationInput) Validate() error {
	for _, quota := range []QuotaConfig{v.RelayQuota, v.SubscriptionQuota} {
		if quota.LimitBytes < 0 || quota.LimitBytes > 9007199254740991 || quota.ResetDay < 1 || quota.ResetDay > 31 {
			return ErrInvalid
		}
		if quota.ExpiresAt != "" {
			if _, err := time.Parse(time.DateOnly, quota.ExpiresAt); err != nil {
				return ErrInvalid
			}
		}
	}
	if len(v.RelayRouteIDs) > 100 {
		return ErrInvalid
	}
	seen := map[string]bool{}
	for _, id := range v.RelayRouteIDs {
		if id == "" || len(id) > 128 || seen[id] || strings.IndexFunc(id, unicode.IsControl) >= 0 {
			return ErrInvalid
		}
		seen[id] = true
	}
	return nil
}

func (s *Service) UpdateMemberAllocation(ctx context.Context, actor, id string, input MemberEdit) (MemberAllocation, error) {
	if input.Version < 1 {
		return MemberAllocation{}, ErrInvalid
	}
	if err := input.AllocationInput.Validate(); err != nil {
		return MemberAllocation{}, err
	}
	return s.repo.UpdateMemberAllocation(ctx, actor, id, input)
}

func (s *Service) SetMemberDisabled(ctx context.Context, actor, id string, version int64, disabled bool) error {
	if version < 1 || strings.TrimSpace(id) == "" {
		return ErrInvalid
	}
	return s.repo.SetMemberDisabled(ctx, actor, id, version, disabled)
}
