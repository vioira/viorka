package storage

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/vioira/viorka/internal/auth"
	"github.com/vioira/viorka/internal/proxy"
	"github.com/vioira/viorka/internal/subscription"
)

const linkAccessFormat = "link"

var (
	accessURL    = regexp.MustCompile(`(?i)[a-z][a-z0-9+.-]*://[^\s]+`)
	accessSecret = regexp.MustCompile(`(?i)\b[0-9a-f]{64}\b|\b[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}\b`)
)

func safeSubscriptionUserAgent(userAgent, token string) string {
	userAgent = strings.ToValidUTF8(userAgent, "")
	userAgent = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, userAgent)
	userAgent = strings.ReplaceAll(userAgent, token, "[redacted]")
	userAgent = accessURL.ReplaceAllString(userAgent, "[url]")
	userAgent = accessSecret.ReplaceAllString(userAgent, "[redacted]")
	if len(userAgent) > subscription.MaxUserAgent {
		userAgent = userAgent[:subscription.MaxUserAgent]
		for !utf8.ValidString(userAgent) {
			userAgent = userAgent[:len(userAgent)-1]
		}
	}
	return userAgent
}

func checkSubscriptionDownloadToken(ctx context.Context, tx *sql.Tx, id, tokenHash string) error {
	var current bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM subscriptions WHERE id=? AND token_hash=?)`, id, tokenHash).Scan(&current); err != nil {
		return err
	}
	if !current {
		return subscription.ErrNotFound
	}
	return nil
}

// SubscriptionTokenExists is the cheap admission check before rendering. The
// endpoint still revalidates ownership and revocation in its own transaction.
func (s *Store) SubscriptionTokenExists(ctx context.Context, hash string) (bool, error) {
	var exists bool
	err := s.reader().QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM subscriptions WHERE token_hash=?)`, hash).Scan(&exists)
	return exists, err
}

// FetchSubscription authenticates the independent bearer token and checks the
// owner's current authorization for every selected, still-existing service in
// one transaction. User-Agent affects format selection and compatibility only.
func (s *Store) FetchSubscription(ctx context.Context, token, userAgent, override string, params ...map[string]string) (subscription.Rendered, error) {
	var out subscription.Rendered
	if !subscription.ValidToken(token) || len(override) > 32 {
		return out, subscription.ErrNotFound
	}
	start := time.Now()
	opts := &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead}
	tx, err := s.reader().BeginTx(ctx, opts)
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	tokenHash := auth.Hash(token)
	var id, owner string
	var port int
	err = tx.QueryRowContext(ctx, `SELECT id,owner_id,mihomo_port FROM subscriptions WHERE token_hash=?`, tokenHash).Scan(&id, &owner, &port)
	if errors.Is(err, sql.ErrNoRows) {
		return out, subscription.ErrNotFound
	}
	if err != nil {
		return out, err
	}
	safeUA := safeSubscriptionUserAgent(userAgent, token)
	format, ruleID := "", ""
	finish := func(tx *sql.Tx, result string, cause error) (subscription.Rendered, error) {
		if result == "ok" {
			out.Profile, err = subscriptionProfileTx(ctx, tx, id, format, time.Now().UTC())
			if err != nil {
				return subscription.Rendered{}, err
			}
		}
		access := subscriptionAccessRecord{id, safeUA, ruleID, format, result, time.Now()}
		if err := tx.Commit(); err != nil {
			return subscription.Rendered{}, err
		}
		if err := s.enqueueSubscriptionAccess(ctx, access); err != nil {
			return subscription.Rendered{}, err
		}
		if cause != nil {
			return subscription.Rendered{}, cause
		}
		return out, nil
	}
	if err = checkMemberDownload(ctx, tx, id); err != nil {
		if errors.Is(err, subscription.ErrForbidden) {
			return finish(tx, "forbidden", err)
		}
		return out, err
	}
	if _, err = subscriptionActor(ctx, tx, owner, false); errors.Is(err, subscription.ErrForbidden) {
		return finish(tx, "forbidden", subscription.ErrForbidden)
	} else if err != nil {
		return out, err
	}
	rules, err := subscriptionRulesTx(ctx, tx, id)
	if err != nil {
		return out, err
	}
	format, ruleID, err = subscription.SelectFormat(rules, userAgent, override)
	if errors.Is(err, subscription.ErrUnsupported) {
		return finish(tx, "unrecognized", subscription.ErrUnsupported)
	}
	if err != nil {
		return out, err
	}
	selectedRuleID := ruleID
	if override != "" {
		// The rule permits this format but did not match the User-Agent.
		ruleID = ""
	}
	request := subscription.TemplateRequest{UserAgent: userAgent}
	if len(params) > 0 {
		request.Params = params[0]
	}
	client := subscription.NewExportClient(format, request)
	nodes, err := s.subscriptionExportNodesTx(ctx, tx, id, owner, client)
	if errors.Is(err, subscription.ErrForbidden) {
		return finish(tx, "forbidden", subscription.ErrForbidden)
	}
	if errors.Is(err, subscription.ErrSingBoxVersion) {
		return finish(tx, "no_services", err)
	}
	if err != nil {
		return out, err
	}
	if len(nodes) == 0 {
		return finish(tx, "no_services", subscription.ErrNoServices)
	}
	var templateID string
	for _, rule := range rules {
		if rule.ID == selectedRuleID {
			templateID = rule.TemplateID
			break
		}
	}
	template, err := scanSubscriptionTemplate(tx.QueryRowContext(ctx, `SELECT `+subscriptionTemplateColumns+` FROM subscription_templates t WHERE t.id=?`, templateID))
	if err != nil {
		return out, err
	}
	// A script may read Date or Math.random(), so only its compiled program
	// is reusable. Every request, including a cache hit, resolves current grants.
	var key [32]byte
	cacheable := template.Script == ""
	if cacheable {
		key, err = subscriptionRenderKey(tokenHash, template, port, nodes, request)
		if err != nil {
			return out, err
		}
		if cached, ok := s.subscriptionRenders.get(key); ok {
			out = cached
			return finish(tx, "ok", nil)
		}
	}
	before, err := s.subscriptionFingerprint(ctx, tx, id, start)
	if err != nil {
		return out, err
	}
	// Release the database transaction before evaluating user scripts.
	if err = tx.Commit(); err != nil {
		return out, err
	}
	var renderErr error
	out, renderErr = subscription.RenderTemplate(ctx, template, port, nodes, request)
	result := "ok"
	if renderErr != nil {
		result = "unavailable"
	}
	logTx, err := s.reader().BeginTx(ctx, opts)
	if err != nil {
		return subscription.Rendered{}, err
	}
	defer logTx.Rollback()
	// A route may be stopped or switched while a template script renders.
	// Fence that download against the owner's current ordered endpoints.
	if renderErr == nil {
		after, err := s.subscriptionFingerprint(ctx, logTx, id, time.Now())
		if err != nil {
			return subscription.Rendered{}, err
		}
		if after != before {
			// Discard a response whose authorization or backing data changed.
			// Preserve permission-loss reporting without reading any credentials.
			_, err = subscriptionActor(ctx, logTx, owner, false)
			if err == nil {
				_, err = authorizedSubscriptionRefsTx(ctx, logTx, id, owner)
			}
			switch {
			case errors.Is(err, subscription.ErrForbidden):
				renderErr, result = err, "forbidden"
			case err != nil:
				return subscription.Rendered{}, err
			default:
				renderErr, result = subscription.ErrNoServices, "no_services"
			}
		}
	}
	if err = checkMemberDownload(ctx, logTx, id); err != nil {
		if !errors.Is(err, subscription.ErrForbidden) {
			return subscription.Rendered{}, err
		}
		renderErr = err
		result = "forbidden"
	}
	// Rendering released the first transaction. Token rotation or deletion
	// takes precedence over a stale render and must leave no access record.
	if err = checkSubscriptionDownloadToken(ctx, logTx, id, tokenHash); err != nil {
		return subscription.Rendered{}, err
	}
	if renderErr != nil {
		if !errors.Is(renderErr, subscription.ErrForbidden) && !errors.Is(renderErr, subscription.ErrNoServices) {
			renderErr = errors.Join(subscription.ErrTemplate, renderErr)
		}
		return finish(logTx, result, renderErr)
	}
	out.ETag = fmt.Sprintf(`"%x"`, sha256.Sum256(out.Body))
	response, err := finish(logTx, "ok", nil)
	if err == nil && cacheable {
		s.subscriptionRenders.put(key, out)
	}
	return response, err
}

func subscriptionProfileTx(ctx context.Context, tx *sql.Tx, id, format string, clock time.Time) (subscription.Profile, error) {
	p := subscription.Profile{Format: format}
	var used int64
	var day int
	var period, expiry string
	err := tx.QueryRowContext(ctx, `SELECT s.name,coalesce(q.used_bytes,0),coalesce(q.upload_bytes,0),coalesce(q.limit_bytes,0),coalesce(q.reset_day,1),coalesce(q.period_start,''),coalesce(q.expires_at,''),
 coalesce((SELECT public_origin FROM system_settings WHERE id=1 AND subscription_portal_header=1),'')
 FROM subscriptions s LEFT JOIN user_quotas q ON q.user_id=s.user_id AND q.kind='subscription' WHERE s.id=?`, id).Scan(&p.Name, &used, &p.Upload, &p.Total, &day, &period, &expiry, &p.PortalOrigin)
	if err != nil {
		return p, err
	}
	if period < quotaPeriodStart(clock, day) {
		p.Upload = 0
	} else {
		p.Download = used - p.Upload
	}
	if expiry != "" {
		date, err := time.Parse(time.DateOnly, expiry)
		if err != nil {
			return p, err
		}
		p.Expire = date.AddDate(0, 0, 1).Unix()
	}
	return p, nil
}

// Both downloads and template comparisons resolve the owner's published services
// under the same node permissions and client compatibility rules. Callers first
// verify that the subscription owner can still manage subscriptions.
func (s *Store) subscriptionExportNodesTx(ctx context.Context, tx *sql.Tx, id, owner string, client subscription.ExportClient) ([]subscription.ClientNode, error) {
	ctx = context.WithValue(ctx, exportReadCacheKey{}, &exportReadCache{tx: tx, owner: owner, targets: make(map[string]engineTarget), connections: make(map[string][]EngineConnection)})
	refs, err := authorizedSubscriptionRefsTx(ctx, tx, id, owner)
	if err != nil {
		return nil, err
	}
	nodes := make([]subscription.ClientNode, 0, len(refs))
	versionFiltered := false
	for _, ref := range refs {
		view, node, err := s.subscriptionServiceTx(ctx, tx, owner, id, ref.ref, ref.invalidated)
		if err != nil {
			return nil, err
		}
		if view.Status == "forbidden" {
			return nil, subscription.ErrForbidden
		}
		if node != nil && client.Compatible(*node) {
			nodes = append(nodes, *node)
		} else if node != nil && client.NeedsNewerSingBox(*node) {
			versionFiltered = true
		}
	}
	// A relay can only be exported alongside an eligible direct landing.
	if len(nodes) == 0 && versionFiltered {
		return nil, subscription.ErrSingBoxVersion
	}
	nodes, err = s.appendMemberRelays(ctx, tx, id, owner, nodes)
	if err != nil || len(nodes) == 0 {
		return nodes, err
	}
	// Group by entry node so several services share one metadata read.
	positions := map[string][]int{}
	var args []any
	for i, n := range nodes {
		if _, ok := positions[n.NodeID]; !ok {
			args = append(args, n.NodeID)
		}
		positions[n.NodeID] = append(positions[n.NodeID], i)
	}
	rows, err := tx.QueryContext(ctx, `SELECT n.id,n.geo_country_code,n.geo_subdivision,coalesce(c.name,'') FROM nodes n
 LEFT JOIN node_category_members m ON m.node_id=n.id AND m.kind='group' LEFT JOIN node_categories c ON c.id=m.category_id
 WHERE n.id IN (`+placeholders(len(args))+")", args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id, country, region, group string
		if err := rows.Scan(&id, &country, &region, &group); err != nil {
			return nil, err
		}
		for _, i := range positions[id] {
			nodes[i].Country, nodes[i].Region, nodes[i].Group = country, region, group
		}
	}
	return nodes, rows.Err()
}

func authorizedSubscriptionRefsTx(ctx context.Context, tx *sql.Tx, id, owner string) ([]storedServiceRef, error) {
	refs, err := subscriptionRefsTx(ctx, tx, id)
	if err != nil {
		return nil, err
	}
	return refs, checkSubscriptionRefAccessTx(ctx, tx, owner, refs)
}

func checkSubscriptionRefAccessTx(ctx context.Context, tx *sql.Tx, owner string, refs []storedServiceRef) error {
	// Check every existing node, including those with invalidated selections,
	// before reading connection credentials from any of them.
	checked := make(map[string]bool)
	for _, ref := range refs {
		nodeID := ref.ref.NodeID
		if checked[nodeID] {
			continue
		}
		checked[nodeID] = true
		var exists bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM nodes WHERE id=?)`, nodeID).Scan(&exists); err != nil {
			return err
		}
		if exists {
			if err := subscriptionExportAccessTx(ctx, tx, owner, nodeID); err != nil {
				return err
			}
		}
	}
	return nil
}

// Expand only the verified serving path of an available selected landing.
// The subscription owner must still have export access to both endpoints.
func (s *Store) appendMemberRelays(ctx context.Context, tx *sql.Tx, id, owner string, nodes []subscription.ClientNode) ([]subscription.ClientNode, error) {
	var member string
	err := tx.QueryRowContext(ctx, `SELECT user_id FROM subscriptions WHERE id=?`, id).Scan(&member)
	if errors.Is(err, sql.ErrNoRows) {
		return nodes, nil
	}
	if err != nil {
		return nil, err
	}
	blocked, err := quotaBlockedTx(ctx, tx, member, "relay", time.Now())
	if err != nil {
		return nil, err
	}
	if blocked {
		return nodes, nil
	}
	ids, err := memberResourceIDs(ctx, tx, `SELECT DISTINCT r.id FROM subscriptions s JOIN subscription_service_links l ON l.subscription_id=s.id AND l.invalidated=0
	JOIN (`+relayBillingPaths+`) paths ON paths.engine_id=l.engine_id AND paths.service_id=l.service_id
	JOIN relay_routes r ON r.id=paths.id
	WHERE s.id=? AND r.deleted=0 AND r.stopped_at='' AND r.target_revision>0 AND r.quota_user_id=s.user_id ORDER BY r.id`, id)
	if err != nil {
		return nil, err
	}
	type landingKey struct{ engine, service string }
	direct := make(map[landingKey]int, len(nodes))
	for i, n := range nodes {
		if !n.Relay {
			direct[landingKey{n.EngineID, n.ServiceID}] = i
		}
	}
	relayed := make(map[int]bool)
	for _, route := range ids {
		r, node, err := s.relayDetailTx(ctx, tx, owner, route, true)
		if errors.Is(err, proxy.ErrForbidden) || errors.Is(err, subscription.ErrForbidden) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if node == nil || r.ServingPath == nil {
			continue
		}
		i, ok := direct[landingKey{r.ServingPath.LandingEngineID, r.ServingPath.LandingServiceID}]
		if !ok {
			continue
		}
		if !bindMemberRelay(node, nodes[i]) {
			continue
		}
		nodes = append(nodes, *node)
		relayed[i] = true
	}
	for i := range relayed {
		nodes[i].Name += "（直连）"
	}
	return nodes, nil
}

// The verified relay supplies the public endpoint; its selected landing supplies the member identity.
func bindMemberRelay(relay *subscription.ClientNode, landing subscription.ClientNode) bool {
	if landing.Relay || relay.Protocol != landing.Protocol || relay.SharedUsers != landing.SharedUsers {
		return false
	}
	if relay.SharedUsers {
		relay.UUID, relay.Username, relay.Password = landing.UUID, landing.Username, landing.Password
	}
	relay.Name += "（中转）"
	return true
}
