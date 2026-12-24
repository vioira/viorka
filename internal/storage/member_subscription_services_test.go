package storage

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/vioira/viorka/internal/auth"
	"github.com/vioira/viorka/internal/proxy"
	"github.com/vioira/viorka/internal/subscription"
)

func TestMemberSubscriptionExclusiveServices(t *testing.T) {
	ctx := context.Background()
	s, edit := publishedSubscriptionFixture(t)
	if _, err := s.db.Exec(`UPDATE users SET role='member',password_hash=NULL WHERE id='viewer'`); err != nil {
		t.Fatal(err)
	}
	item, _, err := createSubForExistingMember(ctx, s, "admin", "viewer", edit)
	if err != nil {
		t.Fatal(err)
	}
	if path, err := s.RelayLanding(ctx, "admin", "sing", "one"); err != nil || path.BillingOwner == "" {
		t.Fatal("missing landing billing owner", err)
	}
	landings, _, err := s.RelayLandings(ctx, "admin", 0, 20, "")
	if err != nil || len(landings) != 2 {
		t.Fatal("unexpected shared landing candidates", landings, err)
	}
	page, err := s.ProxyServices(ctx, "admin", proxy.ServiceListQuery{Limit: 1, Search: "one"})
	if err != nil || len(page.Items) != 1 || !page.Items[0].RelayEligible {
		t.Fatal("missing dedicated service relay action", err)
	}
	edit.Name = "another"
	if _, _, err = createTestSub(ctx, s, "admin", edit); !errors.Is(err, subscription.ErrDedicatedServiceAssigned) || !errors.Is(err, subscription.ErrConflict) {
		t.Fatalf("sharing an assigned service: %v", err)
	}
	edit.Services[0].ServiceID = "two"
	other, _, err := createTestSub(ctx, s, "admin", edit)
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
	stop := actionEngine(t, s, "sing", "stop-exclusive", "engine.stop", 0)
	replyEngine(t, s, stop, "stopped")
	if _, _, err = createTestSub(ctx, s, "admin", edit); !errors.Is(err, subscription.ErrDedicatedServiceAssigned) {
		t.Fatalf("stopped service lost its existing assignment: %v", err)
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
	sub, _, err := createTestSub(ctx, s, "admin", edit)
	if err != nil {
		t.Fatal(err)
	}
	allocation := auth.AllocationInput{RelayQuota: auth.QuotaConfig{ResetDay: 1}, SubscriptionQuota: auth.QuotaConfig{ResetDay: 1}, RelayRouteIDs: []string{route.ID}}
	if _, _, err = createTestMember(ctx, s, "admin", "member", "member", allocation, nil); !errors.Is(err, auth.ErrConflict) {
		t.Fatalf("assigned a shared relay: %v", err)
	}
	if err = s.DeleteSubscription(ctx, "admin", sub.ID, sub.Version); err != nil {
		t.Fatal(err)
	}
	if _, _, err = createTestMember(ctx, s, "admin", "member", "member", allocation, nil); err != nil {
		t.Fatal(err)
	}
	if _, _, err = createTestSub(ctx, s, "admin", edit); !errors.Is(err, subscription.ErrConflict) {
		t.Fatalf("exported a dedicated relay: %v", err)
	}
}

func TestMemberLandingRelayExport(t *testing.T) {
	ctx := t.Context()
	s, r, edit := relayFixture(t)
	input := auth.AllocationInput{RelayQuota: auth.QuotaConfig{ResetDay: 1}, SubscriptionQuota: auth.QuotaConfig{ResetDay: 1}}
	sub, token, err := createTestMember(ctx, s, "admin", "alice", "alice", input, &edit)
	if err != nil {
		t.Fatal(err)
	}
	_ = sub
	allocation, err := s.MemberDetail(ctx, "admin", "alice")
	if err != nil || len(allocation.RelayRoutes) != 0 || len(allocation.RelayRouteIDs) != 0 {
		t.Fatal(allocation, err)
	}
	// This second entry is created after the subscription assignment.
	second := r.Draft.RelayEdit
	second.Version = 0
	second.Public.Port++
	second.Listen.Port++
	if _, err = s.SaveRelay(ctx, "admin", "", second); err != nil {
		t.Fatal(err)
	}
	input.RelayRouteIDs = []string{r.ID}
	if _, err = s.UpdateMemberAllocation(ctx, "admin", "alice", auth.MemberEdit{Version: allocation.Version, AllocationInput: input}); err != nil {
		t.Fatal(err)
	}
	if _, _, err = createTestMember(ctx, s, "admin", "bob", "bob", input, nil); !errors.Is(err, auth.ErrConflict) {
		t.Fatal("second user claimed assigned entry", err)
	}
	task, err := s.PublishRelay(ctx, "admin", r.ID, reviewRelay(r, "inherited"))
	if err != nil {
		t.Fatal(err)
	}
	replyRelay(t, s, task.ID, 1, "running")
	r, err = s.RelayRoute(ctx, "admin", r.ID)
	if err != nil {
		t.Fatal(err)
	}
	check := func(wantErr error) {
		t.Helper()
		portal, err := s.MemberPortal(ctx, token)
		if err != nil || len(portal.RelayRoutes) != 1 {
			t.Fatal("missing assigned route", err)
		}
		relay := portal.RelayRoutes[0]
		detail, err := s.MemberDetail(ctx, "admin", "alice")
		if err != nil || len(detail.RelayRoutes) != 1 {
			t.Fatal("missing admin route", err)
		}
		adminRoute := detail.RelayRoutes[0]
		if adminRoute.Status != relay.Status || adminRoute.Reason != relay.Reason || relay.LandingName == "" || adminRoute.LandingName != relay.LandingName {
			t.Fatalf("member relay disagrees with portal: %+v %+v", adminRoute, relay)
		}
		if (relay.ConnectionEngineID == "realm") != (wantErr == nil) {
			t.Fatal("wrong portal export eligibility", relay.Status, relay.ConnectionEngineID)
		}
		self, err := s.PortalGrantLink(ctx, token, "realm", r.ID, "portal")
		if !errors.Is(err, wantErr) || (self == "") != (wantErr != nil) {
			t.Fatal("unexpected portal relay export", err)
		}
		managed, err := s.MemberGrantLink(ctx, "admin", "alice", "realm", r.ID)
		if !errors.Is(err, wantErr) || managed != self {
			t.Fatal("unexpected admin relay export", err)
		}
		if wantErr == nil {
			checkConnectionLinkName(t, self, r.Published.Name)
			n, err := subscription.ParseClientLink(self)
			if err != nil || n.Host != "relay.example" || n.Port != r.Draft.Public.Port {
				t.Fatal("wrong assigned entry", err)
			}
		}
	}
	checkDownload := func(relayed bool) {
		t.Helper()
		res, err := s.FetchSubscription(ctx, token, "clash-verge/v2", "")
		if err != nil || strings.Contains(string(res.Body), "relay.example") != relayed {
			t.Fatal("incorrect direct/relay export", err)
		}
		want := []string{"one"}
		if relayed {
			want = append(want, r.Published.Name)
		}
		checkClashProxyNames(t, res.Body, want...)
	}
	check(subscription.ErrNoServices)
	checkDownload(false)
	passPublicProbe(t, s, r)
	check(nil)
	checkDownload(true)
	if _, err = s.db.ExecContext(ctx, `UPDATE user_quotas SET limit_bytes=1024 WHERE kind='relay' AND user_id='alice'`); err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.ExecContext(ctx, `INSERT INTO service_quota_cursors(engine_id,service_id,user_id,kind,counter_epoch,total_bytes,sampled_at,assigned_at) SELECT engine_id,id,quota_user_id,'relay','boot',0,?,quota_assigned_at FROM relay_routes WHERE id=?`, at(time.Now().Add(-11*time.Minute)), r.ID); err != nil {
		t.Fatal(err)
	}
	check(subscription.ErrNoServices)
	if portal, err := s.MemberPortal(ctx, token); err != nil || portal.RelayRoutes[0].Reason != grantMeterStale {
		t.Fatal("stale meter", portal.RelayRoutes, err)
	}
	if _, err = s.db.ExecContext(ctx, `UPDATE service_quota_cursors SET sampled_at=? WHERE service_id=?`, now(), r.ID); err != nil {
		t.Fatal(err)
	}
	check(nil)
	if _, err = s.db.Exec(`UPDATE user_quotas SET expires_at='2001-01-01' WHERE user_id='alice' AND kind='relay'`); err != nil {
		t.Fatal(err)
	}
	check(subscription.ErrForbidden)
	checkDownload(false)
	if _, err = s.db.Exec(`UPDATE user_quotas SET expires_at=CASE WHEN kind='subscription' THEN '2001-01-01' ELSE '' END WHERE user_id='alice'`); err != nil {
		t.Fatal(err)
	}
	check(subscription.ErrForbidden)
	if _, err = s.FetchSubscription(ctx, token, "clash-verge/v2", ""); !errors.Is(err, subscription.ErrForbidden) {
		t.Fatal(err)
	}
}
