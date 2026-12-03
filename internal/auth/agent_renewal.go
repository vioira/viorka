package auth

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"time"

	v1 "github.com/vioira/viorka/protocol/v1"
)

type agentSessionRotator interface {
	RotateAgentSession(context.Context, string, string, string, time.Time, func(key, origin string) bool) error
}

func (a *Agents) SupportsSessionRenewal() bool {
	_, ok := a.repo.(agentSessionRotator)
	return ok
}

// RenewSession is called with the one-time challenge owned by the live gateway.
func (a *Agents) RenewSession(ctx context.Context, node, previousToken string, challenge v1.SessionRenewalChallenge, proof v1.SessionRenewalProof) (AgentSession, error) {
	now := time.Now().UTC()
	repo, ok := a.repo.(agentSessionRotator)
	signature, err := base64.StdEncoding.Strict().DecodeString(proof.Signature)
	if !ok || err != nil || len(signature) != ed25519.SignatureSize || !challenge.Valid(now) || len(previousToken) != 64 {
		return AgentSession{}, ErrUnauthorized
	}
	next := AgentSession{Token: Random(), ExpiresAt: now.Add(15 * time.Minute)}
	verify := func(key, origin string) bool {
		publicKey, err := base64.StdEncoding.DecodeString(key)
		return err == nil && len(publicKey) == ed25519.PublicKeySize && time.Now().Before(challenge.ExpiresAt) &&
			ed25519.Verify(publicKey, challenge.Message(node, origin, previousToken), signature)
	}
	if err := repo.RotateAgentSession(ctx, node, Hash(previousToken), Hash(next.Token), next.ExpiresAt, verify); err != nil {
		return AgentSession{}, err
	}
	return next, nil
}
