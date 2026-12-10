package storage

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"strings"

	"github.com/vioira/viorka/internal/proxy"
)

type serviceDraftCounts struct {
	all, publishedEnabled, pending, managed int
}

// Only immutable draft facts are cached. Node visibility and runtime, engine
// sync state and the visibility of managed relay references come from this read.
type serviceCountsCache struct {
	draftProjectionCache[serviceDraftCounts]
}

func (cache *serviceCountsCache) draftCounts(name, engine string, raw, snapshot []byte, presets map[string]proxy.Preset, presetHash []byte, managed map[string]bool) (serviceDraftCounts, error) {
	var key [32]byte
	// Realm rules owned by a route have audience-dependent visibility.
	cacheable := name != "realm"
	if cacheable {
		h := sha256.New()
		h.Write(presetHash)
		h.Write(raw)
		h.Write([]byte{0}) // a literal NUL cannot occur in JSON
		h.Write(snapshot)
		h.Sum(key[:0])
		if counts, ok := cache.get(key); ok {
			return counts, nil
		}
	}
	var counts serviceDraftCounts
	var services []proxy.Service
	var published struct{ Services []proxy.Service }
	if err := json.Unmarshal(raw, &services); err != nil {
		return counts, err
	}
	if len(snapshot) > 0 {
		if err := json.Unmarshal(snapshot, &published); err != nil {
			return counts, err
		}
	}
	applied := make(map[string]*proxy.Service, len(published.Services))
	for i := range published.Services {
		svc := &published.Services[i]
		applied[svc.ID] = svc
	}
	for _, svc := range services {
		if name == "realm" {
			if visible, ok := managed[engine+"/"+svc.ID]; ok {
				if visible {
					counts.managed++
				}
				continue
			}
		}
		if svc.PresetID != "" {
			preset, ok := presets[svc.PresetID]
			if !ok {
				return counts, proxy.ErrUnavailable
			}
			if preset.Referenceable {
				svc = proxy.ResolvePreset(svc, preset.Config)
			}
		}
		pub := applied[svc.ID]
		counts.all++
		if pub != nil && pub.Enabled && !pub.PendingDelete {
			counts.publishedEnabled++
		}
		if svc.PendingDelete || proxy.ServiceDraftChanged(svc, pub) {
			counts.pending++
		}
	}
	if cacheable {
		cache.put(key, counts)
	}
	return counts, nil
}

func (s *Store) serviceListCounts(ctx context.Context, tx *sql.Tx, actor string, managed map[string]bool, presets map[string]proxy.Preset, presetHash []byte, out *proxy.ServiceList) error {
	rows, err := tx.QueryContext(ctx, `SELECT e.id,e.name,n.state,e.desired_revision,coalesce(et.revision,0),
		d.services_json,coalesce(et.public_snapshot,''),`+serviceEngineState+serviceEngineFrom, actor)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id, name, nodeState, status, lastError, syncState string
		var desired, published, observed int64
		var draft, snapshot sql.RawBytes
		if err := rows.Scan(&id, &name, &nodeState, &desired, &published, &draft, &snapshot, &status, &observed, &lastError, &syncState); err != nil {
			return err
		}
		counts, err := s.serviceCounts.draftCounts(name, id, draft, snapshot, presets, presetHash, managed)
		if err != nil {
			return err
		}
		out.ManagedRelayCount += counts.managed
		out.Counts.All += counts.all
		if syncState != "failed" && (syncState == "syncing" || desired > observed) {
			out.Counts.Pending += counts.all
		} else {
			out.Counts.Pending += counts.pending
		}
		live := nodeState == "online" && lastError != "engine_external"
		if live && observed == published && status == "running" {
			out.Counts.Running += counts.publishedEnabled
		}
		if !live || syncState == "failed" {
			out.Counts.Attention += counts.all
		} else if observed == published && status == "degraded" {
			out.Counts.Attention += counts.publishedEnabled
		}
	}
	return rows.Err()
}

// Aggregate only visible page keys, including a selected service outside the page.
func serviceMemberCounts(ctx context.Context, tx *sql.Tx, items map[string]*proxy.ServiceListItem) error {
	if len(items) == 0 {
		return nil
	}
	args := make([]any, 0, len(items)*3)
	for _, item := range items {
		args = append(args, item.Node.ID, item.Engine.ID, item.Service.ID)
	}
	rows, err := tx.QueryContext(ctx, `WITH page(node_id,engine_id,service_id) AS (VALUES `+strings.TrimSuffix(strings.Repeat("(?,?,?),", len(items)), ",")+`)
	SELECT l.engine_id,l.service_id,count(*),
	count(CASE WHEN g.desired_present=1 AND g.observed_present=1 AND g.version=g.observed_version AND g.restore_pending=0 AND g.last_error='' THEN 1 END),
	count(CASE WHEN g.desired_present=1 AND (g.observed_present=0 OR g.version!=g.observed_version OR g.restore_pending=1 OR g.last_error='grant_pending') THEN 1 END)
	FROM page JOIN subscription_service_links l ON l.node_id=page.node_id AND l.engine_id=page.engine_id AND l.service_id=page.service_id AND l.invalidated=0
	JOIN subscriptions s ON s.id=l.subscription_id JOIN users u ON u.id=s.user_id AND u.role='member' AND u.disabled=0
	LEFT JOIN shared_user_grants g ON g.user_id=s.user_id AND g.engine_id=l.engine_id AND g.service_id=l.service_id AND g.linked=1
	GROUP BY l.engine_id,l.service_id`, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var engine, service string
		var total, confirmed, pending int
		if err := rows.Scan(&engine, &service, &total, &confirmed, &pending); err != nil {
			return err
		}
		item := items[engine+"/"+service]
		item.AuthorizedUserCount, item.ConfirmedUserCount, item.PendingUserCount = total, confirmed, pending
	}
	return rows.Err()
}
