package settings

import (
	"context"
	"crypto/subtle"

	"github.com/vioira/viorka/internal/auth"
	v1 "github.com/vioira/viorka/protocol/v1"
)

const (
	UserAgentOff      = "off"
	UserAgentObserve  = "observe"
	UserAgentEnforce  = "enforce"
	UserAgentStable   = "stable"
	UserAgentPrepared = "prepared"
	UserAgentRotating = "rotating"
)

// The ordinary settings response, audit trail and realtime events must never
// carry either header. Only the dedicated administrator endpoint reveals them.
type AgentUserAgentPolicy struct {
	Revision  int64  `json:"revision"`
	Mode      string `json:"mode"`
	Phase     string `json:"phase"`
	Current   string `json:"-"`
	Secondary string `json:"-"`
}

func (p AgentUserAgentPolicy) Valid() bool {
	if p.Revision == 1 {
		return p.Mode == UserAgentOff && p.Phase == UserAgentStable && p.Current == "" && p.Secondary == ""
	}
	if p.Revision < 2 || (p.Mode != UserAgentOff && p.Mode != UserAgentObserve && p.Mode != UserAgentEnforce) || !v1.ValidPanelUserAgent(p.Current) {
		return false
	}
	if p.Phase == UserAgentStable {
		return p.Secondary == ""
	}
	return (p.Phase == UserAgentPrepared || p.Phase == UserAgentRotating) && p.Current != p.Secondary && v1.ValidPanelUserAgent(p.Secondary)
}

// Match rejects duplicate fields, even when one value is correct.
func (p AgentUserAgentPolicy) Match(headers []string) string {
	if len(headers) != 1 || len(headers[0]) > v1.MaxPanelUserAgentBytes || headers[0] == "" {
		return ""
	}
	if subtle.ConstantTimeCompare([]byte(headers[0]), []byte(p.Current)) == 1 {
		return p.Current
	}
	if subtle.ConstantTimeCompare([]byte(headers[0]), []byte(p.Secondary)) == 1 {
		return p.Secondary
	}
	return ""
}

type AgentUserAgentEdit struct {
	Revision int64  `json:"revision" minimum:"1"`
	Action   string `json:"action" enum:"configure,mode,prepare,cancel,activate,rollback,retire"`
	Mode     string `json:"mode,omitempty" enum:"off,observe,enforce"`
	Value    string `json:"value,omitempty" writeOnly:"true" maxLength:"192"`
}

// Next stages an overlap before changing the header sent to Agents. Keep
// accepting both headers through rollback until the administrator retires one.
func (p AgentUserAgentPolicy) Next(e AgentUserAgentEdit) (AgentUserAgentPolicy, error) {
	if e.Revision != p.Revision {
		return p, auth.ErrConflict
	}
	if (e.Action != "mode" && e.Mode != "") || (e.Action != "configure" && e.Action != "prepare" && e.Value != "") {
		return p, auth.ErrInvalid
	}
	switch e.Action {
	case "configure":
		if p.Current != "" || !v1.ValidPanelUserAgent(e.Value) {
			return p, auth.ErrInvalid
		}
		p.Current, p.Mode = e.Value, UserAgentObserve
	case "mode":
		if p.Current == "" || e.Mode == p.Mode || (e.Mode == UserAgentEnforce && p.Mode != UserAgentObserve) {
			return p, auth.ErrInvalid
		}
		p.Mode = e.Mode
	case "prepare":
		if p.Mode == UserAgentOff || p.Phase != UserAgentStable || !v1.ValidPanelUserAgent(e.Value) || e.Value == p.Current {
			return p, auth.ErrInvalid
		}
		p.Secondary, p.Phase = e.Value, UserAgentPrepared
	case "cancel", "retire":
		if (e.Action == "cancel" && p.Phase != UserAgentPrepared) || (e.Action == "retire" && p.Phase != UserAgentRotating) {
			return p, auth.ErrInvalid
		}
		p.Secondary, p.Phase = "", UserAgentStable
	case "activate", "rollback":
		if p.Mode == UserAgentOff || (e.Action == "activate" && p.Phase != UserAgentPrepared) || (e.Action == "rollback" && p.Phase != UserAgentRotating) {
			return p, auth.ErrInvalid
		}
		p.Current, p.Secondary = p.Secondary, p.Current
		p.Phase = UserAgentRotating
	default:
		return p, auth.ErrInvalid
	}
	p.Revision++
	if !p.Valid() {
		return p, auth.ErrInvalid
	}
	return p, nil
}

type AgentUserAgentStats struct {
	Total       int                  `json:"total"`
	Current     int                  `json:"current"`
	Secondary   int                  `json:"secondary"`
	Mismatch    int                  `json:"mismatch"`
	Unseen      int                  `json:"unseen"`
	Unsupported int                  `json:"unsupported"`
	Failed      int                  `json:"failed"`
	Attention   []AgentUserAgentNode `json:"attention"`
}

type AgentUserAgentNode struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Match     string `json:"match"`
	Delivery  string `json:"delivery"`
	CheckedAt string `json:"checked_at"`
}

type AgentUserAgentConfig struct {
	AgentUserAgentPolicy
	Configured bool                `json:"configured"`
	Stats      AgentUserAgentStats `json:"stats"`
}

func (s *Service) AgentUserAgentPolicy(ctx context.Context) (AgentUserAgentPolicy, error) {
	return s.repo.AgentUserAgentPolicy(ctx)
}

func (s *Service) AgentUserAgentConfig(ctx context.Context) (AgentUserAgentConfig, error) {
	p, err := s.repo.AgentUserAgentPolicy(ctx)
	if err != nil {
		return AgentUserAgentConfig{}, err
	}
	stats, err := s.repo.AgentUserAgentStats(ctx, p)
	return AgentUserAgentConfig{p, p.Current != "", stats}, err
}

func (s *Service) SaveAgentUserAgent(ctx context.Context, actor string, edit AgentUserAgentEdit) error {
	return s.repo.SaveAgentUserAgent(ctx, actor, edit)
}
