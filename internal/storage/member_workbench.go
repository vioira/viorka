package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/mail"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/vioira/viorka/internal/auth"
	"github.com/vioira/viorka/internal/proxy"
	"github.com/vioira/viorka/internal/realtime"
	"github.com/vioira/viorka/internal/subscription"
	v1 "github.com/vioira/viorka/protocol/v1"
)

func classifyMemberCategory(disabled bool, subQ, relayQ auth.MemberQuota, relayCount int, hasSub, revoked bool, pending, attention int) string {
	if disabled || !hasSub || revoked {
		return "inactive"
	}
	if subQ.Status != "active" || (relayCount > 0 && relayQ.Status != "active") {
		return "quota"
	}
	if pending > 0 || attention > 0 {
		return "attention"
	}
	return "healthy"
}

func memberGrantUsageTx(ctx context.Context, tx *sql.Tx, userID, engineID, serviceID string) (observedVersion int64, usedBytes int64, err error) {
	err = tx.QueryRowContext(ctx, `SELECT coalesce(g.observed_version,0),
		CASE WHEN e.name='sing-box' THEN coalesce((SELECT sum(m.accounted) FROM singbox_grant_meters m WHERE m.grant_id=g.id AND m.user_id=g.user_id),0)
		ELSE coalesce((SELECT sum(c.uplink+c.downlink) FROM shared_grant_quota_cursors c WHERE c.grant_id=g.id AND c.user_id=g.user_id),0) END
		FROM shared_user_grants g JOIN engines e ON e.id=g.engine_id WHERE g.user_id=? AND g.engine_id=? AND g.service_id=? AND g.linked=1`,
		userID, engineID, serviceID).Scan(&observedVersion, &usedBytes)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, 0, nil
	}
	return observedVersion, usedBytes, err
}

func (s *Store) memberRelaysTx(ctx context.Context, tx *sql.Tx, userID string) ([]string, []auth.MemberRelay, error) {
	rows, err := tx.QueryContext(ctx, `SELECT r.id,r.draft_json,coalesce(p.path_json,''),r.quota_user_id IS NOT NULL,
		coalesce(n.name,''),coalesce(n.geo_country_code,''),
		coalesce(ln.name,''),coalesce(ln.geo_country_code,''),
		r.landing_engine_id,r.landing_service_id,coalesce(c.sampled_at,'')
		FROM relay_routes r
		LEFT JOIN relay_publications p ON p.route_id=r.id AND p.revision=r.confirmed_revision AND p.operation='publish' AND r.stopped_at=''
		JOIN (`+relayBillingBindings+`) b ON b.service_id=r.id
		LEFT JOIN engines e ON e.id=r.engine_id
		LEFT JOIN nodes n ON n.id=e.node_id
		LEFT JOIN engines le ON le.id=coalesce(json_extract(p.path_json,'$.landing_engine_id'),r.landing_engine_id)
		LEFT JOIN nodes ln ON ln.id=le.node_id
		LEFT JOIN service_quota_cursors c ON c.engine_id=r.engine_id AND c.service_id=r.id AND c.user_id=b.user_id AND c.kind='relay' AND c.assigned_at=b.assigned_at
		WHERE b.user_id=? ORDER BY r.id`, userID)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	ids := []string{}
	relays := []auth.MemberRelay{}
	for rows.Next() {
		var route auth.MemberRelay
		var draft, published string
		var explicit bool
		if err := rows.Scan(
			&route.ID, &draft, &published, &explicit,
			&route.NodeName, &route.NodeCountryCode,
			&route.LandingNodeName, &route.LandingCountryCode,
			&route.LandingEngineID, &route.LandingServiceID, &route.MeterSampledAt,
		); err != nil {
			return nil, nil, err
		}
		var path proxy.RelayPath
		if err = json.Unmarshal([]byte(draft), &path); err != nil {
			return nil, nil, err
		}
		route.Name, route.LandingName, route.Protocol = path.Name, path.LandingName, path.LandingProtocol
		if published != "" {
			if err = json.Unmarshal([]byte(published), &path); err != nil {
				return nil, nil, err
			}
			route.Name, route.LandingName, route.Protocol = path.Name, path.LandingName, path.LandingProtocol
			route.PublicHost, route.PublicPort = path.Public.Host, path.Public.Port
			if path.LandingEngineID != "" && path.LandingServiceID != "" {
				route.LandingEngineID, route.LandingServiceID = path.LandingEngineID, path.LandingServiceID
			}
		}
		if explicit {
			ids = append(ids, route.ID)
		}
		relays = append(relays, route)
	}
	if err := rows.Err(); err != nil {
		return nil, nil, err
	}
	rows.Close()
	if len(relays) == 0 {
		return ids, relays, nil
	}
	var owner, subID string
	var revoked bool
	err = tx.QueryRowContext(ctx, `SELECT id,owner_id, token_hash IS NULL FROM subscriptions WHERE user_id=?`, userID).Scan(&subID, &owner, &revoked)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, nil, err
	}
	permissionLost := false
	if owner != "" && !revoked {
		_, err = subscriptionActor(ctx, tx, owner, false)
		if err == nil {
			_, err = authorizedSubscriptionRefsTx(ctx, tx, subID, owner)
		}
		if err != nil && !errors.Is(err, subscription.ErrForbidden) {
			return nil, nil, err
		}
		permissionLost = err != nil
	}
	for i := range relays {
		r := &relays[i]
		if owner == "" || revoked {
			r.Status, r.Reason = "unavailable", "subscription_revoked"
			if owner == "" {
				r.Reason = "subscription_missing"
			}
			continue
		}
		if permissionLost {
			*r = auth.MemberRelay{ID: r.ID, Status: "forbidden", Reason: "permission_lost"}
			continue
		}
		detail, node, err := s.relayDetailTx(ctx, tx, owner, r.ID, true)
		if errors.Is(err, subscription.ErrForbidden) || errors.Is(err, proxy.ErrForbidden) {
			*r = auth.MemberRelay{ID: r.ID, Status: "forbidden", Reason: "permission_lost"}
			continue
		}
		if err != nil {
			return nil, nil, err
		}
		var view subscription.ServiceView
		describeRelayService(&view, detail)
		r.ServiceConnectivity = view.ServiceConnectivity
		r.Name, r.PublicHost, r.PublicPort = view.ServiceName, view.PublicHost, view.PublicPort
		r.Status, r.Reason = view.Status, view.Reason
		if path := detail.Published; path != nil {
			r.LandingName, r.Protocol = view.LandingName, view.Protocol
			r.LandingEngineID, r.LandingServiceID = path.LandingEngineID, path.LandingServiceID
		}
		if node != nil && detail.ServingPath != nil {
			path := detail.ServingPath
			r.EntryEngineID, r.SharedLanding = node.EngineID, node.SharedUsers
			r.LandingEngineID, r.LandingServiceID = path.LandingEngineID, path.LandingServiceID
		}
	}
	return ids, relays, nil
}

func (s *Store) memberDetailTx(ctx context.Context, tx *sql.Tx, actor, id string) (subscription.MemberDetail, error) {
	out := subscription.MemberDetail{RelayRouteIDs: []string{}, RelayRoutes: []auth.MemberRelay{}, Tags: []subscription.MemberTag{}}
	if err := tx.QueryRowContext(ctx, `SELECT id,username,email,disabled,created_at,allocation_version FROM users WHERE id=? AND role='member' AND deleted_at=''`, id).
		Scan(&out.ID, &out.Username, &out.Email, &out.Disabled, &out.CreatedAt, &out.Version); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return out, auth.ErrNotFound
		}
		return out, err
	}
	var err error
	out.Tags, err = memberTagsForUserTx(ctx, tx, id)
	if err != nil {
		return out, err
	}
	out.RelayQuota, out.SubscriptionQuota, err = memberQuotasTx(ctx, tx, id)
	if err != nil {
		return out, err
	}
	ids, relays, err := s.memberRelaysTx(ctx, tx, id)
	if err != nil {
		return out, err
	}
	applyMemberRelayQuotas(relays, out.Disabled, out.SubscriptionQuota, out.RelayQuota, time.Now())
	out.RelayRouteIDs, out.RelayRoutes = ids, relays

	var subID string
	err = tx.QueryRowContext(ctx, `SELECT id FROM subscriptions WHERE user_id=?`, id).Scan(&subID)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return out, err
	}
	pending, attention := 0, 0
	if subID != "" {
		sub, err := s.subscriptionDetailTx(ctx, tx, actor, subID, false)
		if err != nil {
			return out, err
		}
		grants := make([]subscription.MemberGrantView, 0, len(sub.Services))
		for _, sv := range sub.Services {
			applyMemberServiceLimits(&sv, out.Disabled, sub.Revoked, out.SubscriptionQuota)
			obsVer, used, err := memberGrantUsageTx(ctx, tx, id, sv.EngineID, sv.ServiceID)
			if err != nil {
				return out, err
			}
			if sv.Status == "pending" {
				pending++
			} else if sv.Status != "available" {
				attention++
			}
			grants = append(grants, subscription.MemberGrantView{
				ServiceView:     sv,
				ObservedVersion: obsVer,
				UsedBytes:       used,
			})
		}
		out.Subscription = &subscription.MemberSubscriptionView{
			OwnerRetired: sub.OwnerRetired,
			ID:           sub.ID,
			Name:         sub.Name,
			Revoked:      sub.Revoked,
			Port:         sub.Port,
			Version:      sub.Version,
			RuleIDs:      sub.RuleIDs,
			CreatedAt:    sub.CreatedAt,
			UpdatedAt:    sub.UpdatedAt,
			LastAccess:   sub.LastAccess,
			Services:     grants,
		}
	}
	if out.Subscription != nil {
		for i := range out.RelayRoutes {
			r := &out.RelayRoutes[i]
			var landing *subscription.ServiceView
			for j := range out.Subscription.Services {
				g := &out.Subscription.Services[j]
				if g.EngineID == r.LandingEngineID && g.ServiceID == r.LandingServiceID {
					landing = &g.ServiceView
					break
				}
			}
			applyMemberRelayLanding(r, landing)
		}
	}
	hasSub := out.Subscription != nil
	revoked := hasSub && out.Subscription.Revoked
	out.Category = classifyMemberCategory(out.Disabled, out.SubscriptionQuota, out.RelayQuota, len(out.RelayRoutes), hasSub, revoked, pending, attention)
	return out, nil
}

func matchesMemberTags(memberTags []subscription.MemberTag, filterTagIDs []string, mode string, untagged bool) bool {
	if untagged {
		return len(memberTags) == 0
	}
	if len(filterTagIDs) == 0 {
		return true
	}
	if len(memberTags) == 0 {
		return false
	}
	have := make(map[string]bool, len(memberTags))
	for _, t := range memberTags {
		have[t.ID] = true
	}
	if mode == "all" {
		for _, want := range filterTagIDs {
			if !have[want] {
				return false
			}
		}
		return true
	}
	for _, want := range filterTagIDs {
		if have[want] {
			return true
		}
	}
	return false
}

func matchesMemberKeyword(username, email string, tags []subscription.MemberTag, keyword string) bool {
	if keyword == "" {
		return true
	}
	if strings.Contains(strings.ToLower(username+" "+email), keyword) {
		return true
	}
	for _, t := range tags {
		if strings.Contains(strings.ToLower(t.Name), keyword) {
			return true
		}
	}
	return false
}

func (s *Store) Members(ctx context.Context, actor string, filter subscription.MemberListQuery) (subscription.MemberList, error) {
	out := subscription.MemberList{Items: []subscription.MemberSummary{}}
	status := filter.Status
	if status == "" {
		status = "all"
	}
	tagMode := filter.TagMode
	if tagMode == "" {
		tagMode = "any"
	}
	query, offset, limit := filter.Query, filter.Offset, filter.Limit
	tagIDs, err := normalizeTagIDList(filter.TagIDs, subscription.MaxMemberTagsPerUser)
	if err != nil {
		return out, subscription.ErrInvalid
	}
	if filter.Untagged && len(tagIDs) > 0 {
		return out, subscription.ErrInvalid
	}
	if !validSubscriptionSearch(query) || offset < 0 || limit < 1 || limit > 100 ||
		!slices.Contains([]string{"all", "healthy", "attention", "quota", "inactive"}, status) ||
		!slices.Contains([]string{"any", "all"}, tagMode) {
		return out, subscription.ErrInvalid
	}
	tx, err := s.reader().BeginTx(ctx, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	if _, err = subscriptionActor(ctx, tx, actor, true); err != nil {
		return out, err
	}
	tagsByUser, err := allMemberTagsMapTx(ctx, tx)
	if err != nil {
		return out, err
	}
	keyword := strings.ToLower(strings.TrimSpace(query))
	t := time.Now().UTC()
	const batchSize = 100
	var scanCreated, scanID string
	relayStatuses := make(map[memberRelayOwner]string)
	for {
		rows, err := tx.QueryContext(ctx, `SELECT u.id,u.username,u.email,u.disabled,u.created_at,u.allocation_version,
			coalesce(s.id,''),s.token_hash IS NULL,coalesce(last.at,''),coalesce(last.format,''),coalesce(last.result,''),
			coalesce(r.limit_bytes,0),coalesce(r.reset_day,1),coalesce(r.expires_at,''),coalesce(r.used_bytes,0),coalesce(r.period_start,''),
			coalesce(q.limit_bytes,0),coalesce(q.reset_day,1),coalesce(q.expires_at,''),coalesce(q.used_bytes,0),coalesce(q.period_start,''),
			(SELECT count(*) FROM relay_routes route WHERE route.deleted=0 AND route.quota_user_id=u.id)
			FROM users u
			LEFT JOIN subscriptions s ON s.user_id=u.id
			LEFT JOIN subscription_accesses last ON last.id=(SELECT a.id FROM subscription_accesses a WHERE a.subscription_id=s.id ORDER BY a.id DESC LIMIT 1)
			LEFT JOIN user_quotas r ON r.user_id=u.id AND r.kind='relay'
			LEFT JOIN user_quotas q ON q.user_id=u.id AND q.kind='subscription'
			WHERE u.role='member' AND u.deleted_at='' AND (?='' OR (u.created_at,u.id)<(?,?))
			ORDER BY u.created_at DESC,u.id DESC LIMIT ?`, scanID, scanCreated, scanID, batchSize)
		if err != nil {
			return out, err
		}
		type listRow struct{ summary subscription.MemberSummary }
		batch := make([]listRow, 0, batchSize)
		for rows.Next() {
			var rec listRow
			m := &rec.summary
			var relayStart, subStart string
			var last subscription.AccessSummary
			err = rows.Scan(&m.ID, &m.Username, &m.Email, &m.Disabled, &m.CreatedAt, &m.Version, &m.SubscriptionID, &m.SubscriptionRevoked, &last.At, &last.Format, &last.Result,
				&m.RelayQuota.LimitBytes, &m.RelayQuota.ResetDay, &m.RelayQuota.ExpiresAt, &m.RelayQuota.UsedBytes, &relayStart,
				&m.SubscriptionQuota.LimitBytes, &m.SubscriptionQuota.ResetDay, &m.SubscriptionQuota.ExpiresAt, &m.SubscriptionQuota.UsedBytes, &subStart,
				&m.RelayCount)
			if err != nil {
				break
			}
			if last.At != "" {
				m.LastAccess = &last
			}
			applyMemberQuotaPeriod(&m.RelayQuota, relayStart, t)
			applyMemberQuotaPeriod(&m.SubscriptionQuota, subStart, t)
			m.HasSubscription = m.SubscriptionID != ""
			if !m.HasSubscription {
				m.SubscriptionRevoked = false
			}
			if list := tagsByUser[m.ID]; len(list) > 0 {
				m.Tags = list
			} else {
				m.Tags = []subscription.MemberTag{}
			}
			batch = append(batch, rec)
		}
		if err == nil {
			err = rows.Err()
		}
		rows.Close()
		if err != nil {
			return out, err
		}
		subIDs := make([]string, 0, len(batch))
		for _, rec := range batch {
			if rec.summary.HasSubscription {
				subIDs = append(subIDs, rec.summary.SubscriptionID)
			}
		}
		counts, err := s.memberServiceSummaryTx(ctx, tx, subIDs, t, relayStatuses)
		if err != nil {
			return out, err
		}
		for _, rec := range batch {
			item := rec.summary
			candidate := matchesMemberKeyword(item.Username, item.Email, item.Tags, keyword) &&
				matchesMemberTags(item.Tags, tagIDs, tagMode, filter.Untagged)
			c := counts[item.SubscriptionID]
			if item.Disabled || item.SubscriptionRevoked || item.SubscriptionQuota.Status != "active" {
				c.attention += c.available
				c.available = 0
			}
			item.ServiceAvailable, item.ServicePending, item.ServiceAttention = c.available, c.pending, c.attention
			item.ServiceTotal = c.available + c.pending + c.attention
			item.Category = classifyMemberCategory(item.Disabled, item.SubscriptionQuota, item.RelayQuota, item.RelayCount, item.HasSubscription, item.SubscriptionRevoked, c.pending, c.attention)
			out.Counts.All++
			switch item.Category {
			case "healthy":
				out.Counts.Healthy++
			case "attention":
				out.Counts.Attention++
			case "quota":
				out.Counts.Quota++
			default:
				out.Counts.Inactive++
			}
			if !candidate || (status != "all" && status != item.Category) {
				continue
			}
			out.Total++
			if out.Total > offset && len(out.Items) < limit {
				out.Items = append(out.Items, item)
			}
		}
		if len(batch) < batchSize {
			break
		}
		last := batch[len(batch)-1].summary
		scanCreated, scanID = last.CreatedAt, last.ID
	}
	return out, tx.Commit()
}

func (s *Store) MemberDetail(ctx context.Context, actor, id string) (subscription.MemberDetail, error) {
	var out subscription.MemberDetail
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	if _, err = subscriptionActor(ctx, tx, actor, true); err != nil {
		return out, err
	}
	out, err = s.memberDetailTx(ctx, tx, actor, id)
	if err != nil {
		return out, err
	}
	return out, tx.Commit()
}

func (s *Store) SetMemberDisabled(ctx context.Context, actor, id string, version int64, disabled bool) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = subscriptionActor(ctx, tx, actor, true); err != nil {
		return err
	}
	var currentDisabled bool
	var currentVersion int64
	err = tx.QueryRowContext(ctx, `SELECT disabled,allocation_version FROM users WHERE id=? AND role='member' AND deleted_at=''`, id).Scan(&currentDisabled, &currentVersion)
	if errors.Is(err, sql.ErrNoRows) {
		return auth.ErrNotFound
	}
	if err != nil {
		return err
	}
	if currentVersion != version {
		return auth.ErrConflict
	}
	val := 0
	action := "member.enable"
	if disabled {
		val = 1
		action = "member.disable"
	}
	res, err := tx.ExecContext(ctx, `UPDATE users SET disabled=?,allocation_version=allocation_version+1 WHERE id=? AND role='member' AND deleted_at='' AND allocation_version=?`, val, id, version)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil {
		return err
	} else if n != 1 {
		return auth.ErrConflict
	}
	if err = s.syncMemberGrants(ctx, tx); err != nil {
		return err
	}
	if err = audit(ctx, tx, actor, action, "user", id); err != nil {
		return err
	}
	return s.commitChanges(tx, realtime.Change{Kind: "engines"}, realtime.Change{Kind: "tasks"})
}

func defaultEnabledRulesTx(ctx context.Context, tx *sql.Tx) ([]string, error) {
	rows, err := tx.QueryContext(ctx, `SELECT r.id FROM subscription_rules r WHERE r.enabled=1 ORDER BY `+subscriptionRuleOrder)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	ids := []string{}
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

func (s *Store) createAndBindMemberSubTx(ctx context.Context, tx *sql.Tx, actor, memberID, username string, req subscription.MemberActivateSubscriptionRequest) (string, string, error) {
	var existing string
	err := tx.QueryRowContext(ctx, `SELECT id FROM subscriptions WHERE user_id=?`, memberID).Scan(&existing)
	if err == nil && existing != "" {
		return "", "", subscription.ErrConflict
	}
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return "", "", err
	}

	ruleIDs := req.RuleIDs
	if len(ruleIDs) == 0 {
		ruleIDs, err = defaultEnabledRulesTx(ctx, tx)
		if err != nil {
			return "", "", err
		}
	}
	if len(ruleIDs) == 0 {
		return "", "", subscription.ErrInvalid
	}
	port := req.Port
	if port == 0 {
		port = 7890
	}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		name = username + " 的个人订阅"
	}
	edit := subscription.Edit{
		Name:     name,
		Port:     port,
		RuleIDs:  ruleIDs,
		Services: req.Services,
		Version:  0,
	}
	if err := subscription.ValidateEdit(edit); err != nil {
		return "", "", err
	}

	for _, ruleID := range edit.RuleIDs {
		var enabled bool
		err = tx.QueryRowContext(ctx, `SELECT enabled FROM subscription_rules WHERE id=?`, ruleID).Scan(&enabled)
		if errors.Is(err, sql.ErrNoRows) || (err == nil && !enabled) {
			return "", "", subscription.ErrInvalid
		}
		if err != nil {
			return "", "", err
		}
	}
	for _, ref := range edit.Services {
		view, _, err := s.subscriptionServiceTx(ctx, tx, actor, "", ref, false)
		if err != nil {
			return "", "", err
		}
		if err = validateMemberServiceSelectionTx(ctx, tx, memberID, view); err != nil {
			return "", "", err
		}
	}

	subID, err := subscriptionRandom()
	if err != nil {
		return "", "", err
	}
	secret, err := subscriptionRandom()
	if err != nil {
		return "", "", err
	}
	encrypted, err := s.sealEngine("subscription:"+subID, []byte(secret))
	if err != nil {
		return "", "", err
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO subscriptions(id,user_id,owner_id,name,token_hash,token_encrypted,mihomo_port,version,created_at,updated_at) VALUES(?,?,?,?,?,?,?,1,?,?)`,
		subID, memberID, actor, edit.Name, auth.Hash(secret), encrypted, edit.Port, now(), now()); err != nil {
		return "", "", constraint(err)
	}
	for _, rule := range edit.RuleIDs {
		if _, err = tx.ExecContext(ctx, `INSERT INTO subscription_rule_links(subscription_id,rule_id) VALUES(?,?)`, subID, rule); err != nil {
			return "", "", err
		}
	}
	for pos, ref := range edit.Services {
		if _, err = tx.ExecContext(ctx, `INSERT INTO subscription_service_links(subscription_id,node_id,engine_id,service_id,position,invalidated,assigned_at) VALUES(?,?,?,?,?,0,?)`,
			subID, ref.NodeID, ref.EngineID, ref.ServiceID, pos, now()); err != nil {
			return "", "", err
		}
	}
	if err = validateMemberSubscriptionsTx(ctx, tx, memberID); err != nil {
		return "", "", err
	}
	if err = s.syncMemberGrants(ctx, tx); err != nil {
		return "", "", err
	}
	if err = audit(ctx, tx, actor, "subscription.create", "subscription", subID); err != nil {
		return "", "", err
	}
	return subID, secret, nil
}

func validateMemberProfile(name, email string) error {
	if name == "" || len(name) > 64 || strings.IndexFunc(name, unicode.IsControl) >= 0 || len(email) > 254 {
		return auth.ErrInvalid
	}
	if email != "" {
		a, err := mail.ParseAddress(email)
		if err != nil || a.Address != email {
			return auth.ErrInvalid
		}
	}
	return nil
}

func (s *Store) OnboardMember(ctx context.Context, actor string, req subscription.MemberOnboardRequest) (subscription.MemberOnboardResponse, error) {
	var out subscription.MemberOnboardResponse
	name, email := strings.TrimSpace(req.Username), strings.TrimSpace(req.Email)
	if err := validateMemberProfile(name, email); err != nil {
		return out, err
	}
	alloc := auth.AllocationInput{
		RelayQuota:        req.RelayQuota,
		SubscriptionQuota: req.SubscriptionQuota,
		RelayRouteIDs:     req.RelayRouteIDs,
	}
	if alloc.RelayQuota.ResetDay == 0 {
		alloc.RelayQuota.ResetDay = 1
	}
	if alloc.SubscriptionQuota.ResetDay == 0 {
		alloc.SubscriptionQuota.ResetDay = 1
	}
	if err := alloc.Validate(); err != nil {
		return out, err
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	if _, err = subscriptionActor(ctx, tx, actor, true); err != nil {
		return out, err
	}
	memberID := auth.Random()
	res, err := tx.ExecContext(ctx, `INSERT INTO users(id,username,email,role,created_at,allocation_version)
		SELECT ?,?,?,'member',?,1 WHERE NOT EXISTS(SELECT 1 FROM user_invitations WHERE username=? AND expires_at>?)`,
		memberID, name, email, now(), name, now())
	if err != nil {
		return out, constraint(err)
	}
	if n, err := res.RowsAffected(); err != nil {
		return out, err
	} else if n != 1 {
		return out, auth.ErrConflict
	}
	if err = s.setMemberAllocationTx(ctx, tx, memberID, alloc); err != nil {
		return out, err
	}
	if len(req.TagIDs) > 0 {
		if err = setMemberTagsTx(ctx, tx, memberID, req.TagIDs); err != nil {
			return out, err
		}
	}
	var token string
	if req.Subscription != nil && req.Subscription.Activate {
		_, token, err = s.createAndBindMemberSubTx(ctx, tx, actor, memberID, name, subscription.MemberActivateSubscriptionRequest{
			Name:     req.Subscription.Name,
			Port:     req.Subscription.Port,
			RuleIDs:  req.Subscription.RuleIDs,
			Services: req.Subscription.Services,
		})
		if err != nil {
			return out, err
		}
	}
	if err = audit(ctx, tx, actor, "member.create", "user", memberID); err != nil {
		return out, err
	}
	out, err = s.memberSubscriptionResponseTx(ctx, tx, actor, memberID, token)
	if err != nil {
		return out, err
	}
	if err = s.commitChanges(tx, realtime.Change{Kind: "engines"}, realtime.Change{Kind: "tasks"}); err != nil {
		return out, err
	}
	return out, nil
}

func (s *Store) ActivateMemberSubscription(ctx context.Context, actor, memberID string, req subscription.MemberActivateSubscriptionRequest) (subscription.MemberOnboardResponse, error) {
	var out subscription.MemberOnboardResponse
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	if _, err = subscriptionActor(ctx, tx, actor, true); err != nil {
		return out, err
	}
	var username string
	var disabled bool
	err = tx.QueryRowContext(ctx, `SELECT username,disabled FROM users WHERE id=? AND role='member' AND deleted_at=''`, memberID).Scan(&username, &disabled)
	if errors.Is(err, sql.ErrNoRows) {
		return out, auth.ErrNotFound
	}
	if err != nil {
		return out, err
	}
	if disabled {
		return out, auth.ErrConflict
	}
	_, token, err := s.createAndBindMemberSubTx(ctx, tx, actor, memberID, username, req)
	if err != nil {
		return out, err
	}
	out, err = s.memberSubscriptionResponseTx(ctx, tx, actor, memberID, token)
	if err != nil {
		return out, err
	}
	if err = s.commitChanges(tx, realtime.Change{Kind: "engines"}, realtime.Change{Kind: "tasks"}); err != nil {
		return out, err
	}
	return out, nil
}

func (s *Store) AddMemberGrant(ctx context.Context, actor, memberID string, ref subscription.ServiceRef) (subscription.MemberDetail, error) {
	var out subscription.MemberDetail
	if ref.NodeID == "" || ref.EngineID == "" || ref.ServiceID == "" {
		return out, subscription.ErrInvalid
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	if _, err = subscriptionActor(ctx, tx, actor, true); err != nil {
		return out, err
	}
	var username string
	var disabled bool
	err = tx.QueryRowContext(ctx, `SELECT username,disabled FROM users WHERE id=? AND role='member' AND deleted_at=''`, memberID).Scan(&username, &disabled)
	if errors.Is(err, sql.ErrNoRows) {
		return out, auth.ErrNotFound
	}
	if err != nil {
		return out, err
	}
	if disabled {
		return out, auth.ErrConflict
	}
	var subID string
	err = tx.QueryRowContext(ctx, `SELECT id FROM subscriptions WHERE user_id=?`, memberID).Scan(&subID)
	if errors.Is(err, sql.ErrNoRows) {
		_, _, err = s.createAndBindMemberSubTx(ctx, tx, actor, memberID, username, subscription.MemberActivateSubscriptionRequest{
			Services: []subscription.ServiceRef{ref},
		})
		if err != nil {
			return out, err
		}
	} else if err != nil {
		return out, err
	} else {
		var owner string
		if err = tx.QueryRowContext(ctx, `SELECT owner_id FROM subscriptions WHERE id=?`, subID).Scan(&owner); err != nil {
			return out, err
		}
		view, _, err := s.subscriptionServiceTx(ctx, tx, owner, subID, ref, false)
		if err != nil {
			return out, err
		}
		if err = validateMemberServiceSelectionTx(ctx, tx, memberID, view); err != nil {
			return out, err
		}
		var exists bool
		if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM subscription_service_links WHERE subscription_id=? AND node_id=? AND engine_id=? AND service_id=? AND invalidated=0)`,
			subID, ref.NodeID, ref.EngineID, ref.ServiceID).Scan(&exists); err != nil {
			return out, err
		}
		if !exists {
			var count, maxPos int
			if err = tx.QueryRowContext(ctx, `SELECT count(*),coalesce(max(position),-1) FROM subscription_service_links WHERE subscription_id=?`, subID).Scan(&count, &maxPos); err != nil {
				return out, err
			}
			if count >= subscription.MaxServices {
				return out, subscription.ErrConflict
			}
			if _, err = tx.ExecContext(ctx, `DELETE FROM subscription_service_links WHERE subscription_id=? AND node_id=? AND engine_id=? AND service_id=?`, subID, ref.NodeID, ref.EngineID, ref.ServiceID); err != nil {
				return out, err
			}
			if _, err = tx.ExecContext(ctx, `INSERT INTO subscription_service_links(subscription_id,node_id,engine_id,service_id,position,invalidated,assigned_at) VALUES(?,?,?,?,?,0,?)`,
				subID, ref.NodeID, ref.EngineID, ref.ServiceID, maxPos+1, now()); err != nil {
				return out, err
			}
			if _, err = tx.ExecContext(ctx, `UPDATE subscriptions SET version=version+1,updated_at=? WHERE id=?`, now(), subID); err != nil {
				return out, err
			}
			if err = validateMemberSubscriptionsTx(ctx, tx, memberID); err != nil {
				return out, err
			}
			if err = s.syncMemberGrants(ctx, tx); err != nil {
				return out, err
			}
			if err = audit(ctx, tx, actor, "subscription.update", "subscription", subID); err != nil {
				return out, err
			}
		}
	}
	out, err = s.memberDetailTx(ctx, tx, actor, memberID)
	if err != nil {
		return out, err
	}
	return out, s.commitChanges(tx, realtime.Change{Kind: "engines", NodeID: ref.NodeID, EngineID: ref.EngineID}, realtime.Change{Kind: "tasks", NodeID: ref.NodeID})
}

func (s *Store) RemoveMemberGrant(ctx context.Context, actor, memberID, engineID, serviceID string) (subscription.MemberDetail, error) {
	var out subscription.MemberDetail
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	if _, err = subscriptionActor(ctx, tx, actor, true); err != nil {
		return out, err
	}
	var subID string
	err = tx.QueryRowContext(ctx, `SELECT id FROM subscriptions WHERE user_id=?`, memberID).Scan(&subID)
	if errors.Is(err, sql.ErrNoRows) {
		return out, subscription.ErrNotFound
	}
	if err != nil {
		return out, err
	}
	var nodeID string
	err = tx.QueryRowContext(ctx, `SELECT node_id FROM subscription_service_links WHERE subscription_id=? AND engine_id=? AND service_id=?`, subID, engineID, serviceID).Scan(&nodeID)
	if errors.Is(err, sql.ErrNoRows) {
		return out, subscription.ErrNotFound
	}
	if err != nil {
		return out, err
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM subscription_service_links WHERE subscription_id=? AND engine_id=? AND service_id=?`, subID, engineID, serviceID); err != nil {
		return out, err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE subscriptions SET version=version+1,updated_at=? WHERE id=?`, now(), subID); err != nil {
		return out, err
	}
	if err = s.syncMemberGrants(ctx, tx); err != nil {
		return out, err
	}
	if err = audit(ctx, tx, actor, "subscription.update", "subscription", subID); err != nil {
		return out, err
	}
	out, err = s.memberDetailTx(ctx, tx, actor, memberID)
	if err != nil {
		return out, err
	}
	return out, s.commitChanges(tx, realtime.Change{Kind: "engines", NodeID: nodeID, EngineID: engineID}, realtime.Change{Kind: "tasks", NodeID: nodeID})
}

// LockdownMemberSubscription atomically rotates the member's single subscription
// download token AND rotates every active shared inbound credential for that member.
func (s *Store) LockdownMemberSubscription(ctx context.Context, actor, memberID string, version int64) (subscription.MemberOnboardResponse, int, error) {
	var out subscription.MemberOnboardResponse
	if version < 1 {
		return out, 0, subscription.ErrInvalid
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return out, 0, err
	}
	defer tx.Rollback()
	if _, err = subscriptionActor(ctx, tx, actor, true); err != nil {
		return out, 0, err
	}
	var subID string
	err = tx.QueryRowContext(ctx, `SELECT id FROM subscriptions WHERE user_id=?`, memberID).Scan(&subID)
	if errors.Is(err, sql.ErrNoRows) {
		return out, 0, subscription.ErrNotFound
	}
	if err != nil {
		return out, 0, err
	}
	current, err := subscriptionBaseTx(ctx, tx, actor, subID, true)
	if err != nil {
		return out, 0, err
	}
	if current.Version != version || current.OwnerRetired {
		return out, 0, subscription.ErrConflict
	}

	// 1. Rotate single subscription token
	subSecret, err := subscriptionRandom()
	if err != nil {
		return out, 0, err
	}
	subEnc, err := s.sealEngine("subscription:"+subID, []byte(subSecret))
	if err != nil {
		return out, 0, err
	}
	res, err := tx.ExecContext(ctx, `UPDATE subscriptions SET token_hash=?,token_encrypted=?,version=version+1,updated_at=? WHERE id=? AND version=?`,
		auth.Hash(subSecret), subEnc, now(), subID, version)
	if err != nil {
		return out, 0, err
	}
	if n, err := res.RowsAffected(); err != nil {
		return out, 0, err
	} else if n != 1 {
		return out, 0, subscription.ErrConflict
	}

	// 2. Rotate all linked shared grants for this member
	rows, err := tx.QueryContext(ctx, `SELECT g.id,e.node_id,g.engine_id,g.service_id,e.name='sing-box' AND g.restore_pending=1 FROM shared_user_grants g JOIN engines e ON e.id=g.engine_id
		WHERE g.user_id=? AND g.linked=1 ORDER BY g.id`, memberID)
	if err != nil {
		return out, 0, err
	}
	type grantRef struct {
		id, node, engine, service string
		quarantined               bool
	}
	var grants []grantRef
	for rows.Next() {
		var g grantRef
		if err = rows.Scan(&g.id, &g.node, &g.engine, &g.service, &g.quarantined); err != nil {
			rows.Close()
			return out, 0, err
		}
		grants = append(grants, g)
	}
	if err = rows.Err(); err != nil {
		rows.Close()
		return out, 0, err
	}
	rows.Close()

	changes := make([]realtime.Change, 0, len(grants)*2)
	for _, g := range grants {
		if g.quarantined {
			return out, 0, subscription.ErrConflict
		}
		sealed, err := s.sharedCredentialForService(ctx, tx, g.id, g.engine, g.service)
		if err != nil {
			return out, 0, err
		}
		if _, err = tx.ExecContext(ctx, `UPDATE shared_user_grants SET credential_encrypted=?,version=version+1,credential_version=credential_version+1,restore_pending=0,next_check='',
			last_error=CASE WHEN restore_pending=1 OR last_error='verify_restored_version' THEN 'verify_restored_version' ELSE '' END WHERE id=?`,
			sealed, g.id); err != nil {
			return out, 0, err
		}
		if err = s.recordSharedIntent(ctx, tx, g.id, actor); err != nil {
			return out, 0, err
		}
		changes = append(changes, realtime.Change{Kind: "tasks", NodeID: g.node}, realtime.Change{Kind: "engines", NodeID: g.node, EngineID: g.engine})
	}

	if err = audit(ctx, tx, actor, "subscription.lockdown", "subscription", subID); err != nil {
		return out, 0, err
	}
	out, err = s.memberSubscriptionResponseTx(ctx, tx, actor, memberID, subSecret)
	if err != nil {
		return out, 0, err
	}
	if err = s.commitChanges(tx, changes...); err != nil {
		return out, 0, err
	}
	return out, len(grants), nil
}

func describeSharedCapability(nodeCapable bool, engine proxy.Engine, svc proxy.Service) (bool, string) {
	if engine.Name == "sing-box" {
		switch {
		case !v1.EngineVersionSupported("sing-box", engine.Version) || !engine.SingboxUsersCapable:
			return false, "节点尚未具备 sing-box 共享开户与计量能力"
		case !engine.SingboxMetering:
			return false, "引擎未启用共享开户与按用户计量"
		case !v1.SingboxSharedServiceSupported(svc.Protocol, svc.Method):
			return false, "当前协议或加密方式仅支持服务级凭据"
		case !svc.SharedUsers:
			return false, "该入口创建时选择了服务级凭据模式"
		default:
			return true, ""
		}
	}
	if engine.Name == "realm" {
		return false, "Realm 仅转发 TCP/UDP，无法识别落地代理身份，需按独享中转归属单用户"
	}
	if svc.Protocol != "" {
		return false, "当前协议暂未开放共享开户，仅支持服务级凭据"
	}
	if !nodeCapable {
		return false, "节点 Agent 未声明此协议的共享开户能力"
	}
	if !v1.EngineVersionSupported("xray", engine.Version) {
		return false, "当前 Xray 版本未通过共享在线开户验证"
	}
	if !svc.SharedUsers {
		return false, "该入口创建时选择了服务级凭据模式"
	}
	return true, ""
}

func (s *Store) ProxyServiceGrants(ctx context.Context, actor, engineID, serviceID string) (proxy.ServiceGrants, error) {
	out := proxy.ServiceGrants{EngineID: engineID, ServiceID: serviceID, Items: []proxy.ServiceGrantUser{}}
	if !proxy.ValidID(engineID) || !proxy.ValidID(serviceID) {
		return out, proxy.ErrInvalid
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	if _, err = subscriptionActor(ctx, tx, actor, true); err != nil {
		return out, err
	}
	e, err := scanEngine(tx.QueryRowContext(ctx, `SELECT `+engineColumns+` FROM engines e JOIN engine_drafts d ON d.engine_id=e.id WHERE e.id=?`, engineID))
	if errors.Is(err, sql.ErrNoRows) {
		return out, auth.ErrNotFound
	}
	if err != nil {
		return out, err
	}
	var nodeCapable bool
	if err = tx.QueryRowContext(ctx, `SELECT shared_users_capable FROM nodes WHERE id=?`, e.NodeID).Scan(&nodeCapable); err != nil {
		return out, err
	}
	idx := slices.IndexFunc(e.Draft.Services, func(svc proxy.Service) bool { return svc.ID == serviceID })
	if idx < 0 {
		return out, auth.ErrNotFound
	}
	svc := e.Draft.Services[idx]
	out.SharedUsersCapable, out.SharedUsersUnsupportedReason = describeSharedCapability(nodeCapable, e, svc)

	rows, err := tx.QueryContext(ctx, `WITH linked AS (
		SELECT u.id,u.username,u.email,u.disabled,s.id AS subscription_id,s.owner_id,s.token_hash IS NULL AS revoked,l.invalidated
		FROM subscription_service_links l
		JOIN subscriptions s ON s.id=l.subscription_id
		JOIN users u ON u.id=s.user_id AND u.role='member'
		WHERE l.engine_id=? AND l.service_id=?
	)
	SELECT l.id,l.username,l.email,l.disabled,l.subscription_id,l.owner_id,l.revoked,l.invalidated,
	 CASE WHEN ?=1 AND EXISTS(SELECT 1 FROM shared_user_grants g WHERE g.engine_id=? AND g.service_id=? AND g.user_id=l.id
	 AND g.desired_present=0 AND g.observed_present=1) THEN 1 ELSE 0 END AS withdrawal FROM linked l
	UNION ALL
	SELECT u.id,u.username,u.email,u.disabled,coalesce(s.id,''),coalesce(s.owner_id,''),s.token_hash IS NULL,0,1
	 FROM shared_user_grants g JOIN users u ON u.id=g.user_id AND u.role='member'
	 LEFT JOIN subscriptions s ON s.user_id=u.id
	 WHERE ?=1 AND g.engine_id=? AND g.service_id=? AND NOT EXISTS(SELECT 1 FROM linked l WHERE l.id=u.id)
	 AND (g.observed_present=1 OR EXISTS(SELECT 1 FROM singbox_grant_meters m WHERE m.grant_id=g.id AND m.retired=1 AND m.settled=0))
	ORDER BY username,id`, engineID, serviceID, e.Name == "sing-box", engineID, serviceID, e.Name == "sing-box", engineID, serviceID)
	if err != nil {
		return out, err
	}
	type linkedRow struct {
		userID, username, email, subID, ownerID    string
		disabled, revoked, invalidated, withdrawal bool
	}
	var linked []linkedRow
	for rows.Next() {
		var r linkedRow
		if err = rows.Scan(&r.userID, &r.username, &r.email, &r.disabled, &r.subID, &r.ownerID, &r.revoked, &r.invalidated, &r.withdrawal); err != nil {
			rows.Close()
			return out, err
		}
		linked = append(linked, r)
	}
	if err = rows.Err(); err != nil {
		rows.Close()
		return out, err
	}
	rows.Close()

	ref := subscription.ServiceRef{NodeID: e.NodeID, EngineID: engineID, ServiceID: serviceID}
	for _, r := range linked {
		view := subscription.ServiceView{SharedUsers: true, Status: "pending", Reason: "grant_withdraw_pending"}
		if !r.withdrawal {
			view, _, err = s.subscriptionServiceTx(ctx, tx, r.ownerID, r.subID, ref, r.invalidated)
			if err != nil {
				return out, err
			}
		}
		obsVer, used, err := memberGrantUsageTx(ctx, tx, r.userID, engineID, serviceID)
		if err != nil {
			return out, err
		}
		item := proxy.ServiceGrantUser{
			UserID:              r.userID,
			Username:            r.username,
			Email:               r.email,
			Disabled:            r.disabled,
			SubscriptionID:      r.subID,
			SubscriptionRevoked: r.revoked,
			SharedUsers:         view.SharedUsers,
			GrantVersion:        view.GrantVersion,
			ObservedVersion:     obsVer,
			Status:              view.Status,
			Reason:              view.Reason,
			MeterSampledAt:      view.MeterSampledAt,
			UsedBytes:           used,
		}
		if e.Name == "sing-box" && e.SingboxMetering {
			if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM singbox_grant_meters m
			JOIN user_quotas q ON q.user_id=m.user_id AND q.kind='subscription'
			WHERE m.engine_id=? AND m.service_id=? AND m.user_id=? AND m.gap=1 AND m.sampled_at>=q.period_start)`,
				engineID, serviceID, r.userID).Scan(&item.MeterGap); err != nil {
				return out, err
			}
		}
		if r.disabled && !r.withdrawal {
			item.Status, item.Reason = "unavailable", "grant_suspended"
		}
		out.Items = append(out.Items, item)
	}
	return out, tx.Commit()
}
