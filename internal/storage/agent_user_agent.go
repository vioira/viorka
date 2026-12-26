package storage

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"sync"
	"sync/atomic"

	"github.com/vioira/viorka/internal/auth"
	"github.com/vioira/viorka/internal/realtime"
	"github.com/vioira/viorka/internal/settings"
)

const agentUserAgentAAD = "agent-user-agent-v1"

// The Panel has one process and one writer. Publish immutable policies only
// after commit so rejected handshakes need no per-request database access.
type agentUserAgentCache struct {
	mu     sync.Mutex
	policy atomic.Pointer[settings.AgentUserAgentPolicy]
}

func (s *Store) AgentUserAgentPolicy(ctx context.Context) (settings.AgentUserAgentPolicy, error) {
	if p := s.agentUserAgent.policy.Load(); p != nil {
		return *p, nil
	}
	s.agentUserAgent.mu.Lock()
	defer s.agentUserAgent.mu.Unlock()
	if p := s.agentUserAgent.policy.Load(); p != nil {
		return *p, nil
	}
	var p settings.AgentUserAgentPolicy
	var encrypted string
	err := s.reader().QueryRowContext(ctx, `SELECT revision,mode,phase,values_encrypted
		FROM agent_user_agent_settings WHERE id=1`).Scan(&p.Revision, &p.Mode, &p.Phase, &encrypted)
	if err != nil {
		return p, err
	}
	if encrypted != "" {
		raw, err := s.openPayload(agentUserAgentAAD, encrypted)
		var values []string
		if err != nil || json.Unmarshal(raw, &values) != nil || len(values) != 2 {
			return settings.AgentUserAgentPolicy{}, errors.New("invalid encrypted Agent User-Agent configuration")
		}
		p.Current, p.Secondary = values[0], values[1]
	}
	if !p.Valid() {
		return settings.AgentUserAgentPolicy{}, errors.New("invalid Agent User-Agent policy")
	}
	s.agentUserAgent.policy.Store(&p)
	return p, nil
}

func (s *Store) SaveAgentUserAgent(ctx context.Context, actor string, edit settings.AgentUserAgentEdit) error {
	p, err := s.AgentUserAgentPolicy(ctx)
	if err != nil {
		return err
	}
	next, err := p.Next(edit)
	if err != nil {
		return err
	}
	raw, err := json.Marshal([2]string{next.Current, next.Secondary})
	if err != nil {
		return err
	}
	encrypted, err := s.sealPayload(agentUserAgentAAD, raw)
	if err != nil {
		return err
	}

	s.agentUserAgent.mu.Lock()
	defer s.agentUserAgent.mu.Unlock()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	result, err := tx.ExecContext(ctx, `UPDATE agent_user_agent_settings SET revision=?,mode=?,phase=?,values_encrypted=?
		WHERE id=1 AND revision=?`, next.Revision, next.Mode, next.Phase, encrypted, p.Revision)
	if err != nil {
		return err
	}
	if n, err := result.RowsAffected(); err != nil {
		return err
	} else if n != 1 {
		return auth.ErrConflict
	}
	if next.Mode == settings.UserAgentOff {
		if _, err := tx.ExecContext(ctx, "DELETE FROM agent_user_agent_nodes"); err != nil {
			return err
		}
	}
	action := edit.Action
	if action == "mode" {
		action = next.Mode
	}
	if err := audit(ctx, tx, actor, "settings.agent_user_agent."+action, "settings", "agent_user_agent"); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	s.agentUserAgent.policy.Store(&next)
	s.events.Publish(realtime.Change{Kind: "settings"})
	return nil
}

// Only configured, matched values get a keyed marker. Never record arbitrary
// incoming headers. A match follows its value across activate and rollback.
func (s *Store) agentHeaderMarker(value string) string {
	if value == "" {
		return ""
	}
	mac := hmac.New(sha256.New, s.engineKey)
	mac.Write([]byte("matched-agent-user-agent-v1:" + value))
	return hex.EncodeToString(mac.Sum(nil))
}

// The authenticated session and credential must still be live. An ACK only
// changes delivery status, never the header observed on the WSS handshake.
func (s *Store) ObserveAgentUserAgent(ctx context.Context, node, tokenHash string, revision int64, match, delivery, checkedAt string) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO agent_user_agent_nodes(credential_id,revision,matched,delivery,checked_at)
		SELECT c.id,?,?,?,? FROM agent_credentials c JOIN agent_sessions a ON a.node_id=c.node_id
		JOIN agent_user_agent_settings p ON p.id=1
		WHERE c.node_id=? AND c.status='active' AND a.token_hash=? AND a.expires_at>? AND p.revision=? AND p.mode!='off'
		ON CONFLICT(credential_id) DO UPDATE SET revision=excluded.revision,matched=excluded.matched,
		delivery=excluded.delivery,checked_at=excluded.checked_at`,
		revision, s.agentHeaderMarker(match), delivery, checkedAt, node, tokenHash, now(), revision)
	return err
}

func (s *Store) AgentUserAgentStats(ctx context.Context, p settings.AgentUserAgentPolicy) (settings.AgentUserAgentStats, error) {
	stats := settings.AgentUserAgentStats{Attention: []settings.AgentUserAgentNode{}}
	if p.Mode == settings.UserAgentOff {
		return stats, nil
	}
	rows, err := s.reader().QueryContext(ctx, `SELECT n.id,n.name,COALESCE(o.matched,''),COALESCE(o.delivery,''),COALESCE(o.checked_at,'')
		FROM nodes n JOIN agent_credentials c ON c.node_id=n.id AND c.status='active'
		LEFT JOIN agent_user_agent_nodes o ON o.credential_id=c.id
		WHERE n.state IN ('online','offline') ORDER BY n.name,n.id`)
	if err != nil {
		return stats, err
	}
	defer rows.Close()
	current, secondary := s.agentHeaderMarker(p.Current), s.agentHeaderMarker(p.Secondary)
	for rows.Next() {
		var n settings.AgentUserAgentNode
		var marker string
		if err := rows.Scan(&n.ID, &n.Name, &marker, &n.Delivery, &n.CheckedAt); err != nil {
			return stats, err
		}
		stats.Total++
		switch {
		case n.Delivery == "":
			n.Match = "unseen"
			stats.Unseen++
		case marker == current:
			n.Match = "current"
			stats.Current++
		case marker != "" && marker == secondary:
			n.Match = "secondary"
			stats.Secondary++
		default:
			n.Match = "mismatch"
			stats.Mismatch++
		}
		switch n.Delivery {
		case "unsupported":
			stats.Unsupported++
		case "failed", "stale":
			stats.Failed++
		}
		if (n.Match != "current" || n.Delivery != "applied") && len(stats.Attention) < 50 {
			stats.Attention = append(stats.Attention, n)
		}
	}
	return stats, rows.Err()
}
