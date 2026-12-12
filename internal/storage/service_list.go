package storage

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"maps"
	"slices"
	"strings"

	"github.com/vioira/viorka/internal/proxy"
)

type serviceNodeGrant struct {
	proxy.ServiceNode
	export        bool
	sharedCapable bool
}

func serviceNodes(ctx context.Context, tx *sql.Tx, actor string, result *proxy.ServiceList) (map[string]serviceNodeGrant, error) {
	rows, err := tx.QueryContext(ctx, `SELECT n.id,n.name,n.state,coalesce(n.last_seen_at,''),n.shared_users_capable,
		u.role='admin' OR g.user_id IS NOT NULL,
		u.role='admin' OR (u.role='operator' AND coalesce(g.can_manage,0)=1),
		u.role='admin' OR coalesce(g.can_export,0)=1
		FROM nodes n JOIN users u ON u.id=? AND u.disabled=0
		LEFT JOIN engine_node_grants g ON g.node_id=n.id AND g.user_id=u.id ORDER BY n.id`, actor)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	nodes := map[string]serviceNodeGrant{}
	for rows.Next() {
		var n serviceNodeGrant
		var readable bool
		if err := rows.Scan(&n.ID, &n.Name, &n.State, &n.LastSeenAt, &n.sharedCapable, &readable, &n.CanManage, &n.export); err != nil {
			return nil, err
		}
		if !readable {
			result.Restricted = true
			continue
		}
		nodes[n.ID] = n
		result.Nodes = append(result.Nodes, n.ServiceNode)
	}
	return nodes, rows.Err()
}

type serviceRelayRef struct{ id, search string }

func (s *Store) serviceRelayIndex(ctx context.Context, tx *sql.Tx, actor string, nodes map[string]serviceNodeGrant) (map[string][]serviceRelayRef, map[string]bool, error) {
	routes, err := s.relayIndex(ctx, tx, actor, "")
	if err != nil {
		return nil, nil, err
	}
	byLanding := map[string][]serviceRelayRef{}
	// A readable Realm entry does not imply access to its landings. Reserve
	// every managed rule key on granted entries, including hidden routes, so
	// none reappear as manual forwards in counts, searches or deep links.
	managed := map[string]bool{}
	rows, err := tx.QueryContext(ctx, `SELECT r.engine_id,r.id FROM engine_node_grants g
 JOIN engines e ON e.node_id=g.node_id JOIN relay_routes r ON r.engine_id=e.id
 WHERE g.user_id=? AND r.deleted=0`, actor)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var engine, id string
		if err = rows.Scan(&engine, &id); err != nil {
			return nil, nil, err
		}
		managed[engine+"/"+id] = false
	}
	if err = rows.Err(); err != nil {
		return nil, nil, err
	}
	for _, r := range routes {
		managed[r.engine+"/"+r.id] = true
		for _, key := range r.landings {
			byLanding[key] = append(byLanding[key], serviceRelayRef{r.id, strings.ToLower(r.name + " " + nodes[r.node].Name)})
		}
	}
	return byLanding, managed, nil
}

// Only the fields used by service rows enter this projection. A re-enrollment
// check hides unverified observations just as it does in scanEngine.
const serviceEngineFrom = ` FROM engines e JOIN engine_drafts d ON d.engine_id=e.id
 JOIN nodes n ON n.id=e.node_id JOIN users u ON u.id=? AND u.disabled=0
 LEFT JOIN engine_targets et ON et.engine_id=e.id
 LEFT JOIN subscription_restore_engines r ON r.engine_id=e.id AND r.reason!='restore' AND r.state!='matched'
 LEFT JOIN tasks k ON k.id=r.task_id
 WHERE e.ownership='managed' AND (u.role='admin' OR EXISTS(SELECT 1 FROM engine_node_grants g WHERE g.node_id=n.id AND g.user_id=u.id))`

const serviceEngineState = `CASE WHEN r.engine_id IS NOT NULL AND r.state!='mismatch' THEN 'unknown' ELSE e.status END AS status,
 CASE WHEN r.engine_id IS NOT NULL AND r.state!='mismatch' THEN 0 ELSE e.observed_revision END AS observed_revision,
 CASE WHEN r.engine_id IS NOT NULL THEN coalesce(json_extract(k.result_json,'$.error_code'), k.last_error,'') ELSE ` + latestEngineError + ` END AS last_error,
 CASE WHEN r.engine_id IS NULL AND et.sync_error!='' THEN 'failed'
  WHEN EXISTS(SELECT 1 FROM engine_operations o WHERE o.engine_id=e.id AND o.active=1) THEN 'syncing'
  WHEN r.engine_id IS NOT NULL THEN 'unverified' WHEN et.revision>e.observed_revision THEN 'pending'
  WHEN et.engine_id IS NOT NULL THEN 'synced' ELSE 'unpublished' END AS sync_state`

func servicePresets(ctx context.Context, tx *sql.Tx, actor string) (map[string]proxy.Preset, []byte, error) {
	rows, err := tx.QueryContext(ctx, `SELECT id,config_json FROM protocol_presets WHERE id IN (
		SELECT json_extract(svc.value,'$.preset_id') FROM engine_drafts d JOIN engines e ON e.id=d.engine_id
		JOIN users u ON u.id=? AND u.disabled=0 CROSS JOIN json_each(d.services_json) svc
		WHERE e.ownership='managed' AND (u.role='admin' OR EXISTS (
		SELECT 1 FROM engine_node_grants g WHERE g.node_id=e.node_id AND g.user_id=u.id))) ORDER BY id`, actor)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	presets := map[string]proxy.Preset{}
	hash := sha256.New()
	for rows.Next() {
		var p proxy.Preset
		var raw []byte
		if err := rows.Scan(&p.ID, &raw); err != nil {
			return nil, nil, err
		}
		if err := json.Unmarshal(raw, &p.Config); err != nil {
			return nil, nil, err
		}
		p.Referenceable = proxy.PresetReferenceable(p.Config)
		presets[p.ID] = p
		hash.Write([]byte(p.ID))
		hash.Write([]byte{0})
		hash.Write(raw)
		hash.Write([]byte{0})
	}
	return presets, hash.Sum(nil), rows.Err()
}

const servicePageColumns = `e.id,e.name,e.node_id,e.run_intent,e.desired_revision, d.version,
 CASE WHEN r.engine_id IS NOT NULL AND r.state!='mismatch' THEN '' ELSE coalesce(e.version,'') END,
 n.singbox_users_capable,e.singbox_metering,coalesce(et.revision,0),
 CASE WHEN r.engine_id IS NULL THEN coalesce(et.sync_error,'') ELSE '' END,
 CASE WHEN r.engine_id IS NULL AND et.sync_error!='' THEN ` + engineSyncDiagnostic + ` ELSE '' END,
 d.services_json, coalesce(json_extract(et.public_snapshot,'$.services'),'[]'),` + serviceEngineState

func scanServiceEngine(rows *sql.Rows) (proxy.Engine, error) {
	var engine proxy.Engine
	var draft, applied string
	err := rows.Scan(&engine.ID, &engine.Name, &engine.NodeID, &engine.RunIntent, &engine.DesiredRevision, &engine.Draft.Version,
		&engine.Version, &engine.SingboxUsersCapable, &engine.SingboxMetering, &engine.PublishedRevision,
		&engine.SyncError, &engine.SyncErrorMessage, &draft, &applied, &engine.Status, &engine.ObservedRevision, &engine.LastError, &engine.SyncState)
	if err != nil {
		return engine, err
	}
	if err = json.Unmarshal([]byte(draft), &engine.Draft.Services); err != nil {
		return engine, err
	}
	if engine.PublishedRevision > 0 {
		engine.PublishedDraft = &proxy.Draft{}
		err = json.Unmarshal([]byte(applied), &engine.PublishedDraft.Services)
	}
	return engine, err
}

func (s *Store) ProxyServices(ctx context.Context, actor string, q proxy.ServiceListQuery) (proxy.ServiceList, error) {
	out := proxy.ServiceList{Items: []proxy.ServiceListItem{}, Nodes: []proxy.ServiceNode{}}
	if q.Limit < 1 || q.Limit > 50 || !validSubscriptionSearch(q.Search) {
		return out, proxy.ErrInvalid
	}
	tx, err := s.reader().BeginTx(ctx, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	if err = presetAccess(ctx, tx, actor, false); err != nil {
		return out, err
	}
	nodes, err := serviceNodes(ctx, tx, actor, &out)
	if err != nil {
		return out, err
	}
	relays, managed, err := s.serviceRelayIndex(ctx, tx, actor, nodes)
	if err != nil {
		return out, err
	}
	presets, presetHash, err := servicePresets(ctx, tx, actor)
	if err != nil {
		return out, err
	}
	if err := s.serviceListCounts(ctx, tx, actor, managed, presets, presetHash, &out); err != nil {
		return out, err
	}
	keyword := strings.ToLower(strings.TrimSpace(q.Search))
	pageQuery := ""
	args := []any{actor}
	if q.Node != "" {
		pageQuery += " AND e.node_id=?"
		args = append(args, q.Node)
	}
	if q.Engine != "" {
		pageQuery += " AND e.name=?"
		args = append(args, q.Engine)
	}
	readPage := func(where string, args []any, selectedOnly bool) error {
		rows, err := tx.QueryContext(ctx, "SELECT "+servicePageColumns+serviceEngineFrom+where+" ORDER BY e.id", args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			e, err := scanServiceEngine(rows)
			if err != nil {
				return err
			}
			node := nodes[e.NodeID]
			published := map[string]*proxy.Service{}
			if e.PublishedDraft != nil {
				for i := range e.PublishedDraft.Services {
					v := &e.PublishedDraft.Services[i]
					published[v.ID] = v
				}
			}
			slices.SortFunc(e.Draft.Services, func(a, b proxy.Service) int { return strings.Compare(a.ID, b.ID) })
			for _, svc := range e.Draft.Services {
				key := e.ID + "/" + svc.ID
				if _, ok := managed[key]; e.Name == "realm" && ok {
					continue
				}
				if selectedOnly && key != q.Selected {
					continue
				}
				protocol, presetName := "VLESS / TCP / REALITY", ""
				if e.Name == "realm" {
					protocol = "TCP 转发"
				}
				if svc.PresetID != "" {
					p, ok := presets[svc.PresetID]
					if !ok {
						return proxy.ErrUnavailable
					}
					presetName = p.Config.Name
					protocol = strings.ToUpper(p.Config.Protocol + " / " + p.Config.Transport + " / " + p.Config.Security)
					if p.Referenceable {
						svc = proxy.ResolvePreset(svc, p.Config)
					}
				}
				switch svc.Protocol {
				case "udp":
					protocol = "UDP 转发"
				case "socks5":
					protocol = "SOCKS5 / TCP"
				case "http":
					protocol = "HTTP / TCP"
				case "hysteria2":
					protocol = "Hysteria2 / QUIC / TLS"
				case "tuic":
					protocol = "TUIC v5 / QUIC / TLS"
				case "shadowsocks":
					protocol = "Shadowsocks / TCP / " + svc.Method
				}
				item := proxy.DescribeService(node.ServiceNode, e, svc, published[svc.ID], presetName, protocol)
				item.RelayEligible = item.RelayEligible && node.export
				item.SharedUsersCapable, item.SharedUsersUnsupportedReason = describeSharedCapability(node.sharedCapable, e, svc)
				pending := slices.Contains([]string{"draft", "pending", "unpublished", "pending_delete"}, item.Configuration)
				running := item.Runtime == "running"
				attention := item.Runtime == "degraded" || e.SyncState == "failed" || node.State != "online" || e.LastError == "engine_external"
				if selectedOnly {
					out.Selected = &item
					return nil
				}
				if q.Status == "running" && !running || q.Status == "pending" && !pending || q.Status == "attention" && !attention {
					continue
				}
				refs := relays[key]
				if q.Access == "relayed" && len(refs) == 0 || q.Access == "direct" && (len(refs) > 0 || e.Name == "realm") {
					continue
				}
				if !item.MatchesSearch(keyword) && !slices.ContainsFunc(refs, func(ref serviceRelayRef) bool { return strings.Contains(ref.search, keyword) }) {
					continue
				}
				out.Total++
				if out.Total > q.Offset && len(out.Items) < q.Limit {
					out.Items = append(out.Items, item)
				}
			}
		}
		return rows.Err()
	}
	if err = readPage(pageQuery, args, false); err != nil {
		return out, err
	}
	if engine, _, ok := strings.Cut(q.Selected, "/"); ok && !slices.ContainsFunc(out.Items, func(i proxy.ServiceListItem) bool { return i.ID == q.Selected }) {
		if err = readPage(" AND e.id=?", []any{actor, engine}, true); err != nil {
			return out, err
		}
	}
	// Only aggregate relay states for the returned page and a deep-linked service.
	items := make(map[string]*proxy.ServiceListItem, len(out.Items)+1)
	for i := range out.Items {
		items[out.Items[i].ID] = &out.Items[i]
	}
	if out.Selected != nil {
		items[out.Selected.ID] = out.Selected
	}
	// One route can serve, target and draft different services on this page.
	// Resolve once, then count each index match in route ID order.
	byRoute := map[string][]*proxy.ServiceListItem{}
	for key, item := range items {
		for _, ref := range relays[key] {
			byRoute[ref.id] = append(byRoute[ref.id], item)
		}
	}
	err = s.visitRelayIDs(ctx, tx, actor, slices.Sorted(maps.Keys(byRoute)), func(route proxy.RelaySummary) {
		if !route.CleanupOnly {
			for _, item := range byRoute[route.ID] {
				item.RelaySummary.Add(route, item.Engine.ID, item.Service.ID)
			}
		}
	})
	if err != nil {
		return out, err
	}
	if err = serviceMemberCounts(ctx, tx, items); err != nil {
		return out, err
	}
	return out, tx.Commit()
}
