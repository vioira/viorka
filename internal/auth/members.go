package auth

import (
	"context"
	"strings"
	"time"
	"unicode"

	"golang.org/x/crypto/bcrypt"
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

type MemberService struct {
	SharedUsers    bool   `json:"shared_users,omitempty"`
	EngineID       string `json:"engine_id"`
	MeterSampledAt string `json:"meter_sampled_at,omitempty"`
	GrantVersion   int64  `json:"grant_version,omitempty"`
	ID             string `json:"id"`
	Name           string `json:"name"`
	NodeName       string `json:"node_name"`
	Protocol       string `json:"protocol,omitempty"`
	PublicHost     string `json:"public_host,omitempty"`
	PublicPort     int    `json:"public_port,omitempty"`
	Status         string `json:"status"`
	Reason         string `json:"reason,omitempty"`
}

type MemberSubscription struct {
	Services   []MemberService   `json:"services"`
	ID         string            `json:"id"`
	Name       string            `json:"name"`
	Revoked    bool              `json:"revoked,omitempty"`
	URL        string            `json:"url,omitempty"`
	FormatURLs map[string]string `json:"format_urls,omitempty"`
}
type MemberRelay struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	PublicHost  string `json:"public_host"`
	PublicPort  int    `json:"public_port"`
	LandingName string `json:"landing_name,omitempty"`
	Status      string `json:"status,omitempty"`
	Reason      string `json:"reason,omitempty"`
}
type MemberAllocation struct {
	Version           int64               `json:"version"`
	RelayQuota        MemberQuota         `json:"relay_quota"`
	SubscriptionQuota MemberQuota         `json:"subscription_quota"`
	RelayRouteIDs     []string            `json:"relay_route_ids"`
	RelayRoutes       []MemberRelay       `json:"relay_routes"`
	Subscription      *MemberSubscription `json:"subscription,omitempty"`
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

func (s *Service) MemberAllocation(ctx context.Context, actor, id string) (MemberAllocation, error) {
	return s.repo.MemberAllocation(ctx, actor, id)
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

func (s *Service) HashMemberPassword(ctx context.Context, password string) (string, error) {
	if len(password) < 12 || len(password) > 72 {
		return "", ErrInvalid
	}
	select {
	case s.slots <- struct{}{}:
		defer func() { <-s.slots }()
	case <-ctx.Done():
		return "", ctx.Err()
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return "", err
	}
	return string(hash), nil
}
