package storage

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/vioira/viorka/internal/auth"
	"github.com/vioira/viorka/internal/subscription"
)

func TestMemberResourceAllocation(t *testing.T) {
	ctx := t.Context()
	s, route, edit := relayFixture(t)
	edit.Services[0].ServiceID = "two"
	sub, ownerToken, err := s.SaveSubscription(ctx, "admin", "", edit)
	if err != nil {
		t.Fatal(err)
	}
	v := auth.AllocationInput{
		RelayQuota:        auth.QuotaConfig{LimitBytes: 1024, ResetDay: 31},
		SubscriptionQuota: auth.QuotaConfig{LimitBytes: 200, ResetDay: 11},
		RelayRouteIDs:     []string{route.ID}, SubscriptionIDs: []string{sub.ID},
	}
	alice, bob := auth.Account{ID: "alice", Username: "alice"}, auth.Account{ID: "bob", Username: "bob"}
	if err = s.CreateMember(ctx, "admin", alice, "hash", v); err != nil {
		t.Fatal(err)
	}
	if err = s.CreateMember(ctx, "admin", bob, "hash", v); !errors.Is(err, auth.ErrConflict) {
		t.Fatalf("shared assignments: %v", err)
	}
	if _, err = s.UserByName(ctx, "bob"); !errors.Is(err, auth.ErrUnauthorized) {
		t.Fatalf("partially created member: %v", err)
	}
	tokenFor := func(id string) string {
		t.Helper()
		view, err := s.MemberAllocation(ctx, id, id)
		if err != nil || len(view.Subscriptions) != 1 {
			t.Fatal(view, err)
		}
		return strings.TrimPrefix(view.Subscriptions[0].URL, "/api/v1/subscription-links/")
	}
	token := tokenFor("alice")
	if token == ownerToken || len(token) != 64 {
		t.Fatal("member download token was not issued independently")
	}
	fetch := func(token string, want error) {
		t.Helper()
		_, err := s.FetchSubscription(ctx, token, "clash-verge", "")
		if !errors.Is(err, want) {
			t.Fatalf("fetch error: got %v want %v", err, want)
		}
	}
	view, err := s.MemberAllocation(ctx, "admin", "alice")
	if err != nil || view.Subscriptions[0].URL != "" || view.Version != 1 || len(view.RelayRoutes) != 1 || view.RelayRoutes[0].Name != route.Draft.Name {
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
	if err = snapshot.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM member_subscriptions WHERE subscription_id=? AND user_id='alice' AND token_hash IS NULL AND token_encrypted='')`, sub.ID).Scan(&restoredSafe); err != nil || !restoredSafe {
		t.Fatalf("restored assignment retained credentials or lost ownership: %v", err)
	}
	if _, err = s.UpdateMemberAllocation(ctx, "admin", "alice", change); !errors.Is(err, auth.ErrConflict) {
		t.Fatalf("stale edit overwrote current allocation: %v", err)
	}
	if _, err = s.db.Exec(`UPDATE user_quotas SET used_bytes=limit_bytes WHERE user_id='alice' AND kind='subscription'`); err != nil {
		t.Fatal(err)
	}
	fetch(token, subscription.ErrForbidden)
	fetch(ownerToken, subscription.ErrForbidden)
	change.Version++
	change.SubscriptionQuota.LimitBytes = 300
	view, err = s.UpdateMemberAllocation(ctx, "admin", "alice", change)
	if err != nil || view.SubscriptionQuota.UsedBytes != 200 {
		t.Fatal(view, err)
	}
	fetch(token, nil)
	if _, err = s.RotateSubscription(ctx, "admin", sub.ID, sub.Version, false); err != nil {
		t.Fatal(err)
	}
	fetch(token, subscription.ErrNotFound)
	token = tokenFor("alice")
	fetch(token, nil)
	if err = s.RemoveAccount(ctx, "admin", "alice"); err != nil {
		t.Fatal(err)
	}
	fetch(token, subscription.ErrForbidden)
	if err = s.CreateMember(ctx, "admin", bob, "hash", v); err != nil {
		t.Fatal("failed to reclaim disabled member's resources", err)
	}
	fetch(token, subscription.ErrNotFound)
	token = tokenFor("bob")
	fetch(token, nil)
	v.SubscriptionIDs = nil
	if _, err = s.UpdateMemberAllocation(ctx, "admin", "bob", auth.MemberEdit{Version: 1, AllocationInput: v}); err != nil {
		t.Fatal(err)
	}
	fetch(token, subscription.ErrNotFound)
}
