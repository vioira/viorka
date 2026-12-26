package storage

import (
	"context"
	"database/sql"
	"errors"
	"sort"
	"strings"
	"time"

	"github.com/vioira/viorka/internal/auth"
	"github.com/vioira/viorka/internal/proxy"
	"github.com/vioira/viorka/internal/subscription"
)

type subscriptionEngine struct {
	ID, NodeID, Name, Version, NodeName string
	Offline                             bool
}

type subscriptionEngineKey struct{ node, engine string }

func subscriptionExportAccessTx(ctx context.Context, tx *sql.Tx, actor, node string) error {
	// The download preflight checks every selected node before credentials
	// are read. Reuse only successful checks for that same owner and snapshot.
	cache := cachedExportReads(ctx, tx)
	if cache != nil && cache.owner == actor && cache.exportable[node] {
		return nil
	}
	if err := engineAccess(ctx, tx, actor, node, false); err != nil {
		if errors.Is(err, proxy.ErrForbidden) {
			return subscription.ErrForbidden
		}
		return err
	}
	var allowed bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM users WHERE id=? AND role='admin' AND disabled=0) OR EXISTS(SELECT 1 FROM engine_node_grants WHERE user_id=? AND node_id=? AND can_export=1)`, actor, actor, node).Scan(&allowed); err != nil {
		return err
	}
	if !allowed {
		return subscription.ErrForbidden
	}
	if cache != nil && cache.owner == actor {
		cache.exportable[node] = true
	}
	return nil
}

func subscriptionEngineTx(ctx context.Context, tx *sql.Tx, ref subscription.ServiceRef) (subscriptionEngine, error) {
	cache := cachedExportReads(ctx, tx)
	key := subscriptionEngineKey{ref.NodeID, ref.EngineID}
	if cache != nil {
		if e, ok := cache.engines[key]; ok {
			if e == nil {
				return subscriptionEngine{}, sql.ErrNoRows
			}
			return *e, nil
		}
	}
	var e subscriptionEngine
	err := tx.QueryRowContext(ctx, `SELECT e.id,e.node_id,e.name,coalesce(e.version,''),n.name,n.state='offline' FROM engines e JOIN nodes n ON n.id=e.node_id WHERE e.id=? AND e.node_id=?`, ref.EngineID, ref.NodeID).Scan(&e.ID, &e.NodeID, &e.Name, &e.Version, &e.NodeName, &e.Offline)
	if cache != nil {
		if err == nil {
			cache.engines[key] = &e
		} else if errors.Is(err, sql.ErrNoRows) {
			cache.engines[key] = nil
		}
	}
	return e, err
}

func subscriptionRecoveryStateTx(ctx context.Context, tx *sql.Tx, engine string) (sql.NullString, error) {
	cache := cachedExportReads(ctx, tx)
	if cache != nil {
		if state, ok := cache.recovery[engine]; ok {
			return state, nil
		}
	}
	var state sql.NullString
	err := tx.QueryRowContext(ctx, `SELECT state FROM subscription_restore_engines WHERE engine_id=?`, engine).Scan(&state)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return state, err
	}
	if cache != nil {
		cache.recovery[engine] = state
	}
	return state, nil
}

func subscriptionConnection(e subscriptionEngine, c proxy.Connection) (subscription.ServiceView, subscription.ClientNode, error) {
	node, err := subscription.ParseClientLink(c.URL)
	if err != nil {
		return subscription.ServiceView{}, subscription.ClientNode{}, err
	}
	node.HoppingPorts, node.HopInterval = c.HoppingPorts, c.HopInterval
	node.ServiceRef = subscription.ServiceRef{NodeID: e.NodeID, EngineID: e.ID, ServiceID: c.ServiceID}
	node.Name, node.Engine, node.EngineVersion = c.Name, e.Name, e.Version
	view := subscription.ServiceView{EntryType: "direct", ServiceRef: node.ServiceRef, NodeName: e.NodeName, Engine: e.Name, Protocol: node.Protocol, ServiceName: c.Name, Status: "available", PublicHost: node.Host, PublicPort: node.Port}
	view.RuntimeStatus, view.NodeOffline, view.ExternalConnectivity = c.RuntimeStatus, e.Offline, c.ExternalConnectivity
	describeSubscriptionFormats(&view, node)
	return view, node, nil
}

func describeSubscriptionFormats(view *subscription.ServiceView, node subscription.ClientNode) {
	view.IncompatibleFormats = []string{}
	view.SingBoxMinVersion = node.SingBoxMinVersion()
	for _, format := range subscription.Formats() {
		if !subscription.Compatible(format, node) {
			view.IncompatibleFormats = append(view.IncompatibleFormats, format)
		}
	}
}

// SubscriptionCandidates lists published services visible to the actor.
func (s *Store) SubscriptionCandidates(ctx context.Context, actor string, offset, limit int, query string) ([]subscription.ServiceView, int, error) {
	return s.serviceCandidates(ctx, actor, offset, limit, query, false)
}

func (s *Store) RelayLandings(ctx context.Context, actor string, offset, limit int, query string) ([]subscription.ServiceView, int, error) {
	return s.serviceCandidates(ctx, actor, offset, limit, query, true)
}

func (s *Store) serviceCandidates(ctx context.Context, actor string, offset, limit int, query string, landingsOnly bool) ([]subscription.ServiceView, int, error) {
	if offset < 0 || limit < 1 || limit > 20 || !validSubscriptionSearch(query) {
		return nil, 0, subscription.ErrInvalid
	}
	total := 0
	tx, err := s.reader().BeginTx(ctx, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return nil, 0, err
	}
	defer tx.Rollback()
	admin, err := subscriptionActor(ctx, tx, actor, false)
	if err != nil {
		return nil, 0, err
	}
	items := []subscription.ServiceView{}
	keyword := strings.ToLower(strings.TrimSpace(query))
	engineCursor := ""
	eligible := "e.name IN ('sing-box','xray','realm')"
	if landingsOnly {
		eligible = "e.name IN ('sing-box','xray') AND " + runningRelayLanding
	}
	for {
		rows, err := tx.QueryContext(ctx, `SELECT e.id,e.node_id,e.name,coalesce(e.version,''),n.name,n.state='offline' FROM engines e JOIN nodes n ON n.id=e.node_id WHERE e.id>? AND `+eligible+` AND e.ownership='managed' AND (?=1 OR EXISTS(SELECT 1 FROM engine_node_grants g WHERE g.node_id=e.node_id AND g.user_id=? AND g.can_export=1)) ORDER BY e.id LIMIT 20`, engineCursor, admin, actor)
		if err != nil {
			return nil, 0, err
		}
		engines := []subscriptionEngine{}
		for rows.Next() {
			var e subscriptionEngine
			if err = rows.Scan(&e.ID, &e.NodeID, &e.Name, &e.Version, &e.NodeName, &e.Offline); err != nil {
				break
			}
			engines = append(engines, e)
		}
		if err == nil {
			err = rows.Err()
		}
		rows.Close()
		if err != nil {
			return nil, 0, err
		}
		for _, e := range engines {
			views, err := s.subscriptionEngineCandidates(ctx, tx, actor, e, landingsOnly)
			if errors.Is(err, proxy.ErrConflict) || errors.Is(err, proxy.ErrInvalid) || errors.Is(err, auth.ErrNotFound) {
				continue
			}
			if err != nil {
				return nil, 0, err
			}
			sort.Slice(views, func(i, j int) bool { return views[i].ServiceID < views[j].ServiceID })
			for _, view := range views {
				searchable := strings.Join([]string{e.NodeName, e.NodeID, e.Name, view.ServiceName, view.ServiceID, view.Protocol}, " ")
				if !strings.Contains(strings.ToLower(searchable), keyword) {
					continue
				}
				total++
				if total > offset && len(items) < limit {
					if !landingsOnly {
						selectable := selectableSubscriptionService(view)
						view.Selectable = &selectable
					}
					items = append(items, view)
				}
			}
		}
		if len(engines) < 20 {
			break
		}
		engineCursor = engines[len(engines)-1].ID
	}
	return items, total, tx.Commit()
}

// subscriptionServiceTx returns an explicit state for previously selected
// services. It never substitutes an unpublished draft or a historic credential.
func (s *Store) subscriptionServiceTx(ctx context.Context, tx *sql.Tx, owner, subscriptionID string, ref subscription.ServiceRef, invalidated bool) (subscription.ServiceView, *subscription.ClientNode, error) {
	view, node, err := s.subscriptionEndpointTx(ctx, tx, owner, subscriptionID, ref, invalidated)
	if err != nil || subscriptionID == "" || view.SharedUsers || view.Engine == "realm" || (view.Status != "available" && view.Reason != "listener_disabled") {
		return view, node, err
	}
	meter, err := dedicatedMeterTx(ctx, tx, subscriptionID, ref)
	if err != nil {
		return view, nil, err
	}
	view.MeterSampledAt = meter.sampled
	if meter.held {
		view.Status, view.Reason = "unavailable", "listener_quota_paused"
		return view, nil, nil
	}
	if reason := quotaMeterReason(meter.finite, meter.sampled, meter.day, time.Now()); reason != "" {
		view.Status, view.Reason = "unavailable", reason
		if reason == "listener_meter_waiting" {
			view.Status = "pending"
		}
		return view, nil, nil
	}
	return view, node, nil
}

type dedicatedMeter struct {
	held    bool
	finite  bool
	day     int
	sampled string
}

// Cache only within the caller's authorized read transaction. Unlinked
// candidates remain selectable, regardless of another user's meter.
func dedicatedMeterTx(ctx context.Context, tx *sql.Tx, id string, ref subscription.ServiceRef) (dedicatedMeter, error) {
	cache := cachedExportReads(ctx, tx)
	if cache != nil && cache.meters[id] != nil {
		return cache.meters[id][ref], nil
	}
	rows, err := tx.QueryContext(ctx, `SELECT l.node_id,l.engine_id,l.service_id,q.limit_bytes>0,q.reset_day,coalesce(c.sampled_at,''),
        EXISTS(SELECT 1 FROM singbox_admission_blocks a WHERE a.engine_id=l.engine_id AND a.service_id=l.service_id)
        FROM subscription_service_links l JOIN subscriptions s ON s.id=l.subscription_id
        JOIN user_quotas q ON q.user_id=s.user_id AND q.kind='subscription'
        LEFT JOIN service_quota_cursors c ON c.engine_id=l.engine_id AND c.service_id=l.service_id
            AND c.kind='subscription' AND c.user_id=s.user_id AND c.assigned_at=l.assigned_at
        WHERE l.subscription_id=? AND l.invalidated=0`, id)
	if err != nil {
		return dedicatedMeter{}, err
	}
	defer rows.Close()
	items := make(map[subscription.ServiceRef]dedicatedMeter)
	for rows.Next() {
		var k subscription.ServiceRef
		var m dedicatedMeter
		if err := rows.Scan(&k.NodeID, &k.EngineID, &k.ServiceID, &m.finite, &m.day, &m.sampled, &m.held); err != nil {
			return dedicatedMeter{}, err
		}
		items[k] = m
	}
	if err := rows.Err(); err != nil {
		return dedicatedMeter{}, err
	}
	if cache != nil {
		cache.meters[id] = items
	}
	return items[ref], nil
}

func (s *Store) subscriptionEndpointTx(ctx context.Context, tx *sql.Tx, owner, subscriptionID string, ref subscription.ServiceRef, invalidated bool) (subscription.ServiceView, *subscription.ClientNode, error) {
	view := subscription.ServiceView{EntryType: "direct", ServiceRef: ref, Status: "unavailable", IncompatibleFormats: []string{}}

	e, err := subscriptionEngineTx(ctx, tx, ref)
	if errors.Is(err, sql.ErrNoRows) {
		view.Status, view.Reason = "invalid", "service_removed"
		return view, nil, nil
	}
	if err != nil {
		return view, nil, err
	}
	if invalidated {
		view.NodeName, view.Engine = e.NodeName, e.Name
		if e.Name == "realm" {
			view.EntryType = "relay"
		}
		view.Status, view.Reason = "invalid", "service_removed"
		return view, nil, nil
	}
	if e.Name == "realm" {
		return s.relaySubscriptionTx(ctx, tx, owner, ref)
	}
	view.NodeName, view.Engine = e.NodeName, e.Name
	if err = subscriptionExportAccessTx(ctx, tx, owner, e.NodeID); errors.Is(err, subscription.ErrForbidden) {
		view.Status, view.Reason = "forbidden", "permission_lost"
		return view, nil, nil
	} else if err != nil {
		return view, nil, err
	}
	shared, err := s.sharedEndpointTx(ctx, tx, e, ref.ServiceID)
	if err != nil {
		return view, nil, err
	}
	if shared != nil {
		return s.personalSharedNode(ctx, tx, subscriptionID, shared)
	}
	set, err := s.engineConnectionSetTx(ctx, tx, owner, e.ID, true)
	if errors.Is(err, auth.ErrNotFound) {
		view.Status, view.Reason = "invalid", "service_removed"
		return view, nil, nil
	}
	if err != nil {
		return view, nil, err
	}
	view.RuntimeStatus, view.NodeOffline, view.ExternalConnectivity = set.runtimeStatus, e.Offline, "unverified"
	for _, c := range set.connections {
		if c.ServiceID == ref.ServiceID {
			connected, node, err := subscriptionConnection(e, c)
			if err != nil {
				return view, nil, err
			}
			return connected, &node, nil
		}
	}
	view.Reason = "service_missing"
	if omitted, ok := set.omitted[ref.ServiceID]; ok {
		svc := omitted.service
		view.ServiceName, view.Protocol = svc.Name, svc.Protocol
		if view.Protocol == "" {
			view.Protocol = "vless"
		}
		view.PublicHost, view.PublicPort = svc.PublicHost, svc.PublicPort
		view.Reason = omitted.reason
		describeSubscriptionFormats(&view, subscription.ClientNode{Engine: e.Name, EngineVersion: e.Version, Protocol: view.Protocol, Method: svc.Method})
	}
	if set.reason != "" {
		view.Reason = set.reason
	}
	switch view.Reason {
	case "apply_unconfirmed", "restore_verification_required", "restore_endpoint_confirmation_required":
		view.Status = "pending"
	}
	return view, nil, nil
}
