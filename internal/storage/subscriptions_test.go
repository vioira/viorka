package storage

import (
	"context"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/vioira/viorka/internal/auth"
	"github.com/vioira/viorka/internal/proxy"
	"github.com/vioira/viorka/internal/subscription"
	"github.com/vioira/viorka/migrations"
	"gopkg.in/yaml.v3"
)

func checkClashProxyNames(t *testing.T, body []byte, want ...string) {
	t.Helper()
	var config struct {
		Proxies []struct{ Name string }
	}
	if err := yaml.Unmarshal(body, &config); err != nil {
		t.Fatal("invalid subscription YAML", err)
	}
	got := make([]string, len(config.Proxies))
	for i, p := range config.Proxies {
		got[i] = p.Name
	}
	if !slices.Equal(got, want) {
		t.Fatalf("exported proxy names = %q, want %q", got, want)
	}
}

func checkConnectionLinkName(t *testing.T, link, want string) {
	t.Helper()
	u, err := url.Parse(link)
	if err != nil {
		t.Fatal("invalid connection link")
	}
	if u.Fragment != want {
		t.Fatalf("connection link name = %q, want %q", u.Fragment, want)
	}
}

func publishedSubscriptionFixture(t *testing.T) (*Store, subscription.Edit) {
	t.Helper()
	s := engineFixture(t)
	draft := saveEngine(t, s, "sing", proxy.Draft{Services: []proxy.Service{sampleService("one", 8443), sampleService("two", 9443)}})
	dispatch := actionEngine(t, s, "sing", "initial-subscription-apply", "engine.apply", draft.Version)
	replyEngine(t, s, dispatch, "running")
	return s, subscription.Edit{Name: "手机", Port: 7890, RuleIDs: []string{"mihomo", "sing-box"}, Services: []subscription.ServiceRef{{NodeID: "node", EngineID: "sing", ServiceID: "one"}}}
}

func TestSubscriptionTokenRulesAndBoundedAccess(t *testing.T) {
	ctx := context.Background()
	s, edit := publishedSubscriptionFixture(t)
	item, token, err := createTestSub(ctx, s, "admin", edit)
	if err != nil || len(token) != 64 || item.Revoked || len(item.Services) != 1 || item.Services[0].Status != "available" {
		t.Fatalf("create: %+v %q %v", item, token, err)
	}
	var stored string
	if err = s.db.QueryRow(`SELECT token_hash FROM subscriptions WHERE id=?`, item.ID).Scan(&stored); err != nil || stored != auth.Hash(token) || stored == token {
		t.Fatal("token was not hashed", err)
	}
	if _, _, err = s.SubscriptionLink(ctx, "operator", item.ID); !errors.Is(err, subscription.ErrForbidden) {
		t.Fatal("unrelated operator could read link", err)
	}
	result, err := s.FetchSubscription(ctx, token, "clash-verge/v2", "")
	if err != nil {
		t.Fatal(err)
	}
	checkClashProxyNames(t, result.Body, "one")
	if _, recovered, err := s.SubscriptionLink(ctx, "admin", item.ID); err != nil || recovered != token {
		t.Fatal("could not read original link", err)
	}
	if err = s.db.QueryRow(`SELECT token_encrypted FROM subscriptions WHERE id=?`, item.ID).Scan(&stored); err != nil || stored == "" || strings.Contains(stored, token) {
		t.Fatal("expected encrypted credential", err)
	}
	result, err = s.FetchSubscription(ctx, token, "unknown", subscription.SingBox)
	if err != nil || result.ContentType != "application/json; charset=utf-8" {
		t.Fatalf("explicit format: %v", err)
	}
	if _, err = s.FetchSubscription(ctx, token, "unrecognized", ""); !errors.Is(err, subscription.ErrUnsupported) {
		t.Fatalf("unknown client accepted: %v", err)
	}
	for i := 0; i < 25; i++ {
		if _, err = s.FetchSubscription(ctx, token, "test "+token, subscription.Mihomo); err != nil {
			t.Fatal(err)
		}
	}
	logs, err := s.SubscriptionAccess(ctx, "admin", item.ID)
	if err != nil || len(logs) != 20 {
		t.Fatalf("access retention: %d %v", len(logs), err)
	}
	latest, err := s.Subscription(ctx, "admin", item.ID)
	if err != nil || latest.LastAccess == nil || latest.LastAccess.At != logs[0].At || latest.LastAccess.Result != "ok" || latest.LastAccess.Format != subscription.Mihomo {
		t.Fatalf("latest access: %+v %v", latest.LastAccess, err)
	}
	for _, log := range logs {
		if strings.Contains(log.UserAgent, token) {
			t.Fatal("access log contains token")
		}
		if log.RuleID != "" || log.Format != subscription.Mihomo {
			t.Fatal("explicit format was misreported as a User-Agent rule match")
		}
	}
	rotated, err := s.RotateSubscription(ctx, "admin", item.ID, item.Version, false)
	if err != nil || rotated == token || len(rotated) != 64 {
		t.Fatal("rotate", err)
	}
	if _, err = s.FetchSubscription(ctx, token, "clash-verge", ""); !errors.Is(err, subscription.ErrNotFound) {
		t.Fatalf("old token survived rotation: %v", err)
	}
	if _, err = s.FetchSubscription(ctx, rotated, "clash-verge", ""); err != nil {
		t.Fatal(err)
	}
	if _, err = s.RotateSubscription(ctx, "admin", item.ID, item.Version+1, true); err != nil {
		t.Fatal(err)
	}
	if _, err = s.FetchSubscription(ctx, rotated, "clash-verge", ""); !errors.Is(err, subscription.ErrNotFound) {
		t.Fatalf("revoked token survived: %v", err)
	}
	if err = s.ClearSubscriptionAccess(ctx, "admin", item.ID); err != nil {
		t.Fatal(err)
	}
	latest, err = s.Subscription(ctx, "admin", item.ID)
	if err != nil || latest.LastAccess != nil || !latest.Revoked {
		t.Fatalf("cleared latest: %+v %v", latest, err)
	}

}

func TestSubscriptionPermissionsAreRechecked(t *testing.T) {
	ctx := context.Background()
	s, edit := publishedSubscriptionFixture(t)
	if _, _, err := createTestSub(ctx, s, "operator", edit); !errors.Is(err, subscription.ErrForbidden) {
		t.Fatalf("operator without export permission: %v", err)
	}
	if err := s.SetEngineGrant(ctx, "admin", "node", proxy.Grant{UserID: "operator", CanExport: true}); err != nil {
		t.Fatal(err)
	}
	item, token, err := createTestSub(ctx, s, "operator", edit)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.Subscription(ctx, "viewer", item.ID); !errors.Is(err, subscription.ErrForbidden) {
		t.Fatalf("unrelated viewer read subscription: %v", err)
	}
	if _, err = s.FetchSubscription(ctx, token, "clash-verge", ""); err != nil {
		t.Fatal(err)
	}
	if err = s.SetEngineGrant(ctx, "admin", "node", proxy.Grant{UserID: "operator"}); err != nil {
		t.Fatal(err)
	}
	if _, err = s.FetchSubscription(ctx, token, "clash-verge", ""); !errors.Is(err, subscription.ErrForbidden) {
		t.Fatalf("revoked export permission not enforced: %v", err)
	}
}

func TestSubscriptionSharedRuleRequiresCurrentImpactConfirmation(t *testing.T) {
	ctx := context.Background()
	s, edit := publishedSubscriptionFixture(t)
	_, firstToken, err := createTestSub(ctx, s, "admin", edit)
	if err != nil {
		t.Fatal(err)
	}
	edit.Name = "平板"
	edit.Services = []subscription.ServiceRef{{NodeID: "node", EngineID: "sing", ServiceID: "two"}}
	_, secondToken, err := createTestSub(ctx, s, "admin", edit)
	if err != nil {
		t.Fatal(err)
	}
	rules, err := s.SubscriptionRules(ctx, "admin")
	if err != nil {
		t.Fatal(err)
	}
	var rule subscription.Rule
	for _, candidate := range rules {
		if candidate.ID == "mihomo" {
			rule = candidate
		}
	}
	change := subscription.RuleEdit{Name: rule.Name, TemplateID: rule.TemplateID, Conditions: []subscription.Condition{{Kind: "contains", Pattern: "flclash"}}, Position: rule.Position, Version: rule.Version, ExpectedReferences: 2, Enabled: true}
	if _, err = s.SaveSubscriptionRule(ctx, "admin", rule.ID, change); !errors.Is(err, subscription.ErrConflict) {
		t.Fatalf("shared rule changed without confirmation: %v", err)
	}
	change.Confirm, change.ExpectedReferences = true, 1
	if _, err = s.SaveSubscriptionRule(ctx, "admin", rule.ID, change); !errors.Is(err, subscription.ErrConflict) {
		t.Fatalf("stale impact count accepted: %v", err)
	}
	change.ExpectedReferences = 2
	if _, err = s.SaveSubscriptionRule(ctx, "operator", rule.ID, change); !errors.Is(err, subscription.ErrForbidden) {
		t.Fatalf("operator changed global rule: %v", err)
	}
	updated, err := s.SaveSubscriptionRule(ctx, "admin", rule.ID, change)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.DeleteSubscriptionRule(ctx, "admin", rule.ID, updated.Version); !errors.Is(err, subscription.ErrConflict) {
		t.Fatalf("referenced rule deleted: %v", err)
	}
	for _, token := range []string{firstToken, secondToken} {
		if _, err = s.FetchSubscription(ctx, token, "FlClash/1", ""); err != nil {
			t.Fatalf("updated application rule not applied: %v", err)
		}
	}
}

func TestSubscriptionRuleSwap(t *testing.T) {
	ctx := t.Context()
	s, edit := publishedSubscriptionFixture(t)
	// All existing rules have equal priority and use ID order before their first move.
	if _, err := s.db.Exec(`UPDATE subscription_rules SET position=10000`); err != nil {
		t.Fatal(err)
	}
	read := func() []subscription.Rule {
		t.Helper()
		got, err := s.SubscriptionRules(ctx, "admin")
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	rules := read()
	earlier, later := rules[2], rules[3]
	edit.RuleIDs = []string{earlier.ID, later.ID}
	sub, _, err := createTestSub(ctx, s, "admin", edit)
	if err != nil {
		t.Fatal(err)
	}
	edit.Name = "平板"
	edit.Services = []subscription.ServiceRef{{NodeID: "node", EngineID: "sing", ServiceID: "two"}}
	if _, _, err := createTestSub(ctx, s, "admin", edit); err != nil {
		t.Fatal(err)
	}
	rules = read()
	entry := func(rule subscription.Rule) subscription.RuleOrderEntry {
		return subscription.RuleOrderEntry{ID: rule.ID, Version: rule.Version, ExpectedReferences: rule.References}
	}
	swap := subscription.RuleSwap{Earlier: entry(rules[2]), Later: entry(rules[3]), Confirm: true}
	if swap.Earlier.ExpectedReferences != 2 || swap.Later.ExpectedReferences != 2 {
		t.Fatal("expected two referencing subscriptions")
	}
	for _, tc := range []struct {
		name, actor string
		alter       func(*subscription.RuleSwap)
		want        error
	}{
		{"not admin", "operator", func(v *subscription.RuleSwap) {}, subscription.ErrForbidden},
		{"confirmation required", "admin", func(v *subscription.RuleSwap) { v.Confirm = false }, subscription.ErrConflict},
		{"stale second version", "admin", func(v *subscription.RuleSwap) { v.Later.Version++ }, subscription.ErrConflict},
		{"stale impact", "admin", func(v *subscription.RuleSwap) { v.Later.ExpectedReferences-- }, subscription.ErrConflict},
		{"nonadjacent", "admin", func(v *subscription.RuleSwap) { v.Later = entry(rules[4]) }, subscription.ErrConflict},
		{"wrong direction", "admin", func(v *subscription.RuleSwap) { v.Earlier, v.Later = v.Later, v.Earlier }, subscription.ErrConflict},
		{"same rule", "admin", func(v *subscription.RuleSwap) { v.Later = v.Earlier }, subscription.ErrInvalid},
	} {
		t.Run(tc.name, func(t *testing.T) {
			change := swap
			tc.alter(&change)
			if err := s.SwapSubscriptionRules(ctx, tc.actor, change); !errors.Is(err, tc.want) {
				t.Fatalf("got %v, want %v", err, tc.want)
			}
			if !reflect.DeepEqual(read(), rules) {
				t.Fatal("rejected swap changed rules")
			}
		})
	}
	// Two admins can submit the same confirmation. Only one move may commit.
	results := make(chan error, 2)
	for range 2 {
		go func() { results <- s.SwapSubscriptionRules(ctx, "admin", swap) }()
	}
	first, second := <-results, <-results
	if !((first == nil && errors.Is(second, subscription.ErrConflict)) || (second == nil && errors.Is(first, subscription.ErrConflict))) {
		t.Fatalf("concurrent swap: %v, %v", first, second)
	}
	rules[2], rules[3] = rules[3], rules[2]
	rules[2].Version++
	rules[3].Version++
	if got := read(); !reflect.DeepEqual(got, rules) {
		t.Fatalf("expected only adjacent rules and their versions to swap: %+v", got)
	}
	detail, err := s.Subscription(ctx, "admin", sub.ID)
	if err != nil || !reflect.DeepEqual(detail.RuleIDs, []string{later.ID, earlier.ID}) {
		t.Fatalf("subscriber match order: %v, %v", detail.RuleIDs, err)
	}
	var audits int
	if err = s.db.QueryRow(`SELECT count(*) FROM audit_logs WHERE action='subscription.rule.swap' AND resource_id IN (?,?)`, earlier.ID, later.ID).Scan(&audits); err != nil || audits != 2 {
		t.Fatalf("audit rows: %d, %v", audits, err)
	}

	path := filepath.Join(t.TempDir(), "rule-order.db")
	if err = s.BackupWithoutHistory(ctx, path); err != nil {
		t.Fatal(err)
	}
	if err = ValidateSnapshot(ctx, path); err != nil {
		t.Fatal(err)
	}
	snapshot, err := snapshotDB(path, true)
	if err != nil {
		t.Fatal(err)
	}
	defer snapshot.Close()
	var id string
	if err = snapshot.QueryRow(`SELECT r.id FROM subscription_rules r ORDER BY ` + subscriptionRuleOrder + ` LIMIT 1 OFFSET 2`).Scan(&id); err != nil || id != later.ID {
		t.Fatalf("snapshot order: %q %v", id, err)
	}
}

func TestSubscriptionRetainsPublishedServicesWhenStopped(t *testing.T) {
	ctx := context.Background()
	s, edit := publishedSubscriptionFixture(t)
	_, token, err := createTestSub(ctx, s, "admin", edit)
	if err != nil {
		t.Fatal(err)
	}
	stopped := actionEngine(t, s, "sing", "stop-for-subscription", "engine.stop", 0)
	replyEngine(t, s, stopped, "stopped")
	result, err := s.FetchSubscription(ctx, token, "clash-verge", "")
	if err != nil {
		t.Fatal("stopping the engine removed its published service", err)
	}
	checkClashProxyNames(t, result.Body, "one")
}

func TestSubscriptionConfirmedDeletionAndRestore(t *testing.T) {
	ctx := context.Background()
	s, edit := publishedSubscriptionFixture(t)
	edit.Services = append(edit.Services, subscription.ServiceRef{NodeID: "node", EngineID: "sing", ServiceID: "two"})
	item, token, err := createTestSub(ctx, s, "admin", edit)
	if err != nil {
		t.Fatal(err)
	}
	engine, err := s.Engine(ctx, "admin", "sing")
	if err != nil {
		t.Fatal(err)
	}
	engine.Draft.Services[0].PendingDelete = true
	draft := saveEngine(t, s, "sing", engine.Draft)
	dispatch := actionEngine(t, s, "sing", "delete-one", "engine.apply", draft.Version)
	before, err := s.FetchSubscription(ctx, token, "clash-verge", "")
	if err != nil {
		t.Fatal("unconfirmed deletion changed output", err)
	}
	checkClashProxyNames(t, before.Body, "one", "two")
	replyEngine(t, s, dispatch, "running")
	after, err := s.FetchSubscription(ctx, token, "clash-verge", "")
	if err != nil {
		t.Fatal(err)
	}
	checkClashProxyNames(t, after.Body, "two")
	got, err := s.Subscription(ctx, "admin", item.ID)
	if err != nil || got.Services[0].Status != "invalid" || got.Services[1].Status != "available" {
		t.Fatalf("wrong service status: %+v %v", got.Services, err)
	}
	// Reusing the same service ID must not silently revive a removed selection.
	engine, err = s.Engine(ctx, "admin", "sing")
	if err != nil {
		t.Fatal(err)
	}
	engine.Draft.Services = append(engine.Draft.Services, sampleService("one", 8443))
	draft = saveEngine(t, s, "sing", engine.Draft)
	recreated := actionEngine(t, s, "sing", "recreate-one", "engine.apply", draft.Version)
	replyEngine(t, s, recreated, "running")
	after, err = s.FetchSubscription(ctx, token, "clash-verge", "")
	if err != nil {
		t.Fatal(err)
	}
	checkClashProxyNames(t, after.Body, "two")
	edit.Version = got.Version
	edit.Reselect = []subscription.ServiceRef{edit.Services[0]}
	updated, _, err := s.SaveSubscription(ctx, "admin", item.ID, edit)
	if err != nil || updated.Services[0].Status != "available" {
		t.Fatalf("explicit re-selection failed: %+v %v", updated.Services, err)
	}
	edit.Version = updated.Version
	if _, _, err = s.SaveSubscription(ctx, "admin", item.ID, edit); !errors.Is(err, subscription.ErrInvalid) {
		t.Fatalf("a valid selection was incorrectly accepted as a re-selection: %v", err)
	}
	after, err = s.FetchSubscription(ctx, token, "clash-verge", "")
	if err != nil {
		t.Fatal("explicitly selected service was not exported", err)
	}
	checkClashProxyNames(t, after.Body, "one", "two")

	path := filepath.Join(t.TempDir(), "snapshot.db")
	if err = s.Backup(ctx, path); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(path+".engine-key", s.engineKey, 0600); err != nil {
		t.Fatal(err)
	}
	if err = PrepareRestoredSnapshot(ctx, path); err != nil {
		t.Fatal(err)
	}
	restored, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer restored.Close()
	if _, err = restored.FetchSubscription(ctx, token, "clash-verge", ""); !errors.Is(err, subscription.ErrNotFound) {
		t.Fatalf("snapshot revived token: %v", err)
	}
	restoredItem, err := restored.Subscription(ctx, "admin", item.ID)
	if err != nil || !restoredItem.Revoked || restoredItem.Services[1].Status != "pending" {
		t.Fatalf("restored state: %+v %v", restoredItem, err)
	}
	newToken, err := restored.RotateSubscription(ctx, "admin", item.ID, restoredItem.Version, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = restored.FetchSubscription(ctx, newToken, "clash-verge", ""); !errors.Is(err, subscription.ErrNoServices) {
		t.Fatalf("unverified restored service was exported: %v", err)
	}
}

func TestSubscriptionNodeDeletionRemovesSelections(t *testing.T) {
	ctx := t.Context()
	s, edit := publishedSubscriptionFixture(t)
	edit.Services = append(edit.Services, subscription.ServiceRef{NodeID: "node", EngineID: "sing", ServiceID: "two"})
	item, token, err := createTestSub(ctx, s, "admin", edit)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.FetchSubscription(ctx, token, "clash-verge", ""); err != nil {
		t.Fatal(err)
	}
	if err = s.DeleteNode(ctx, "admin", "node"); err != nil {
		t.Fatal(err)
	}
	detail, err := s.MemberDetail(ctx, "admin", item.UserID)
	if err != nil || detail.Subscription == nil || detail.Subscription.Version != item.Version+1 || len(detail.Subscription.Services) != 0 {
		t.Fatalf("deleted services still in subscription or version not advanced once: %+v %v", detail.Subscription, err)
	}
	portal, err := s.MemberPortal(ctx, token)
	if err != nil || portal.Subscription == nil || len(portal.Subscription.Services) != 0 {
		t.Fatalf("portal after node deletion: %+v %v", portal.Subscription, err)
	}
	page, err := s.Members(ctx, "admin", subscription.MemberListQuery{Limit: 10})
	if err != nil || len(page.Items) != 1 || page.Items[0].ServiceTotal != 0 || page.Items[0].ServiceAttention != 0 {
		t.Fatalf("deleted services counted in member list: %+v %v", page.Items, err)
	}
	edit.Version = item.Version
	if _, err = s.UpdateMemberSubscription(ctx, "admin", item.UserID, edit); !errors.Is(err, subscription.ErrConflict) {
		t.Fatalf("stale edit after node deletion: %v", err)
	}
	if _, err = s.FetchSubscription(ctx, token, "clash-verge", ""); !errors.Is(err, subscription.ErrNoServices) {
		t.Fatalf("deleted node still exported: %v", err)
	}
}

func TestSubscriptionNodeCleanupMigration(t *testing.T) {
	ctx := t.Context()
	s, edit := publishedSubscriptionFixture(t)
	item, token, err := createTestSub(ctx, s, "admin", edit)
	if err != nil {
		t.Fatal(err)
	}
	edit.Services[0].ServiceID = "two"
	unaffected, _, err := createTestSub(ctx, s, "admin", edit)
	if err != nil {
		t.Fatal(err)
	}
	// A previous node deletion left two selections. A separate service on
	// an existing node was removed and must still allow explicit re-selection.
	const assigned = "2026-01-01T00:00:00.000000000Z"
	if _, err = s.db.ExecContext(ctx, `UPDATE subscription_service_links SET assigned_at=? WHERE subscription_id=?`, assigned, item.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.ExecContext(ctx, `INSERT INTO subscription_service_links(subscription_id,node_id,engine_id,service_id,position,invalidated,assigned_at) VALUES
		(?,'gone','old','one',1,1,?), (?,'gone','old','two',2,1,?), (?,'other','removed','three',3,1,?)`,
		item.ID, assigned, item.ID, assigned, item.ID, assigned); err != nil {
		t.Fatal(err)
	}
	files, prefix := migrations.Files, ""
	if s.postgres {
		files, prefix = migrations.PostgresFiles, "postgres/"
	}
	cleanup, err := files.ReadFile(prefix + "0038_subscription_node_cleanup.up.sql")
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if _, err = s.db.ExecContext(ctx, string(cleanup)); err != nil {
			t.Fatal(err)
		}
	}
	got, err := s.Subscription(ctx, "admin", item.ID)
	if err != nil || got.Version != item.Version+1 || len(got.Services) != 2 ||
		got.Services[0].Status != "available" || got.Services[1].NodeID != "other" || got.Services[1].Status != "invalid" {
		t.Fatal("incorrect migrated selections", got, err)
	}
	var baseline string
	if err = s.db.QueryRowContext(ctx, `SELECT assigned_at FROM subscription_service_links WHERE subscription_id=? AND node_id='node'`, item.ID).Scan(&baseline); err != nil || baseline != assigned {
		t.Fatal("surviving assignment changed", baseline, err)
	}
	if other, err := s.Subscription(ctx, "admin", unaffected.ID); err != nil || !reflect.DeepEqual(other, unaffected) {
		t.Fatal("unrelated subscription changed", other, err)
	}
	if _, err = s.FetchSubscription(ctx, token, "clash-verge", ""); err != nil {
		t.Fatal("migration broke the existing download link", err)
	}
}

func TestSubscriptionCandidateCursor(t *testing.T) {
	ctx := context.Background()
	s, _ := publishedSubscriptionFixture(t)
	candidates, cursor, err := s.SubscriptionCandidates(ctx, "admin", 0, 1, "VLESS")
	if err != nil || len(candidates) != 1 || candidates[0].ServiceID != "one" || cursor < 2 {
		t.Fatalf("initial candidates: %+v %d %v", candidates, cursor, err)
	}
	candidates, cursor, err = s.SubscriptionCandidates(ctx, "admin", 1, 1, "vless")
	if err != nil || len(candidates) != 1 || candidates[0].ServiceID != "two" || cursor != 2 {
		t.Fatalf("next candidates: %+v %d %v", candidates, cursor, err)
	}
	candidates, cursor, err = s.SubscriptionCandidates(ctx, "admin", 0, 1, "two")
	if err != nil || len(candidates) != 1 || candidates[0].ServiceID != "two" || cursor != 1 {
		t.Fatalf("filtered candidates: %+v %d %v", candidates, cursor, err)
	}
}
