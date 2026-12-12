package storage

import (
	"testing"

	"github.com/vioira/viorka/internal/inventory"
	"github.com/vioira/viorka/internal/proxy"
	"github.com/vioira/viorka/internal/relayprobe"
)

func TestOverviewRelayGrantScope(t *testing.T) {
	ctx := t.Context()
	s, route, _ := relayFixture(t)
	task, err := s.PublishRelay(ctx, "admin", route.ID, reviewRelay(route, "overview-auth-publish"))
	if err != nil {
		t.Fatal(err)
	}
	replyRelay(t, s, task.ID, 1, "running")
	failOverviewRelayProbe(t, s)

	grant := func(node, actor string, manage, export bool) {
		t.Helper()
		if err := s.SetEngineGrant(ctx, "admin", node, proxy.Grant{UserID: actor, CanManage: manage, CanExport: export}); err != nil {
			t.Fatal(err)
		}
	}
	assertScope := func(actor string, count int, cleanupOnly, readProbe bool) {
		t.Helper()
		routes, _, err := relayPageForTest(s, t, actor, "", "", "", 0, 50)
		if err != nil || len(routes) != count {
			t.Fatalf("%s relay list: %+v, %v", actor, routes, err)
		}
		if count != 0 && (routes[0].CleanupOnly != cleanupOnly || (routes[0].PublicState != "") != readProbe) {
			t.Fatalf("%s relay detail does not match access: %+v", actor, routes[0])
		}
		out, err := s.Overview(ctx, actor)
		if err != nil {
			t.Fatal(err)
		}
		want := inventory.OverviewRelaySummary{Total: count}
		if cleanupOnly {
			want.Pending = 1
		}
		if readProbe {
			want.Failed = 1
			want.Note = route.Draft.Name + " 公网探测失败"
		}
		if out.Relays != want {
			t.Fatalf("%s overview relays: got %+v, want %+v", actor, out.Relays, want)
		}
		for _, item := range out.Attention {
			if item.Route == "/proxy/relays" {
				if !readProbe {
					t.Fatalf("%s received probe attention: %+v", actor, item)
				}
				return
			}
		}
		if readProbe {
			t.Fatalf("%s missing authorized probe attention: %+v", actor, out.Attention)
		}
	}

	grant("node", "viewer", false, true)
	assertScope("viewer", 0, false, false)
	grant("node", "viewer", false, false)
	grant("other", "viewer", false, false)
	assertScope("viewer", 0, false, false)
	grant("node", "viewer", false, true)
	assertScope("viewer", 1, false, true)
	grant("node", "viewer", false, false)
	assertScope("viewer", 0, false, false)
	grant("other", "operator", true, false)
	assertScope("operator", 1, true, false)
}

func TestOverviewRelayCurrentPublicProbe(t *testing.T) {
	ctx := t.Context()
	s, route, _ := relayFixture(t)
	assertSummary := func(want inventory.OverviewRelaySummary) inventory.Overview {
		t.Helper()
		out, err := s.Overview(ctx, "admin")
		if err != nil || out.Relays != want {
			t.Fatalf("relays: %+v, want %+v, err=%v", out.Relays, want, err)
		}
		return out
	}
	assertSummary(inventory.OverviewRelaySummary{Total: 1, Pending: 1})
	task, err := s.PublishRelay(ctx, "admin", route.ID, reviewRelay(route, "overview-state-publish"))
	if err != nil {
		t.Fatal(err)
	}
	replyRelay(t, s, task.ID, 1, "running")
	assertSummary(inventory.OverviewRelaySummary{Total: 1, Pending: 1})
	failOverviewRelayProbe(t, s)
	route, err = s.RelayRoute(ctx, "admin", route.ID)
	if err != nil || route.Reason != "public_failed" || route.PublicProbe == nil {
		t.Fatalf("route after failed probe: %+v, %v", route, err)
	}
	out := assertSummary(inventory.OverviewRelaySummary{Total: 1, Failed: 1, Note: route.Draft.Name + " 公网探测失败"})
	found := false
	for _, item := range out.Attention {
		if item.Route == "/proxy/relays" && item.Tone == "danger" && item.OccurredAt == route.PublicProbe.At {
			found = true
		}
	}
	if !found {
		t.Fatalf("missing failed probe attention: %+v", out.Attention)
	}
	if _, err = s.RetestRelayPublic(ctx, "admin", route.ID, proxy.RelayRetest{Revision: route.TargetRevision, CheckID: route.PublicProbe.ID}); err != nil {
		t.Fatal(err)
	}
	assertSummary(inventory.OverviewRelaySummary{Total: 1, Pending: 1})
	passPublicProbe(t, s, route)
	assertSummary(inventory.OverviewRelaySummary{Total: 1, Passed: 1})

	// Restoring a snapshot retains earlier results and queues the same revision in a new epoch.
	epoch := now()
	if _, err = s.db.ExecContext(ctx, `INSERT INTO relay_public_probes(route_id,revision,epoch,host,port,requested_by,check_id,state,due_at)
 SELECT route_id,revision,?,host,port,requested_by,?,'queued',? FROM relay_public_probes WHERE route_id=? AND revision=? AND state='passed'`, epoch, "overview-restored-check", epoch, route.ID, route.TargetRevision); err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.ExecContext(ctx, `UPDATE relay_routes SET confirmed_revision=0,verify_after=? WHERE id=?`, epoch, route.ID); err != nil {
		t.Fatal(err)
	}
	assertSummary(inventory.OverviewRelaySummary{Total: 1, Pending: 1})
	if _, err = s.WithdrawRelay(ctx, "admin", route.ID, proxy.RelayAction{Version: route.Draft.Version, RequestKey: "overview-stop"}); err != nil {
		t.Fatal(err)
	}
	assertSummary(inventory.OverviewRelaySummary{Total: 1, Stopped: 1})
}

func failOverviewRelayProbe(t *testing.T, s *Store) {
	t.Helper()
	job, err := s.claimPublicProbe(t.Context())
	if err != nil || job == nil {
		t.Fatalf("claim probe: %+v, %v", job, err)
	}
	if err = s.finishPublicProbe(t.Context(), *job, relayprobe.Result{State: "failed", Source: "panel", Detail: "refused"}); err != nil {
		t.Fatal(err)
	}
}
