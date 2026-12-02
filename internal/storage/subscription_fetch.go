package storage

import (
	"context"
	"database/sql"
	"encoding/hex"
	"errors"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/vioira/viorka/internal/auth"
	"github.com/vioira/viorka/internal/proxy"
	"github.com/vioira/viorka/internal/subscription"
)

var (
	accessURL    = regexp.MustCompile(`(?i)https?://[^\s]+`)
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

func recordSubscriptionAccessTx(ctx context.Context, tx *sql.Tx, id, tokenHash, userAgent, rule, format, result string) error {
	// Rendering runs outside the transaction. A rotation, revocation, or
	// deletion that committed in the meantime invalidates this download.
	inserted, err := tx.ExecContext(ctx, `INSERT INTO subscription_accesses(subscription_id,at,user_agent,rule_id,format,result)
		SELECT s.id,?,?,?,?,? FROM subscriptions s WHERE s.id=? AND s.token_hash IS NOT NULL
		AND (s.token_hash=? OR EXISTS(SELECT 1 FROM member_subscriptions m WHERE m.subscription_id=s.id AND m.token_hash=?))`, now(), userAgent, rule, format, result, id, tokenHash, tokenHash)
	if err != nil {
		return err
	}
	count, err := inserted.RowsAffected()
	if err != nil {
		return err
	}
	if count == 0 {
		return subscription.ErrNotFound
	}
	_, err = tx.ExecContext(ctx, `DELETE FROM subscription_accesses WHERE subscription_id=? AND id NOT IN (SELECT id FROM subscription_accesses WHERE subscription_id=? ORDER BY id DESC LIMIT 20)`, id, id)
	return err
}

// FetchSubscription authenticates the independent bearer token and checks the
// owner's current authorization for every selected, still-existing service in
// one transaction. User-Agent selects a format and never grants access.
func (s *Store) FetchSubscription(ctx context.Context, token, userAgent, override string, params ...map[string]string) (subscription.Rendered, error) {
	var out subscription.Rendered
	if len(token) != 64 || len(override) > 32 {
		return out, subscription.ErrNotFound
	}
	if _, err := hex.DecodeString(token); err != nil {
		return out, subscription.ErrNotFound
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	tokenHash := auth.Hash(token)
	var id, owner string
	var port int
	err = tx.QueryRowContext(ctx, `SELECT id,owner_id,mihomo_port FROM subscriptions WHERE token_hash=?
		UNION ALL SELECT s.id,s.owner_id,s.mihomo_port FROM member_subscriptions m JOIN subscriptions s ON s.id=m.subscription_id
		WHERE m.token_hash=? AND s.token_hash IS NOT NULL`, tokenHash, tokenHash).Scan(&id, &owner, &port)
	if errors.Is(err, sql.ErrNoRows) {
		return out, subscription.ErrNotFound
	}
	if err != nil {
		return out, err
	}
	safeUA := safeSubscriptionUserAgent(userAgent, token)
	format, ruleID := "", ""
	finish := func(result string, cause error) (subscription.Rendered, error) {
		if err := recordSubscriptionAccessTx(ctx, tx, id, tokenHash, safeUA, ruleID, format, result); err != nil {
			return subscription.Rendered{}, err
		}
		if err := tx.Commit(); err != nil {
			return subscription.Rendered{}, err
		}
		return out, cause
	}
	if err = checkMemberDownload(ctx, tx, id); err != nil {
		if errors.Is(err, subscription.ErrForbidden) {
			return finish("forbidden", err)
		}
		return out, err
	}
	if _, err = subscriptionActor(ctx, tx, owner, false); errors.Is(err, subscription.ErrForbidden) {
		return finish("forbidden", subscription.ErrForbidden)
	} else if err != nil {
		return out, err
	}
	rules, err := subscriptionRulesTx(ctx, tx, id)
	if err != nil {
		return out, err
	}
	format, ruleID, err = subscription.SelectFormat(rules, userAgent, override)
	if errors.Is(err, subscription.ErrUnsupported) {
		return finish("unrecognized", subscription.ErrUnsupported)
	}
	if err != nil {
		return out, err
	}
	selectedRuleID := ruleID
	if override != "" {
		// The rule permits this format but did not match the User-Agent.
		ruleID = ""
	}
	nodes, err := s.subscriptionExportNodesTx(ctx, tx, id, owner, format)
	if errors.Is(err, subscription.ErrForbidden) {
		return finish("forbidden", subscription.ErrForbidden)
	}
	if err != nil {
		return out, err
	}
	if len(nodes) == 0 {
		return finish("no_services", subscription.ErrNoServices)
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
	// Release the database transaction before evaluating user scripts.
	if err = tx.Commit(); err != nil {
		return out, err
	}
	request := subscription.TemplateRequest{UserAgent: userAgent, Params: map[string]string{}}
	if len(params) > 0 {
		request.Params = params[0]
	}
	out, renderErr := subscription.RenderTemplate(ctx, template, port, nodes, request)
	result := "ok"
	if renderErr != nil {
		result = "unavailable"
	}
	logTx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return subscription.Rendered{}, err
	}
	defer logTx.Rollback()
	// A route may be stopped or switched while a template script renders.
	// Fence that download against the owner's current ordered endpoints.
	if renderErr == nil {
		var relaySelected bool
		if err = logTx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM subscription_service_links l JOIN engines e ON e.id=l.engine_id WHERE l.subscription_id=? AND e.name='realm')`, id).Scan(&relaySelected); err != nil {
			return subscription.Rendered{}, err
		}
		if relaySelected || slices.ContainsFunc(nodes, func(n subscription.ClientNode) bool { return n.Relay }) {
			var current []subscription.ClientNode
			_, err = subscriptionActor(ctx, logTx, owner, false)
			if err == nil {
				current, err = s.subscriptionExportNodesTx(ctx, logTx, id, owner, format)
			}
			if errors.Is(err, subscription.ErrForbidden) {
				renderErr = err
				result = "forbidden"
			} else if err != nil {
				return subscription.Rendered{}, err
			} else if !slices.Equal(current, nodes) {
				renderErr = subscription.ErrNoServices
				result = "no_services"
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
	if err = recordSubscriptionAccessTx(ctx, logTx, id, tokenHash, safeUA, ruleID, format, result); err != nil {
		return subscription.Rendered{}, err
	}
	if err = logTx.Commit(); err != nil {
		return subscription.Rendered{}, err
	}
	if renderErr != nil {
		if errors.Is(renderErr, subscription.ErrForbidden) || errors.Is(renderErr, subscription.ErrNoServices) {
			return subscription.Rendered{}, renderErr
		}
		return subscription.Rendered{}, errors.Join(subscription.ErrTemplate, renderErr)
	}
	return out, nil
}

// Both downloads and template comparisons resolve the owner's published services
// under the same node permissions and client compatibility rules. Callers first
// verify that the subscription owner can still manage subscriptions.
func (s *Store) subscriptionExportNodesTx(ctx context.Context, tx *sql.Tx, id, owner, format string) ([]subscription.ClientNode, error) {
	refs, err := subscriptionRefsTx(ctx, tx, id)
	if err != nil {
		return nil, err
	}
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
			return nil, err
		}
		if exists {
			if err := subscriptionExportAccessTx(ctx, tx, owner, nodeID); err != nil {
				return nil, err
			}
		}
	}
	nodes := make([]subscription.ClientNode, 0, len(refs))
	for _, ref := range refs {
		view, node, err := s.subscriptionServiceTx(ctx, tx, owner, ref.ref, ref.invalidated)
		if err != nil {
			return nil, err
		}
		if view.Status == "forbidden" {
			return nil, subscription.ErrForbidden
		}
		if node != nil && subscription.Compatible(format, *node) {
			nodes = append(nodes, *node)
		}
	}
	return s.appendMemberRelays(ctx, tx, id, owner, nodes)
}

// Expand only the verified serving path of an available selected landing.
// The subscription owner must still have export access to both endpoints.
func (s *Store) appendMemberRelays(ctx context.Context, tx *sql.Tx, id, owner string, nodes []subscription.ClientNode) ([]subscription.ClientNode, error) {
	var member string
	err := tx.QueryRowContext(ctx, `SELECT user_id FROM member_subscriptions WHERE subscription_id=?`, id).Scan(&member)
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
	ids, err := memberResourceIDs(ctx, tx, `SELECT DISTINCT r.id FROM member_subscriptions m JOIN subscription_service_links l ON l.subscription_id=m.subscription_id AND l.invalidated=0
	JOIN (`+relayLandingOwners+`) q ON q.engine_id=l.engine_id AND q.service_id=l.service_id AND q.user_id=m.user_id
	JOIN relay_routes r ON r.id=q.id
	WHERE m.subscription_id=? AND r.deleted=0 AND r.stopped_at='' AND r.target_revision>0 AND (r.quota_user_id IS NULL OR r.quota_user_id=m.user_id) ORDER BY r.id`, id)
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
		node.Name += "（中转）"
		nodes = append(nodes, *node)
		relayed[i] = true
	}
	for i := range relayed {
		nodes[i].Name += "（直连）"
	}
	return nodes, nil
}
