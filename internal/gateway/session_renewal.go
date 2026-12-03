package gateway

import (
	"context"
	"time"

	"github.com/vioira/viorka/internal/auth"
	v1 "github.com/vioira/viorka/protocol/v1"
)

type gatewaySessionRenewal struct {
	challenge v1.SessionRenewalChallenge
	messageID string
}

func (r *gatewaySessionRenewal) push(node string, now, expires time.Time, send func(v1.Envelope) error) error {
	if !expires.After(now) {
		return auth.ErrAgentSessionExpired
	}
	if r.messageID != "" {
		if !r.challenge.ExpiresAt.After(now) {
			return auth.ErrUnauthorized
		}
		return nil
	}
	if expires.After(now.Add(time.Minute)) {
		return nil
	}
	deadline := now.Add(30 * time.Second)
	if expires.Before(deadline) {
		deadline = expires
	}
	r.challenge = v1.SessionRenewalChallenge{Nonce: auth.Random(), ExpiresAt: deadline.UTC()}
	r.messageID = auth.Random()
	return send(v1.Message(v1.SessionRenewalChallengeType, node, r.messageID, r.challenge))
}

func (r *gatewaySessionRenewal) accept(ctx context.Context, agents *auth.Agents, node, previous string, e v1.Envelope) (auth.AgentSession, error) {
	var proof v1.SessionRenewalProof
	if r.messageID == "" || e.Revision != nil || e.CorrelationID != r.messageID || v1.Decode(e.Payload, &proof) != nil {
		return auth.AgentSession{}, auth.ErrUnauthorized
	}
	r.messageID = ""
	deadline := time.Now().Add(5 * time.Second)
	if r.challenge.ExpiresAt.Before(deadline) {
		deadline = r.challenge.ExpiresAt
	}
	bounded, cancel := context.WithDeadline(ctx, deadline)
	defer cancel()
	return agents.RenewSession(bounded, node, previous, r.challenge, proof)
}
