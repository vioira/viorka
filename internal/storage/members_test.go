package storage

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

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
	view, err := s.MemberAllocation(ctx, "alice", "alice")
	if err != nil || view.Subscription != nil {
		t.Fatalf("account without subscription: %+v, %v", view.Subscription, err)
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
	view, err = s.MemberAllocation(ctx, "alice", "alice")
	if err != nil || view.Subscription == nil || strings.TrimPrefix(view.Subscription.URL, "/api/v1/subscription-links/") != token {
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
	if _, _, err = createTestMember(ctx, s, "admin", "bob", "bob", v, nil); !errors.Is(err, auth.ErrConflict) {
		t.Fatalf("shared exclusive relay assignment: %v", err)
	}
	if _, err = s.UserByName(ctx, "bob"); !errors.Is(err, auth.ErrUnauthorized) {
		t.Fatalf("partially created member: %v", err)
	}
	tokenFor := func(id string) string {
		t.Helper()
		view, err := s.MemberAllocation(ctx, id, id)
		if err != nil || view.Subscription == nil {
			t.Fatal(view, err)
		}
		return strings.TrimPrefix(view.Subscription.URL, "/api/v1/subscription-links/")
	}
	sub, ownerToken, err := s.SubscriptionLink(ctx, "admin", sub.ID)
	if err != nil {
		t.Fatal(err)
	}
	if token != ownerToken || tokenFor("alice") != token || len(token) != 64 {
		t.Fatal("single personal subscription token mismatch")
	}
	fetch := func(token string, want error) {
		t.Helper()
		_, err := s.FetchSubscription(ctx, token, "clash-verge", "")
		if !errors.Is(err, want) {
			t.Fatalf("fetch error: got %v want %v", err, want)
		}
	}
	view, err := s.MemberAllocation(ctx, "admin", "alice")
	if err != nil || view.Subscription.URL != "" || view.Version != 1 || len(view.RelayRoutes) != 1 || view.RelayRoutes[0].Name != route.Draft.Name {
		t.Fatal(view, err)
	}
	change := auth.MemberEdit{Version: 1, AllocationInput: v}
	change.RelayQuota.ExpiresAt = "2020-01-01"
	view, err = s.UpdateMemberAllocation(ctx, "admin", "alice", change)
	if err != nil || view.RelayQuota.Status != "expired" || view.SubscriptionQuota.Status != "active" || tokenFor("alice") != token {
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
	if err = snapshot.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM subscriptions WHERE id=? AND user_id='alice' AND token_hash IS NULL AND token_encrypted='')`, sub.ID).Scan(&restoredSafe); err != nil || !restoredSafe {
		t.Fatalf("restored subscription retained credentials or lost ownership: %v", err)
	}
	if _, err = s.UpdateMemberAllocation(ctx, "admin", "alice", change); !errors.Is(err, auth.ErrConflict) {
		t.Fatalf("stale edit overwrote current allocation: %v", err)
	}
	if _, err = s.db.Exec(`UPDATE user_quotas SET used_bytes=limit_bytes WHERE user_id='alice' AND kind='subscription'`); err != nil {
		t.Fatal(err)
	}
	fetch(token, subscription.ErrForbidden)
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
	if tokenFor("alice") != newToken {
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
		if _, err = tx.ExecContext(ctx, `INSERT INTO users(id,username,email,password_hash,role,created_at,allocation_version) VALUES(?,?,'','hash','member','2024-01-01T00:00:00.000Z',1)`, id, id); err != nil {
			t.Fatal(err)
		}
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	result, err := s.Members(ctx, "admin", "", "inactive", "", 100)
	if err != nil || len(result.Items) != 100 || result.Counts.All != 202 || result.Counts.Inactive != 202 || result.NextCursor != "member-102" {
		t.Fatalf("unexpected first page: size=%d counts=%+v cursor=%q err=%v", len(result.Items), result.Counts, result.NextCursor, err)
	}
	result, err = s.Members(ctx, "admin", "", "inactive", result.NextCursor, 100)
	if err != nil || len(result.Items) != 100 || result.Counts.All != 202 || result.NextCursor != "member-002" {
		t.Fatalf("unexpected second page: size=%d counts=%+v cursor=%q err=%v", len(result.Items), result.Counts, result.NextCursor, err)
	}
	result, err = s.Members(ctx, "admin", "", "inactive", result.NextCursor, 100)
	if err != nil || len(result.Items) != 2 || result.Items[1].ID != "member-000" || result.NextCursor != "" {
		t.Fatalf("unexpected last page: %+v err=%v", result, err)
	}
	result, err = s.Members(ctx, "admin", "MEMBER-000", "all", "", 1)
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
