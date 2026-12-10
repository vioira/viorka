package auth

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"fmt"
	v1 "github.com/vioira/viorka/protocol/v1"
	"time"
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
	CreateEnrollment(context.Context, string, string, string, string, Enrollment) error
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
	if len(name) < 1 || len(name) > 128 || (kind != "vps" && kind != "nat") {
		return Enrollment{}, ErrInvalid
	}
	v := Enrollment{Random(), Random(), time.Now().UTC().Add(15 * time.Minute)}
	return v, a.repo.CreateEnrollment(ctx, actor, name, kind, Hash(v.Token), v)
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
