package storage

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/vioira/viorka/internal/auth"
	"github.com/vioira/viorka/internal/subscription"
)

func TestPersonalSubscriptionUniqueness(t *testing.T) {
	ctx := t.Context()
	s := testStore(t)
	allocation := auth.AllocationInput{RelayQuota: auth.QuotaConfig{ResetDay: 1}, SubscriptionQuota: auth.QuotaConfig{ResetDay: 1}}
	if _, _, err := createTestMember(ctx, s, "admin", "alice", "alice", allocation, nil); err != nil {
		t.Fatal(err)
	}
	detail, err := s.MemberDetail(ctx, "admin", "alice")
	if err != nil || detail.Subscription != nil {
		t.Fatalf("account without subscription: %+v, %v", detail.Subscription, err)
	}
	first, token, err := createSubForExistingMember(ctx, s, "admin", "alice", subscription.Edit{Name: "first", Port: 7890, RuleIDs: []string{"mihomo"}})
	if err != nil {
		t.Fatal(err)
	}
	// Second personal subscription for same member is rejected at both application & DB unique index levels
	if _, _, err = createSubForExistingMember(ctx, s, "admin", "alice", subscription.Edit{Name: "second", Port: 7890, RuleIDs: []string{"mihomo"}}); !errors.Is(err, subscription.ErrConflict) {
		t.Fatalf("second personal subscription: %v", err)
	}
	if _, err = s.db.ExecContext(ctx, `INSERT INTO subscriptions(id,user_id,owner_id,name,token_hash,token_encrypted,mihomo_port,version,created_at,updated_at) VALUES('dup','alice','admin','dup',NULL,'',7890,1,?,?)`, now(), now()); !errors.Is(constraint(err), auth.ErrConflict) {
		t.Fatalf("unique index on subscriptions(user_id) did not reject duplicate: %v", err)
	}
	// Single token matches between admin link read and member portal
	view, err := s.MemberPortal(ctx, token)
	if err != nil || view.Username != "alice" || view.Subscription == nil || strings.TrimPrefix(view.Subscription.URL, "/api/v1/subscription-links/") != token {
		t.Fatalf("member portal token mismatch: %+v, %v", view.Subscription, err)
	}
	if _, err = s.FetchSubscription(ctx, token, "clash-verge", ""); !errors.Is(err, subscription.ErrNoServices) {
		t.Fatal("empty personal subscription", err)
	}
	if err = s.DeleteSubscription(ctx, "admin", first.ID, first.Version); err != nil {
		t.Fatal(err)
	}
	if _, err = s.FetchSubscription(ctx, token, "clash-verge", ""); !errors.Is(err, subscription.ErrNotFound) {
		t.Fatal("deleted subscription still accepts downloads", err)
	}
	if _, err = s.MemberPortal(ctx, token); !errors.Is(err, subscription.ErrNotFound) {
		t.Fatal("deleted subscription still opens the portal", err)
	}
}

func TestMemberPortalAndConsoleCredentials(t *testing.T) {
	ctx := t.Context()
	s := testStore(t)
	creation, err := s.OnboardMember(ctx, "admin", subscription.MemberOnboardRequest{
		Username:          "alice",
		SubscriptionQuota: auth.QuotaConfig{ExpiresAt: "2000-01-01"},
		Subscription:      &subscription.MemberOnboardSubscription{Activate: true, Port: 7890},
	})
	if err != nil {
		t.Fatal(err)
	}
	memberID := creation.Member.ID
	if _, err = s.db.ExecContext(ctx, `UPDATE users SET password_hash='hash' WHERE id=?`, memberID); !errors.Is(constraint(err), auth.ErrConflict) {
		t.Fatal("member accepted a console password", err)
	}
	if _, err = s.db.ExecContext(ctx, `UPDATE users SET password_hash=NULL WHERE id='admin'`); !errors.Is(constraint(err), auth.ErrConflict) {
		t.Fatal("console account accepted a missing password", err)
	}
	if _, err = s.UserByName(ctx, "alice"); !errors.Is(err, auth.ErrUnauthorized) {
		t.Fatal("member visible to password login", err)
	}
	if _, err = s.UserByID(ctx, memberID); !errors.Is(err, auth.ErrUnauthorized) {
		t.Fatal("member visible to Passkey login", err)
	}
	session := auth.Session{User: auth.User{ID: memberID, Role: "member"}, ExpiresAt: time.Now().Add(time.Hour)}
	if err = s.SaveSession(ctx, auth.Hash(auth.Random()), session); !errors.Is(err, auth.ErrUnauthorized) {
		t.Fatal("member could create a console session", err)
	}
	token := strings.TrimPrefix(creation.URL, "/api/v1/subscription-links/")
	portal, err := s.MemberPortal(ctx, token)
	if err != nil || portal.Username != "alice" || portal.SubscriptionQuota.Status != "expired" || portal.Subscription == nil || portal.Subscription.URL != creation.URL || len(portal.Subscription.Services) != 0 {
		t.Fatalf("expired subscription portal: %+v, %v", portal, err)
	}
	if _, err = s.RotateMemberSubscription(ctx, "admin", memberID, creation.Member.Subscription.Version, true); err != nil {
		t.Fatal(err)
	}
	if _, err = s.MemberPortal(ctx, token); !errors.Is(err, subscription.ErrNotFound) {
		t.Fatal("revoked token still opens the portal", err)
	}
}

func TestMemberResourceAllocation(t *testing.T) {
	ctx := t.Context()
	s, route, edit := relayFixture(t)
	edit.Services[0].ServiceID = "two"
	v := auth.AllocationInput{
		RelayQuota:        auth.QuotaConfig{LimitBytes: 1024, ResetDay: 31},
		SubscriptionQuota: auth.QuotaConfig{LimitBytes: 200, ResetDay: 11},
		RelayRouteIDs:     []string{route.ID},
	}
	sub, token, err := createTestMember(ctx, s, "admin", "alice", "alice", v, &edit)
	if err != nil {
		t.Fatal(err)
	}
	recordDedicatedSample(t, s, edit.Services[0], 1000)
	if _, _, err = createTestMember(ctx, s, "admin", "bob", "bob", v, nil); !errors.Is(err, auth.ErrConflict) {
		t.Fatalf("shared exclusive relay assignment: %v", err)
	}
	if _, err = s.MemberDetail(ctx, "admin", "bob"); !errors.Is(err, auth.ErrNotFound) {
		t.Fatalf("partially created member: %v", err)
	}
	linkFor := func(token string) string {
		t.Helper()
		view, err := s.MemberPortal(ctx, token)
		if err != nil || view.Subscription == nil {
			t.Fatal(view, err)
		}
		return strings.TrimPrefix(view.Subscription.URL, "/api/v1/subscription-links/")
	}
	sub, ownerToken, err := s.SubscriptionLink(ctx, "admin", sub.ID)
	if err != nil {
		t.Fatal(err)
	}
	if token != ownerToken || linkFor(token) != token || len(token) != 64 {
		t.Fatal("single personal subscription token mismatch")
	}
	fetch := func(token string, want error) {
		t.Helper()
		_, err := s.FetchSubscription(ctx, token, "clash-verge", "")
		if !errors.Is(err, want) {
			t.Fatalf("fetch error: got %v want %v", err, want)
		}
	}
	detail, err := s.MemberDetail(ctx, "admin", "alice")
	if err != nil || detail.Version != 1 || len(detail.RelayRoutes) != 1 || detail.RelayRoutes[0].Name != route.Draft.Name {
		t.Fatal(detail, err)
	}
	change := auth.MemberEdit{Version: 1, AllocationInput: v}
	change.RelayQuota.ExpiresAt = "2020-01-01"
	view, err := s.UpdateMemberAllocation(ctx, "admin", "alice", change)
	if err != nil || view.Subscription.URL != "" || view.RelayQuota.Status != "expired" || view.SubscriptionQuota.Status != "active" || linkFor(token) != token {
		t.Fatal(view, err)
	}
	fetch(token, nil)
	snapshotPath := filepath.Join(t.TempDir(), "members.db")
	if err = s.Backup(ctx, snapshotPath); err != nil {
		t.Fatal(err)
	}
	if err = PrepareRestoredSnapshot(ctx, snapshotPath); err != nil {
		t.Fatal(err)
	}
	snapshot, err := snapshotDB(snapshotPath, true)
	if err != nil {
		t.Fatal(err)
	}
	defer snapshot.Close()
	var restoredSafe bool
	if err = snapshot.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM subscriptions s JOIN users u ON u.id=s.user_id
		WHERE s.id=? AND s.user_id='alice' AND s.token_hash IS NULL AND s.token_encrypted='' AND u.password_hash IS NULL)`, sub.ID).Scan(&restoredSafe); err != nil || !restoredSafe {
		t.Fatalf("restored subscription retained credentials or lost ownership: %v", err)
	}
	if _, err = s.UpdateMemberAllocation(ctx, "admin", "alice", change); !errors.Is(err, auth.ErrConflict) {
		t.Fatalf("stale edit overwrote current allocation: %v", err)
	}
	if _, err = s.db.Exec(`UPDATE user_quotas SET used_bytes=limit_bytes WHERE user_id='alice' AND kind='subscription'`); err != nil {
		t.Fatal(err)
	}
	fetch(token, subscription.ErrForbidden)
	if link, err := s.PortalGrantLink(ctx, token, edit.Services[0].EngineID, edit.Services[0].ServiceID, "test"); link != "" || !errors.Is(err, subscription.ErrForbidden) {
		t.Fatal("exhausted subscription exported a service connection", err)
	}
	change.Version++
	change.SubscriptionQuota.LimitBytes = 300
	view, err = s.UpdateMemberAllocation(ctx, "admin", "alice", change)
	if err != nil || view.SubscriptionQuota.UsedBytes != 200 {
		t.Fatal(view, err)
	}
	fetch(token, nil)
	newToken, err := s.RotateSubscription(ctx, "admin", sub.ID, sub.Version, false)
	if err != nil {
		t.Fatal(err)
	}
	fetch(token, subscription.ErrNotFound)
	if _, err = s.MemberPortal(ctx, token); !errors.Is(err, subscription.ErrNotFound) {
		t.Fatal("rotated token still opens the portal", err)
	}
	if linkFor(newToken) != newToken {
		t.Fatal("member portal did not observe rotated single token")
	}
	fetch(newToken, nil)
	if err = s.RemoveAccount(ctx, "admin", "alice"); !errors.Is(err, auth.ErrNotFound) {
		t.Fatalf("team account removal accepted member: %v", err)
	}
	fetch(newToken, nil)
	if err = s.SetMemberDisabled(ctx, "admin", "alice", view.Version, true); err != nil {
		t.Fatal(err)
	}
	fetch(newToken, subscription.ErrForbidden)
	if _, err = s.MemberPortal(ctx, newToken); !errors.Is(err, subscription.ErrNotFound) {
		t.Fatal("disabled member can still open the portal", err)
	}
	// Disabled member's exclusive relay can be reclaimed by bob
	if _, _, err = createTestMember(ctx, s, "admin", "bob", "bob", v, nil); err != nil {
		t.Fatal("failed to reclaim disabled member's relay", err)
	}
}

func TestMemberPaginationBeyondOldLimit(t *testing.T) {
	ctx := t.Context()
	s := testStore(t)
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	for i := range 202 {
		id := fmt.Sprintf("member-%03d", i)
		if _, err = tx.ExecContext(ctx, `INSERT INTO users(id,username,role,created_at,allocation_version) VALUES(?,?,'member','2024-01-01T00:00:00.000Z',1)`, id, id); err != nil {
			t.Fatal(err)
		}
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	result, err := s.Members(ctx, "admin", subscription.MemberListQuery{Status: "inactive", Limit: 100})
	if err != nil || len(result.Items) != 100 || result.Counts.All != 202 || result.Counts.Inactive != 202 || result.Total != 202 {
		t.Fatalf("unexpected first page: size=%d counts=%+v total=%d err=%v", len(result.Items), result.Counts, result.Total, err)
	}
	result, err = s.Members(ctx, "admin", subscription.MemberListQuery{Status: "inactive", Offset: 100, Limit: 100})
	if err != nil || len(result.Items) != 100 || result.Counts.All != 202 || result.Total != 202 {
		t.Fatalf("unexpected second page: size=%d counts=%+v total=%d err=%v", len(result.Items), result.Counts, result.Total, err)
	}
	result, err = s.Members(ctx, "admin", subscription.MemberListQuery{Status: "inactive", Offset: 200, Limit: 100})
	if err != nil || len(result.Items) != 2 || result.Items[1].ID != "member-000" || result.Total != 202 {
		t.Fatalf("unexpected last page: %+v err=%v", result, err)
	}
	result, err = s.Members(ctx, "admin", subscription.MemberListQuery{Query: "MEMBER-000", Status: "all", Limit: 1})
	if err != nil || len(result.Items) != 1 || result.Items[0].ID != "member-000" || result.Counts.All != 202 {
		t.Fatalf("old member missing from search: %+v err=%v", result, err)
	}
}

func TestMemberSubscriptionAssignmentTime(t *testing.T) {
	ctx := t.Context()
	s, edit := publishedSubscriptionFixture(t)
	item, _, err := createTestSub(ctx, s, "admin", edit)
	if err != nil {
		t.Fatal(err)
	}
	var actual string
	if err := s.db.QueryRowContext(ctx, `SELECT assigned_at FROM subscription_service_links WHERE subscription_id=?`, item.ID).Scan(&actual); err != nil || actual == "" {
		t.Fatalf("new service selection has no assignment time: %q %v", actual, err)
	}
	const original = "2024-01-01T00:00:00.000Z"
	if _, err := s.db.ExecContext(ctx, `UPDATE subscription_service_links SET assigned_at=? WHERE subscription_id=?`, original, item.ID); err != nil {
		t.Fatal(err)
	}
	edit.Version = item.Version
	edit.Port++
	edited, err := s.UpdateMemberSubscription(ctx, "admin", item.UserID, edit)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.RotateMemberSubscription(ctx, "admin", item.UserID, edited.Subscription.Version, false); err != nil {
		t.Fatal(err)
	}
	if err = s.db.QueryRowContext(ctx, `SELECT assigned_at FROM quota_subscription_services WHERE user_id=?`, item.UserID).Scan(&actual); err != nil || actual != original {
		t.Fatalf("edit or token rotation reset the billing assignment time: %q %v", actual, err)
	}
}

func TestMemberPortalEnrichedMetadata(t *testing.T) {
	ctx := t.Context()
	s, route, edit := relayFixture(t)
	if _, err := s.db.ExecContext(ctx, `UPDATE nodes SET geo_country_code='JP' WHERE id='node'`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.ExecContext(ctx, `UPDATE nodes SET geo_country_code='HK' WHERE id='other'`); err != nil {
		t.Fatal(err)
	}
	alloc := auth.AllocationInput{
		RelayQuota:        auth.QuotaConfig{LimitBytes: 1024, ResetDay: 1},
		SubscriptionQuota: auth.QuotaConfig{LimitBytes: 2048, ResetDay: 1},
		RelayRouteIDs:     []string{route.ID},
	}
	_, token, err := createTestMember(ctx, s, "admin", "alice", "alice", alloc, &edit)
	if err != nil {
		t.Fatal(err)
	}
	recordDedicatedSample(t, s, edit.Services[0], 1000)
	if _, err = s.FetchSubscription(ctx, token, "clash-verge", ""); err != nil {
		t.Fatal(err)
	}
	portal, err := s.MemberPortal(ctx, token)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := time.Parse(time.RFC3339, portal.ServerTime); err != nil {
		t.Fatalf("expected valid server_time, got %q: %v", portal.ServerTime, err)
	}
	if portal.Subscription == nil || portal.Subscription.LastAccess == nil || portal.Subscription.LastAccess.Format != "mihomo" || portal.Subscription.LastAccess.Result != "ok" {
		t.Fatalf("expected last_access summary, got %+v", portal.Subscription)
	}
	if len(portal.Subscription.Services) != 1 {
		t.Fatalf("expected 1 service, got %+v", portal.Subscription.Services)
	}
	svc := portal.Subscription.Services[0]
	if svc.NodeCountryCode != "JP" || svc.Engine != "sing-box" || svc.Protocol == "" {
		t.Fatalf("expected enriched service metadata, got %+v", svc)
	}
	if len(portal.RelayRoutes) != 1 {
		t.Fatalf("expected 1 relay route, got %+v", portal.RelayRoutes)
	}
	relay := portal.RelayRoutes[0]
	if relay.NodeCountryCode != "HK" || relay.NodeName == "" || relay.LandingCountryCode != "JP" || relay.LandingName == "" || relay.Protocol == "" {
		t.Fatalf("expected enriched relay metadata, got %+v", relay)
	}
}
