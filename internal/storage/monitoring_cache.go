package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"slices"
	"sync"
	"sync/atomic"

	"github.com/vioira/viorka/internal/alerts"
	"github.com/vioira/viorka/internal/monitoring"
)

type publicationVersion struct {
	revision, categories int64
	enabled              bool
}

type cachedAlertPolicy struct {
	alerts.Config
	metricRules bool
	mu          sync.RWMutex
	nodes       map[string]*metricAlertNode
}

// Each snapshot belongs to one policy and is immutable after publication.
type metricAlertNode struct {
	categories []string
	states     map[string]alertState
}

func (p *cachedAlertPolicy) metricNode(node string) *metricAlertNode {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.nodes[node]
}

func (p *cachedAlertPolicy) forgetMetricNode(node string) {
	p.mu.Lock()
	delete(p.nodes, node)
	p.mu.Unlock()
}

// Cold loads and invalidations run while holding the writer connection. Cache
// hits never hold the cache mutex while waiting for a database connection.
func (s *Store) loadMetricAlertNode(ctx context.Context, tx *sql.Tx, node string) (*cachedAlertPolicy, *metricAlertNode, error) {
	p, err := s.cachedAlertConfig(ctx, tx)
	if err != nil || !p.metricRules {
		return p, nil, err
	}
	if known := p.metricNode(node); known != nil {
		return p, known, nil
	}
	categories, err := alertNodeCategories(ctx, tx, p.Rules, node)
	if err != nil {
		return nil, nil, err
	}
	n := &metricAlertNode{categories: categories, states: map[string]alertState{}}
	// Use the (rule_id,node_id) primary key for the applicable rules only.
	args := []any{node}
	for _, rule := range p.Rules {
		if rule.Metric != "offline" && rule.Applies(node, categories...) {
			args = append(args, rule.ID)
		}
	}
	if len(args) > 1 {
		rows, err := tx.QueryContext(ctx, "SELECT rule_id,started_ms,last_sent_ms,evaluated_ms,period_ms FROM alert_states WHERE node_id=? AND rule_id IN ("+placeholders(len(args)-1)+")", args...)
		if err != nil {
			return nil, nil, err
		}
		defer rows.Close()
		for rows.Next() {
			var id string
			var state alertState
			if err := rows.Scan(&id, &state.start, &state.sent, &state.last, &state.period); err != nil {
				return nil, nil, err
			}
			n.states[id] = state
		}
		if err := rows.Err(); err != nil {
			return nil, nil, err
		}
	}
	p.mu.Lock()
	if len(p.nodes) >= monitoring.MaxNodes {
		clear(p.nodes)
	}
	p.nodes[node] = n
	p.mu.Unlock()
	return p, n, nil
}

func (s *Store) metricAlertInputs(ctx context.Context, node string) (*cachedAlertPolicy, *metricAlertNode, error) {
	if p := s.monitoringCache.alerts.Load(); p != nil {
		if !p.metricRules {
			return p, nil, nil
		}
		if n := p.metricNode(node); n != nil {
			return p, n, nil
		}
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, nil, err
	}
	defer tx.Rollback()
	return s.loadMetricAlertNode(ctx, tx, node)
}

// Cold loads publish their immutable value on the single writer connection
// before releasing it. Writers invalidate before COMMIT, so the
// next cold load observes either the committed edit or the previous row on rollback.
type monitoringCache struct {
	realtime    atomic.Pointer[realtimeSettings]
	probes      nodeProbeCache
	publication atomic.Pointer[publicationVersion]
	alerts      atomic.Pointer[cachedAlertPolicy]
}

func (s *Store) cachedAlertConfig(ctx context.Context, tx *sql.Tx) (*cachedAlertPolicy, error) {
	if cached := s.monitoringCache.alerts.Load(); cached != nil {
		return cached, nil
	}
	cfg, err := readAlertConfig(ctx, tx)
	if err != nil {
		return nil, err
	}
	cached := &cachedAlertPolicy{Config: cfg, nodes: make(map[string]*metricAlertNode), metricRules: slices.ContainsFunc(cfg.Rules, func(r alerts.Rule) bool {
		return r.Enabled && r.Metric != "offline"
	})}
	s.monitoringCache.alerts.Store(cached)
	return cached, nil
}

type realtimeSettings struct {
	enabled bool
	display []string
}

func (s *Store) cachedRealtimeSettings(ctx context.Context) (realtimeSettings, error) {
	if err := ctx.Err(); err != nil {
		return realtimeSettings{}, err
	}
	if v := s.monitoringCache.realtime.Load(); v != nil {
		return *v, nil
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return realtimeSettings{}, err
	}
	defer tx.Rollback()
	if v := s.monitoringCache.realtime.Load(); v != nil {
		return *v, nil
	}
	var settings realtimeSettings
	var display sql.NullString
	if err = tx.QueryRowContext(ctx, "SELECT realtime_updates,tcp_probe_display_targets FROM system_settings WHERE id=1").Scan(&settings.enabled, &display); err != nil {
		return realtimeSettings{}, err
	}
	if display.Valid {
		if err := json.Unmarshal([]byte(display.String), &settings.display); err != nil {
			return realtimeSettings{}, err
		}
	}
	s.monitoringCache.realtime.Store(&settings)
	return settings, nil
}

func (s *Store) RealtimeUpdates(ctx context.Context) (bool, error) {
	settings, err := s.cachedRealtimeSettings(ctx)
	return settings.enabled, err
}

func (s *Store) TCPProbeDisplayTargets(ctx context.Context) ([]string, error) {
	settings, err := s.cachedRealtimeSettings(ctx)
	return slices.Clone(settings.display), err
}
