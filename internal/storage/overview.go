package storage

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"math/big"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/vioira/viorka/internal/auth"
	"github.com/vioira/viorka/internal/inventory"
	"github.com/vioira/viorka/internal/proxy"
	"github.com/vioira/viorka/internal/scheduler"
	"github.com/vioira/viorka/internal/subscription"
	v1 "github.com/vioira/viorka/protocol/v1"
)

const overviewDay = 24 * time.Hour

func (s *Store) Overview(ctx context.Context, actor string) (inventory.Overview, error) {
	nowTime := time.Now().UTC()
	out := inventory.Overview{
		Attention:   []inventory.OverviewAttention{},
		Protocols:   []inventory.OverviewProtocolCount{},
		RecentTasks: []inventory.OverviewTaskItem{},
	}
	var actorRole string
	err := s.reader().QueryRowContext(ctx, `SELECT role FROM users WHERE id=? AND disabled=0`, actor).Scan(&actorRole)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return out, err
	}
	isAdmin := actorRole == "admin"

	err = s.reader().QueryRowContext(ctx, `SELECT count(*),
 count(*) FILTER (WHERE state='online'),
 count(*) FILTER (WHERE state='offline'),
 count(*) FILTER (WHERE state='pending'),
 count(*) FILTER (WHERE state='disabled') FROM nodes`).Scan(&out.Nodes, &out.Online, &out.Offline, &out.Pending, &out.Disabled)
	if err != nil {
		return out, err
	}
	out.Tasks, out.NextChange, err = s.taskSummaryWindow(ctx)
	if err != nil {
		return out, err
	}

	// Offline nodes attention
	rows, err := s.reader().QueryContext(ctx, `SELECT id,name,coalesce(last_seen_at,'') FROM nodes WHERE state='offline' ORDER BY id LIMIT 5`)
	if err != nil {
		return out, err
	}
	for rows.Next() {
		var id, name, lastSeen string
		if err = rows.Scan(&id, &name, &lastSeen); err != nil {
			rows.Close()
			return out, err
		}
		out.AddAttention(inventory.OverviewAttention{
			NodeID:     id,
			Title:      name + " 离线",
			Detail:     "节点上的服务状态待确认",
			Tone:       "danger",
			Category:   "node",
			Route:      "/nodes/" + id,
			OccurredAt: lastSeen,
		})
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return out, err
	}

	// Authorized engines, protocol breakdown, and sync status
	protocolCounts := map[string]int{}
	rows, err = s.reader().QueryContext(ctx, `SELECT e.node_id,e.name,d.services_json,d.routing_json,d.outbound_ip_mode,coalesce(t.public_snapshot,''),
	 CASE WHEN r.engine_id IS NULL AND t.sync_error!='' THEN 'failed'
	 WHEN EXISTS(SELECT 1 FROM engine_operations o WHERE o.engine_id=e.id AND o.active=1) THEN 'syncing'
	 WHEN r.engine_id IS NOT NULL OR t.engine_id IS NULL OR t.revision>e.observed_revision THEN 'pending'
	 ELSE 'synced' END
	 FROM engines e JOIN engine_drafts d ON d.engine_id=e.id LEFT JOIN engine_targets t ON t.engine_id=e.id
	 LEFT JOIN subscription_restore_engines r ON r.engine_id=e.id AND r.reason!='restore' AND r.state!='matched'
	 JOIN users u ON u.id=? AND u.disabled=0 WHERE u.role='admin'
	 OR EXISTS(SELECT 1 FROM engine_node_grants g WHERE g.user_id=u.id AND g.node_id=e.node_id)
	 ORDER BY e.node_id,e.id`, actor)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var node, name, state, mode string
		var services, routing, snapshot sql.RawBytes
		if err = rows.Scan(&node, &name, &services, &routing, &mode, &snapshot, &state); err != nil {
			return out, err
		}
		stats, err := s.overviewDraft(services, routing, mode, snapshot)
		if err != nil {
			return out, err
		}
		if stats.count == 0 {
			continue
		}
		if name == "realm" {
			protocolCounts["realm"] += stats.count
		} else {
			for protocol, n := range stats.protocols {
				protocolCounts[protocol] += n
			}
		}
		out.Services += stats.count
		if state == "synced" && stats.equal {
			out.Synced += stats.count
			continue
		}
		title, detail, tone := "配置待同步", "当前草稿尚未全部应用到节点", "warning"
		if state == "failed" {
			out.FailedServices += stats.count
			title, detail, tone = "配置同步失败", "请进入节点查看同步状态并重试", "danger"
		} else {
			out.PendingServices += stats.count
			if state == "syncing" {
				title, detail = "配置同步中", "等待 Agent 执行结果"
			}
		}
		out.AddAttention(inventory.OverviewAttention{NodeID: node, Title: name + " " + title, Detail: detail, Tone: tone, Category: "service", Route: "/nodes/" + node + "?tab=engines"})
	}
	if err = rows.Err(); err != nil {
		return out, err
	}
	rows.Close()
	for proto, count := range protocolCounts {
		if count > 0 {
			out.Protocols = append(out.Protocols, inventory.OverviewProtocolCount{Protocol: proto, Count: count})
		}
	}
	slices.SortFunc(out.Protocols, func(a, b inventory.OverviewProtocolCount) int {
		if a.Count != b.Count {
			return b.Count - a.Count
		}
		return strings.Compare(a.Protocol, b.Protocol)
	})

	// Relay routes health (authorized engines only)
	if err = s.overviewRelays(ctx, actor, &out); err != nil {
		return out, err
	}

	// Certificates lifecycle (authorized or admin)
	if err = s.overviewCertificates(ctx, actor, isAdmin, nowTime, &out); err != nil {
		return out, err
	}

	// Agent versions & node billing expiry
	if err = s.overviewAgentsAndBilling(ctx, nowTime, &out); err != nil {
		return out, err
	}

	// Recent tasks (all authenticated users)
	if err = s.overviewRecentTasks(ctx, &out); err != nil {
		return out, err
	}

	// Admin-only: members quota summary + recent audit logs
	if isAdmin {
		if err = s.overviewMembers(ctx, nowTime, &out); err != nil {
			return out, err
		}
		if err = s.overviewRecentAudit(ctx, &out); err != nil {
			return out, err
		}
	}

	return out, nil
}

type overviewDraftStats struct {
	count     int
	protocols map[string]int
	equal     bool
}

// Authorization and runtime state are read on every query. Only the summary
// of these exact public configuration bytes can be reused across actors.
func (s *Store) overviewDraft(services, routing []byte, mode string, snapshot []byte) (overviewDraftStats, error) {
	h := sha256.New()
	h.Write(services)
	h.Write([]byte{0})
	h.Write(routing)
	h.Write([]byte{0})
	h.Write([]byte(mode))
	h.Write([]byte{0})
	h.Write(snapshot)
	var key [32]byte
	h.Sum(key[:0])
	if stats, ok := s.overviewDrafts.get(key); ok {
		return stats, nil
	}

	var draft proxy.Draft
	var stats overviewDraftStats
	if err := json.Unmarshal(services, &draft.Services); err != nil {
		return stats, err
	}
	stats.protocols = make(map[string]int)
	for _, svc := range draft.Services {
		if !svc.PendingDelete {
			stats.count++
			stats.protocols[normalizeOverviewProtocol(svc.Protocol)]++
		}
	}
	if len(snapshot) > 0 && stats.count > 0 {
		var pub struct {
			Services, Routing json.RawMessage
			OutboundIPMode    string `json:"outbound_ip_mode"`
		}
		if err := json.Unmarshal(snapshot, &pub); err != nil {
			return stats, err
		}
		if len(pub.Routing) == 0 {
			pub.Routing = json.RawMessage("null")
		}
		stats.equal = bytes.Equal(pub.Services, services) && bytes.Equal(pub.Routing, routing)
		if !stats.equal {
			// Compare legacy representations semantically, including omitted
			// optional fields and differences in JSON field order.
			var published proxy.Draft
			if err := json.Unmarshal(snapshot, &published); err != nil {
				return stats, err
			}
			if err := json.Unmarshal(routing, &draft.Routing); err != nil {
				return stats, err
			}
			stats.equal = reflect.DeepEqual(draft.Services, published.Services) && reflect.DeepEqual(draft.Routing, published.Routing)
		}
		stats.equal = stats.equal && mode == canonicalOutboundIPMode(pub.OutboundIPMode)
	}
	s.overviewDrafts.put(key, stats)
	return stats, nil
}

func normalizeOverviewProtocol(p string) string {
	switch strings.ToLower(strings.TrimSpace(p)) {
	case "", "vless":
		return "vless"
	case "hysteria2":
		return "hysteria2"
	case "tuic":
		return "tuic"
	case "shadowsocks":
		return "shadowsocks"
	case "socks5":
		return "socks5"
	case "http":
		return "http"
	case "tcp", "udp", "realm":
		return "realm"
	default:
		return "other"
	}
}

func (s *Store) overviewRelays(ctx context.Context, actor string, out *inventory.Overview) error {
	rows, err := s.reader().QueryContext(ctx, `SELECT r.id,e.node_id,coalesce(json_extract(r.draft_json,'$.name'),''),
 r.target_revision,r.confirmed_revision,r.stopped_at,coalesce(q.state,''),coalesce(q.checked_at,''),`+relayReadLanding+relayReadFrom+`
 LEFT JOIN relay_public_probes q ON q.route_id=r.id AND q.revision=r.target_revision AND q.epoch=r.verify_after
 WHERE r.deleted=0 AND `+relayReadAccess+` ORDER BY r.id`, actor)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id, nodeID, name, stoppedAt, probeState, probeAt string
		var targetRev, confirmedRev int64
		var canReadLanding bool
		if err = rows.Scan(&id, &nodeID, &name, &targetRev, &confirmedRev, &stoppedAt, &probeState, &probeAt, &canReadLanding); err != nil {
			return err
		}
		out.Relays.Total++
		if stoppedAt != "" {
			out.Relays.Stopped++
			continue
		}
		if !canReadLanding {
			out.Relays.Pending++
			continue
		}
		switch {
		case probeState == "passed" && confirmedRev == targetRev:
			out.Relays.Passed++
		case probeState == "failed":
			// A failed probe clears confirmed_revision but remains the current result.
			out.Relays.Failed++
			if name == "" {
				name = id
			}
			if out.Relays.Note == "" {
				out.Relays.Note = name + " 公网探测失败"
			}
			out.AddAttention(inventory.OverviewAttention{
				NodeID:     nodeID,
				Title:      "中转 " + name + " 探测失败",
				Detail:     "公网连通性探测未通过，请检查入口与落地状态",
				Tone:       "danger",
				Category:   "service",
				Route:      "/proxy/relays",
				OccurredAt: probeAt,
			})
		default:
			out.Relays.Pending++
		}
	}
	return rows.Err()
}

func (s *Store) overviewCertificates(ctx context.Context, actor string, isAdmin bool, nowTime time.Time, out *inventory.Overview) error {
	rows, err := s.reader().QueryContext(ctx, `SELECT c.id, c.name, v.not_after, coalesce(c.last_scan_error,''), coalesce(c.last_scanned_at,'')
 FROM certificates c JOIN certificate_versions v ON v.certificate_id=c.id AND v.version=c.latest_version
 WHERE v.revoked_at='' AND (?=1 OR EXISTS(SELECT 1 FROM certificate_node_grants g JOIN engine_node_grants a ON a.node_id=g.node_id WHERE g.certificate_id=c.id AND a.user_id=?))
 ORDER BY v.not_after ASC, c.id ASC`, isAdmin, actor)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id, name, notAfter, scanErr, scannedAt string
		if err = rows.Scan(&id, &name, &notAfter, &scanErr, &scannedAt); err != nil {
			return err
		}
		out.Certificates.Total++
		if scanErr != "" {
			out.Certificates.ScanErrorCount++
			out.AddAttention(inventory.OverviewAttention{
				Title:      "证书 " + name + " 目录扫描失败",
				Detail:     "最近一次自动扫描异常，请前往证书页核查",
				Tone:       "warning",
				Category:   "lifecycle",
				Route:      "/proxy/certificates",
				OccurredAt: scannedAt,
			})
		}
		expiry, parseErr := time.Parse(time.RFC3339Nano, notAfter)
		if parseErr != nil {
			continue
		}
		remaining := expiry.Sub(nowTime)
		days := int64(remaining / overviewDay)
		if remaining < 0 && remaining%overviewDay != 0 {
			days--
		}
		nearest := out.Certificates.NearestDays == nil || days < *out.Certificates.NearestDays
		if nearest {
			out.Certificates.NearestDays = &days
			out.Certificates.NearestName = name
		}
		const warningWindow = 14 * overviewDay
		out.ScheduleChange(nowTime, expiry.Add(-warningWindow))
		out.ScheduleChange(nowTime, expiry)
		if days > 0 && (nearest || remaining <= warningWindow) {
			// A floored day count decrements just after crossing the whole-day boundary.
			out.ScheduleChange(nowTime, nowTime.Add(remaining%overviewDay+time.Nanosecond))
		}
		if remaining <= 0 {
			out.Certificates.Expired++
			out.Certificates.ExpiringSoon++
			out.AddAttention(inventory.OverviewAttention{
				Title:      "证书 " + name + " 已过期",
				Detail:     "请立即上传或续签新版本证书并下发到关联节点",
				Tone:       "danger",
				Category:   "lifecycle",
				Route:      "/proxy/certificates",
				OccurredAt: notAfter,
			})
		} else if remaining <= warningWindow {
			out.Certificates.ExpiringSoon++
			detail := "不足 1 天到期，请提前续签"
			if days > 0 {
				detail = fmt.Sprintf("剩余 %d 天到期，请提前续签", days)
			}
			out.AddAttention(inventory.OverviewAttention{
				Title:      "证书 " + name + " 即将过期",
				Detail:     detail,
				Tone:       "warning",
				Category:   "lifecycle",
				Route:      "/proxy/certificates",
				OccurredAt: notAfter,
			})
		}
	}
	return rows.Err()
}

func (s *Store) overviewAgentsAndBilling(ctx context.Context, nowTime time.Time, out *inventory.Overview) error {
	rows, err := s.reader().QueryContext(ctx, `SELECT n.id, n.name, n.state, coalesce(n.agent_version,''), coalesce(n.rental_expires_at,''),
 coalesce(a.version,''), coalesce(a.sha256,''), coalesce(a.checked_at,'')
 FROM nodes n LEFT JOIN agent_release_assets a ON `+agentReleaseMatch+`
 WHERE n.state!='disabled' ORDER BY n.id`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id, name, state, currentVer, rentalExp, targetVer, targetSHA, checkedAt string
		if err = rows.Scan(&id, &name, &state, &currentVer, &rentalExp, &targetVer, &targetSHA, &checkedAt); err != nil {
			return err
		}
		if state == "online" || state == "offline" {
			out.Agents.Total++
			u := v1.AgentUpdate{Version: targetVer, SHA256: targetSHA}
			checked, parseErr := time.Parse(time.RFC3339Nano, checkedAt)
			freshUntil := checked.Add(agentReleaseMaxAge)
			if parseErr == nil && u.Valid() && freshUntil.After(nowTime) {
				out.ScheduleChange(nowTime, freshUntil)
				if out.Agents.LatestVersion == "" || u.NewerThan(out.Agents.LatestVersion) {
					out.Agents.LatestVersion = u.Version
				}
				if _, parseErr := v1.ParseReleaseVersion(currentVer); parseErr == nil {
					if u.NewerThan(currentVer) {
						out.Agents.Updatable++
					} else {
						out.Agents.UpToDate++
					}
				}
			}
		}
		expiry, parseErr := time.Parse(time.RFC3339Nano, rentalExp)
		if parseErr != nil {
			continue
		}
		const warningWindow = 7 * overviewDay
		out.ScheduleChange(nowTime, expiry.Add(-warningWindow))
		out.ScheduleChange(nowTime, expiry)
		out.Billing.TrackedNodes++
		remaining := expiry.Sub(nowTime)
		if remaining > warningWindow {
			continue
		}
		out.Billing.Expiring7d++
		attention := inventory.OverviewAttention{
			NodeID:     id,
			Category:   "lifecycle",
			Route:      "/nodes/" + id,
			OccurredAt: rentalExp,
		}
		if remaining <= 0 {
			out.Billing.Expired++
			attention.Title = name + " 续费已到期"
			attention.Detail = "节点租期已过，请确认机房续费状态并更新到期时间"
			attention.Tone = "danger"
		} else {
			days := (remaining-1)/overviewDay + 1
			out.ScheduleChange(nowTime, expiry.Add(-(days-1)*overviewDay))
			attention.Title = name + " 即将到期"
			attention.Detail = fmt.Sprintf("节点租期剩余约 %d 天，请及时处理续费", days)
			attention.Tone = "warning"
		}
		out.AddAttention(attention)
	}
	return rows.Err()
}

func (s *Store) overviewRecentTasks(ctx context.Context, out *inventory.Overview) error {
	rows, err := s.reader().QueryContext(ctx, `SELECT t.id, t.node_id, n.name, t.task_type, t.state, t.updated_at,`+relayProbeColumns+`
 FROM tasks t JOIN nodes n ON n.id=t.node_id WHERE `+visibleTask+`
 ORDER BY t.updated_at DESC, t.id DESC LIMIT 5`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var item inventory.OverviewTaskItem
		var probe scheduler.TaskRelayProbe
		if err = rows.Scan(&item.ID, &item.NodeID, &item.NodeName, &item.Operation, &item.State, &item.UpdatedAt, &probe.Source, &probe.Listen, &probe.Dial); err != nil {
			return err
		}
		if probe.Source != "" {
			item.RelayProbe = &probe
		}
		out.RecentTasks = append(out.RecentTasks, item)
	}
	return rows.Err()
}

func (s *Store) overviewRecentAudit(ctx context.Context, out *inventory.Overview) error {
	rows, err := s.reader().QueryContext(ctx, `SELECT a.id, COALESCE(u.username,a.actor_id,'系统'), a.action, a.resource_type, COALESCE(a.resource_id,''), a.created_at
 FROM audit_logs a LEFT JOIN users u ON u.id=a.actor_id
 ORDER BY a.created_at DESC, a.id DESC LIMIT 5`)
	if err != nil {
		return err
	}
	defer rows.Close()
	items := []inventory.OverviewAuditItem{}
	for rows.Next() {
		var item inventory.OverviewAuditItem
		if err = rows.Scan(&item.ID, &item.Actor, &item.Action, &item.ResourceType, &item.ResourceID, &item.CreatedAt); err != nil {
			return err
		}
		items = append(items, item)
	}
	if err = rows.Err(); err != nil {
		return err
	}
	out.RecentAudit = items
	return nil
}

// Scan members by primary key and close the cursor before reading their
// service summaries on the same repeatable-read snapshot.
func overviewMemberBatch(ctx context.Context, tx *sql.Tx, nowTime time.Time, after string, limit int) ([]subscription.MemberSummary, error) {
	rows, err := tx.QueryContext(ctx, `SELECT u.id, u.username, u.disabled,
 coalesce(s.id,''), s.token_hash IS NULL,
 coalesce(sq.limit_bytes,0), coalesce(sq.used_bytes,0), coalesce(sq.reset_day,1), coalesce(sq.expires_at,''), coalesce(sq.period_start,''),
 coalesce(rq.limit_bytes,0), coalesce(rq.used_bytes,0), coalesce(rq.reset_day,1), coalesce(rq.expires_at,''), coalesce(rq.period_start,''),
 (SELECT count(*) FROM relay_routes r WHERE r.deleted=0 AND r.quota_user_id=u.id)
 FROM users u
 LEFT JOIN subscriptions s ON s.user_id=u.id
 LEFT JOIN user_quotas sq ON sq.user_id=u.id AND sq.kind='subscription'
 LEFT JOIN user_quotas rq ON rq.user_id=u.id AND rq.kind='relay'
 WHERE u.role='member' AND u.deleted_at='' AND u.id>? ORDER BY u.id LIMIT ?`, after, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var batch []subscription.MemberSummary
	for rows.Next() {
		var item subscription.MemberSummary
		subQ, relayQ := &item.SubscriptionQuota, &item.RelayQuota
		var subStart, relayStart string
		if err := rows.Scan(&item.ID, &item.Username, &item.Disabled, &item.SubscriptionID, &item.SubscriptionRevoked,
			&subQ.LimitBytes, &subQ.UsedBytes, &subQ.ResetDay, &subQ.ExpiresAt, &subStart,
			&relayQ.LimitBytes, &relayQ.UsedBytes, &relayQ.ResetDay, &relayQ.ExpiresAt, &relayStart,
			&item.RelayCount); err != nil {
			return nil, err
		}
		applyMemberQuotaPeriod(subQ, subStart, nowTime)
		applyMemberQuotaPeriod(relayQ, relayStart, nowTime)
		item.HasSubscription = item.SubscriptionID != ""
		item.SubscriptionRevoked = item.HasSubscription && item.SubscriptionRevoked
		batch = append(batch, item)
	}
	return batch, rows.Err()
}

func (s *Store) overviewMembers(ctx context.Context, nowTime time.Time, out *inventory.Overview) error {
	summary := &inventory.OverviewMemberSummary{
		Clients:    []inventory.OverviewClientFormatCount{},
		TopMembers: []inventory.OverviewMemberQuotaItem{},
	}
	tx, err := s.reader().BeginTx(ctx, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return err
	}
	defer tx.Rollback()
	type candidate struct {
		item  inventory.OverviewMemberQuotaItem
		ratio float64
	}
	var candidates []candidate
	const limit = 100
	var after string
	relayStatuses := make(map[memberRelayOwner]string)
	for {
		batch, err := overviewMemberBatch(ctx, tx, nowTime, after, limit)
		if err != nil {
			return err
		}
		subIDs := make([]string, 0, len(batch))
		for i := range batch {
			item := &batch[i]
			// Inactive and quota states take precedence over service status.
			(memberServiceCounts{}).apply(item)
			if item.Category == "healthy" {
				subIDs = append(subIDs, item.SubscriptionID)
			}
		}
		counts, err := s.memberServiceSummaryTx(ctx, tx, subIDs, nowTime, relayStatuses)
		if err != nil {
			return err
		}
		for i := range batch {
			item := &batch[i]
			if item.Category == "healthy" {
				counts[item.SubscriptionID].apply(item)
			}
			id, username, disabled := item.ID, item.Username, item.Disabled
			subQ, relayQ, relayCount := item.SubscriptionQuota, item.RelayQuota, item.RelayCount
			summary.Total++
			summary.TotalUsed += subQ.UsedBytes + relayQ.UsedBytes

			switch item.Category {
			case "healthy":
				summary.Healthy++
			case "quota":
				summary.Quota++
			case "attention":
				summary.Attention++
			default:
				summary.Inactive++
			}

			// Pick the highest-pressure quota bucket for this active member
			if !disabled {
				primary := subQ
				kind := "subscription"
				if relayCount > 0 && quotaPressure(relayQ) > quotaPressure(subQ) {
					primary = relayQ
					kind = "relay"
				}
				ratio := quotaPressure(primary)
				if primary.UsedBytes > 0 || primary.LimitBytes > 0 || primary.Status != "active" {
					candidates = append(candidates, candidate{
						item: inventory.OverviewMemberQuotaItem{
							ID:         id,
							Username:   username,
							UsedBytes:  primary.UsedBytes,
							LimitBytes: primary.LimitBytes,
							Status:     primary.Status,
							Kind:       kind,
						},
						ratio: ratio,
					})
				}
				if primary.Status == "exhausted" {
					out.AddAttention(inventory.OverviewAttention{
						Title:    "成员 " + username + " 流量已耗尽",
						Detail:   "当前计费周期已达限额，服务已自动限制",
						Tone:     "danger",
						Category: "member",
						Route:    "/subscriptions",
					})
				} else if primary.Status == "expired" {
					out.AddAttention(inventory.OverviewAttention{
						Title:    "成员 " + username + " 配额已过期",
						Detail:   "成员有效期已截止，请确认是否续期",
						Tone:     "danger",
						Category: "member",
						Route:    "/subscriptions",
					})
				} else if primary.LimitBytes > 0 && ratio >= 0.9 {
					out.AddAttention(inventory.OverviewAttention{
						Title:    fmt.Sprintf("成员 %s 配额使用率 %.0f%%", username, math.Min(ratio*100, 100)),
						Detail:   "已接近周期限额阈值，建议关注或扩容",
						Tone:     "warning",
						Category: "member",
						Route:    "/subscriptions",
					})
				}
			}
		}
		// Keep only the best five across batches.
		slices.SortFunc(candidates, func(a, b candidate) int {
			if a.ratio != b.ratio {
				if a.ratio > b.ratio {
					return -1
				}
				return 1
			}
			if a.item.UsedBytes != b.item.UsedBytes {
				if a.item.UsedBytes > b.item.UsedBytes {
					return -1
				}
				return 1
			}
			return strings.Compare(a.item.Username, b.item.Username)
		})
		if len(candidates) > 5 {
			candidates = candidates[:5]
		}

		if len(batch) < limit {
			break
		}
		after = batch[len(batch)-1].ID
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	for _, c := range candidates {
		summary.TopMembers = append(summary.TopMembers, c.item)
	}

	if err = s.overviewSubscriptionFetches(ctx, nowTime, out, summary); err != nil {
		return err
	}

	out.Members = summary
	return nil
}

func quotaPressure(q auth.MemberQuota) float64 {
	if q.Status == "expired" || q.Status == "exhausted" {
		return 1.1
	}
	if q.LimitBytes > 0 {
		return float64(q.UsedBytes) / float64(q.LimitBytes)
	}
	return 0
}

type overviewTrafficCoverage struct {
	firstDate    string
	collectionMs int64
}

// Resetting registration replaces enrollment_used_at. Retained daily ledgers
// preserve earlier registrations, including legacy rows without a generation.
func overviewTrafficNodes(ctx context.Context, tx *sql.Tx, loc *time.Location) (map[string]overviewTrafficCoverage, error) {
	rows, err := tx.QueryContext(ctx, `SELECT n.id, COALESCE(
   (SELECT MIN(d.registration_at) FROM node_daily_traffic d WHERE d.node_id=n.id AND d.registration_at>''),
   n.enrollment_used_at,n.created_at),
   (SELECT MIN(d.day_start) FROM node_daily_traffic d WHERE d.node_id=n.id AND d.registration_at=''),
   COALESCE(t.collection_seconds,?)
   FROM nodes n LEFT JOIN node_telemetry_settings t ON t.node_id=n.id
   WHERE n.state IN ('online','offline')`, v1.DefaultTelemetrySettings().CollectionSeconds)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	nodes := make(map[string]overviewTrafficCoverage)
	for rows.Next() {
		var id, registered string
		var legacyStart sql.NullInt64
		var collectionSeconds int64
		if err := rows.Scan(&id, &registered, &legacyStart, &collectionSeconds); err != nil {
			return nil, err
		}
		first, err := time.Parse(time.RFC3339Nano, registered)
		if err != nil {
			return nil, err
		}
		if legacyStart.Valid && time.UnixMilli(legacyStart.Int64).Before(first) {
			first = time.UnixMilli(legacyStart.Int64)
		}
		nodes[id] = overviewTrafficCoverage{
			firstDate:    first.In(loc).Format(time.DateOnly),
			collectionMs: collectionSeconds * time.Second.Milliseconds(),
		}
	}
	return nodes, rows.Err()
}

// Daily records remain indivisible: group by their start date in the requested
// timezone, never prorate a daily counter into fabricated hourly measurements.
func (s *Store) OverviewTraffic(ctx context.Context, days int, loc *time.Location, now time.Time) (inventory.OverviewTraffic, error) {
	local := now.In(loc)
	end := time.Date(local.Year(), local.Month(), local.Day()+1, 0, 0, 0, 0, loc)
	start := end.AddDate(0, 0, -days)
	out := inventory.OverviewTraffic{
		NextChange: end,
		Start:      start.UTC().Format(time.RFC3339),
		End:        now.UTC().Format(time.RFC3339),
		Timezone:   loc.String(),
		Points:     make([]inventory.OverviewTrafficPoint, days),
		TopNodes:   []inventory.OverviewTrafficNode{},
	}
	snapshot, err := s.reader().BeginTx(ctx, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return out, err
	}
	defer snapshot.Rollback()
	coverage, err := overviewTrafficNodes(ctx, snapshot, loc)
	if err != nil {
		return out, err
	}
	out.ExpectedNodes = len(coverage)
	type bucket struct {
		rx, tx      big.Int
		nodes       map[string]bool
		sampledAtMs int64
	}
	type nodeTotal struct {
		id, name, country, state string
		rx, tx, sum              big.Int
	}
	nodeTotals := map[string]*nodeTotal{}
	buckets := make([]bucket, days)
	dates := map[string]int{}
	for i := range out.Points {
		date := start.AddDate(0, 0, i).Format("2006-01-02")
		out.Points[i].Date = date
		dates[date] = i
		buckets[i].nodes = map[string]bool{}
	}
	rows, err := snapshot.QueryContext(ctx, `SELECT d.node_id,n.name,n.geo_country_code,n.state,d.day_start,d.day_end,d.rx_bytes,d.tx_bytes,d.sampled_at,d.quality FROM node_daily_traffic d JOIN nodes n ON n.id=d.node_id WHERE n.state IN ('online','offline') AND d.day_start>=? AND d.day_start<=? AND `+latestDailyTraffic+` ORDER BY d.day_start,d.node_id`, start.UnixMilli(), now.UnixMilli())
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var node, name, country, state string
		var atMs, endAt, rxVal, txVal, sampled, quality int64
		if err = rows.Scan(&node, &name, &country, &state, &atMs, &endAt, &rxVal, &txVal, &sampled, &quality); err != nil {
			return out, err
		}
		i := dates[time.UnixMilli(atMs).In(loc).Format("2006-01-02")]
		b := &buckets[i]
		p := &out.Points[i]
		rxBig := big.NewInt(rxVal)
		txBig := big.NewInt(txVal)
		b.rx.Add(&b.rx, rxBig)
		b.tx.Add(&b.tx, txBig)
		b.nodes[node] = true

		nt := nodeTotals[node]
		if nt == nil {
			nt = &nodeTotal{id: node, name: name, country: country, state: state}
			nodeTotals[node] = nt
		}
		nt.rx.Add(&nt.rx, rxBig)
		nt.tx.Add(&nt.tx, txBig)
		nt.sum.Add(&nt.sum, rxBig)
		nt.sum.Add(&nt.sum, txBig)

		p.Partial = p.Partial || uint64(quality)&v1.DailyTrafficHistoryGap != 0
		if endAt <= now.UnixMilli() {
			// A sample just after midnight belongs to the next interval. The
			// ledger has no historical cadence, so allow one configured interval.
			p.Partial = p.Partial || endAt-sampled > coverage[node].collectionMs
		} else {
			p.Partial = p.Partial || now.Sub(time.UnixMilli(sampled)) > 5*time.Minute
			// Both freshness and the local calendar window can change without a write.
			for _, deadline := range []time.Time{time.UnixMilli(endAt), time.UnixMilli(sampled).Add(5*time.Minute + time.Millisecond)} {
				if deadline.After(now) && deadline.Before(out.NextChange) {
					out.NextChange = deadline
				}
			}
		}
		b.sampledAtMs = max(b.sampledAtMs, sampled)
	}
	if err = rows.Err(); err != nil {
		return out, err
	}
	var rx, tx big.Int
	any := false
	for i := range out.Points {
		p := &out.Points[i]
		b := &buckets[i]
		p.ReportingNodes = len(b.nodes)
		for node, expected := range coverage {
			if expected.firstDate <= p.Date && !b.nodes[node] {
				p.Partial = true
				break
			}
		}
		out.Partial = out.Partial || p.Partial
		if p.ReportingNodes > 0 {
			p.SampledAt = stamp(time.UnixMilli(b.sampledAtMs))
			a, c := b.rx.String(), b.tx.String()
			p.RX, p.TX = &a, &c
			rx.Add(&rx, &b.rx)
			tx.Add(&tx, &b.tx)
			any = true
		}
	}
	if any {
		a, b := rx.String(), tx.String()
		out.RX, out.TX = &a, &b
	}

	// Build Top 5 traffic nodes sorted by rx + tx descending
	ranked := make([]*nodeTotal, 0, len(nodeTotals))
	for _, nt := range nodeTotals {
		if nt.sum.Sign() > 0 {
			ranked = append(ranked, nt)
		}
	}
	slices.SortFunc(ranked, func(a, b *nodeTotal) int {
		if cmp := b.sum.Cmp(&a.sum); cmp != 0 {
			return cmp
		}
		return strings.Compare(a.id, b.id)
	})
	if len(ranked) > 5 {
		ranked = ranked[:5]
	}
	for _, nt := range ranked {
		out.TopNodes = append(out.TopNodes, inventory.OverviewTrafficNode{
			NodeID:      nt.id,
			Name:        nt.name,
			CountryCode: nt.country,
			State:       nt.state,
			RX:          nt.rx.String(),
			TX:          nt.tx.String(),
		})
	}
	return out, nil
}

// OverviewLiveNodes reads just the identity and presence used by the live KPI projection.
func (s *Store) OverviewLiveNodes(ctx context.Context, limit int, after string) ([]inventory.OverviewLiveNode, error) {
	rows, err := s.reader().QueryContext(ctx, "SELECT id,name,state FROM nodes WHERE id>? ORDER BY id LIMIT ?", after, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var nodes []inventory.OverviewLiveNode
	for rows.Next() {
		var node inventory.OverviewLiveNode
		if err := rows.Scan(&node.ID, &node.Name, &node.State); err != nil {
			return nil, err
		}
		nodes = append(nodes, node)
	}
	return nodes, rows.Err()
}
