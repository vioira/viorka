package gateway

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/vioira/viorka/internal/auth"
)

type countedSessionRepository struct {
	auth.AgentRepository
	node       string
	expiry     time.Time
	generation uint64
	reads      int
	err        error
}

func (r *countedSessionRepository) AgentSessionGeneration(string) uint64 { return r.generation }
func (r *countedSessionRepository) AgentSession(context.Context, string) (string, time.Time, error) {
	r.reads++
	return r.node, r.expiry, r.err
}
func TestTelemetrySessionCacheFences(t *testing.T) {
	now := time.Now()
	repo := &countedSessionRepository{node: "node", expiry: now.Add(5 * time.Second)}
	a := auth.NewAgents(repo)
	s := telemetrySession{node: "node", token: auth.Random()}
	check := func(at time.Time, want error, reads int) {
		t.Helper()
		err := s.authenticate(t.Context(), a, auth.Hash(s.token), at)
		if !errors.Is(err, want) || repo.reads != reads {
			t.Fatalf("authentication error %v reads %d, want %v and %d", err, repo.reads, want, reads)
		}
	}
	check(now, nil, 1)
	check(now.Add(time.Second), nil, 1)
	repo.err = auth.ErrAgentSessionExpired
	check(repo.expiry, auth.ErrAgentSessionExpired, 2)
	repo.generation++
	repo.err = auth.ErrAgentIdentityRevoked
	check(now.Add(2*time.Second), auth.ErrAgentIdentityRevoked, 3)
	s.token = auth.Random()
	repo.err = nil
	check(now.Add(3*time.Second), nil, 4)
	check(now.Add(4*time.Second), nil, 4)
}

type handshakeRepository struct {
	auth.AgentRepository
	check func()
}

func (r handshakeRepository) AgentSession(context.Context, string) (string, time.Time, error) {
	r.check()
	return "", time.Time{}, auth.ErrUnauthorized
}

func TestGatewayReleasesRegistryDuringIdentityIO(t *testing.T) {
	g := New(nil, nil)
	check := func() {
		t.Helper()
		if !g.mu.TryLock() {
			t.Fatal("credential I/O holds the global connection registry")
		}
		g.mu.Unlock()
	}
	g.auth = auth.NewAgents(handshakeRepository{check: check})
	w := httptest.NewRecorder()
	g.Serve(w, httptest.NewRequest(http.MethodGet, "/", nil), auth.Random(), "node", time.Now().Add(time.Minute))
	if w.Code != http.StatusUnauthorized {
		t.Fatal(w.Code)
	}
	if err := g.WithDisconnectedNode("node", func() error { check(); return nil }); err != nil {
		t.Fatal(err)
	}
}
