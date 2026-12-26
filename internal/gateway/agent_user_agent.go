package gateway

import (
	"context"
	"errors"
	"time"

	"github.com/vioira/viorka/internal/auth"
	"github.com/vioira/viorka/internal/settings"
	v1 "github.com/vioira/viorka/protocol/v1"
)

type agentUserAgentRepository interface {
	AgentUserAgentPolicy(context.Context) (settings.AgentUserAgentPolicy, error)
	ObserveAgentUserAgent(context.Context, string, string, int64, string, string, string) error
}

// Owned by one authenticated WSS dispatch loop. At most one command is in
// flight. Settings wakes during delivery are coalesced by rereading after ACK.
type agentUserAgentSession struct {
	repo      agentUserAgentRepository
	node      string
	headers   []string
	supported bool
	checkedAt string
	revision  int64
	pending   string
	sentAt    time.Time
	match     string
	off       bool
}

func (s *agentUserAgentSession) observe(ctx context.Context, token, delivery string) error {
	if s.off {
		return nil
	}
	return s.repo.ObserveAgentUserAgent(ctx, s.node, auth.Hash(token), s.revision, s.match, delivery, s.checkedAt)
}

func (s *agentUserAgentSession) push(ctx context.Context, agents *auth.Agents, token string, send func(v1.Envelope) error) error {
	if s.repo == nil {
		return nil
	}
	work, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	p, err := s.repo.AgentUserAgentPolicy(work)
	if err != nil || p.Revision == s.revision {
		return err
	}
	match := p.Match(s.headers)
	// Apply changes to existing sessions too. Do not reveal a new value
	// over an old connection that no longer satisfies enforcement.
	if p.Mode == settings.UserAgentEnforce && match == "" {
		return auth.ErrUnauthorized
	}
	if s.pending != "" {
		return nil
	}
	s.revision, s.match, s.off = p.Revision, match, p.Mode == settings.UserAgentOff
	if p.Revision == 1 {
		return nil
	}
	if !s.supported {
		return s.observe(work, token, "unsupported")
	}
	if current, _, err := agents.Authenticate(work, token); err != nil || current != s.node || work.Err() != nil {
		return auth.ErrUnauthorized
	}
	if err := s.observe(work, token, "pending"); err != nil {
		return err
	}
	value := p.Current
	if s.off {
		value = ""
	}
	s.pending, s.sentAt = auth.Random(), time.Now()
	return send(v1.Message(v1.PanelUserAgentType, s.node, s.pending, v1.PanelUserAgent{Revision: p.Revision, Value: &value}))
}

func (s *agentUserAgentSession) result(ctx context.Context, token string, e v1.Envelope) error {
	var result v1.PanelUserAgentResult
	if s.pending == "" || e.NodeID != s.node || e.CorrelationID != s.pending || e.Revision != nil ||
		v1.Decode(e.Payload, &result) != nil || result.Revision != s.revision ||
		(result.State != "applied" && result.State != "failed" && result.State != "stale") {
		return errors.New("unexpected Agent User-Agent receipt")
	}
	s.pending = ""
	work, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	return s.observe(work, token, result.State)
}
