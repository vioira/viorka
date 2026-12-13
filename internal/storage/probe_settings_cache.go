package storage

import (
	"context"
	"database/sql"
	"slices"
	"sync"

	"github.com/vioira/viorka/internal/monitoring"
	v1 "github.com/vioira/viorka/protocol/v1"
)

// A nil entry is a known node with no targets. Missing nodes are never cached.
type nodeProbeCache struct {
	mu    sync.RWMutex
	nodes map[string]*v1.TelemetryTCPProbeSettings
}

func (c *nodeProbeCache) forget(node string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if node == "" {
		clear(c.nodes)
	} else {
		delete(c.nodes, node)
	}
}

func (c *nodeProbeCache) lookup(ids []string, out map[string]*v1.TelemetryTCPProbeSettings) []any {
	c.mu.RLock()
	defer c.mu.RUnlock()
	var missing []any
	for _, id := range ids {
		if config, ok := c.nodes[id]; ok {
			out[id] = config
		} else {
			missing = append(missing, id)
		}
	}
	return missing
}

// The single writer connection serializes cold loads with pre-commit
// invalidation. Recheck the entire scope after acquiring it, including hits
// that may have changed while waiting. Never hold the cache lock during I/O.
func (s *Store) ProbeSettingsForNodes(ctx context.Context, ids []string) (map[string]*v1.TelemetryTCPProbeSettings, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	c := &s.monitoringCache.probes
	out := make(map[string]*v1.TelemetryTCPProbeSettings, len(ids))
	if len(c.lookup(ids, out)) != 0 {
		tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
		if err != nil {
			return nil, err
		}
		defer tx.Rollback()
		clear(out)
		if missing := c.lookup(ids, out); len(missing) != 0 {
			if err := c.load(ctx, tx, missing, out); err != nil {
				return nil, err
			}
		}
	}
	for id, config := range out {
		if config != nil {
			copy := *config
			copy.Targets = slices.Clone(config.Targets)
			copy.Names = slices.Clone(config.Names)
			out[id] = &copy
		}
	}
	return out, nil
}

func (c *nodeProbeCache) load(ctx context.Context, tx *sql.Tx, missing []any, out map[string]*v1.TelemetryTCPProbeSettings) error {
	rows, err := tx.QueryContext(ctx, "SELECT n.id,"+telemetrySettingsColumns+" FROM nodes n LEFT JOIN node_telemetry_settings t ON t.node_id=n.id WHERE n.id IN ("+placeholders(len(missing))+")", missing...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		settings, err := scanTelemetrySettings(rows, &id)
		if err != nil {
			return err
		}
		out[id] = settings.TcpProbe
	}
	if err := rows.Err(); err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.nodes == nil {
		c.nodes = make(map[string]*v1.TelemetryTCPProbeSettings)
	}
	for id, config := range out {
		if len(c.nodes) >= monitoring.MaxNodes {
			clear(c.nodes)
		}
		c.nodes[id] = config
	}
	return nil
}
