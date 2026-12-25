package storage

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/vioira/viorka/internal/auth"
	"github.com/vioira/viorka/internal/monitoring"
	"github.com/vioira/viorka/internal/proxy"
	"github.com/vioira/viorka/internal/subscription"
	v1 "github.com/vioira/viorka/protocol/v1"
)

const meterEpoch = "0123456789abcdef0123456789abcdef"

func recordDedicatedSample(t *testing.T, s *Store, ref subscription.ServiceRef, total uint64) {
	t.Helper()
	rev := engineAt(t, s, ref.EngineID).ObservedRevision
	m := &v1.TelemetryEngineServiceActivity{EngineID: ref.EngineID, ServiceID: ref.ServiceID, Revision: uint64(rev), Bytes: &total, CounterEpoch: meterEpoch}
	if err := s.RecordServiceUsage(t.Context(), ref.NodeID, []*v1.TelemetryFull{{Sequence: 1, SampledAt: time.Now(), ServiceActivity: []*v1.TelemetryEngineServiceActivity{m}}}, 0); err != nil {
		t.Fatal(err)
	}
}

type testMeter struct {
	status string
	total  uint64
	calls  int
	onRead func(context.Context, *monitoring.ServiceMeterReading) error
}

func (m *testMeter) AgentHealth(string) monitoring.AgentHealth {
	return monitoring.AgentHealth{ServiceMeter: m.status}
}
func (m *testMeter) ReadServiceMeters(ctx context.Context, node string, q v1.TelemetryServiceMeterRequest) (monitoring.ServiceMeterReading, error) {
	m.calls++
	r := monitoring.ServiceMeterReading{Result: v1.TelemetryServiceMeterResult{Status: m.status, SampledAt: time.Now().UTC()}, Done: make(chan struct{})}
	if node != "node" || !q.Valid() {
		return r, errors.New("invalid meter target")
	}
	if m.status == v1.ServiceMeterReady {
		for _, target := range q.Targets {
			r.Result.Samples = append(r.Result.Samples, &v1.TelemetryServiceMeterSample{EngineID: target.EngineID, ServiceID: target.ServiceID, Revision: target.Revision, Bytes: m.total, CounterEpoch: meterEpoch})
		}
	}
	if m.onRead != nil {
		err := m.onRead(ctx, &r)
		return r, err
	}
	return r, nil
}

func meterOnboard(refs ...subscription.ServiceRef) subscription.MemberOnboardRequest {
	return subscription.MemberOnboardRequest{Username: "metered", SubscriptionQuota: auth.QuotaConfig{LimitBytes: 200, ResetDay: 1}, Subscription: &subscription.MemberOnboardSubscription{Activate: true, Services: refs, RuleIDs: []string{"mihomo"}}}
}

func TestServiceMeterPreflightAllEdits(t *testing.T) {
	ctx := t.Context()
	s, edit := publishedSubscriptionFixture(t)
	ref := edit.Services[0]
	original := engineAt(t, s, "sing")
	reader := &testMeter{status: v1.ServiceMeterDenied}
	s.ConfigureServiceMeters(reader)
	denied := func(err error) {
		t.Helper()
		if !errors.Is(err, monitoring.ServiceMeterError(v1.ServiceMeterDenied)) {
			t.Fatalf("expected meter permission error, got %v", err)
		}
	}
	req := meterOnboard(ref)
	_, err := s.OnboardMember(ctx, "admin", req)
	denied(err)
	req.Subscription = nil
	created, err := s.OnboardMember(ctx, "admin", req)
	if err != nil {
		t.Fatal(err)
	}
	id := created.Member.ID
	_, err = s.AddMemberGrant(ctx, "admin", id, ref)
	denied(err)
	_, err = s.ActivateMemberSubscription(ctx, "admin", id, subscription.MemberActivateSubscriptionRequest{Services: edit.Services})
	denied(err)
	empty, err := s.ActivateMemberSubscription(ctx, "admin", id, subscription.MemberActivateSubscriptionRequest{})
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.AddMemberGrant(ctx, "admin", id, ref)
	denied(err)
	edit.Version = empty.Member.Subscription.Version
	_, err = s.UpdateMemberSubscription(ctx, "admin", id, edit)
	denied(err)
	detail, err := s.MemberDetail(ctx, "admin", id)
	if err != nil || detail.Subscription.Version != edit.Version || len(detail.Subscription.Services) != 0 {
		t.Fatalf("preview leaked an edit: %v", err)
	}
	alloc := auth.MemberEdit{Version: 1, AllocationInput: auth.AllocationInput{RelayQuota: auth.QuotaConfig{ResetDay: 1}, SubscriptionQuota: auth.QuotaConfig{ResetDay: 1}}}
	if _, err = s.UpdateMemberAllocation(ctx, "admin", id, alloc); err != nil {
		t.Fatal(err)
	}
	if _, err = s.AddMemberGrant(ctx, "admin", id, ref); err != nil {
		t.Fatal(err)
	}
	alloc.Version++
	alloc.SubscriptionQuota.LimitBytes = 200
	_, err = s.UpdateMemberAllocation(ctx, "admin", id, alloc)
	denied(err)
	detail, err = s.MemberDetail(ctx, "admin", id)
	if err != nil || detail.SubscriptionQuota.LimitBytes != 0 || detail.Version != 2 || len(detail.Subscription.Services) != 1 || reader.calls != 6 {
		t.Fatalf("failed preflight changed allocation or unexpected calls: %v %d", err, reader.calls)
	}
	if d, err := s.ClaimEngineCapabilities(ctx, "node", []string{v1.EngineCapability}, false); err != nil || d != nil {
		t.Fatalf("unexpected quota dispatch %v", err)
	}
	current := engineAt(t, s, "sing")
	if current.DesiredRevision != original.DesiredRevision || current.QuotaPaused || current.Status != "running" {
		t.Fatal("failed preflight changed engine")
	}
	recordDedicatedSample(t, s, ref, 1000)
	reader.status, reader.total = v1.ServiceMeterReady, 1021
	result, err := s.UpdateMemberAllocation(ctx, "admin", id, alloc)
	if err != nil || result.SubscriptionQuota.UsedBytes != 21 {
		t.Fatalf("unlimited to finite lost last interval: %+v %v", result.SubscriptionQuota, err)
	}
	assertTrafficBytes(t, s, id, "subscription", trafficBytes{undirected: 21}, 0)
}

func TestServiceMeterAssignmentAndProtection(t *testing.T) {
	ctx := t.Context()
	s, edit := publishedSubscriptionFixture(t)
	one, two := edit.Services[0], edit.Services[0]
	two.ServiceID = "two"
	m := &testMeter{status: v1.ServiceMeterReady, total: 5000}
	m.onRead = func(ctx context.Context, r *monitoring.ServiceMeterReading) error {
		// The single writer is available while the Panel waits for the Agent.
		var count int
		if err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM users WHERE username='metered'`).Scan(&count); err != nil {
			return err
		}
		if count != 0 || len(r.Result.Samples) != 2 {
			return errors.New("preview visible or not batched")
		}
		return nil
	}
	s.ConfigureServiceMeters(m)
	created, err := s.OnboardMember(ctx, "admin", meterOnboard(one, two))
	if err != nil || created.Member.SubscriptionQuota.UsedBytes != 0 || m.calls != 1 {
		t.Fatalf("activation: %v", err)
	}
	assertNoTraffic(t, s, created.Member.ID)
	token := strings.TrimPrefix(created.URL, "/api/v1/subscription-links/")
	if _, err = s.FetchSubscription(ctx, token, "clash-verge", ""); err != nil {
		t.Fatal(err)
	}
	if d, err := s.ClaimEngineCapabilities(ctx, "node", []string{v1.EngineCapability}, false); err != nil || d != nil {
		t.Fatalf("activation caused restart %v", err)
	}
	recordDedicatedSample(t, s, one, 5100)
	detail, err := s.MemberDetail(ctx, "admin", created.Member.ID)
	if err != nil || detail.SubscriptionQuota.UsedBytes != 100 {
		t.Fatal("bad initial offset", err)
	}
	if _, err = s.db.Exec(`UPDATE service_quota_cursors SET sampled_at=? WHERE service_id='one'`, at(time.Now().Add(-11*time.Minute))); err != nil {
		t.Fatal(err)
	}
	mixed, err := s.FetchSubscription(ctx, token, "clash-verge", "")
	if err != nil {
		t.Fatalf("cache included a stale service or excluded a fresh one: %v", err)
	}
	checkClashProxyNames(t, mixed.Body, "two")
	engine := engineAt(t, s, "sing")
	if engine.QuotaPaused || engine.QuotaPauses["one"] != "listener_meter_stale" || !engine.QuotaSyncPending {
		t.Fatal("partial pause not reported")
	}
	recordDedicatedSample(t, s, one, 5200)
	if _, err = s.FetchSubscription(ctx, token, "clash-verge", ""); !errors.Is(err, subscription.ErrForbidden) {
		t.Fatalf("exhausted subscription exported: %v", err)
	}
	d, err := s.ClaimEngineCapabilities(ctx, "node", []string{v1.EngineCapability}, false)
	if err != nil || d == nil || d.Engine.RunIntent != "running" || d.Engine.Services[0].Enabled || d.Engine.Services[1].Enabled {
		t.Fatalf("quota protection absent: %v", err)
	}
	replyEngine(t, s, d, "stopped")
	engine = engineAt(t, s, "sing")
	if !engine.QuotaPaused || engine.QuotaSyncPending || engine.QuotaPauses["two"] != "exhausted" {
		t.Fatalf("pause not reported: %v", engine.QuotaPauses)
	}
	if _, err = s.EngineAction(ctx, "admin", "sing", proxy.Action{Operation: "engine.start", Confirm: true, IdempotencyKey: "masked-start-test"}); !errors.Is(err, proxy.ErrQuotaPaused) {
		t.Fatalf("masked start: %v", err)
	}
}

func TestServiceMeterMissingAndStaleExports(t *testing.T) {
	ctx := t.Context()
	s, edit := publishedSubscriptionFixture(t)
	ref := edit.Services[0]
	_, token, err := createTestMember(ctx, s, "admin", "legacy", "legacy", auth.AllocationInput{SubscriptionQuota: auth.QuotaConfig{LimitBytes: 1000, ResetDay: 1}}, &edit)
	if err != nil {
		t.Fatal(err)
	}
	check := func(reason string, waiting bool) {
		t.Helper()
		detail, err := s.MemberDetail(ctx, "admin", "legacy")
		if err != nil || detail.Subscription.Services[0].Reason != reason {
			t.Fatalf("workbench: %s %v", reason, err)
		}
		portal, err := s.MemberPortal(ctx, token)
		if err != nil || portal.Subscription.Services[0].Reason != reason {
			t.Fatalf("portal: %s %v", reason, err)
		}
		list, err := s.Members(ctx, "admin", subscription.MemberListQuery{Limit: 5, Query: "legacy"})
		if err != nil || len(list.Items) != 1 || list.Items[0].ServiceAvailable != 0 || (list.Items[0].ServicePending == 1) != waiting {
			t.Fatalf("member summary: %+v, %v", list, err)
		}
		if res, err := s.FetchSubscription(ctx, token, "clash-verge", ""); !errors.Is(err, subscription.ErrNoServices) || len(res.Body) > 0 {
			t.Fatalf("download allowed: %v", err)
		}
		if link, err := s.MemberGrantLink(ctx, "admin", "legacy", ref.EngineID, ref.ServiceID); !errors.Is(err, subscription.ErrNoServices) || link != "" {
			t.Fatalf("workbench grant allowed: %v", err)
		}
		if link, err := s.PortalGrantLink(ctx, token, ref.EngineID, ref.ServiceID, "test"); !errors.Is(err, subscription.ErrNoServices) || link != "" {
			t.Fatalf("portal grant allowed: %v", err)
		}
	}
	check("listener_meter_waiting", true)
	s.ConfigureServiceMeters(&testMeter{status: v1.ServiceMeterDenied})
	page, err := s.NodeMeterHealth(ctx, "admin", "node", 20, 0)
	if err != nil || page.AffectedUsers != 1 || page.Items[0].Reason != v1.ServiceMeterDenied {
		t.Fatalf("meter diagnosis: %+v %v", page, err)
	}
	recordDedicatedSample(t, s, ref, 0)
	if _, err = s.FetchSubscription(ctx, token, "clash-verge", ""); err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.ExecContext(ctx, `UPDATE service_quota_cursors SET sampled_at=?`, at(time.Now().Add(-11*time.Minute))); err != nil {
		t.Fatal(err)
	}
	check("listener_meter_stale", false)
	if _, err = s.db.ExecContext(ctx, `UPDATE service_quota_cursors SET sampled_at=?,assigned_at='previous-assignment'`, now()); err != nil {
		t.Fatal(err)
	}
	check("listener_meter_waiting", true)
	if _, err = s.db.ExecContext(ctx, `UPDATE user_quotas SET used_bytes=limit_bytes WHERE user_id='legacy' AND kind='subscription'`); err != nil {
		t.Fatal(err)
	}
	detail, err := s.MemberDetail(ctx, "admin", "legacy")
	if err != nil || detail.Subscription.Services[0].Reason != "subscription_exhausted" {
		t.Fatalf("missing baseline hid exhausted quota: %v", err)
	}
	list, err := s.Members(ctx, "admin", subscription.MemberListQuery{Limit: 5, Query: "legacy"})
	if err != nil || len(list.Items) != 1 || list.Items[0].ServicePending != 0 || list.Items[0].ServiceAttention != 1 {
		t.Fatalf("exhausted subscription counted as pending: %+v %v", list, err)
	}
}

func TestServiceMeterPreflightFences(t *testing.T) {
	for _, tc := range []struct {
		name   string
		want   error
		modify func(*monitoring.ServiceMeterReading)
	}{
		{"past", monitoring.MeterTimeout, func(r *monitoring.ServiceMeterReading) { r.Result.SampledAt = time.Now().Add(-time.Minute) }},
		{"future", monitoring.MeterTimeout, func(r *monitoring.ServiceMeterReading) { r.Result.SampledAt = time.Now().Add(time.Minute) }},
		{"revision", monitoring.MeterChanged, func(r *monitoring.ServiceMeterReading) { r.Result.Samples[0].Revision++ }},
		{"epoch", monitoring.MeterChanged, func(r *monitoring.ServiceMeterReading) { r.Result.Samples[0].CounterEpoch = "" }},
		{"session", monitoring.MeterOffline, func(r *monitoring.ServiceMeterReading) { done := make(chan struct{}); close(done); r.Done = done }},
		{"no-session", monitoring.MeterOffline, func(r *monitoring.ServiceMeterReading) { r.Done = nil }},
		{"waiting", monitoring.ServiceMeterError(v1.ServiceMeterWaiting), func(r *monitoring.ServiceMeterReading) {
			r.Result.Status = v1.ServiceMeterWaiting
			r.Result.Samples = nil
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, edit := publishedSubscriptionFixture(t)
			m := &testMeter{status: v1.ServiceMeterReady, onRead: func(_ context.Context, r *monitoring.ServiceMeterReading) error { tc.modify(r); return nil }}
			s.ConfigureServiceMeters(m)
			if _, err := s.OnboardMember(t.Context(), "admin", meterOnboard(edit.Services...)); !errors.Is(err, tc.want) {
				t.Fatalf("wanted %v, got %v", tc.want, err)
			}
			var count int
			if err := s.db.QueryRow(`SELECT count(*) FROM subscription_service_links`).Scan(&count); err != nil || count != 0 {
				t.Fatal("failed check granted access", err)
			}
		})
	}
}

func TestServiceMeterReassignmentAndConcurrentEdit(t *testing.T) {
	s, edit := publishedSubscriptionFixture(t)
	ref := edit.Services[0]
	ctx := t.Context()
	m := &testMeter{status: v1.ServiceMeterReady, total: 100}
	s.ConfigureServiceMeters(m)
	old, err := s.OnboardMember(ctx, "admin", meterOnboard(ref))
	if err != nil {
		t.Fatal(err)
	}
	recordDedicatedSample(t, s, ref, 125)
	if _, err = s.RemoveMemberGrant(ctx, "admin", old.Member.ID, ref.EngineID, ref.ServiceID); err != nil {
		t.Fatal(err)
	}
	req := meterOnboard(ref)
	req.Username = "second"
	m.total = 300
	m.onRead = func(ctx context.Context, r *monitoring.ServiceMeterReading) error {
		// A full telemetry frame overtakes the requested sample.
		_, err := s.db.ExecContext(ctx, `UPDATE service_quota_cursors SET sampled_at=? WHERE engine_id=? AND service_id=?`, at(r.Result.SampledAt), ref.EngineID, ref.ServiceID)
		return err
	}
	if _, err = s.OnboardMember(ctx, "admin", req); !errors.Is(err, monitoring.MeterChanged) {
		t.Fatalf("superseded sample replaced the previous assignment's cursor: %v", err)
	}
	m.onRead = nil
	next, err := s.OnboardMember(ctx, "admin", req)
	if err != nil {
		t.Fatal(err)
	}
	recordDedicatedSample(t, s, ref, 310)
	for id, want := range map[string]int64{old.Member.ID: 25, next.Member.ID: 10} {
		d, err := s.MemberDetail(ctx, "admin", id)
		if err != nil || d.SubscriptionQuota.UsedBytes != want {
			t.Fatalf("cross-assignment charge: %+v %v", d.SubscriptionQuota, err)
		}
		assertTrafficBytes(t, s, id, "subscription", trafficBytes{undirected: want}, 0)
	}
	ref.ServiceID = "two"
	m.onRead = func(context.Context, *monitoring.ServiceMeterReading) error {
		s.agentSessionGeneration(ref.NodeID).Add(1)
		return nil
	}
	if _, err = s.AddMemberGrant(ctx, "admin", next.Member.ID, ref); !errors.Is(err, monitoring.MeterOffline) {
		t.Fatalf("superseded session accepted: %v", err)
	}
	// The Agent's answer is valid for the original revision only.
	m.onRead = func(ctx context.Context, _ *monitoring.ServiceMeterReading) error {
		_, err := s.db.ExecContext(ctx, `UPDATE engines SET desired_revision=desired_revision+1,observed_revision=observed_revision+1 WHERE id='sing'`)
		return err
	}
	if _, err = s.AddMemberGrant(ctx, "admin", next.Member.ID, ref); !errors.Is(err, monitoring.MeterChanged) {
		t.Fatalf("concurrent revision accepted: %v", err)
	}
	m.onRead = func(ctx context.Context, _ *monitoring.ServiceMeterReading) error {
		_, err := s.EngineAction(ctx, "admin", "sing", proxy.Action{Operation: "engine.stop", Confirm: true, IdempotencyKey: "stop-during-meter"})
		return err
	}
	if _, err = s.AddMemberGrant(ctx, "admin", next.Member.ID, ref); !errors.Is(err, monitoring.MeterChanged) {
		t.Fatalf("active operation accepted: %v", err)
	}
	d, err := s.MemberDetail(ctx, "admin", next.Member.ID)
	if err != nil || len(d.Subscription.Services) != 1 {
		t.Fatal("original links changed", err)
	}
}
