package storage

import (
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/vioira/viorka/internal/auth"
	"github.com/vioira/viorka/internal/proxy"
	"github.com/vioira/viorka/internal/relayprobe"
	"github.com/vioira/viorka/internal/subscription"
)

func TestSubscriptionDirectExportDiagnostics(t *testing.T) {
	ctx := t.Context()
	s, edit := publishedSubscriptionFixture(t)
	edit.Services = append(edit.Services, subscription.ServiceRef{NodeID: "node", EngineID: "sing", ServiceID: "two"})
	sub, token, err := createTestSub(ctx, s, "admin", edit)
	if err != nil {
		t.Fatal(err)
	}
	check := func(status, reason, name, host string, port int) subscription.ServiceView {
		t.Helper()
		detail, err := s.MemberDetail(ctx, "admin", sub.UserID)
		if err != nil || detail.Subscription == nil || len(detail.Subscription.Services) != 2 {
			t.Fatal("member services missing", err)
		}
		v := detail.Subscription.Services[0].ServiceView
		if v.Status != status || v.Reason != reason || v.ServiceName != name || v.PublicHost != host || v.PublicPort != port || v.Protocol != "vless" || v.ExternalConnectivity != "unverified" || v.VerifiedAt != "" {
			t.Fatalf("unexpected direct service metadata %+v", v)
		}
		portal, err := s.MemberPortal(ctx, token)
		if err != nil || portal.Subscription == nil || len(portal.Subscription.Services) != 2 {
			t.Fatal("missing portal services", err)
		}
		got := portal.Subscription.Services[0]
		if got.Name != name || got.PublicHost != host || got.PublicPort != port || got.EntryType != "direct" || got.Status != status || got.Reason != reason || got.ServiceConnectivity != v.ServiceConnectivity {
			t.Fatalf("portal metadata differs %+v", got)
		}
		return v
	}
	candidates, _, err := s.SubscriptionCandidates(ctx, "admin", 0, 20, "one")
	if err != nil || len(candidates) != 1 || candidates[0].Selectable == nil || !*candidates[0].Selectable || candidates[0].ExternalConnectivity != "unverified" {
		t.Fatal("missing candidate export metadata", err)
	}
	stop := actionEngine(t, s, "sing", "stop-direct", "engine.stop", 0)
	replyEngine(t, s, stop, "stopped")
	if v := check("available", "", "one", "example.net", 443); v.RuntimeStatus != "stopped" {
		t.Fatal("stopping the engine changed the export contract or hid the runtime", v)
	}
	start := actionEngine(t, s, "sing", "start-direct", "engine.start", 0)
	replyEngine(t, s, start, "running")
	draft := engineAt(t, s, "sing").Draft
	draft.Services[0].Name = "Tokyo"
	draft.Services[0].Enabled = false
	draft = saveEngine(t, s, "sing", draft)
	change := actionEngine(t, s, "sing", "disable-direct", "engine.apply", draft.Version)
	check("available", "", "one", "example.net", 443)
	link, err := s.MemberGrantLink(ctx, "admin", sub.UserID, "sing", "one")
	if err != nil {
		t.Fatal(err)
	}
	checkConnectionLinkName(t, link, "one")
	replyEngine(t, s, change, "running")
	check("unavailable", "service_disabled", "Tokyo", "example.net", 443)
	draft = engineAt(t, s, "sing").Draft
	draft.Services[0].Name, draft.Services[0].PublicHost = "draft only", "draft.example"
	draft = saveEngine(t, s, "sing", draft)
	check("unavailable", "service_disabled", "Tokyo", "example.net", 443)
	if _, _, err = createTestSub(ctx, s, "admin", edit); !errors.Is(err, subscription.ErrDedicatedServiceAssigned) {
		t.Fatal("disabled service lost its existing owner", err)
	}
	if link, err := s.MemberGrantLink(ctx, "admin", sub.UserID, "sing", "one"); link != "" || !errors.Is(err, subscription.ErrNoServices) {
		t.Fatal("disabled service exported a link", err)
	}
	result, err := s.FetchSubscription(ctx, token, "client", "mihomo")
	if err != nil {
		t.Fatal("disabled service affected other selections", err)
	}
	checkClashProxyNames(t, result.Body, "two")
	draft.Services[0].Name, draft.Services[0].Enabled = "Tokyo", true
	draft.Services[0].PublicHost, draft.Services[0].PublicPort = "", 0
	draft = saveEngine(t, s, "sing", draft)
	change = actionEngine(t, s, "sing", "missing-endpoint", "engine.apply", draft.Version)
	replyEngine(t, s, change, "running")
	check("unavailable", "public_endpoint_required", "Tokyo", "", 0)
}

func TestSubscriptionDirectAccountLimits(t *testing.T) {
	ctx := t.Context()
	s, edit := publishedSubscriptionFixture(t)
	sub, token, err := createTestSub(ctx, s, "admin", edit)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.ExecContext(ctx, `UPDATE user_quotas SET expires_at='2000-01-01' WHERE user_id=? AND kind='subscription'`, sub.UserID); err != nil {
		t.Fatal(err)
	}
	detail, err := s.MemberDetail(ctx, "admin", sub.UserID)
	if err != nil || detail.Subscription.Services[0].Reason != "subscription_expired" {
		t.Fatal("missing subscription quota restriction", err)
	}
	portal, err := s.MemberPortal(ctx, token)
	if err != nil || portal.Subscription.Services[0].Status == "available" || portal.Subscription.Services[0].Reason != "subscription_expired" {
		t.Fatal("expired service presented as exportable", err)
	}
	checkSingleMemberAvailability(t, s, false)
	if _, err := s.FetchSubscription(ctx, token, "client", "mihomo"); !errors.Is(err, subscription.ErrForbidden) {
		t.Fatal("download not blocked", err)
	}
}

func TestSubscriptionDirectIncompletePublication(t *testing.T) {
	ctx := t.Context()
	s, edit := publishedSubscriptionFixture(t)
	edit.Services = append(edit.Services, subscription.ServiceRef{NodeID: "node", EngineID: "sing", ServiceID: "two"})
	_, token, err := createTestSub(ctx, s, "admin", edit)
	if err != nil {
		t.Fatal(err)
	}
	var sealed string
	if err = s.db.QueryRowContext(ctx, `SELECT credential_encrypted FROM engine_operations WHERE engine_id='sing' AND operation='engine.apply' ORDER BY revision DESC LIMIT 1`).Scan(&sealed); err != nil {
		t.Fatal(err)
	}
	plain, err := s.openEngine("sing", sealed)
	if err != nil {
		t.Fatal(err)
	}
	var credentials map[string]engineCredential
	if err = json.Unmarshal(plain, &credentials); err != nil {
		t.Fatal(err)
	}
	broken := credentials["one"]
	broken.UUID = ""
	credentials["one"] = broken
	raw, err := json.Marshal(credentials)
	if err != nil {
		t.Fatal(err)
	}
	incomplete, err := s.sealEngine("sing", raw)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.ExecContext(ctx, `UPDATE engine_operations SET credential_encrypted=? WHERE engine_id='sing' AND credential_encrypted=?`, incomplete, sealed); err != nil {
		t.Fatal(err)
	}
	check := func(reason string, otherAvailable bool) {
		t.Helper()
		portal, err := s.MemberPortal(ctx, token)
		if err != nil || portal.Subscription == nil || len(portal.Subscription.Services) != 2 {
			t.Fatal("missing services", err)
		}
		a, b := portal.Subscription.Services[0], portal.Subscription.Services[1]
		if a.Status != "unavailable" || a.Reason != reason || a.Name != "one" || a.PublicHost != "example.net" || a.PublicPort != 443 || (b.Status == "available") != otherAvailable {
			t.Fatalf("wrong publication state %+v %+v", a, b)
		}
	}
	check("service_credentials_incomplete", true)
	result, err := s.FetchSubscription(ctx, token, "client", "mihomo")
	if err != nil {
		t.Fatal("incomplete service affected independent export", err)
	}
	checkClashProxyNames(t, result.Body, "two")
	if _, err = s.db.ExecContext(ctx, `DELETE FROM engine_targets WHERE engine_id='sing'`); err != nil {
		t.Fatal(err)
	}
	check("engine_target_missing", false)
	if _, err = s.FetchSubscription(ctx, token, "client", "mihomo"); !errors.Is(err, subscription.ErrNoServices) {
		t.Fatal("old snapshot used for export after target loss", err)
	}
}

func TestSubscriptionSharedExportDiagnostics(t *testing.T) {
	ctx := t.Context()
	f := publishedSharedDispatch(t)
	s := f.store
	if _, err := f.enroll(ctx, "alice"); err != nil {
		t.Fatal(err)
	}
	check := func(status, reason string, offline bool) {
		t.Helper()
		detail, err := s.MemberDetail(ctx, "admin", "alice")
		if err != nil || detail.Subscription == nil || len(detail.Subscription.Services) != 1 {
			t.Fatal("missing shared grant", err)
		}
		v := detail.Subscription.Services[0]
		if !v.SharedUsers || v.ServiceName != "shared" || v.PublicHost != "example.net" || v.PublicPort != 443 || v.NodeOffline != offline || v.Status != status || v.Reason != reason || v.ExternalConnectivity != "unverified" {
			t.Fatalf("wrong shared metadata %+v", v)
		}
	}
	check("pending", "grant_pending", false)
	task := f.claim(t, "ensure")
	if err := s.Reply(ctx, "node", "task.result", sharedSuccess(task)); err != nil {
		t.Fatal(err)
	}
	check("available", "", false)
	grant := task.Engine.UserChange.GrantID
	empty, err := s.sealEngine("shared-grant:"+grant, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.ExecContext(ctx, `UPDATE shared_user_grants SET credential_encrypted=? WHERE id=?`, empty, grant); err != nil {
		t.Fatal(err)
	}
	check("unavailable", "grant_credentials_incomplete", false)
	if err = s.Offline(ctx, "node"); err != nil {
		t.Fatal(err)
	}
	check("pending", "node_offline", true)
}

func TestSubscriptionRelayConnectivity(t *testing.T) {
	ctx := t.Context()
	s, r, edit := relayFixture(t)
	task, err := s.PublishRelay(ctx, "admin", r.ID, reviewRelay(r, "public-evidence"))
	if err != nil {
		t.Fatal(err)
	}
	replyRelay(t, s, task.ID, 1, "running")
	r, err = s.RelayRoute(ctx, "admin", r.ID)
	if err != nil {
		t.Fatal(err)
	}
	passPublicProbe(t, s, r)
	edit.Services = []subscription.ServiceRef{{NodeID: "other", EngineID: "realm", ServiceID: r.ID}}
	sub, token, err := createTestSub(ctx, s, "admin", edit)
	if err != nil {
		t.Fatal(err)
	}
	check := func(status, reason, connectivity, detail string, verified bool) {
		t.Helper()
		member, err := s.MemberDetail(ctx, "admin", sub.UserID)
		if err != nil || member.Subscription == nil || len(member.Subscription.Services) != 1 {
			t.Fatal("missing relay", err)
		}
		svc := member.Subscription.Services[0]
		if svc.ServiceName != r.Published.Name || svc.PublicHost != r.Published.Public.Host || svc.PublicPort != r.Published.Public.Port || svc.Status != status || svc.Reason != reason || svc.ExternalConnectivity != connectivity || svc.ProbeDetail != detail || (svc.VerifiedAt != "") != verified {
			t.Fatalf("wrong relay status %+v", svc)
		}
		portal, err := s.MemberPortal(ctx, token)
		if err != nil || portal.Subscription == nil || len(portal.Subscription.Services) != 1 {
			t.Fatal("missing relay in portal", err)
		}
		p := portal.Subscription.Services[0]
		if p.EntryType != "relay" || p.LandingName != svc.LandingName || p.Name != svc.ServiceName || p.PublicHost != svc.PublicHost || p.Status != status || p.Reason != reason || p.ServiceConnectivity != svc.ServiceConnectivity {
			t.Fatalf("portal relay mismatch %+v", p)
		}
	}
	check("available", "", "passed", "", true)
	stop := actionEngine(t, s, "sing", "stop-landing", "engine.stop", 0)
	replyEngine(t, s, stop, "stopped")
	check("unavailable", "landing_engine_stopped", "unverified", "", false)
	start := actionEngine(t, s, "sing", "start-landing", "engine.start", 0)
	replyEngine(t, s, start, "running")
	check("available", "", "passed", "", true)
	if _, err = s.db.ExecContext(ctx, `UPDATE relay_public_probes SET checked_at=?,detail='timeout' WHERE route_id=?`, at(time.Now().Add(-25*time.Hour)), r.ID); err != nil {
		t.Fatal(err)
	}
	check("available", "", "stale", "timeout", true)
	if _, err = s.RetestRelayPublic(ctx, "admin", r.ID, proxy.RelayRetest{Revision: r.TargetRevision, CheckID: r.PublicProbe.ID}); err != nil {
		t.Fatal(err)
	}
	check("pending", "awaiting_public", "pending", "", false)
	j, err := s.claimPublicProbe(ctx)
	if err != nil || j == nil {
		t.Fatal("missing probe", err)
	}
	if err = s.finishPublicProbe(ctx, *j, relayprobe.Result{State: "failed", Detail: "refused", Source: "panel"}); err != nil {
		t.Fatal(err)
	}
	check("unavailable", "public_failed", "failed", "refused", false)
	if _, err = s.db.ExecContext(ctx, `UPDATE relay_public_probes SET detail='sensitive-error-text' WHERE route_id=?`, r.ID); err != nil {
		t.Fatal(err)
	}
	check("unavailable", "public_failed", "failed", "", false)
	draft := engineAt(t, s, "sing").Draft
	draft.Services[0].Enabled = false
	draft = saveEngine(t, s, "sing", draft)
	disable := actionEngine(t, s, "sing", "disable-landing", "engine.apply", draft.Version)
	replyEngine(t, s, disable, "running")
	check("unavailable", "landing_service_disabled", "unverified", "", false)
}

func TestSubscriptionExclusiveRelayWaitsForLanding(t *testing.T) {
	ctx := t.Context()
	s, r, edit := relayFixture(t)
	allocation := auth.AllocationInput{RelayQuota: auth.QuotaConfig{ResetDay: 1}, SubscriptionQuota: auth.QuotaConfig{ResetDay: 1}, RelayRouteIDs: []string{r.ID}}
	edit.Services = nil
	_, token, err := createTestMember(ctx, s, "admin", "alice", "alice", allocation, &edit)
	if err != nil {
		t.Fatal(err)
	}
	task, err := s.PublishRelay(ctx, "admin", r.ID, reviewRelay(r, "pending-public"))
	if err != nil {
		t.Fatal(err)
	}
	replyRelay(t, s, task.ID, 1, "running")
	r, err = s.RelayRoute(ctx, "admin", r.ID)
	if err != nil {
		t.Fatal(err)
	}
	check := func(reason, connectivity string) {
		t.Helper()
		member, err := s.MemberDetail(ctx, "admin", "alice")
		if err != nil || len(member.RelayRoutes) != 1 {
			t.Fatal("missing relay", err)
		}
		relay := member.RelayRoutes[0]
		if relay.Status == "available" || relay.Reason != reason || relay.ExternalConnectivity != connectivity || relay.Name != r.Published.Name || relay.PublicHost != r.Published.Public.Host || relay.PublicPort != r.Published.Public.Port {
			t.Fatalf("exclusive relay: %+v", relay)
		}
		portal, err := s.MemberPortal(ctx, token)
		if err != nil || len(portal.RelayRoutes) != 1 {
			t.Fatal("missing portal relay", err)
		}
		p := portal.RelayRoutes[0]
		if p.Reason != reason || p.ServiceConnectivity != relay.ServiceConnectivity || p.PublicHost != relay.PublicHost || p.ConnectionEngineID != "" {
			t.Fatal("portal relay link or metadata mismatch", p)
		}
	}
	check("awaiting_public", "pending")
	passPublicProbe(t, s, r)
	check("landing_not_assigned", "passed")
}
