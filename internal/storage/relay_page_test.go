package storage

import (
	"reflect"
	"testing"

	"github.com/vioira/viorka/internal/proxy"
)

// The single-route read independently checks permissions, revisions and
// probes. Compare all fields, including nil vs empty slices and redactions.
func checkRelayPageDetail(t *testing.T, s *Store, actor string, expected proxy.RelayRoute) {
	t.Helper()
	ctx := t.Context()
	items, total, err := s.RelayRoutes(ctx, actor, "", "", "", 0, 50)
	if err != nil || total != 1 || len(items) != 1 || !reflect.DeepEqual(items[0], expected) {
		t.Fatal("relay list and detail differ", actor, expected.Reason, total, err)
	}
	page, err := s.ProxyServices(ctx, actor, proxy.ServiceListQuery{Limit: 50})
	if err != nil {
		t.Fatal(err)
	}
	seen := 0
	for _, service := range page.Items {
		if len(service.Relays) == 0 {
			continue
		}
		if len(service.Relays) != 1 || !reflect.DeepEqual(service.Relays[0], expected) {
			t.Fatal("service association and detail differ", actor, expected.Reason)
		}
		seen++
	}
	if seen != len(expected.Landings) {
		t.Fatal("hidden or duplicated landing", actor, seen, len(expected.Landings))
	}
}

func TestRelayPageSharedEntry(t *testing.T) {
	ctx := t.Context()
	s, first, _ := relayFixture(t)
	publish := func(r proxy.RelayRoute, count int) proxy.RelayRoute {
		t.Helper()
		task, err := s.PublishRelay(ctx, "admin", r.ID, reviewRelay(r, "publish"))
		if err != nil {
			t.Fatal(err)
		}
		replyRelay(t, s, task.ID, count, "running")
		r, err = s.RelayRoute(ctx, "admin", r.ID)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	first = publish(first, 1)
	passPublicProbe(t, s, first)
	edit := first.Draft.RelayEdit
	edit.Version = 0
	edit.Name = "Second entry"
	edit.Public.Port++
	edit.Listen.Port++
	second, err := s.SaveRelay(ctx, "admin", "", edit)
	if err != nil {
		t.Fatal(err)
	}
	second = publish(second, 2)
	// A new draft uses service two, while the serving path and both targets
	// still share service one. The selected service is outside the page.
	edit = first.Draft.RelayEdit
	edit.LandingServiceID = "two"
	if _, err = s.SaveRelay(ctx, "admin", first.ID, edit); err != nil {
		t.Fatal(err)
	}
	if err = s.SetEngineGrant(ctx, "admin", "other", proxy.Grant{UserID: "viewer"}); err != nil {
		t.Fatal(err)
	}
	if err = s.SetEngineGrant(ctx, "admin", "node", proxy.Grant{UserID: "viewer", CanExport: true}); err != nil {
		t.Fatal(err)
	}
	for _, actor := range []string{"admin", "viewer"} {
		routes, total, err := s.RelayRoutes(ctx, actor, "sing", "one", "", 0, 50)
		if err != nil || total != 2 || len(routes) != 2 || routes[0].ID >= routes[1].ID {
			t.Fatal("unexpected shared landing page", total, err)
		}
		var selected proxy.RelayRoute
		for _, r := range routes {
			detail, err := s.RelayRoute(ctx, actor, r.ID)
			if err != nil || !reflect.DeepEqual(r, detail) || len(r.Affected) != 1 || r.CanManage != (actor == "admin") {
				t.Fatal("route-specific publication or permission lost", actor, err)
			}
			switch r.ID {
			case first.ID:
				selected = r
				if r.Reason != "available" || r.Affected[0] != second.Draft.Name || len(r.Landings) != 2 {
					t.Fatal("first route lost verified revision", r.Reason)
				}
			case second.ID:
				if r.Reason != "awaiting_public" || r.Affected[0] != first.Draft.Name || len(r.Landings) != 1 {
					t.Fatal("second route inherited a verification", r.Reason)
				}
			default:
				t.Fatal("unexpected route")
			}
		}
		page, err := s.ProxyServices(ctx, actor, proxy.ServiceListQuery{Limit: 1, Selected: "sing/two"})
		if err != nil || len(page.Items) != 1 || page.Items[0].ID != "sing/one" || !reflect.DeepEqual(page.Items[0].Relays, routes) ||
			page.Selected == nil || !reflect.DeepEqual(page.Selected.Relays, []proxy.RelayRoute{selected}) {
			t.Fatal("relays differ on page and deep link", actor, err)
		}
	}
	if err = s.SetEngineGrant(ctx, "admin", "node", proxy.Grant{UserID: "viewer"}); err != nil {
		t.Fatal(err)
	}
	if rows, total, err := s.RelayRoutes(ctx, "viewer", "", "", "", 0, 50); err != nil || total != 0 || len(rows) != 0 {
		t.Fatal("viewer retained revoked landing access", total, err)
	}
	page, err := s.ProxyServices(ctx, "viewer", proxy.ServiceListQuery{Limit: 50, Selected: "realm/" + first.ID})
	if err != nil || page.Selected != nil || page.Total != 2 || len(page.Items) != 2 ||
		page.Items[0].ID != "sing/one" || page.Items[1].ID != "sing/two" ||
		page.Counts.All != 2 || page.ManagedRelayCount != 0 || len(page.Items[0].Relays)+len(page.Items[1].Relays) != 0 {
		t.Fatal("revoked relay visible through proxy list", err)
	}
}
