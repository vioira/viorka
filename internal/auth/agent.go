package auth

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"fmt"
	"strings"
	"time"

	v1 "github.com/vioira/viorka/protocol/v1"
)

// These classifications retain errors.Is(err, ErrUnauthorized) for existing
// callers. Only a known expired session may trigger telemetry credential refresh.
var (
	ErrAgentSessionExpired  = fmt.Errorf("agent session expired: %w", ErrUnauthorized)
	ErrAgentIdentityRevoked = fmt.Errorf("agent identity revoked: %w", ErrUnauthorized)
	ErrAgentNodeDisabled    = fmt.Errorf("agent node disabled: %w", ErrUnauthorized)
)

type Enrollment struct {
	ID        string    `json:"id"`
	Token     string    `json:"token"`
	ExpiresAt time.Time `json:"expires_at"`
}

type EnrollmentOptions struct {
	Name       string                       `json:"name" doc:"1–128 UTF-8 bytes after trimming, control characters forbidden"`
	Kind       string                       `json:"kind" enum:"vps,nat"`
	Domain     string                       `json:"domain,omitempty" maxLength:"254" doc:"Public DNS hostname. Leave empty to use the public IP."`
	Categories *EnrollmentCategories        `json:"categories,omitempty"`
	Billing    *EnrollmentBilling           `json:"billing,omitempty" doc:"Initial rental price, expiry date or both. Independent of the traffic reset cycle."`
	Traffic    *v1.TelemetryTrafficSettings `json:"traffic,omitempty" doc:"Initial monthly traffic settings. Quota is in bytes, zero means unlimited."`
}

var ErrInvalidEnrollmentBilling = fmt.Errorf("invalid enrollment billing: %w", ErrInvalid)

// A pending node has no previous billing revision or expiry to preserve.
type EnrollmentBilling struct {
	Price        *string `json:"price,omitempty" maxLength:"22" doc:"Exact total for the entire period. Supply price, currency and period_months together. JPY requires an integer. Other currencies allow up to two decimal places."`
	Currency     string  `json:"currency,omitempty" enum:"CNY,USD,EUR,JPY"`
	PeriodMonths *int    `json:"period_months,omitempty" enum:"1,3,6,12,24,36,48,60"`
	ExpiresOn    *string `json:"expires_on,omitempty" format:"date" doc:"Rental expiry date, resolved at 23:59:59 in time_zone. Omit for no expiry."`
	TimeZone     string  `json:"time_zone,omitempty" maxLength:"128" doc:"IANA time zone. Supply only with expires_on."`
}

type EnrollmentCategories struct {
	Revision int64                `json:"revision" minimum:"1" doc:"Current node category catalog revision."`
	Items    []EnrollmentCategory `json:"items" minItems:"1" maxItems:"256" doc:"At most one group and any number of distinct tags. Supply either id or name for each entry."`
}

type EnrollmentCategory struct {
	Kind string `json:"kind" enum:"group,tag"`
	ID   string `json:"id,omitempty" maxLength:"64" doc:"Existing category ID."`
	Name string `json:"name,omitempty" maxLength:"64" doc:"Name of a new private category."`
}

type Challenge struct {
	MigrateTo string    `json:"migrate_to,omitempty" doc:"HTTPS migration target returned to clients advertising their current address in Viorka-Agent-Origin"`
	ID        string    `json:"id"`
	Message   string    `json:"message"`
	ExpiresAt time.Time `json:"expires_at"`
}
type AgentSession struct {
	Token     string    `json:"token"`
	ExpiresAt time.Time `json:"expires_at"`
}
type AgentRepository interface {
	RegistrationRepository
	CreateEnrollment(context.Context, string, EnrollmentOptions, string, Enrollment) error
	RevokeEnrollment(context.Context, string, string) error
	RenewEnrollment(context.Context, string, string, Enrollment) error
	ResetEnrollment(context.Context, string, string, Enrollment) error
	Enroll(context.Context, string, string, ...*v1.EngineRecovery) (string, error)
	AgentKey(context.Context, string) (string, error)
	SaveChallenge(context.Context, string, Challenge) error
	ConsumeChallenge(context.Context, string, func(string, string) bool, string, time.Time) (string, error)
	AgentSession(context.Context, string) (string, time.Time, error)
	RevokeNode(context.Context, string, string) error
}
type Agents struct {
	repo AgentRepository
}

func NewAgents(repo AgentRepository) *Agents { return &Agents{repo} }
func (a *Agents) CreateEnrollment(ctx context.Context, actor, name, kind string) (Enrollment, error) {
	return a.CreateEnrollmentWithOptions(ctx, actor, EnrollmentOptions{Name: name, Kind: kind})
}
func (a *Agents) CreateEnrollmentWithOptions(ctx context.Context, actor string, opts EnrollmentOptions) (Enrollment, error) {
	opts.Name = strings.TrimSpace(opts.Name)
	if !ValidName(opts.Name, 128) || (opts.Kind != "vps" && opts.Kind != "nat") {
		return Enrollment{}, ErrInvalid
	}
	v := Enrollment{Random(), Random(), time.Now().UTC().Add(15 * time.Minute)}
	if err := a.repo.CreateEnrollment(ctx, actor, opts, Hash(v.Token), v); err != nil {
		return Enrollment{}, err
	}
	return v, nil
}
func (a *Agents) RenewEnrollment(ctx context.Context, actor, id string) (Enrollment, error) {
	if len(id) == 0 || len(id) > 128 {
		return Enrollment{}, ErrInvalid
	}
	v := Enrollment{ID: id, Token: Random(), ExpiresAt: time.Now().UTC().Add(15 * time.Minute)}
	return v, a.repo.RenewEnrollment(ctx, actor, Hash(v.Token), v)
}
func (a *Agents) ResetEnrollment(ctx context.Context, actor, id string) (Enrollment, error) {
	if len(id) == 0 || len(id) > 128 {
		return Enrollment{}, ErrInvalid
	}
	v := Enrollment{ID: id, Token: Random(), ExpiresAt: time.Now().UTC().Add(15 * time.Minute)}
	return v, a.repo.ResetEnrollment(ctx, actor, Hash(v.Token), v)
}
func (a *Agents) RevokeEnrollment(ctx context.Context, actor, id string) error {
	return a.repo.RevokeEnrollment(ctx, actor, id)
}
func (a *Agents) Enroll(ctx context.Context, token, key, version string, engines ...*v1.EngineRecovery) (string, error) {
	p, err := base64.StdEncoding.DecodeString(key)
	if err != nil || len(p) != ed25519.PublicKeySize || version != "1.0" || len(token) != 64 {
		return "", ErrInvalid
	}
	key = base64.StdEncoding.EncodeToString(p)
	if err := v1.ValidateEngineRecovery(engines); err != nil {
		return "", ErrInvalid
	}
	return a.repo.Enroll(ctx, Hash(token), key, engines...)
}
func (a *Agents) Challenge(ctx context.Context, id, origin string) (Challenge, error) {
	if _, err := a.repo.AgentKey(ctx, id); err != nil {
		return Challenge{}, err
	}
	c := Challenge{ID: Random(), ExpiresAt: time.Now().UTC().Add(time.Minute)}
	c.Message = fmt.Sprintf("viorka-agent-session-v1\n%s\n%s\n%s\n%s", origin, id, c.ID, c.ExpiresAt.Format(time.RFC3339Nano))
	return c, a.repo.SaveChallenge(ctx, id, c)
}
func (a *Agents) Session(ctx context.Context, id, signature string) (AgentSession, error) {
	sig, err := base64.StdEncoding.DecodeString(signature)
	if err != nil || len(sig) != ed25519.SignatureSize {
		return AgentSession{}, ErrUnauthorized
	}
	v := AgentSession{Random(), time.Now().UTC().Add(15 * time.Minute)}
	_, err = a.repo.ConsumeChallenge(ctx, id, func(key, msg string) bool {
		k, e := base64.StdEncoding.DecodeString(key)
		return e == nil && len(k) == 32 && ed25519.Verify(k, []byte(msg), sig)
	}, Hash(v.Token), v.ExpiresAt)
	return v, err
}

// SessionGeneration is available when all session mutations invalidate active
// connections synchronously. Other repositories require a fresh credential read.
func (a *Agents) SessionGeneration(node string) (uint64, bool) {
	source, ok := a.repo.(interface{ AgentSessionGeneration(string) uint64 })
	if !ok {
		return 0, false
	}
	return source.AgentSessionGeneration(node), true
}
func (a *Agents) Authenticate(ctx context.Context, token string) (string, time.Time, error) {
	if len(token) != 64 {
		return "", time.Time{}, ErrUnauthorized
	}
	return a.repo.AgentSession(ctx, Hash(token))
}
func (a *Agents) Revoke(ctx context.Context, actor, id string) error {
	return a.repo.RevokeNode(ctx, actor, id)
}
