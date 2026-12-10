package storage

import (
	"crypto/ed25519"
	"encoding/base64"
	"errors"
	"testing"
	"time"

	"github.com/vioira/viorka/internal/auth"
	v1 "github.com/vioira/viorka/protocol/v1"
)

func TestAgentSessionRenewalRotatesBoundCredential(t *testing.T) {
	ctx := t.Context()
	s := testStore(t)
	a := auth.NewAgents(s)
	public, private, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	enrollment, err := a.CreateEnrollment(ctx, "admin", "renewal-test", "nat")
	if err != nil {
		t.Fatal(err)
	}
	node, err := a.Enroll(ctx, enrollment.Token, base64.StdEncoding.EncodeToString(public), "1.0")
	if err != nil {
		t.Fatal(err)
	}
	const origin = "https://panel.example.test"
	bootstrap, err := a.Challenge(ctx, node, origin)
	if err != nil {
		t.Fatal(err)
	}
	sign := func(message []byte) string {
		return base64.StdEncoding.EncodeToString(ed25519.Sign(private, message))
	}
	previous, err := a.Session(ctx, bootstrap.ID, sign([]byte(bootstrap.Message)))
	if err != nil {
		t.Fatal(err)
	}
	// The current session is nearly expiring. Renewal preserves its origin.
	if _, err := s.db.ExecContext(ctx, `UPDATE agent_sessions SET expires_at=? WHERE token_hash=?`, at(time.Now().Add(time.Minute)), auth.Hash(previous.Token)); err != nil {
		t.Fatal(err)
	}
	challenge := v1.SessionRenewalChallenge{Nonce: auth.Random(), ExpiresAt: time.Now().Add(20 * time.Second)}
	wrongOrigin := v1.SessionRenewalProof{Signature: sign(challenge.Message(node, "https://other.example.test", previous.Token))}
	if _, err := a.RenewSession(ctx, node, previous.Token, challenge, wrongOrigin); !errors.Is(err, auth.ErrUnauthorized) {
		t.Fatalf("proof for a different origin was not rejected: %v", err)
	}
	proof := v1.SessionRenewalProof{Signature: sign(challenge.Message(node, origin, previous.Token))}
	generation := s.AgentSessionGeneration(node)
	next, err := a.RenewSession(ctx, node, previous.Token, challenge, proof)
	if err != nil {
		t.Fatal(err)
	}
	if s.AgentSessionGeneration(node) == generation {
		t.Fatal("rotated bearer still cached")
	}
	if next.Token == previous.Token {
		t.Fatal("previous bearer was reused")
	}
	if _, _, err := a.Authenticate(ctx, previous.Token); !errors.Is(err, auth.ErrUnauthorized) {
		t.Fatalf("previous bearer remained valid: %v", err)
	}
	if got, expires, err := a.Authenticate(ctx, next.Token); err != nil || got != node || !expires.Equal(next.ExpiresAt) {
		t.Fatalf("renewed bearer was invalid: %v", err)
	}
	if _, err := a.RenewSession(ctx, node, previous.Token, challenge, proof); !errors.Is(err, auth.ErrUnauthorized) {
		t.Fatalf("proof replay was not rejected: %v", err)
	}
	generation = s.AgentSessionGeneration(node)
	if err := a.Revoke(ctx, "admin", node); err != nil {
		t.Fatal(err)
	}
	if s.AgentSessionGeneration(node) == generation {
		t.Fatal("revoked bearer still cached")
	}
}
