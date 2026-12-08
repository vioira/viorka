package storage

import (
	"context"
	"database/sql"
	"slices"
	"sync/atomic"

	"github.com/vioira/viorka/internal/alerts"
)

type publicationVersion struct {
	revision, categories int64
	enabled              bool
}

type cachedAlertPolicy struct {
	alerts.Config
	metricRules bool
}

// The Store owns one connection. Each cold load publishes its immutable value
// before releasing that connection. Writers invalidate before COMMIT, so the
// next cold load observes either the committed edit or the previous row on rollback.
type monitoringCache struct {
	realtime    atomic.Pointer[bool]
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
	cached := &cachedAlertPolicy{Config: cfg, metricRules: slices.ContainsFunc(cfg.Rules, func(r alerts.Rule) bool {
		return r.Enabled && r.Metric != "offline"
	})}
	s.monitoringCache.alerts.Store(cached)
	return cached, nil
}

func (s *Store) RealtimeUpdates(ctx context.Context) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if v := s.monitoringCache.realtime.Load(); v != nil {
		return *v, nil
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	if v := s.monitoringCache.realtime.Load(); v != nil {
		return *v, nil
	}
	var enabled bool
	if err = tx.QueryRowContext(ctx, "SELECT realtime_updates FROM system_settings WHERE id=1").Scan(&enabled); err != nil {
		return false, err
	}
	s.monitoringCache.realtime.Store(&enabled)
	return enabled, nil
}
