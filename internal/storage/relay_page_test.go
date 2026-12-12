package storage

import (
	"fmt"
	"reflect"
	"slices"
	"testing"

	"github.com/vioira/viorka/internal/proxy"
)

// The single-route read independently checks permissions, revisions and
// probes. Compare all exposed fields including redactions.
func checkRelayPageDetail(t *testing.T, s *Store, actor string, expected proxy.RelayRoute) {
	t.Helper()
	ctx := t.Context()
	items, total, err := relayPageForTest(s, t, actor, "", "", "", 0, 50)
	if err != nil || total != 1 || len(items) != 1 || !reflect.DeepEqual(items[0], relayCard(expected, expected.PublishBase != nil)) {
		t.Fatal("relay list and detail differ", actor, expected.Reason, total, err)
	}
	page, err := s.ProxyServices(ctx, actor, proxy.ServiceListQuery{Limit: 50})
	if err != nil {
		t.Fatal(err)
	}
	seen := 0
	for _, service := range page.Items {
		if service.RelaySummary.Total == 0 {
			continue
		}
		if service.RelaySummary.Total != 1 || service.RelaySummary.Role != items[0].Role(service.Engine.ID, service.Service.ID) {
			t.Fatal("service association and detail differ", actor, expected.Reason)
		}
		seen++
	}
	if seen != len(expected.Landings) {
		t.Fatal("hidden or duplicated landing", actor, seen, len(expected.Landings))
	}
}

func TestRelayPageSharedEntry(t *testing.T) {
	parallelSQLiteFixture(t)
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
		routes, total, err := relayPageForTest(s, t, actor, "sing", "one", "", 0, 50)
		if err != nil || total != 2 || len(routes) != 2 || routes[0].ID != second.ID || routes[1].ID != first.ID {
			t.Fatal("unexpected shared landing page", total, err)
		}

		for _, r := range routes {
			detail, err := s.RelayRoute(ctx, actor, r.ID)
			if err != nil || !reflect.DeepEqual(r, relayCard(detail, detail.PublishBase != nil)) || len(detail.Affected) != 1 || r.CanManage != (actor == "admin") {
				t.Fatal("route-specific publication or permission lost", actor, err)
			}
			switch r.ID {
			case first.ID:

				if r.Reason != "available" || detail.Affected[0] != second.Draft.Name || len(detail.Landings) != 2 {
					t.Fatal("first route lost verified revision", r.Reason)
				}
			case second.ID:
				if r.Reason != "awaiting_public" || detail.Affected[0] != first.Draft.Name || len(detail.Landings) != 1 {
					t.Fatal("second route inherited a verification", r.Reason)
				}
			default:
				t.Fatal("unexpected route")
			}
		}
		for _, key := range []string{"sing/one", "sing/two"} {
			available, err := s.RelayRoutes(ctx, actor, proxy.RelayListQuery{Landing: key, Status: "available", Limit: 1})
			if err != nil || available.Counts.All != 2 || available.Counts.Available != 1 || available.Total != map[string]int{"sing/one": 1, "sing/two": 0}[key] {
				t.Fatal("incorrect serving filter", actor, key, err)
			}
		}
		page, err := s.ProxyServices(ctx, actor, proxy.ServiceListQuery{Limit: 1, Selected: "sing/two"})
		if err != nil || len(page.Items) != 1 || page.Items[0].ID != "sing/one" || page.Items[0].RelaySummary != (proxy.ServiceRelaySummary{Total: 2, Available: 1, Pending: 1}) ||
			page.Selected == nil || page.Selected.RelaySummary != (proxy.ServiceRelaySummary{Total: 1, Pending: 1, Role: "draft"}) {
			t.Fatal("relays differ on page and deep link", actor, err)
		}
	}
	if err = s.SetEngineGrant(ctx, "admin", "node", proxy.Grant{UserID: "viewer"}); err != nil {
		t.Fatal(err)
	}
	if rows, total, err := relayPageForTest(s, t, "viewer", "", "", "", 0, 50); err != nil || total != 0 || len(rows) != 0 {
		t.Fatal("viewer retained revoked landing access", total, err)
	}
	page, err := s.ProxyServices(ctx, "viewer", proxy.ServiceListQuery{Limit: 50, Selected: "realm/" + first.ID})
	if err != nil || page.Selected != nil || page.Total != 2 || len(page.Items) != 2 ||
		page.Items[0].ID != "sing/one" || page.Items[1].ID != "sing/two" ||
		page.Counts.All != 2 || page.ManagedRelayCount != 0 || page.Items[0].RelaySummary.Total+page.Items[1].RelaySummary.Total != 0 {
		t.Fatal("revoked relay visible through proxy list", err)
	}
}

func relayPageForTest(s *Store, t *testing.T, actor, engine, service, entry string, offset, limit int) ([]proxy.RelaySummary, int, error) {
	t.Helper()
	page, err := s.RelayRoutes(t.Context(), actor, proxy.RelayListQuery{LandingEngine: engine, Service: service, EntryEngine: entry, Offset: offset, Limit: limit})
	return page.Items, page.Total, err
}

func TestRelaySummaryPaging(t *testing.T) {
	parallelSQLiteFixture(t)
	ctx := t.Context()
	s, r, _ := relayFixture(t)
	edit := r.Draft.RelayEdit
	edit.Version = 0
	var duplicates []string
	for i := 1; i <= 50; i++ {
		if i == proxy.MaxServices {
			if _, err := s.db.Exec(`INSERT INTO nodes(id,name,kind,state,os,arch,engine_capable,created_at) VALUES('north','北方','nat','online','linux','amd64',1,'now');
 INSERT INTO engines(id,node_id,name,version,ownership,status) VALUES('realm-north','north','realm','2.9.6','managed','installed')`); err != nil {
				t.Fatal(err)
			}
			edit.EngineID = "realm-north"
		}
		edit.Name = fmt.Sprintf("%02d-entry", i)
		if i == 48 {
			edit.Name = "安徽"
		}
		if i >= 49 {
			edit.Name = "中转"
			edit.LandingServiceID = "two"
		}
		edit.Public.Port++
		edit.Listen.Port++
		next, err := s.SaveRelay(ctx, "admin", "", edit)
		if err != nil {
			t.Fatal(err)
		}
		if i >= 49 {
			duplicates = append(duplicates, next.ID)
		}
	}
	slices.Sort(duplicates)
	read := func(actor string, q proxy.RelayListQuery) proxy.RelayList {
		t.Helper()
		q.Limit = 50
		page, err := s.RelayRoutes(ctx, actor, q)
		if err != nil {
			t.Fatal(err)
		}
		return page
	}
	first := read("admin", proxy.RelayListQuery{})
	last := read("admin", proxy.RelayListQuery{Offset: 50})
	if first.Total != 51 || last.Total != 51 || first.Counts != (proxy.RelayCounts{All: 51, Pending: 51}) || last.Counts != first.Counts || len(first.Items) != 50 || len(last.Items) != 1 || len(first.Entries) != 2 || len(first.Landings) != 2 ||
		first.Items[47].Draft.Name != "安徽" || first.Items[48].Draft.Name != "香港入口" || first.Items[49].ID != duplicates[0] || last.Items[0].ID != duplicates[1] {
		t.Fatal("global counts, options, collation or page boundary")
	}
	filtered := read("admin", proxy.RelayListQuery{Landing: "sing/two", Search: "中转", EntryNode: "north"})
	if filtered.Total != 2 || filtered.Counts != first.Counts || filtered.Items[1].ID != duplicates[1] {
		t.Fatal("filters must precede pagination")
	}
	for _, node := range []string{"other", "node"} {
		if err := s.SetEngineGrant(ctx, "admin", node, proxy.Grant{UserID: "viewer", CanExport: true}); err != nil {
			t.Fatal(err)
		}
	}
	visible := read("viewer", proxy.RelayListQuery{})
	if visible.Total != 32 || visible.Counts.All != 32 || len(visible.Entries) != 1 || len(visible.Landings) != 1 || visible.Landings[0].Value != "sing/one" {
		t.Fatal("hidden entry affected facets")
	}
	if err := s.SetEngineGrant(ctx, "admin", "node", proxy.Grant{UserID: "viewer"}); err != nil {
		t.Fatal(err)
	}
	visible = read("viewer", proxy.RelayListQuery{})
	if visible.Total != 0 || visible.Counts != (proxy.RelayCounts{}) || len(visible.Entries)+len(visible.Landings) != 0 {
		t.Fatal("revoked options leaked")
	}
}

// Expected order from Intl.Collator("zh-CN") in the production browser.
func TestRelayNameOrder(t *testing.T) {
	names := []string{"香港", "北京", "广州", "东莞", "重庆", "杭州", "长春", "郑州", "A", "a", "北1", "北京2", "北a", "002", "上海", "入口", "出口", "中转", "沈阳", "沈", "重", "藏文", "藏"}
	want := []string{"002", "北1", "北京", "北京2", "北a", "藏", "重庆", "出口", "东莞", "广州", "杭州", "入口", "上海", "沈阳", "沈", "香港", "藏文", "长春", "郑州", "中转", "重", "a", "A"}
	slices.SortFunc(names, relayNameOrder())
	if !slices.Equal(names, want) {
		t.Fatal(names)
	}
}
