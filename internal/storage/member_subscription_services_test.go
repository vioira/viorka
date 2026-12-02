package storage

import (
	"context"
	"errors"
	"testing"

	"github.com/vioira/viorka/internal/auth"
	"github.com/vioira/viorka/internal/proxy"
	"github.com/vioira/viorka/internal/subscription"
)

func TestMemberSubscriptionExclusiveServices(t *testing.T) {
	ctx := context.Background()
	s, edit := publishedSubscriptionFixture(t)
	item, _, err := s.SaveSubscription(ctx, "admin", "", edit)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.Exec(`UPDATE users SET is_member=1 WHERE id='viewer'`); err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.Exec(`INSERT INTO member_subscriptions(subscription_id,user_id,created_at,token_encrypted) VALUES(?,'viewer',?,'')`, item.ID, now()); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RelayLanding(ctx, "admin", "sing", "one"); !errors.Is(err, proxy.ErrRelayLanding) {
		t.Fatal("dedicated subscriber credentials were eligible for forwarding", err)
	}
	landings, _, err := s.RelayLandings(ctx, "admin", "", 20, "")
	if err != nil || len(landings) != 1 || landings[0].ServiceID != "two" {
		t.Fatal("unexpected shared landing candidates", landings, err)
	}
	page, err := s.ProxyServices(ctx, "admin", proxy.ServiceListQuery{Limit: 1, Search: "one"})
	if err != nil || len(page.Items) != 1 || page.Items[0].RelayEligible {
		t.Fatal("dedicated service offered a relay action", err)
	}
	edit.Name = "another"
	if _, _, err = s.SaveSubscription(ctx, "admin", "", edit); !errors.Is(err, subscription.ErrConflict) {
		t.Fatalf("sharing an assigned service: %v", err)
	}
	edit.Services[0].ServiceID = "two"
	other, _, err := s.SaveSubscription(ctx, "admin", "", edit)
	if err != nil {
		t.Fatal(err)
	}
	edit.Version = item.Version
	edit.Name = item.Name
	if _, _, err = s.SaveSubscription(ctx, "admin", item.ID, edit); !errors.Is(err, subscription.ErrConflict) {
		t.Fatalf("assigning a shared service: %v", err)
	}
	if err = s.DeleteSubscription(ctx, "admin", other.ID, other.Version); err != nil {
		t.Fatal(err)
	}
	if _, _, err = s.SaveSubscription(ctx, "admin", item.ID, edit); err != nil {
		t.Fatal(err)
	}
	var id string
	if err = s.db.QueryRow(`SELECT service_id FROM quota_subscription_services WHERE user_id='viewer'`).Scan(&id); err != nil || id != "two" {
		t.Fatalf("bound service = %q: %v", id, err)
	}
}

func TestMemberRelayExcludedFromSubscriptions(t *testing.T) {
	ctx := t.Context()
	s, route, edit := relayFixture(t)
	task, err := s.PublishRelay(ctx, "admin", route.ID, reviewRelay(route, "exclusive"))
	if err != nil {
		t.Fatal(err)
	}
	replyRelay(t, s, task.ID, 1, "running")
	route, err = s.RelayRoute(ctx, "admin", route.ID)
	if err != nil {
		t.Fatal(err)
	}
	passPublicProbe(t, s, route)
	edit.Services = []subscription.ServiceRef{{NodeID: "other", EngineID: "realm", ServiceID: route.ID}}
	sub, _, err := s.SaveSubscription(ctx, "admin", "", edit)
	if err != nil {
		t.Fatal(err)
	}
	user := auth.Account{ID: "member", Username: "member"}
	allocation := auth.AllocationInput{RelayQuota: auth.QuotaConfig{ResetDay: 1}, SubscriptionQuota: auth.QuotaConfig{ResetDay: 1}, RelayRouteIDs: []string{route.ID}}
	if err = s.CreateMember(ctx, "admin", user, "hash", allocation); !errors.Is(err, auth.ErrConflict) {
		t.Fatalf("assigned a shared relay: %v", err)
	}
	if err = s.DeleteSubscription(ctx, "admin", sub.ID, sub.Version); err != nil {
		t.Fatal(err)
	}
	if err = s.CreateMember(ctx, "admin", user, "hash", allocation); err != nil {
		t.Fatal(err)
	}
	if _, _, err = s.SaveSubscription(ctx, "admin", "", edit); !errors.Is(err, subscription.ErrConflict) {
		t.Fatalf("exported a dedicated relay: %v", err)
	}
}
