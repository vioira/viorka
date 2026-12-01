package auth

import (
	"context"
	"net/mail"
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
	SubscriptionIDs   []string    `json:"subscription_ids" maxItems:"100"`
}

type MemberEdit struct {
	Version int64 `json:"version" minimum:"1"`
	AllocationInput
}

type MemberCreate struct {
	Username string `json:"username" minLength:"1" maxLength:"64"`
	Password string `json:"password" minLength:"12" maxLength:"72"`
	Email    string `json:"email,omitempty" maxLength:"254"`
	AllocationInput
}

type MemberSubscription struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	URL  string `json:"url,omitempty"`
}
type MemberRelay struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	PublicHost string `json:"public_host"`
	PublicPort int    `json:"public_port"`
}
type MemberAllocation struct {
	Version           int64                `json:"version"`
	RelayQuota        MemberQuota          `json:"relay_quota"`
	SubscriptionQuota MemberQuota          `json:"subscription_quota"`
	RelayRouteIDs     []string             `json:"relay_route_ids"`
	RelayRoutes       []MemberRelay        `json:"relay_routes"`
	Subscriptions     []MemberSubscription `json:"subscriptions"`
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
	for _, ids := range [][]string{v.RelayRouteIDs, v.SubscriptionIDs} {
		if len(ids) > 100 {
			return ErrInvalid
		}
		seen := map[string]bool{}
		for _, id := range ids {
			if id == "" || len(id) > 128 || seen[id] || strings.IndexFunc(id, unicode.IsControl) >= 0 {
				return ErrInvalid
			}
			seen[id] = true
		}
	}
	return nil
}

func (s *Service) CreateMember(ctx context.Context, actor string, input MemberCreate) (Account, error) {
	name, email := strings.TrimSpace(input.Username), strings.TrimSpace(input.Email)
	if name == "" || len(name) > 64 || strings.IndexFunc(name, unicode.IsControl) >= 0 || len(input.Password) < 12 || len(input.Password) > 72 || len(email) > 254 {
		return Account{}, ErrInvalid
	}
	if email != "" {
		a, err := mail.ParseAddress(email)
		if err != nil || a.Address != email {
			return Account{}, ErrInvalid
		}
	}
	if err := input.AllocationInput.Validate(); err != nil {
		return Account{}, err
	}
	select {
	case s.slots <- struct{}{}:
		defer func() { <-s.slots }()
	case <-ctx.Done():
		return Account{}, ctx.Err()
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(input.Password), bcrypt.DefaultCost)
	if err != nil {
		return Account{}, err
	}
	a := Account{ID: Random(), Username: name, Email: email, Role: "member", Status: "active"}
	if err = s.repo.CreateMember(ctx, actor, a, string(hash), input.AllocationInput); err != nil {
		return Account{}, err
	}
	return a, nil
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
