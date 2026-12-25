package storage

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/vioira/viorka/internal/auth"
	"github.com/vioira/viorka/internal/subscription"
	v1 "github.com/vioira/viorka/protocol/v1"
)

func claimQuota(t *testing.T, s *Store) *v1.TaskDispatch {
	t.Helper()
	d, err := s.ClaimEngineCapabilities(t.Context(), "node", []string{v1.EngineCapability, v1.EngineSingboxAdmissionCapability, v1.EngineSingboxUserCapability}, false)
	if err != nil {
		t.Fatal(err)
	}
	if d == nil || d.Operation != v1.EngineSingboxAdmissionOperation || !d.Engine.SingboxAdmission.Valid() || len(d.Engine.Services) != 0 {
		t.Fatalf("wanted a quota task, got %v", d)
	}
	return d
}

func admissionResult(d *v1.TaskDispatch, state string, meters ...*v1.EngineSingboxAdmissionMeter) v1.TaskReply {
	p := d.Engine.SingboxAdmission
	return v1.TaskReply{TaskID: d.TaskID, ResourceID: d.ResourceID, Attempt: *d.Attempt, State: "succeeded", Engine: &v1.EngineResult{Name: "sing-box", Version: d.Engine.Version, Revision: d.Engine.Revision, Status: d.Engine.RunIntent,
		SingboxAdmission: &v1.EngineSingboxAdmissionResult{Sequence: p.Sequence, PolicySHA256: p.Digest(), SampledAt: time.Now().UTC(), State: state, Meters: meters}}}
}

func TestSingboxAdmissionAccounting(t *testing.T) {
	ctx := t.Context()
	s, edit := publishedSubscriptionFixture(t)
	if _, err := s.db.Exec("UPDATE nodes SET singbox_admission_capable=1 WHERE id='node'"); err != nil {
		t.Fatal(err)
	}
	one, two := edit.Services[0], edit.Services[0]
	two.ServiceID = "two"
	initial := engineAt(t, s, "sing")
	reader := &testMeter{status: v1.ServiceMeterReady, total: 5000}
	s.ConfigureServiceMeters(reader)
	created, err := s.OnboardMember(ctx, "admin", meterOnboard(one, two))
	if err != nil {
		t.Fatal(err)
	}
	token := strings.TrimPrefix(created.URL, "/api/v1/subscription-links/")
	recordDedicatedSample(t, s, one, 5200)
	d := claimQuota(t, s)
	if p := d.Engine.SingboxAdmission; p.Sequence != 1 || p.Inspect || len(p.Blocks) != 2 || p.Blocks[0].Assignment == "" || p.Blocks[1].Reason != "exhausted" {
		t.Fatal("incorrect hold scope")
	}
	r := admissionResult(d, "applied", &v1.EngineSingboxAdmissionMeter{ServiceID: one.ServiceID, Up: 5240, Epoch: meterEpoch}, &v1.EngineSingboxAdmissionMeter{ServiceID: two.ServiceID, Up: 5010, Epoch: meterEpoch})
	ack := r
	ack.Engine = nil
	ack.State = "accepted"
	if err := s.Reply(ctx, "node", "task.ack", ack); err != nil {
		t.Fatal(err)
	}
	if !engineAt(t, s, "sing").QuotaSyncPending {
		t.Fatal("ack accepted as applied")
	}
	if _, err = s.FetchSubscription(ctx, token, "clash-verge", ""); !errors.Is(err, subscription.ErrForbidden) {
		t.Fatalf("exported during hold %v", err)
	}
	r.Engine.SingboxAdmission.Sequence++
	if err := s.Reply(ctx, "node", "task.result", r); err == nil {
		t.Fatal("accepted forged sequence")
	}
	r.Engine.SingboxAdmission.Sequence--
	if err := s.Reply(ctx, "node", "task.result", r); err != nil {
		t.Fatal(err)
	}
	if err := s.Reply(ctx, "node", "task.result", r); err != nil {
		t.Fatal(err)
	}
	recordDedicatedSample(t, s, one, 6000)
	detail, err := s.MemberDetail(ctx, "admin", created.Member.ID)
	if err != nil || detail.SubscriptionQuota.UsedBytes != 250 {
		t.Fatalf("bad pause boundary %d %v", detail.SubscriptionQuota.UsedBytes, err)
	}
	if e := engineAt(t, s, "sing"); !e.QuotaPaused || e.QuotaSyncPending || e.Status != "running" || e.DesiredRevision != initial.DesiredRevision {
		t.Fatal("pause changed the engine")
	}
	reader.total = 6000
	_, err = s.UpdateMemberAllocation(ctx, "admin", created.Member.ID, auth.MemberEdit{Version: detail.Version, AllocationInput: auth.AllocationInput{RelayQuota: auth.QuotaConfig{ResetDay: 1}, SubscriptionQuota: auth.QuotaConfig{LimitBytes: 1024, ResetDay: 1}}})
	if err != nil {
		t.Fatal(err)
	}
	d = claimQuota(t, s)
	if p := d.Engine.SingboxAdmission; p.Sequence != 2 || p.Inspect || len(p.Blocks) != 0 {
		t.Fatal("expected empty release snapshot")
	}
	if _, err = s.FetchSubscription(ctx, token, "clash-verge", ""); err == nil {
		t.Fatal("unconfirmed release leaked subscription")
	}
	if err = s.Reply(ctx, "node", "task.result", admissionResult(d, "applied")); !errors.Is(err, auth.ErrInvalid) {
		t.Fatalf("accepted a release without confirmed baselines: %v", err)
	}
	if err = s.Reply(ctx, "node", "task.result", admissionResult(d, "applied", &v1.EngineSingboxAdmissionMeter{ServiceID: one.ServiceID, Up: 6100, Epoch: meterEpoch}, &v1.EngineSingboxAdmissionMeter{ServiceID: two.ServiceID, Up: 6000, Epoch: meterEpoch})); err != nil {
		t.Fatal(err)
	}
	recordDedicatedSample(t, s, one, 6111)
	detail, err = s.MemberDetail(ctx, "admin", created.Member.ID)
	if err != nil || detail.SubscriptionQuota.UsedBytes != 261 {
		t.Fatalf("bad release boundary %d %v", detail.SubscriptionQuota.UsedBytes, err)
	}
	assertTrafficBytes(t, s, created.Member.ID, "subscription", trafficBytes{undirected: 261}, 0)
	if _, err = s.FetchSubscription(ctx, token, "clash-verge", ""); err != nil {
		t.Fatal(err)
	}
	if e := engineAt(t, s, "sing"); e.QuotaPaused || e.QuotaSyncPending || e.Status != "running" || e.DesiredRevision != initial.DesiredRevision {
		t.Fatal("release changed the engine")
	}
}

func liveQuotaSQL(t *testing.T, s *Store, query string, args ...any) {
	t.Helper()
	if _, err := s.db.ExecContext(t.Context(), query, args...); err != nil {
		t.Fatal(err)
	}
}

func TestSingboxAdmissionSharedLifecycle(t *testing.T) {
	ctx := t.Context()
	s := singboxDispatchFixture(t)
	liveQuotaSQL(t, s, `UPDATE nodes SET singbox_admission_capable=1 WHERE id='node'`)
	start := claimSingboxFixture(t, s, "sync")
	if err := s.Reply(ctx, "node", "task.result", singboxFixtureReply(start, &v1.EngineSingboxBatchResult{State: "applied", Grants: singboxFixtureStates(start.Engine.SingboxUsers.Changes)})); err != nil {
		t.Fatal(err)
	}
	sample := func(up, down uint64) {
		t.Helper()
		version, base := uint64(1), start.Engine.Revision
		value := &v1.TelemetryEngineUserTraffic{EngineID: "sing", ServiceID: "shared", GrantID: "alice", Version: 1, CredentialVersion: &version, EngineRevision: &base, Generation: singboxTestEpoch, Uplink: up, Downlink: down}
		if err := s.RecordServiceUsage(ctx, "node", []*v1.TelemetryFull{{Sequence: 1, SampledAt: time.Now(), UserTraffic: []*v1.TelemetryEngineUserTraffic{value}}}, 0); err != nil {
			t.Fatal(err)
		}
	}
	used := func(want int64) {
		t.Helper()
		var got int64
		if err := s.db.QueryRowContext(ctx, `SELECT used_bytes FROM user_quotas WHERE user_id='viewer' AND kind='subscription'`).Scan(&got); err != nil || got != want {
			t.Fatalf("usage=%d expected %d: %v", got, want, err)
		}
	}
	meter := func(up, down uint64) *v1.EngineSingboxAdmissionMeter {
		return &v1.EngineSingboxAdmissionMeter{GrantID: "alice", Up: up, Down: down, Epoch: singboxTestEpoch}
	}
	sample(6300, 3700)
	used(10000)
	d := claimQuota(t, s)
	p := d.Engine.SingboxAdmission
	if len(p.Blocks) != 1 || p.Blocks[0].GrantID != "alice" || *p.Blocks[0].Version != 1 || *p.Blocks[0].CredentialVersion != 1 {
		t.Fatal("shared hold must target only Alice")
	}
	// This telemetry arrived before the mutation reply. Only the receipt
	// identifies the true boundary, including the last 18 forwarded bytes.
	r := admissionResult(d, "applied", meter(6312, 3706))
	sample(6500, 4000)
	used(10000)
	liveQuotaSQL(t, s, `UPDATE tasks SET lease_until=? WHERE id=?`, at(time.Now().Add(-time.Second)), d.TaskID)
	inspect := claimQuota(t, s)
	if next := inspect.Engine.SingboxAdmission; !next.Inspect || next.Digest() != p.Digest() {
		t.Fatal("lost result was replayed without inspection")
	}
	if err := s.Reply(ctx, "node", "task.result", r); !errors.Is(err, auth.ErrConflict) {
		t.Fatalf("late result accepted %v", err)
	}
	r.TaskID, r.Attempt = inspect.TaskID, *inspect.Attempt
	if err := s.Reply(ctx, "node", "task.result", r); err != nil {
		t.Fatal(err)
	}
	used(10018)
	sample(6800, 4100)
	used(10018)
	liveQuotaSQL(t, s, `UPDATE shared_user_grants SET next_check='' WHERE id='alice'`)
	claimSingboxFixture(t, s, "")
	if e := engineAt(t, s, "sing"); e.QuotaSharedPaused != 1 || e.QuotaAdmissionState != "blocked" || e.QuotaPaused {
		t.Fatal("incorrect shared hold summary")
	}
	liveQuotaSQL(t, s, `UPDATE user_quotas SET limit_bytes=20000 WHERE user_id='viewer' AND kind='subscription'`)
	release := claimQuota(t, s)
	if len(release.Engine.SingboxAdmission.Blocks) != 0 {
		t.Fatal("unexpected new holds")
	}
	if err := s.Reply(ctx, "node", "task.result", admissionResult(release, "applied")); !errors.Is(err, auth.ErrInvalid) {
		t.Fatalf("released without baseline %v", err)
	}
	resumed := admissionResult(release, "applied", meter(6850, 4200))
	sample(6860, 4205)
	if err := s.Reply(ctx, "node", "task.result", resumed); err != nil {
		t.Fatal(err)
	}
	sample(6861, 4210)
	used(10039)
	var total int
	if err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM shared_user_grants WHERE version=1 AND credential_version=1 AND observed_present=1 AND desired_present=1`).Scan(&total); err != nil || total != 2 {
		t.Fatalf("quota changed enrollment %d %v", total, err)
	}
	// Permanent unlink still revokes the credential, even while held.
	liveQuotaSQL(t, s, `UPDATE users SET disabled=1 WHERE id='viewer'`)
	d = claimQuota(t, s)
	if len(d.Engine.SingboxAdmission.Blocks) != 1 || d.Engine.SingboxAdmission.Blocks[0].Reason != "member_disabled" {
		t.Fatal("disabled user was not held")
	}
	if err := s.Reply(ctx, "node", "task.result", admissionResult(d, "applied", meter(6861, 4210))); err != nil {
		t.Fatal(err)
	}
	liveQuotaSQL(t, s, `UPDATE shared_user_grants SET version=2,desired_present=0,linked=0 WHERE id='alice'`)
	revoke, err := s.ClaimEngineCapabilities(ctx, "node", []string{v1.EngineCapability, v1.EngineSingboxUserCapability, v1.EngineSingboxAdmissionCapability}, false)
	if err != nil || revoke == nil || revoke.Engine.SingboxUsers == nil || len(revoke.Engine.SingboxUsers.Changes) != 1 || revoke.Engine.SingboxUsers.Changes[0].Action != "revoke" {
		t.Fatalf("released before revoke %v", err)
	}
	if err := s.Reply(ctx, "node", "task.result", singboxFixtureReply(revoke, &v1.EngineSingboxBatchResult{State: "applied", Grants: singboxFixtureStates(revoke.Engine.SingboxUsers.Changes)})); err != nil {
		t.Fatal(err)
	}
	clearOld := claimQuota(t, s)
	if len(clearOld.Engine.SingboxAdmission.Blocks) != 0 {
		t.Fatal("retired identity was retained")
	}
	if err := s.Reply(ctx, "node", "task.result", admissionResult(clearOld, "applied")); err != nil {
		t.Fatal(err)
	}
	// The retired tail is settled after the gate has been removed.
	collect := claimSingboxFixture(t, s, "collect")
	tail := &v1.EngineSingboxCounter{ServiceID: "shared", GrantID: "alice", CredentialVersion: 1, Generation: singboxTestEpoch, Uplink: 6900, Downlink: 4300}
	if err := s.Reply(ctx, "node", "task.result", singboxFixtureReply(collect, &v1.EngineSingboxBatchResult{State: "collected", Counters: []*v1.EngineSingboxCounter{tail}})); err != nil {
		t.Fatal(err)
	}
	used(10039)
	assertTrafficBytes(t, s, "viewer", "subscription", trafficBytes{upload: 6323, download: 3716}, 0)
}

func TestSingboxAdmissionFreshness(t *testing.T) {
	ctx := t.Context()
	s, edit := publishedSubscriptionFixture(t)
	liveQuotaSQL(t, s, `UPDATE nodes SET singbox_admission_capable=1 WHERE id='node'`)
	svc := edit.Services[0]
	s.ConfigureServiceMeters(&testMeter{status: v1.ServiceMeterReady, total: 5000})
	created, err := s.OnboardMember(ctx, "admin", meterOnboard(svc))
	if err != nil {
		t.Fatal(err)
	}
	user := created.Member.ID
	day := time.Date(2026, 2, 28, 0, 0, 30, 0, time.UTC)
	liveQuotaSQL(t, s, `UPDATE user_quotas SET used_bytes=limit_bytes,reset_day=31,period_start='2026-01-31' WHERE user_id=? AND kind='subscription'`, user)
	liveQuotaSQL(t, s, `UPDATE service_quota_cursors SET sampled_at=? WHERE user_id=?`, at(day.Add(-time.Minute)), user)
	check := func(clock time.Time, reason string) {
		t.Helper()
		tx, err := s.db.BeginTx(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback()
		p, err := singboxBlocks(ctx, tx, "sing", clock)
		if err != nil {
			t.Fatal(err)
		}
		if reason == "" && len(p) == 0 {
			return
		}
		if len(p) != 1 || p[0].Reason != reason {
			t.Fatalf("expected %q, got %v", reason, p)
		}
	}
	check(day.Add(-time.Minute), "exhausted")
	check(day, "listener_meter_stale")
	liveQuotaSQL(t, s, `UPDATE service_quota_cursors SET sampled_at=? WHERE user_id=?`, at(day), user)
	check(day, "")
	check(day.Add(10*time.Minute), "")
	check(day.Add(10*time.Minute+time.Second), "listener_meter_stale")
	liveQuotaSQL(t, s, `UPDATE user_quotas SET expires_at='2026-02-27' WHERE user_id=? AND kind='subscription'`, user)
	check(day, "expired")
	liveQuotaSQL(t, s, `UPDATE user_quotas SET expires_at='' WHERE user_id=? AND kind='subscription'`, user)
	liveQuotaSQL(t, s, `UPDATE service_quota_cursors SET assigned_at=? WHERE user_id=?`, at(day.Add(-time.Hour)), user)
	check(day, "listener_meter_waiting")
}

func TestSingboxAdmissionLegacyUpgrade(t *testing.T) {
	ctx := t.Context()
	s, edit := publishedSubscriptionFixture(t)
	svc := edit.Services[0]
	s.ConfigureServiceMeters(&testMeter{status: v1.ServiceMeterReady, total: 600})
	created, err := s.OnboardMember(ctx, "admin", meterOnboard(svc))
	if err != nil {
		t.Fatal(err)
	}
	recordDedicatedSample(t, s, svc, 900)
	legacy, err := s.ClaimEngineCapabilities(ctx, "node", []string{v1.EngineCapability}, false)
	if err != nil || legacy == nil || legacy.Operation != "engine.apply" {
		t.Fatalf("legacy protection unavailable %v", err)
	}
	if err := s.Reply(ctx, "node", "task.result", v1.TaskReply{TaskID: legacy.TaskID, ResourceID: legacy.ResourceID, Attempt: *legacy.Attempt, State: "succeeded", Engine: &v1.EngineResult{Name: "sing-box", Version: legacy.Engine.Version, Revision: legacy.Engine.Revision, Status: "running"}}); err != nil {
		t.Fatal(err)
	}
	liveQuotaSQL(t, s, `UPDATE nodes SET singbox_admission_capable=1 WHERE id='node'`)
	liveQuotaSQL(t, s, `UPDATE user_quotas SET limit_bytes=9999 WHERE user_id=? AND kind='subscription'`, created.Member.ID)
	d, err := s.ClaimEngineCapabilities(ctx, "node", []string{v1.EngineCapability, v1.EngineSingboxAdmissionCapability}, false)
	if err != nil || d != nil {
		t.Fatalf("upgrading a legacy masked listener triggered a reload: %v %v", d, err)
	}
	if e := engineAt(t, s, "sing"); e.QuotaAdmissionState != "publication_required" || uint64(e.DesiredRevision) != legacy.Engine.Revision {
		t.Fatalf("missing legacy warning: %s %d", e.QuotaAdmissionState, e.DesiredRevision)
	}
}

func TestSingboxAdmissionFailureRecovery(t *testing.T) {
	ctx := t.Context()
	s, edit := publishedSubscriptionFixture(t)
	svc := edit.Services[0]
	s.ConfigureServiceMeters(&testMeter{status: v1.ServiceMeterReady, total: 600})
	if _, err := s.OnboardMember(ctx, "admin", meterOnboard(svc)); err != nil {
		t.Fatal(err)
	}
	liveQuotaSQL(t, s, `UPDATE nodes SET singbox_admission_capable=1 WHERE id='node'`)
	recordDedicatedSample(t, s, svc, 900)
	d := claimQuota(t, s)
	checks := func() *v1.TaskDispatch {
		t.Helper()
		failed := admissionResult(d, "applied")
		failed.State, failed.ErrorCode = "failed", "engine_admission_unavailable"
		failed.Engine.SingboxAdmission = nil
		failed.Engine.ErrorCode = failed.ErrorCode
		if err := s.Reply(ctx, "node", "task.result", failed); err != nil {
			t.Fatal(err)
		}
		liveQuotaSQL(t, s, `UPDATE singbox_admission SET next_check=''`)
		check := claimQuota(t, s)
		if !check.Engine.SingboxAdmission.Inspect || check.Engine.SingboxAdmission.Sequence != d.Engine.SingboxAdmission.Sequence {
			t.Fatal("failed operation must be inspected")
		}
		return check
	}
	// Restored Panel with an older sequence can inspect, never roll back.
	observed := uint64(57)
	inspection := admissionResult(checks(), "drift")
	inspection.Engine.SingboxAdmission.ObservedSequence = &observed
	if err := s.Reply(ctx, "node", "task.result", inspection); err != nil {
		t.Fatal(err)
	}
	liveQuotaSQL(t, s, `UPDATE singbox_admission SET next_check=''`)
	d = claimQuota(t, s)
	if d.Engine.SingboxAdmission.Sequence != 58 || d.Engine.SingboxAdmission.Inspect {
		t.Fatal("expected a newer policy")
	}
	// Unknown and drift must not enter the compatibility path.
	if err := s.Reply(ctx, "node", "task.result", admissionResult(checks(), "absent")); err != nil {
		t.Fatal(err)
	}
	liveQuotaSQL(t, s, `UPDATE singbox_admission SET next_check=''`)
	d = claimQuota(t, s)
	if err := s.Reply(ctx, "node", "task.result", admissionResult(checks(), "unprotected")); err != nil {
		t.Fatal(err)
	}
	liveQuotaSQL(t, s, `UPDATE singbox_admission SET next_check=''`)
	d = claimQuota(t, s)
	if err := s.Reply(ctx, "node", "task.result", admissionResult(checks(), "unprotected")); err != nil {
		t.Fatal(err)
	}
	if e := engineAt(t, s, "sing"); e.QuotaAdmissionError != "engine_admission_unprotected" || e.QuotaAdmissionState != "error" {
		t.Fatal("unprotected listener was reported as safe")
	}
	emergency, err := s.ClaimEngineCapabilities(ctx, "node", []string{v1.EngineCapability, v1.EngineSingboxAdmissionCapability}, false)
	if err != nil || emergency == nil || emergency.Operation != "engine.apply" {
		t.Fatalf("lost finite quota protection %v %v", emergency, err)
	}
	for _, listener := range emergency.Engine.Services {
		if listener.Enabled == (listener.ID == svc.ServiceID) {
			t.Fatal("emergency scope changed unrelated service")
		}
	}
}

func TestSingboxAdmissionUndeliveredPause(t *testing.T) {
	ctx := t.Context()
	s, edit := publishedSubscriptionFixture(t)
	svc := edit.Services[0]
	s.ConfigureServiceMeters(&testMeter{status: v1.ServiceMeterReady, total: 500})
	created, err := s.OnboardMember(ctx, "admin", meterOnboard(svc))
	if err != nil {
		t.Fatal(err)
	}
	liveQuotaSQL(t, s, "UPDATE nodes SET singbox_admission_capable=1 WHERE id='node'")
	recordDedicatedSample(t, s, svc, 700)
	first := claimQuota(t, s)
	// Simulate a lost dispatch, followed by a top-up while the node was offline.
	liveQuotaSQL(t, s, "UPDATE tasks SET lease_until='' WHERE id=?", first.TaskID)
	liveQuotaSQL(t, s, "UPDATE user_quotas SET limit_bytes=1500 WHERE user_id=? AND kind='subscription'", created.Member.ID)
	query := claimQuota(t, s)
	if !query.Engine.SingboxAdmission.Inspect || query.Engine.SingboxAdmission.Sequence != first.Engine.SingboxAdmission.Sequence {
		t.Fatal("missed readback after lost dispatch")
	}
	if err = s.Reply(ctx, "node", "task.result", admissionResult(query, "absent")); err != nil {
		t.Fatal(err)
	}
	liveQuotaSQL(t, s, "UPDATE singbox_admission SET next_check=''")
	release := claimQuota(t, s)
	if release.Engine.SingboxAdmission.Inspect || len(release.Engine.SingboxAdmission.Blocks) != 0 {
		t.Fatal("expected an empty snapshot")
	}
	if err = s.Reply(ctx, "node", "task.result", admissionResult(release, "applied")); err != nil {
		t.Fatal(err)
	}
	recordDedicatedSample(t, s, svc, 725)
	detail, err := s.MemberDetail(ctx, "admin", created.Member.ID)
	if err != nil || detail.SubscriptionQuota.UsedBytes != 225 {
		t.Fatalf("lost bytes on a never-activated hold %d %v", detail.SubscriptionQuota.UsedBytes, err)
	}
	if e := engineAt(t, s, "sing"); e.QuotaSyncPending || e.QuotaPaused || e.Status != "running" {
		t.Fatal("undelivered pause left a stale hold")
	}
}
