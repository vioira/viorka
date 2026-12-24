package storage

import (
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/vioira/viorka/internal/auth"
	"github.com/vioira/viorka/internal/proxy"
	"github.com/vioira/viorka/internal/realtime"
	"github.com/vioira/viorka/internal/subscription"
	v1 "github.com/vioira/viorka/protocol/v1"
)

func TestPersonalSharedServiceDistribution(t *testing.T) {
	ctx := t.Context()
	s := engineFixture(t)
	if _, err := s.db.ExecContext(ctx, `UPDATE nodes SET shared_users_capable=1 WHERE id='node'; UPDATE nodes SET relay_admission_capable=1 WHERE id='other'; UPDATE engines SET node_id='other' WHERE id='realm'`); err != nil {
		t.Fatal(err)
	}
	svc := sampleService("shared", 8443)
	svc.Name = "🇯🇵甲骨文AMD-VLESS+REALITY+8443"
	svc.SharedUsers = true
	draft := saveEngine(t, s, "xray", proxy.Draft{Services: []proxy.Service{svc}})
	views, _, err := s.SubscriptionCandidates(ctx, "admin", 0, 20, svc.Name)
	if err != nil || len(views) != 1 || views[0].Status != "pending" || views[0].Reason != "service_unpublished" {
		t.Fatal(views, err)
	}
	edit := subscription.Edit{Port: 7890, RuleIDs: []string{subscription.Mihomo, subscription.SingBox, subscription.Generic}, Services: []subscription.ServiceRef{views[0].ServiceRef}}
	allocation := auth.AllocationInput{RelayQuota: auth.QuotaConfig{ResetDay: 1}, SubscriptionQuota: auth.QuotaConfig{ResetDay: 1}}
	enroll := func(name string) (string, string) {
		t.Helper()
		edit.Name = name
		item, token, err := createTestMember(ctx, s, "admin", name, name, allocation, &edit)
		if err != nil {
			t.Fatal(err)
		}
		v, err := s.MemberPortal(ctx, token)
		if err != nil || v.Subscription == nil || len(v.Subscription.Services) != 1 || v.Subscription.Services[0].Status != "pending" {
			t.Fatal("missing pending service", err)
		}
		return item.ID, token
	}
	alice, aliceLink := enroll("alice")
	_, bobLink := enroll("bob")
	checkUnavailable := func(token string) {
		t.Helper()
		if link, err := s.PortalGrantLink(ctx, token, "xray", svc.ID, "test"); link != "" || !errors.Is(err, subscription.ErrNoServices) {
			t.Fatal("portal exported an unconfirmed grant", err)
		}
		if _, err := s.FetchSubscription(ctx, token, "", subscription.Generic); !errors.Is(err, subscription.ErrNoServices) {
			t.Fatal("unconfirmed credential exposed", err)
		}
	}
	checkUnavailable(aliceLink)
	caps := []string{v1.EngineCapability, v1.EngineUserCapability}
	if d, err := s.ClaimEngineCapabilities(ctx, "node", caps, false); err != nil || d != nil {
		t.Fatal("enrollment tried to publish a draft", err)
	}
	task, err := s.reviewedAction(ctx, "admin", "xray", proxy.Action{Operation: "engine.apply", DraftVersion: draft.Version, IdempotencyKey: "publish-shared", Confirm: true})
	if err != nil {
		t.Fatal(err)
	}
	d, err := s.ClaimEngineCapabilities(ctx, "node", caps, false)
	if err != nil || d == nil || d.TaskID != task.ID {
		t.Fatal("missing publication", err)
	}
	replyEngine(t, s, d, "running")
	checkUnavailable(aliceLink)
	if links, err := s.EngineConnections(ctx, "admin", "xray"); err != nil || len(links) != 0 {
		t.Fatal("shared service offered service-wide credential", err)
	}
	for range 2 {
		d, err := s.ClaimEngineCapabilities(ctx, "node", caps, false)
		if err != nil || d == nil || d.Engine.UserChange == nil || d.Engine.UserChange.Action != "ensure" {
			t.Fatal("missing enrollment", err)
		}
		change := d.Engine.UserChange
		if err = s.Reply(ctx, "node", "task.result", v1.TaskReply{TaskID: d.TaskID, ResourceID: d.ResourceID, Attempt: *d.Attempt, State: "succeeded", Engine: &v1.EngineResult{Name: "xray", Version: d.Engine.Version, Revision: d.Engine.Revision, Status: "running", UserState: &v1.EngineUserState{GrantID: change.GrantID, ServiceID: change.ServiceID, Version: change.Version, Present: true}}}); err != nil {
			t.Fatal(err)
		}
	}
	nodes := func(token string) []subscription.ClientNode {
		t.Helper()
		res, err := s.FetchSubscription(ctx, token, "", subscription.Generic, map[string]string{"user_id": "bob"})
		if err != nil {
			t.Fatal(err)
		}
		raw, err := base64.StdEncoding.DecodeString(string(res.Body))
		if err != nil {
			t.Fatal(err)
		}
		var entries []subscription.ClientNode
		for _, line := range strings.Fields(string(raw)) {
			node, err := subscription.ParseClientLink(line)
			if err != nil {
				t.Fatal(err)
			}
			entries = append(entries, node)
		}
		return entries
	}
	a, b := nodes(aliceLink), nodes(bobLink)
	if len(a) != 1 || len(b) != 1 || a[0].UUID == "" || a[0].UUID == b[0].UUID || a[0].Host != b[0].Host || a[0].Port != b[0].Port {
		t.Fatal("expected distinct logins on the same endpoint")
	}
	for _, recipient := range []struct{ member, token, uuid string }{{"alice", aliceLink, a[0].UUID}, {"bob", bobLink, b[0].UUID}} {
		link, err := s.MemberGrantLink(ctx, "admin", recipient.member, "xray", svc.ID)
		if err != nil {
			t.Fatal(err)
		}
		self, err := s.PortalGrantLink(ctx, recipient.token, "xray", svc.ID, "test")
		if err != nil || self != link {
			t.Fatal("management and portal links differ", err)
		}
		checkConnectionLinkName(t, link, svc.Name)
		node, err := subscription.ParseClientLink(link)
		if err != nil || node.UUID != recipient.uuid || node.Host != a[0].Host || node.Port != a[0].Port {
			t.Fatal("wrong personal connection for shared listener", err)
		}
	}
	if link, err := s.MemberGrantLink(ctx, "bob", "alice", "xray", svc.ID); link != "" || !errors.Is(err, subscription.ErrForbidden) {
		t.Fatal("non-admin could export another member's link", err)
	}
	for _, tombstone := range []bool{false, true} {
		t.Run(fmt.Sprintf("restore ahead of snapshot, preexisting tombstone=%t", tombstone), func(t *testing.T) {
			checkSharedGrantAfterRestore(t, s, alice, a[0].UUID, d.Engine, tombstone)
		})
	}
	t.Run("recovered installation not in the backup", func(t *testing.T) {
		agent := auth.NewAgents(s)
		enrollment, err := agent.CreateEnrollment(ctx, "admin", "new node", "vps")
		if err != nil {
			t.Fatal(err)
		}
		recovered := &v1.EngineRecovery{EngineID: "new-engine", Status: "running", Command: d.Engine}
		node, err := s.Enroll(ctx, auth.Hash(enrollment.Token), "new-key", recovered)
		if err != nil {
			t.Fatal(err)
		}
		if err := s.ConfirmSubscriptionEndpoint(ctx, "admin", "new-engine", svc.ID, "", 0, "recovered.example", 11443, true); err != nil {
			t.Fatal(err)
		}
		items, _, err := s.SubscriptionCandidates(ctx, "admin", 0, 20, "")
		if err != nil {
			t.Fatal(err)
		}
		found := false
		for _, item := range items {
			if item.EngineID == "new-engine" && item.ServiceID == svc.ID {
				found = item.PublicHost == "recovered.example" && item.PublicPort == 11443
			}
		}
		if !found {
			t.Fatal("confirmed recovered endpoint missing from candidates")
		}
		list, err := s.ProxyServices(ctx, "admin", proxy.ServiceListQuery{Search: "recovered.example", Limit: 20})
		if err != nil || len(list.Items) != 1 || list.Items[0].PublishedEndpoint == nil || list.Items[0].PublishedEndpoint.Host != "recovered.example" || list.Items[0].Service.PublicHost != "" {
			t.Fatal("expected confirmed endpoint alongside unchanged recovery draft", err)
		}
		caps := []string{v1.EngineCapability, v1.EngineRecoveryCapability, v1.EngineUserCapability}
		if err = s.Online(ctx, node, v1.Hello{OS: "linux", Arch: "amd64", Capabilities: caps}); err != nil {
			t.Fatal(err)
		}
		task, err := s.ClaimEngineCapabilities(ctx, node, caps, false)
		if err != nil || task == nil || task.ResourceID != "new-engine" || task.Engine.UserList == nil {
			t.Fatal("missing read-only inventory for recovered installation", err)
		}
	})
	t.Run("node-only recovery identities", func(t *testing.T) {
		tx, err := s.db.BeginTx(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback()
		if _, err = tx.ExecContext(ctx, `INSERT INTO subscription_restore_engines(engine_id,restored_at,state) VALUES('xray',?,'matched')`, now()); err != nil {
			t.Fatal(err)
		}
		if err = restartSharedRecoveryScan(ctx, tx, "xray", time.Time{}); err != nil {
			t.Fatal(err)
		}
		if err = tx.Commit(); err != nil {
			t.Fatal(err)
		}
		checkSharedRecoveryInventory(t, s)
		if _, err = s.db.ExecContext(ctx, `DELETE FROM shared_recovery_scans WHERE engine_id='xray'; DELETE FROM subscription_restore_engines WHERE engine_id='xray'`); err != nil {
			t.Fatal(err)
		}
	})
	landing, err := s.RelayLanding(ctx, "admin", "xray", svc.ID)
	if err != nil {
		t.Fatal(err)
	}
	routeName := svc.Name + "→🇨🇳广州联通中转"
	r, err := s.SaveRelay(ctx, "admin", "", proxy.RelayEdit{Name: routeName, EngineID: "realm", LandingEngineID: "xray", LandingServiceID: svc.ID, LandingRevision: landing.LandingRevision, Public: proxy.Endpoint{Host: "relay.example", Port: 30443}, Listen: proxy.Endpoint{Host: "10.0.0.8", Port: 10043}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.ExecContext(ctx, `INSERT INTO port_allocations(id,node_id,public_host,public_port,private_host,private_port,transport,owner,created_at) VALUES('owned','other','93.184.216.34',30443,'10.0.0.8',10043,'tcp','provider',?)`, now()); err != nil {
		t.Fatal(err)
	}
	allocation.RelayRouteIDs = []string{r.ID}
	if _, err = s.UpdateMemberAllocation(ctx, "admin", "alice", auth.MemberEdit{Version: 1, AllocationInput: allocation}); err != nil {
		t.Fatal(err)
	}
	relayTask, err := s.PublishRelay(ctx, "admin", r.ID, reviewRelay(r, "personal"))
	if err != nil {
		t.Fatal(err)
	}
	replyRelay(t, s, relayTask.ID, 1, "running")
	r, err = s.RelayRoute(ctx, "admin", r.ID)
	if err != nil {
		t.Fatal(err)
	}
	passPublicProbe(t, s, r)
	after := nodes(aliceLink)
	if len(after) != 2 || after[0].UUID != a[0].UUID || after[1].UUID != a[0].UUID || after[1].Host != "relay.example" || len(nodes(bobLink)) != 1 {
		t.Fatal("relay used another recipient or distribution path")
	}
	single, err := s.PortalGrantLink(ctx, aliceLink, "realm", r.ID, "portal")
	if err != nil {
		t.Fatal(err)
	}
	checkConnectionLinkName(t, single, routeName)
	parsed, err := subscription.ParseClientLink(single)
	if err != nil || parsed.UUID != a[0].UUID || parsed.Host != after[1].Host || parsed.Port != after[1].Port || parsed.PublicKey != after[1].PublicKey {
		t.Fatal("single relay link differs from the member's subscribed route", err)
	}
	for _, request := range []struct{ token, engine string }{{bobLink, "realm"}, {aliceLink, "xray"}} {
		if link, err := s.PortalGrantLink(ctx, request.token, request.engine, r.ID, "portal"); link != "" || !errors.Is(err, subscription.ErrNotFound) {
			t.Fatal("mismatched route was accessible", err)
		}
	}
	t.Run("Xray REALITY subscriptions", func(t *testing.T) {
		for _, request := range []struct {
			ua, format string
			params     map[string]string
			mihomo     bool
		}{
			{ua: "Clash-Verge/2", mihomo: true},
			{ua: "curl", format: subscription.Mihomo, mihomo: true},
			{ua: "SFA (sing-box 1.14.5; language en_US)"},
			{ua: "curl", format: subscription.SingBox, params: map[string]string{"client_version": "1.14.5"}},
		} {
			out, err := s.FetchSubscription(ctx, aliceLink, request.ua, request.format, request.params)
			if err != nil || strings.Count(string(out.Body), a[0].UUID) != 2 || !strings.Contains(string(out.Body), after[1].Host) || strings.Contains(string(out.Body), b[0].UUID) {
				t.Fatalf("%s did not receive its direct and relay nodes: %v", request.ua, err)
			}
			if request.mihomo {
				checkClashProxyNames(t, out.Body, svc.Name, routeName)
				if strings.Count(string(out.Body), `"support-x25519mlkem768":true`) != 2 {
					t.Fatal("Mihomo template omitted the REALITY handshake option")
				}
			}
		}
		for _, ua := range []string{"sing-box/1.14.4", "sing-box"} {
			if _, err := s.FetchSubscription(ctx, aliceLink, ua, ""); !errors.Is(err, subscription.ErrSingBoxVersion) || !errors.Is(err, subscription.ErrNoServices) {
				t.Fatalf("%s received unsupported nodes: %v", ua, err)
			}
		}
	})
	item, err := s.Subscription(ctx, "admin", alice)
	if err != nil || len(item.Services) != 1 || item.Services[0].SingBoxMinVersion != "1.14.5" || len(item.Services[0].IncompatibleFormats) != 0 {
		t.Fatalf("unexpected compatibility metadata: %v %v", item.Services, err)
	}
	version := item.Services[0].GrantVersion
	if err = s.RotateSharedGrant(ctx, "bob", alice, "xray", svc.ID, version); !errors.Is(err, subscription.ErrForbidden) {
		t.Fatal("member modified another credential", err)
	}
	if err = s.RotateSharedGrant(ctx, "admin", alice, "xray", svc.ID, version); err != nil {
		t.Fatal(err)
	}
	if err = s.RotateSharedGrant(ctx, "admin", alice, "xray", svc.ID, version); !errors.Is(err, subscription.ErrConflict) {
		t.Fatal("stale credential version accepted", err)
	}
	checkUnavailable(aliceLink)
	if got := nodes(bobLink); len(got) != 1 || got[0].UUID != b[0].UUID {
		t.Fatal("rotating Alice affected Bob")
	}
	if _, err = s.db.ExecContext(ctx, `UPDATE shared_user_grants SET restore_pending=1 WHERE user_id='bob'`); err != nil {
		t.Fatal(err)
	}
	checkUnavailable(bobLink)
}

func TestPersonalSharedServiceQuotaStatus(t *testing.T) {
	ctx := t.Context()
	f := publishedSharedDispatch(t)
	s := f.store
	allocation := sharedTestAllocation()
	allocation.SubscriptionQuota.LimitBytes = 1000
	edit := subscription.Edit{Name: "alice", Port: 7890, RuleIDs: []string{subscription.Generic}, Services: []subscription.ServiceRef{f.service}}
	_, token, err := createTestMember(ctx, s, "admin", "alice", "alice", allocation, &edit)
	if err != nil {
		t.Fatal(err)
	}
	checkStatus := func(status, reason string, want error) {
		t.Helper()
		detail, err := s.MemberDetail(ctx, "admin", "alice")
		if err != nil || detail.Subscription == nil || len(detail.Subscription.Services) != 1 {
			t.Fatal("missing workbench service", err)
		}
		if svc := detail.Subscription.Services[0]; svc.Status != status || svc.Reason != reason {
			t.Fatalf("workbench status = %s/%s, want %s/%s", svc.Status, svc.Reason, status, reason)
		}
		list, err := s.Members(ctx, "admin", subscription.MemberListQuery{Limit: 10})
		if err != nil || len(list.Items) != 1 {
			t.Fatal(list, err)
		}
		summary := list.Items[0]
		if summary.ServiceTotal != 1 || (summary.ServiceAvailable == 1) != (status == "available") || (summary.ServicePending == 1) != (status == "pending") {
			t.Fatalf("summary differs from %s: %+v", status, summary)
		}
		member, err := s.MemberPortal(ctx, token)
		if detail.Disabled {
			if !errors.Is(err, subscription.ErrNotFound) {
				t.Fatal("disabled member can still read their service", err)
			}
		} else {
			if err != nil || member.Subscription == nil || len(member.Subscription.Services) != 1 {
				t.Fatal("missing member service", err)
			}
			if svc := member.Subscription.Services[0]; svc.Status != status || svc.Reason != reason {
				t.Fatalf("member status = %s/%s, want %s/%s", svc.Status, svc.Reason, status, reason)
			}
		}
		if _, err = s.FetchSubscription(ctx, token, "", subscription.Generic); !errors.Is(err, want) {
			t.Fatalf("download error = %v, want %v", err, want)
		}
	}
	reply := func(action string) *v1.TaskDispatch {
		t.Helper()
		d := f.claim(t, action)
		if err := s.Reply(ctx, "node", "task.result", sharedSuccess(d)); err != nil {
			t.Fatal(err)
		}
		return d
	}
	record := func(d *v1.TaskDispatch, uplink uint64) {
		t.Helper()
		g := d.Engine.UserChange
		reading := &v1.TelemetryEngineUserTraffic{EngineID: d.ResourceID, ServiceID: g.ServiceID, GrantID: g.GrantID, Version: g.Version, Generation: "11111111111111111111111111111111", Uplink: uplink}
		if err := s.RecordServiceUsage(ctx, "node", []*v1.TelemetryFull{{Sequence: 1, SampledAt: time.Now(), UserTraffic: []*v1.TelemetryEngineUserTraffic{reading}}}, 0); err != nil {
			t.Fatal(err)
		}
	}
	checkStatus("pending", "grant_meter_stale", subscription.ErrNoServices)
	initial := reply("revoke")
	f.claim(t, "") // The gateway already checked and scheduled a later retry.
	record(initial, 0)
	checkStatus("pending", "grant_pending", subscription.ErrNoServices)
	active := f.claim(t, "ensure")
	// A periodic read may race the task result. Only a post-confirmation
	// sample can establish the new version's export baseline.
	record(active, 0)
	if err := s.Reply(ctx, "node", "task.result", sharedSuccess(active)); err != nil {
		t.Fatal(err)
	}
	checkStatus("pending", "grant_meter_stale", subscription.ErrNoServices)
	events := s.Events().Subscribe(func(c realtime.Change) bool {
		return c.Kind == "engines" && c.EngineID == active.ResourceID && c.NodeID == "node"
	})
	defer events.Close()
	checkNotification := func(want bool) {
		t.Helper()
		changes, reset := events.Drain()
		if reset || (len(changes) > 0) != want {
			t.Fatalf("meter notification = %v, reset = %v, want notification %v", changes, reset, want)
		}
		if want && (len(changes) != 1 || !changes[0].QuotaMeterChanged) {
			t.Fatalf("want one quota meter change, got %+v", changes)
		}
	}
	record(active, 0)
	checkNotification(true)
	record(active, 0)
	checkNotification(false)
	checkStatus("available", "", nil)
	if _, err := s.db.ExecContext(ctx, `UPDATE shared_grant_quota_cursors SET sampled_at=? WHERE grant_id=? AND version=?`, at(time.Now().Add(-11*time.Minute)), active.Engine.UserChange.GrantID, active.Engine.UserChange.Version); err != nil {
		t.Fatal(err)
	}
	checkStatus("pending", "grant_meter_stale", subscription.ErrNoServices)
	record(active, 0)
	checkNotification(true)
	record(active, 1000)
	checkNotification(true)
	checkStatus("unavailable", "subscription_exhausted", subscription.ErrForbidden)
	detail, err := s.MemberDetail(ctx, "admin", "alice")
	if err != nil {
		t.Fatal(err)
	}
	if err = s.SetMemberDisabled(ctx, "admin", "alice", detail.Version, true); err != nil {
		t.Fatal(err)
	}
	checkStatus("unavailable", "member_disabled", subscription.ErrForbidden)
}

func checkSharedGrantAfterRestore(t *testing.T, source *Store, subID, oldUUID string, actual *v1.EngineCommand, tombstone bool) {
	t.Helper()
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "restored.db")
	if err := source.Backup(ctx, path); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path+".engine-key", source.engineKey, 0600); err != nil {
		t.Fatal(err)
	}
	withdrawBob := func(s *Store) {
		t.Helper()
		if _, err := s.RemoveMemberGrant(ctx, "admin", "bob", "xray", "shared"); err != nil {
			t.Fatal(err)
		}
	}
	writable, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	if tombstone {
		withdrawBob(writable)
	}
	// A failed or abandoned command reserved a later sequence, while the node
	// still has the previously confirmed base. Recovery must use the base.
	if _, err = writable.db.ExecContext(ctx, `UPDATE engines SET desired_revision=desired_revision+8 WHERE id='xray'`); err != nil {
		t.Fatal(err)
	}
	if err = writable.Close(); err != nil {
		t.Fatal(err)
	}
	if err := PrepareRestoredSnapshot(ctx, path); err != nil {
		t.Fatal(err)
	}
	s, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	caps := []string{v1.EngineCapability, v1.EngineRecoveryCapability, v1.EngineUserCapability}
	if err = s.Online(ctx, "node", v1.Hello{OS: "linux", Arch: "amd64", Capabilities: caps}); err != nil {
		t.Fatal(err)
	}
	_, err = s.EngineAction(ctx, "admin", "xray", proxy.Action{Operation: "engine.inspect", RecoveryCheck: true, IdempotencyKey: "restore-inspect", Confirm: true})
	if err != nil {
		t.Fatal(err)
	}
	claim := func() *v1.TaskDispatch {
		t.Helper()
		d, err := s.ClaimEngineCapabilities(ctx, "node", caps, false)
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	inspect := claim()
	if inspect == nil || inspect.Engine == nil || !inspect.Engine.RecoveryCheck {
		t.Fatal("missing recovery inspection")
	}
	if err = s.Reply(ctx, "node", "task.result", recoveryReply(inspect, actual)); err != nil {
		t.Fatal(err)
	}
	if err = s.ConfirmSubscriptionEndpoint(ctx, "admin", "xray", "shared", "example.net", 443, "example.net", 443, true); err != nil {
		t.Fatal(err)
	}
	item, err := s.Subscription(ctx, "admin", subID)
	if err != nil {
		t.Fatal(err)
	}
	if len(item.Services) != 1 || item.Services[0].Reason != "restore_verification_required" {
		t.Fatal("expected per-grant restore quarantine", item.Services)
	}
	token, err := s.RotateSubscription(ctx, "admin", subID, item.Version, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.FetchSubscription(ctx, token, "", subscription.Generic); !errors.Is(err, subscription.ErrNoServices) {
		t.Fatal("restored grant leaked through renewed link", err)
	}
	if !tombstone {
		withdrawBob(s)
	}
	var bobGrant string
	if err = s.db.QueryRowContext(ctx, `SELECT id FROM shared_user_grants WHERE user_id='bob'`).Scan(&bobGrant); err != nil {
		t.Fatal(err)
	}
	d := claim()
	if d == nil || d.Engine.UserChange == nil || d.Engine.UserChange.GrantID != bobGrant || d.Engine.UserChange.Action != "inspect" || d.Engine.UserChange.Uuid != "" {
		t.Fatal("missing read-only inspection for revoked recipient")
	}
	replyUserState(t, s, d, 70, true)
	d = claim()
	if d == nil || d.Engine.UserChange == nil || d.Engine.UserChange.GrantID != bobGrant || d.Engine.UserChange.Action != "revoke" || d.Engine.UserChange.Uuid != "" || d.Engine.UserChange.Version != 71 {
		t.Fatal("restored tombstone did not withdraw only the known recipient")
	}
	replyUserState(t, s, d, 71, false)
	checkSharedRecoveryInventory(t, s)
	if d := claim(); d != nil {
		t.Fatal("restored credential dispatched before rotation")
	}
	if err = s.RotateSharedGrant(ctx, "admin", subID, "xray", "shared", item.Services[0].GrantVersion); err != nil {
		t.Fatal(err)
	}
	if err = s.RotateSharedGrant(ctx, "admin", subID, "xray", "shared", item.Services[0].GrantVersion+1); err != nil {
		t.Fatal(err)
	}
	d = claim()
	if d == nil || d.Engine.UserChange == nil || d.Engine.UserChange.Action != "inspect" || d.Engine.UserChange.Uuid != "" {
		t.Fatal("restored grant must inspect before mutating")
	}
	observed := d.Engine.UserChange.Version + 40
	replyUserState(t, s, d, observed, true)
	d = claim()
	if d == nil || d.Engine.UserChange == nil {
		t.Fatal("missing post-inspection rotation")
	}
	c := d.Engine.UserChange
	if c.Action != "ensure" || c.Version != observed+1 || c.Uuid == "" || c.Uuid == oldUUID {
		t.Fatal("restored grant reused old credentials or an obsolete version")
	}
	if _, err = s.FetchSubscription(ctx, token, "", subscription.Generic); !errors.Is(err, subscription.ErrNoServices) {
		t.Fatal("pending replacement credential was exported", err)
	}
	replyUserState(t, s, d, c.Version, true)
	result, err := s.FetchSubscription(ctx, token, "", subscription.Generic)
	if err != nil {
		t.Fatal(err)
	}
	body, err := base64.StdEncoding.DecodeString(string(result.Body))
	if err != nil || !strings.Contains(string(body), c.Uuid) || strings.Contains(string(body), oldUUID) {
		t.Fatal("incorrect restored credential distribution", err)
	}
}

func replyUserState(t *testing.T, s *Store, d *v1.TaskDispatch, version uint64, present bool) {
	t.Helper()
	c := d.Engine.UserChange
	if err := s.Reply(t.Context(), "node", "task.result", v1.TaskReply{TaskID: d.TaskID, ResourceID: d.ResourceID, Attempt: *d.Attempt, State: "succeeded", Engine: &v1.EngineResult{Name: "xray", Version: d.Engine.Version, Revision: d.Engine.Revision, Status: "running", UserState: &v1.EngineUserState{GrantID: c.GrantID, ServiceID: c.ServiceID, Version: version, Present: present}}}); err != nil {
		t.Fatal(err)
	}
}

func checkSharedRecoveryInventory(t *testing.T, s *Store) {
	t.Helper()
	ctx := t.Context()
	claim := func() *v1.TaskDispatch {
		t.Helper()
		d, err := s.ClaimEngineCapabilities(ctx, "node", []string{v1.EngineCapability, v1.EngineUserCapability}, false)
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	generation := strings.Repeat("a", 32)
	page := func(d *v1.TaskDispatch, rows []*v1.EngineUserState, next string) v1.TaskReply {
		t.Helper()
		if d == nil || d.Operation != v1.EngineUserListOperation || d.Engine.UserList == nil || d.Engine.UserChange != nil {
			t.Fatal("expected read-only ledger inventory")
		}
		return v1.TaskReply{TaskID: d.TaskID, ResourceID: d.ResourceID, Attempt: *d.Attempt, State: "succeeded", Engine: &v1.EngineResult{Name: "xray", Version: d.Engine.Version, Revision: d.Engine.Revision, Status: "running", UserPage: &v1.EngineUserPage{Generation: generation, Grants: rows, NextAfter: next}}}
	}
	d := claim()
	var known string
	if err := s.db.QueryRowContext(ctx, `SELECT id FROM shared_user_grants WHERE user_id='alice'`).Scan(&known); err != nil {
		t.Fatal(err)
	}
	rows := []*v1.EngineUserState{{GrantID: known, ServiceID: "shared", Version: 13, Present: true}}
	for i := 1; i < 64; i++ {
		rows = append(rows, &v1.EngineUserState{GrantID: fmt.Sprintf("x_%03d", i), ServiceID: "shared", Version: 2})
	}
	one := page(d, rows, "x_063")
	if err := s.Reply(ctx, "other", "task.result", one); !errors.Is(err, auth.ErrNotFound) {
		t.Fatal("other node advanced recovery scan", err)
	}
	if err := s.Reply(ctx, "node", "task.result", one); err != nil {
		t.Fatal(err)
	}
	view, err := s.SubscriptionRecovery(ctx, "admin", "xray")
	if err != nil || view.OrphanScanState != "scanning" || len(view.OrphanUsers) != 0 {
		t.Fatal("partial evidence offered for removal", err)
	}
	d = claim()
	two := page(d, []*v1.EngineUserState{{GrantID: "y_target", ServiceID: "shared", Version: 39, PersistencePending: true}, {GrantID: "z_neighbor", ServiceID: "shared", Version: 47, Present: true}}, "")
	if d.Engine.UserList.After != "x_063" || d.Engine.UserList.Generation != generation {
		t.Fatal("invalid recovery cursor")
	}
	if err = s.Reply(ctx, "node", "task.result", two); err != nil {
		t.Fatal(err)
	}
	if d := claim(); d != nil {
		t.Fatal("discovery mutated an unknown customer")
	}
	view, err = s.SubscriptionRecovery(ctx, "admin", "xray")
	if err != nil || view.OrphanScanState != "ready" || len(view.OrphanUsers) != 2 {
		t.Fatal("ledger did not identify both unknown users", err)
	}
	if err = s.RevokeOrphanUser(ctx, "viewer", "xray", "y_target", 39, true); !errors.Is(err, subscription.ErrForbidden) {
		t.Fatal("viewer approved revoke", err)
	}
	if err = s.RevokeOrphanUser(ctx, "admin", "xray", known, 13, true); !errors.Is(err, subscription.ErrConflict) {
		t.Fatal("known user accepted as orphan", err)
	}
	if err = s.RevokeOrphanUser(ctx, "admin", "xray", "y_target", 38, true); !errors.Is(err, subscription.ErrConflict) {
		t.Fatal("stale orphan version accepted", err)
	}
	if err = s.RevokeOrphanUser(ctx, "admin", "xray", "y_target", 39, true); err != nil {
		t.Fatal(err)
	}
	view, err = s.SubscriptionRecovery(ctx, "admin", "xray")
	if err != nil || len(view.OrphanUsers) != 2 || !view.OrphanUsers[0].Revoking || view.OrphanUsers[1].Revoking {
		t.Fatal("wrong pending identity", err)
	}
	d = claim()
	if d == nil || d.Engine.UserChange == nil || d.Engine.UserChange.Action != "revoke" || d.Engine.UserChange.GrantID != "y_target" || d.Engine.UserChange.Version != 40 || d.Engine.UserChange.Uuid != "" {
		t.Fatal("incorrect orphan revoke")
	}
	replyUserState(t, s, d, 40, false)
	view, err = s.SubscriptionRecovery(ctx, "admin", "xray")
	if err != nil || len(view.OrphanUsers) != 1 || view.OrphanUsers[0].GrantID != "z_neighbor" {
		t.Fatal("revocation affected the other identity", err)
	}

	// An ambiguous mutation result requires new evidence and a new decision.
	if err = s.RevokeOrphanUser(ctx, "admin", "xray", "z_neighbor", 47, true); err != nil {
		t.Fatal(err)
	}
	d = claim()
	if d == nil || d.Engine.UserChange == nil || d.Engine.UserChange.GrantID != "z_neighbor" {
		t.Fatal("wrong second approval")
	}
	failed := v1.TaskReply{TaskID: d.TaskID, ResourceID: d.ResourceID, Attempt: *d.Attempt, State: "failed", ErrorCode: "engine_result_unknown", Engine: &v1.EngineResult{Name: "xray", Revision: d.Engine.Revision, Status: "unknown", ErrorCode: "engine_result_unknown"}}
	if err = s.Reply(ctx, "node", "task.result", failed); err != nil {
		t.Fatal(err)
	}
	if err = s.RevokeOrphanUser(ctx, "admin", "xray", "z_neighbor", 47, true); !errors.Is(err, subscription.ErrConflict) {
		t.Fatal("stale approval retained after ambiguous result", err)
	}
	if _, err = s.db.ExecContext(ctx, `UPDATE shared_recovery_scans SET next_check='' WHERE engine_id='xray'`); err != nil {
		t.Fatal(err)
	}
	d = claim()
	again := page(d, []*v1.EngineUserState{{GrantID: "z_neighbor", ServiceID: "shared", Version: 65, Present: true}}, "")
	if d.Engine.UserList.After != "" || d.Engine.UserList.Generation != "" {
		t.Fatal("failed approval resumed an old scan")
	}
	if err = s.Reply(ctx, "node", "task.result", again); err != nil {
		t.Fatal(err)
	}
	view, err = s.SubscriptionRecovery(ctx, "admin", "xray")
	if err != nil || len(view.OrphanUsers) != 1 || view.OrphanUsers[0].Revoking || view.OrphanUsers[0].Version != 65 || claim() != nil {
		t.Fatal("dispatched an obsolete approval", err)
	}
}
