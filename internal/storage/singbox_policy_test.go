package storage

import (
	"encoding/base64"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/vioira/viorka/internal/proxy"
	"github.com/vioira/viorka/internal/subscription"
	v1 "github.com/vioira/viorka/protocol/v1"
)

func TestSingboxPublicationAndPersonalCredentialGate(t *testing.T) {
	s := engineFixture(t)
	ctx := t.Context()
	caps := []string{v1.EngineCapability, v1.EngineSingboxUserCapability, v1.ShadowsocksInboundCapability}
	if err := s.Online(ctx, "node", v1.Hello{OS: "linux", Arch: "amd64", Capabilities: caps}); err != nil {
		t.Fatal(err)
	}
	svc := proxy.Service{ID: "shared-aes", Name: "Shared AES", Protocol: "shadowsocks", Method: "2022-blake3-aes-128-gcm", SharedUsers: true,
		Enabled: true, ListenHost: "127.0.0.1", ListenPort: 8443, PublicHost: "example.org", PublicPort: 8443}
	draft := proxy.Draft{Services: []proxy.Service{svc}}
	if _, err := s.SaveEngineDraft(ctx, "admin", "sing", draft); !errors.Is(err, proxy.ErrUnavailable) {
		t.Fatalf("shared draft accepted without opt-in: %v", err)
	}
	if err := s.SetEngineGrant(ctx, "admin", "node", proxy.Grant{UserID: "operator", CanManage: true}); err != nil {
		t.Fatal(err)
	}
	on := true
	enable := proxy.Action{Operation: "engine.apply", IdempotencyKey: "enable-meter", Confirm: true, SingboxMetering: &on}
	if _, err := s.reviewedAction(ctx, "operator", "sing", enable); !errors.Is(err, proxy.ErrForbidden) {
		t.Fatalf("operator changed the instance opt-in: %v", err)
	}
	apply := func(action proxy.Action) *v1.TaskDispatch {
		t.Helper()
		task, err := s.reviewedAction(ctx, "admin", "sing", action)
		if err != nil {
			t.Fatal(err)
		}
		if d, err := s.ClaimEngineCapabilities(ctx, "node", nil, false); err != nil || d != nil {
			t.Fatalf("metered base escaped the session capability guard: %v", err)
		}
		d, err := s.ClaimEngineCapabilities(ctx, "node", caps, false)
		if err != nil || d == nil || d.TaskID != task.ID {
			t.Fatalf("metered base not dispatched: %v", err)
		}
		replyEngine(t, s, d, "running")
		return d
	}
	if !apply(enable).Engine.SingboxMetering {
		t.Fatal("instance opt-in missing from published command")
	}
	if _, err := s.SaveEngineDraft(ctx, "operator", "sing", draft); !errors.Is(err, proxy.ErrForbidden) {
		t.Fatalf("operator created a shared listener: %v", err)
	}
	draft = saveEngine(t, s, "sing", draft)
	published := apply(proxy.Action{Operation: "engine.apply", DraftVersion: draft.Version, IdempotencyKey: "publish-shared-aes", Confirm: true}).Engine
	if len(published.Services) != 1 || !published.SingboxMetering {
		t.Fatal("metered service publication lost its setting")
	}
	wire := published.Services[0]
	if !wire.SharedUsers || wire.Username != "" || wire.Uuid != "" || !v1.ValidShadowsocksPassword(wire.Method, wire.Password) {
		t.Fatal("shared server credential has an invalid shape")
	}
	edit := subscription.Edit{Name: "Alice", Port: 7890, RuleIDs: []string{subscription.Generic}, Services: []subscription.ServiceRef{{NodeID: "node", EngineID: "sing", ServiceID: svc.ID}}}
	_, token, err := createTestMember(ctx, s, "admin", "alice", "alice", sharedTestAllocation(), &edit)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.FetchSubscription(ctx, token, "", subscription.Generic); !errors.Is(err, subscription.ErrNoServices) {
		t.Fatalf("unconfirmed personal credentials were exported: %v", err)
	}
	dispatch := claimSingboxFixture(t, s, "sync")
	changes := dispatch.Engine.SingboxUsers.Changes
	if len(changes) != 1 || changes[0].Password == wire.Password || !v1.ValidSingboxSharedCredentials(wire, changes[0]) {
		t.Fatal("batch did not use a distinct personal key")
	}
	states := singboxFixtureStates(changes)
	if err := s.Reply(ctx, "node", "task.result", singboxFixtureReply(dispatch, &v1.EngineSingboxBatchResult{State: "applied", Grants: states})); err != nil {
		t.Fatal(err)
	}
	export, err := s.FetchSubscription(ctx, token, "", subscription.Generic)
	if err != nil {
		t.Fatal(err)
	}
	plain, err := base64.StdEncoding.DecodeString(string(export.Body))
	if err != nil {
		t.Fatal(err)
	}
	directLink, err := s.PortalGrantLink(ctx, token, "sing", svc.ID, "test")
	if err != nil || directLink != strings.TrimSpace(string(plain)) {
		t.Fatal("individual shared Shadowsocks link differs from the subscription", err)
	}
	node, err := subscription.ParseClientLink(directLink)
	if err != nil || node.Password != wire.Password+":"+changes[0].Password {
		t.Fatal("confirmed authorized client did not receive the paired key")
	}
	// The previous download warmed the render cache. A meter for a different
	// credential generation must not release the old response or its ETag.
	if _, err := s.db.ExecContext(ctx, `UPDATE singbox_grant_meters SET credential_version=credential_version+1,intent_version=intent_version+1 WHERE grant_id=?`, changes[0].GrantID); err != nil {
		t.Fatal(err)
	}
	if stale, err := s.FetchSubscription(ctx, token, "", subscription.Generic); !errors.Is(err, subscription.ErrNoServices) || len(stale.Body) != 0 || stale.ETag != "" {
		t.Fatal("mismatched meter generation did not block cached export", err)
	}
	if _, err := s.db.ExecContext(ctx, `UPDATE singbox_grant_meters SET credential_version=credential_version-1,intent_version=intent_version-1 WHERE grant_id=?`, changes[0].GrantID); err != nil {
		t.Fatal(err)
	}
	engine, err := s.Engine(ctx, "admin", "sing")
	if err != nil || engine.SingboxMeteringDrained || engine.SharedGrants[svc.ID].Confirmed != 1 {
		t.Fatalf("confirmed authorizations were not visible in engine details: %v", err)
	}
	if _, err := s.db.ExecContext(ctx, `UPDATE singbox_grant_meters SET gap=1 WHERE grant_id=?`, changes[0].GrantID); err != nil {
		t.Fatal(err)
	}
	grants, err := s.ProxyServiceGrants(ctx, "admin", "sing", svc.ID)
	if err != nil || len(grants.Items) != 1 || !grants.Items[0].MeterGap || grants.Items[0].Status != "available" {
		t.Fatalf("a measured authorization lost its gap indicator: %v", err)
	}
	draft.Services[0].Enabled = false
	draft = saveEngine(t, s, "sing", draft)
	off := false
	if _, err := s.reviewedAction(ctx, "admin", "sing", proxy.Action{Operation: "engine.apply", DraftVersion: draft.Version,
		IdempotencyKey: "disable-meter", Confirm: true, SingboxMetering: &off}); !errors.Is(err, proxy.ErrConflict) {
		t.Fatalf("disabled metering while a live grant remains: %v", err)
	}
	if _, err := s.RemoveMemberGrant(ctx, "admin", "alice", "sing", svc.ID); err != nil {
		t.Fatal(err)
	}
	grants, err = s.ProxyServiceGrants(ctx, "admin", "sing", svc.ID)
	if err != nil || len(grants.Items) != 1 || grants.Items[0].Reason != "grant_withdraw_pending" {
		t.Fatalf("unlinked grant was hidden before withdrawal confirmation: %v", err)
	}
}

func TestSingboxSharedServiceRemovalAndUninstall(t *testing.T) {
	s := engineFixture(t)
	ctx := t.Context()
	caps := []string{v1.EngineCapability, v1.EngineSingboxUserCapability}
	if err := s.Online(ctx, "node", v1.Hello{OS: "linux", Arch: "amd64", Capabilities: caps}); err != nil {
		t.Fatal(err)
	}
	execute := func(action proxy.Action, status string) {
		t.Helper()
		task, err := s.reviewedAction(ctx, "admin", "sing", action)
		if err != nil {
			t.Fatalf("%s: %v", action.Operation, err)
		}
		d, err := s.ClaimEngineCapabilities(ctx, "node", caps, false)
		if err != nil || d == nil || d.TaskID != task.ID || d.Operation != action.Operation {
			t.Fatalf("claim %s: %v", action.Operation, err)
		}
		replyEngine(t, s, d, status)
	}
	on := true
	execute(proxy.Action{Operation: "engine.apply", IdempotencyKey: "enable-meter", Confirm: true, SingboxMetering: &on}, "stopped")
	service := sampleService("shared", 8443)
	service.SharedUsers = true
	draft := saveEngine(t, s, "sing", proxy.Draft{Services: []proxy.Service{service}})
	execute(proxy.Action{Operation: "engine.apply", IdempotencyKey: "publish", Confirm: true, DraftVersion: draft.Version}, "running")
	edit := subscription.Edit{Name: "Alice", Port: 7890, RuleIDs: []string{subscription.Generic}, Services: []subscription.ServiceRef{{NodeID: "node", EngineID: "sing", ServiceID: service.ID}}}
	if _, _, err := createTestMember(ctx, s, "admin", "alice", "alice", sharedTestAllocation(), &edit); err != nil {
		t.Fatal(err)
	}
	replyBatch := func(d *v1.TaskDispatch, result *v1.EngineSingboxBatchResult) {
		t.Helper()
		if err := s.Reply(ctx, "node", "task.result", singboxFixtureReply(d, result)); err != nil {
			t.Fatal(err)
		}
	}
	grant := claimSingboxFixture(t, s, "sync")
	states := singboxFixtureStates(grant.Engine.SingboxUsers.Changes)
	replyBatch(grant, &v1.EngineSingboxBatchResult{State: "applied", Grants: states})

	draft.Services[0].PendingDelete = true
	draft = saveEngine(t, s, "sing", draft)
	remove := proxy.Action{Operation: "engine.apply", IdempotencyKey: "remove", Confirm: true, DraftVersion: draft.Version}
	uninstall := proxy.Action{Operation: "engine.uninstall", IdempotencyKey: "uninstall", Confirm: true, DraftVersion: draft.Version}
	blocked := func(want error) {
		t.Helper()
		for _, action := range []proxy.Action{remove, uninstall} {
			if _, err := s.reviewedAction(ctx, "admin", "sing", action); !errors.Is(err, want) {
				t.Fatalf("%s: got %v, want %v", action.Operation, err, want)
			}
		}
		e := engineAt(t, s, "sing")
		if e.SingboxMeteringDrained || e.ActiveTaskState != "" || e.DesiredRevision != e.ObservedRevision || len(e.PublishedDraft.Services) != 1 {
			t.Fatal("rejection changed the published service or queued a task")
		}
	}
	blocked(proxy.ErrSingboxServiceInUse)
	if _, err := s.RemoveMemberGrant(ctx, "admin", "alice", "sing", service.ID); err != nil {
		t.Fatal(err)
	}
	blocked(proxy.ErrSingboxWithdrawalPending)
	revoke := claimSingboxFixture(t, s, "sync")
	blocked(proxy.ErrSingboxSyncPending)
	replyBatch(revoke, &v1.EngineSingboxBatchResult{State: "applied", Grants: singboxFixtureStates(revoke.Engine.SingboxUsers.Changes)})
	blocked(proxy.ErrSingboxWithdrawalPending)
	replyBatch(claimSingboxFixture(t, s, "collect"), &v1.EngineSingboxBatchResult{State: "collected", Counters: []*v1.EngineSingboxCounter{states[0].Meter}})
	blocked(proxy.ErrSingboxWithdrawalPending)
	replyBatch(claimSingboxFixture(t, s, "settle"), &v1.EngineSingboxBatchResult{State: "settled"})
	execute(remove, "stopped")
	empty := engineAt(t, s, "sing")
	if !empty.SingboxMetering || !empty.SingboxMeteringDrained || len(empty.Draft.Services) != 0 || empty.SyncState != "synced" {
		t.Fatal("expected a confirmed empty configuration with metering still enabled")
	}
	uninstall.DraftVersion = empty.Draft.Version
	execute(uninstall, "not_installed")
	if e := engineAt(t, s, "sing"); e.SingboxMetering || e.Status != "not_installed" || e.PublishedDraft != nil {
		t.Fatal("confirmed uninstall retained metering or the published target")
	}
}

func TestStoppedSingboxSharedServiceAcceptsMultipleMembers(t *testing.T) {
	s := engineFixture(t)
	ctx := t.Context()
	caps := []string{v1.EngineCapability, v1.EngineSingboxUserCapability, v1.SOCKS5InboundCapability}
	if err := s.Online(ctx, "node", v1.Hello{OS: "linux", Arch: "amd64", Capabilities: caps}); err != nil {
		t.Fatal(err)
	}
	applyAction := func(action proxy.Action, status string) {
		t.Helper()
		action.Confirm = true
		task, err := s.reviewedAction(ctx, "admin", "sing", action)
		if err != nil {
			t.Fatal(err)
		}
		d, err := s.ClaimEngineCapabilities(ctx, "node", caps, false)
		if err != nil || d == nil || d.TaskID != task.ID {
			t.Fatalf("%s not dispatched: %v", action.Operation, err)
		}
		replyEngine(t, s, d, status)
	}
	on := true
	applyAction(proxy.Action{Operation: "engine.apply", IdempotencyKey: "enable-meter", SingboxMetering: &on}, "running")
	shared := proxy.Service{ID: "shared-socks", Name: "Shared SOCKS", Protocol: "socks5", SharedUsers: true,
		Enabled: true, ListenHost: "127.0.0.1", ListenPort: 1080, PublicHost: "example.org", PublicPort: 1080}
	disabled := shared
	disabled.ID, disabled.Name, disabled.Enabled, disabled.ListenPort, disabled.PublicPort = "disabled", "Disabled SOCKS", false, 1081, 1081
	draft := saveEngine(t, s, "sing", proxy.Draft{Services: []proxy.Service{shared, disabled}})
	applyAction(proxy.Action{Operation: "engine.apply", IdempotencyKey: "publish-shared", DraftVersion: draft.Version}, "running")
	applyAction(proxy.Action{Operation: "engine.stop", IdempotencyKey: "stop-shared"}, "stopped")
	candidates, _, err := s.SubscriptionCandidates(ctx, "admin", 0, 20, "socks")
	if err != nil || len(candidates) != 2 {
		t.Fatal("missing shared candidates", err)
	}
	for _, c := range candidates {
		if c.Selectable == nil || *c.Selectable != (c.ServiceID == shared.ID) || c.ExternalConnectivity != "unverified" || c.RuntimeStatus != "stopped" {
			t.Fatalf("shared candidate selection must not depend on reachability: %+v", c)
		}
	}

	onboard := func(name, serviceID string) (subscription.MemberOnboardResponse, error) {
		return s.OnboardMember(ctx, "admin", subscription.MemberOnboardRequest{
			Username: name,
			Subscription: &subscription.MemberOnboardSubscription{Activate: true, RuleIDs: []string{subscription.Generic},
				Services: []subscription.ServiceRef{{NodeID: "node", EngineID: "sing", ServiceID: serviceID}}},
		})
	}
	// A queued uninstall has already checked the grant ledger. A stopped
	// listener must not acquire new users between that check and execution.
	uninstall := proxy.Action{Operation: "engine.uninstall", IdempotencyKey: "uninstall", DraftVersion: draft.Version, Confirm: true, DeleteServices: true}
	task, err := s.EngineAction(ctx, "admin", "sing", uninstall)
	if err != nil {
		t.Fatal(err)
	}
	candidates, _, err = s.SubscriptionCandidates(ctx, "admin", 0, 20, shared.Name)
	if err != nil || len(candidates) != 1 || candidates[0].Selectable == nil || *candidates[0].Selectable || candidates[0].Reason != "engine_uninstalling" {
		t.Fatalf("uninstalling shared service must explain why it cannot be assigned: %+v, %v", candidates, err)
	}
	if _, err := onboard("alice", shared.ID); !errors.Is(err, subscription.ErrConflict) {
		t.Fatalf("assigned a service while uninstall was queued: %v", err)
	}
	if d, err := s.ClaimEngineCapabilities(ctx, "node", []string{v1.EngineCapability}, false); err != nil || d != nil {
		t.Fatal("uninstall dispatched without metering capability", err)
	}
	d, err := s.ClaimEngineCapabilities(ctx, "node", caps, false)
	if err != nil || d == nil || d.TaskID != task.ID || d.Engine.SingboxMetering {
		t.Fatal("expected a typed uninstall without a metering toggle", err)
	}
	if err := s.Reply(ctx, "node", "task.result", v1.TaskReply{
		TaskID: d.TaskID, Attempt: *d.Attempt, ResourceID: d.ResourceID, State: "failed", ErrorCode: "engine_io_failed",
		Engine: &v1.EngineResult{Name: d.Engine.Name, Version: d.Engine.Version, Revision: d.Engine.Revision, Status: "stopped", ErrorCode: "engine_io_failed"},
	}); err != nil {
		t.Fatal(err)
	}
	if e := engineAt(t, s, "sing"); !e.SingboxMetering || len(e.Draft.Services) != 2 || e.PublishedDraft == nil {
		t.Fatal("failed uninstall discarded service or metering state")
	}
	var grants []string
	for _, name := range []string{"alice", "bob"} {
		member, err := onboard(name, shared.ID)
		if err != nil {
			t.Fatalf("assign stopped shared service to %s: %v", name, err)
		}
		if member.Member.Subscription == nil {
			t.Fatalf("missing subscription for %s", name)
		}
		services := member.Member.Subscription.Services
		if len(services) != 1 || !services[0].SharedUsers || services[0].Status != "pending" || services[0].Reason != "engine_stopped" ||
			services[0].ServiceName != shared.Name || services[0].PublicHost != shared.PublicHost || services[0].PublicPort != shared.PublicPort || services[0].ExternalConnectivity != "unverified" {
			t.Fatalf("expected pending shared service for %s: %+v", name, services)
		}
		var grant, sealed string
		if err = s.db.QueryRowContext(ctx, `SELECT id,credential_encrypted FROM shared_user_grants WHERE user_id=? AND engine_id='sing' AND service_id=? AND linked=1`, member.Member.ID, shared.ID).Scan(&grant, &sealed); err != nil {
			t.Fatal(err)
		}
		credential, err := s.openSingboxGrantCredential(grant, sealed)
		if err != nil || credential.Username == "" || credential.Password == "" {
			t.Fatalf("missing personal credential for %s: %v", name, err)
		}
		grants = append(grants, credential.Username)
	}
	if grants[0] == grants[1] {
		t.Fatal("members got the same login")
	}
	if _, err := onboard("carol", disabled.ID); !errors.Is(err, subscription.ErrConflict) {
		t.Fatalf("disabled shared service accepted a new member: %v", err)
	}
	if err := s.Offline(ctx, "node"); err != nil {
		t.Fatal(err)
	}
	if _, err := onboard("carol", disabled.ID); !errors.Is(err, subscription.ErrConflict) {
		t.Fatalf("disabled shared service accepted a new member while offline: %v", err)
	}
}

func TestSingboxSnapshotAndReenrollmentFencePersonalGrants(t *testing.T) {
	s := singboxDispatchFixture(t)
	ctx := t.Context()
	batch := claimSingboxFixture(t, s, "sync")
	states := singboxFixtureStates(batch.Engine.SingboxUsers.Changes)
	if err := s.Reply(ctx, "node", "task.result", singboxFixtureReply(batch, &v1.EngineSingboxBatchResult{State: "applied", Grants: states})); err != nil {
		t.Fatal(err)
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `INSERT INTO subscription_restore_engines(engine_id,restored_at,state,reason,requested_by) VALUES('sing',?,'mismatch','reenrollment','admin')`, now()); err != nil {
		t.Fatal(err)
	}
	target, err := s.readTarget(ctx, tx, "sing")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.confirmReenrolledEngine(ctx, tx, "sing", &v1.EngineRecovery{EngineID: "sing", Command: &target.Command, Status: "running"}); err != nil {
		t.Fatal(err)
	}
	var state string
	if err := tx.QueryRowContext(ctx, `SELECT state FROM subscription_restore_engines WHERE engine_id='sing'`).Scan(&state); err != nil || state != "mismatch" {
		t.Fatalf("base observation reopened the recovered enrollment: %q %v", state, err)
	}
	if err := tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	snapshot := filepath.Join(t.TempDir(), "shared-meter.db")
	if err := s.Backup(ctx, snapshot); err != nil {
		t.Fatal(err)
	}
	if err := ValidateSnapshot(ctx, snapshot); err != nil {
		t.Fatal(err)
	}
	if err := PrepareRestoredSnapshot(ctx, snapshot); err != nil {
		t.Fatal(err)
	}
	db, err := snapshotDB(snapshot, true)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var held, active int
	err = db.QueryRowContext(ctx, `SELECT (SELECT count(*) FROM shared_user_grants WHERE engine_id='sing' AND restore_pending=1 AND observed_present=0),
		(SELECT count(*) FROM singbox_grant_meters WHERE engine_id='sing' AND active=1)`).Scan(&held, &active)
	if err != nil || held != len(states) || active != 0 {
		t.Fatalf("restored credentials were not fenced: quarantined=%d active=%d %v", held, active, err)
	}
}
