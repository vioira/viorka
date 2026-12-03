package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/vioira/viorka/internal/auth"
	"github.com/vioira/viorka/internal/monitoring"
	"github.com/vioira/viorka/internal/proxy"
)

type presenceAssignment struct {
	user  monitoring.AssignedUser
	since time.Time
}

func presenceAssignments(ctx context.Context, tx *sql.Tx, engine string) (map[string]presenceAssignment, error) {
	rows, err := tx.QueryContext(ctx, `SELECT a.service_id,u.id,u.username,a.assigned_at
        FROM (`+quotaBindings+`) a JOIN users u ON u.id=a.user_id WHERE a.engine_id=? AND (a.kind!='relay' OR EXISTS(SELECT 1 FROM relay_routes r WHERE r.id=a.service_id AND r.quota_user_id=a.user_id))`, engine)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	owners := map[string]presenceAssignment{}
	for rows.Next() {
		var id, since string
		var owner presenceAssignment
		if err := rows.Scan(&id, &owner.user.ID, &owner.user.Username, &since); err != nil {
			return nil, err
		}
		owner.since, err = time.Parse(time.RFC3339Nano, since)
		if err != nil {
			return nil, err
		}
		if _, exists := owners[id]; exists {
			// Ambiguous ownership must never identify a shared credential as one user.
			owners[id] = presenceAssignment{}
		} else {
			owners[id] = owner
		}
	}
	return owners, rows.Err()
}

// EnginePresence projects only resources of the node whose telemetry was read.
// Verify revision against the current installation; a stale report, a removed
// listener or the same engine/service IDs reported by another node cannot match.
func (s *Store) EnginePresence(ctx context.Context, actor, node, engine string, sample monitoring.ServiceActivitySnapshot, now time.Time) (monitoring.EnginePresence, error) {
	out := monitoring.EnginePresence{State: "unavailable", Services: []monitoring.ServicePresence{}}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	var admin bool
	if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM users WHERE id=? AND role='admin' AND disabled=0)`, actor).Scan(&admin); err != nil {
		return out, err
	}
	if !admin {
		return out, proxy.ErrForbidden
	}
	var revision int64
	var raw string
	var current bool
	err = tx.QueryRowContext(ctx, `SELECT coalesce(t.public_snapshot,''),e.observed_revision,
		e.ownership='managed' AND e.status IN ('running','degraded') AND coalesce(t.revision,0)=e.observed_revision AND e.observed_revision>e.last_absent_revision AND
		NOT EXISTS(SELECT 1 FROM subscription_restore_engines r WHERE r.engine_id=e.id AND r.state!='matched')
		FROM engines e LEFT JOIN engine_targets t ON t.engine_id=e.id WHERE e.id=? AND e.node_id=?`, engine, node).Scan(&raw, &revision, &current)
	if errors.Is(err, sql.ErrNoRows) {
		return out, auth.ErrNotFound
	}
	if err != nil {
		return out, err
	}
	if raw == "" || !current {
		return out, nil
	}
	var draft proxy.Draft
	if err = json.Unmarshal([]byte(raw), &draft); err != nil {
		return out, err
	}
	owners, err := presenceAssignments(ctx, tx, engine)
	if err != nil {
		return out, err
	}
	observed := map[string]monitoring.ServicePeers{}
	for _, activity := range sample.Services {
		if activity.EngineID == engine && activity.Revision == uint64(revision) {
			observed[activity.ServiceID] = activity
		}
	}
	for _, svc := range draft.Services {
		if !svc.Enabled || svc.PendingDelete {
			continue
		}
		item := monitoring.ServicePresence{ServiceID: svc.ID, ServiceName: svc.Name, Peers: []string{}, RecentPeers: []monitoring.ObservedPeer{}}
		owner := owners[svc.ID]
		if owner.user.ID != "" {
			item.AssignedUser = &owner.user
		}
		activity, ok := observed[svc.ID]
		if ok && !sample.ObservedAt.Before(owner.since) {
			out.ObservedAt, out.ExpiresAt = &sample.ObservedAt, &sample.ExpiresAt
			if !now.Before(sample.ExpiresAt) {
				out.State = "stale"
			} else if activity.PeerCount != nil {
				out.State = "available"
				item.PeerCount = activity.PeerCount
				item.Peers = append(item.Peers, activity.Peers...)
			}
			for _, peer := range activity.Recent {
				if !peer.LastSeenAt.Before(owner.since) {
					item.RecentPeers = append(item.RecentPeers, peer)
				}
			}
		}
		out.Services = append(out.Services, item)
	}
	return out, tx.Commit()
}
