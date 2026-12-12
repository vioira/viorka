package storage

import (
	"errors"
	"slices"
	"testing"

	"github.com/vioira/viorka/internal/proxy"
)

func TestLandingRolesAndReviewFence(t *testing.T) {
	parallelSQLiteFixture(t)
	ctx := t.Context()
	s, r, _ := relayFixture(t)
	task, err := s.PublishRelay(ctx, "admin", r.ID, reviewRelay(r, "verified"))
	if err != nil {
		t.Fatal(err)
	}
	replyRelay(t, s, task.ID, 1, "running")
	r, err = s.RelayRoute(ctx, "admin", r.ID)
	if err != nil {
		t.Fatal(err)
	}
	passPublicProbe(t, s, r)
	next := r.Draft.RelayEdit
	next.LandingServiceID = "two"
	if r, err = s.SaveRelay(ctx, "admin", r.ID, next); err != nil {
		t.Fatal(err)
	}
	if r.ServingPath == nil || r.ServingPath.LandingServiceID != "one" || len(r.Landings) != 2 ||
		!slices.Equal(r.Landings[0].Roles, []string{"serving", "target"}) || !slices.Equal(r.Landings[1].Roles, []string{"draft"}) {
		t.Fatal(r.Landings)
	}
	for _, id := range []string{"one", "two", ""} {
		routes, total, err := relayPageForTest(s, t, "admin", "sing", id, "", 0, 1)
		if err != nil || total != 1 || len(routes) != 1 || routes[0].ID != r.ID {
			t.Fatal("landing", id, total, err)
		}
	}
	for i := 0; i < 2; i++ {
		page, err := s.ProxyServices(ctx, "admin", proxy.ServiceListQuery{Access: "relayed", Offset: i, Limit: 1})
		if err != nil || page.Total != 2 || len(page.Items) != 1 || page.Items[0].RelaySummary.Total != 1 || page.Items[0].RelaySummary.Role != []string{"serving", "draft"}[i] {
			t.Fatal("service page", i, page.Total, err)
		}
	}
	page, err := s.ProxyServices(ctx, "admin", proxy.ServiceListQuery{Access: "direct", Limit: 10})
	if err != nil || page.Total != 0 {
		t.Fatal("misclassified landing", err)
	}
	e := engineAt(t, s, "sing")
	for _, tc := range []struct {
		name, reason string
		edit         func(*proxy.Service)
	}{
		{"port", "dial", func(v *proxy.Service) { v.PublicPort++ }},
		{"stop", "disabled", func(v *proxy.Service) { v.Enabled = false }},
		{"delete", "deleted", func(v *proxy.Service) { v.PendingDelete = true; v.Enabled = false }},
		{"sni", "handshake", func(v *proxy.Service) { v.ServerName = "new.example.com" }},
		{"rename", "", func(v *proxy.Service) { v.Name = "new" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			draft := e.Draft
			draft.Services = slices.Clone(draft.Services)
			tc.edit(&draft.Services[0])
			saved := saveEngine(t, s, "sing", draft)
			e.Draft.Version = saved.Version
			review, err := s.RelayImpacts(ctx, "admin", "sing", "", false)
			if err != nil || review.DraftVersion != saved.Version || len(review.Snapshot) != 64 {
				t.Fatal(err)
			}
			if tc.reason == "" {
				if len(review.Items) != 0 {
					t.Fatal("benign change", review.Items)
				}
				return
			}
			if len(review.Items) != 1 || review.Items[0].ID != r.ID || !slices.Equal(review.Items[0].Reasons, []string{tc.reason}) || !slices.Equal(review.Items[0].Roles, []string{"serving", "target"}) {
				t.Fatal(review.Items)
			}
		})
	}
	review, err := s.RelayImpacts(ctx, "admin", "sing", "one", false)
	if err != nil || len(review.Items) != 1 || !slices.Contains(review.Items[0].Reasons, "credentials") {
		t.Fatal(review.Items, err)
	}
	a := proxy.Action{Operation: "engine.apply", Confirm: true, IdempotencyKey: "fence", DraftVersion: review.DraftVersion, RotateServiceID: "one"}
	if _, err = s.EngineAction(ctx, "admin", "sing", a); !errors.Is(err, proxy.ErrConflict) {
		t.Fatal("missing snapshot", err)
	}
	a.ImpactSnapshot = review.Snapshot
	next = r.Draft.RelayEdit
	next.Name = "edited"
	if _, err = s.SaveRelay(ctx, "admin", r.ID, next); err != nil {
		t.Fatal(err)
	}
	if _, err = s.EngineAction(ctx, "admin", "sing", a); !errors.Is(err, proxy.ErrConflict) {
		t.Fatal("relay changed after review", err)
	}
	review, err = s.RelayImpacts(ctx, "admin", "sing", "one", false)
	if err != nil {
		t.Fatal(err)
	}
	a.ImpactSnapshot = review.Snapshot
	updated := saveEngine(t, s, "sing", e.Draft)
	a.DraftVersion = updated.Version
	if _, err = s.EngineAction(ctx, "admin", "sing", a); !errors.Is(err, proxy.ErrConflict) {
		t.Fatal("draft changed after review", err)
	}
	if err = s.SetEngineGrant(ctx, "admin", "node", proxy.Grant{UserID: "operator", CanManage: true, CanExport: true}); err != nil {
		t.Fatal(err)
	}
	hidden, err := s.RelayImpacts(ctx, "operator", "sing", "one", false)
	if err != nil || len(hidden.Items) != 0 {
		t.Fatal("invisible entry leaked", err)
	}
	if _, err = s.RelayImpacts(ctx, "viewer", "sing", "", false); !errors.Is(err, proxy.ErrForbidden) {
		t.Fatal("viewer", err)
	}
}
