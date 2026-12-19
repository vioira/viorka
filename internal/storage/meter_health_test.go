package storage

import (
	"errors"
	"testing"
	"time"

	"github.com/vioira/viorka/internal/auth"
	"github.com/vioira/viorka/internal/inventory"
	"github.com/vioira/viorka/internal/proxy"
	v1 "github.com/vioira/viorka/protocol/v1"
)

func TestMeterHealthFreshness(t *testing.T) {
	clock := time.Date(2026, time.March, 1, 0, 3, 0, 0, time.UTC)
	for _, tc := range []struct {
		age   time.Duration
		reset int
		state string
	}{
		{time.Minute, 1, "normal"}, {8 * time.Minute, 2, "expiring"},
		{10 * time.Minute, 2, "expiring"}, {10*time.Minute + time.Nanosecond, 2, "expired"},
		{4 * time.Minute, 1, "expired"},
	} {
		var item inventory.MeterHealth
		classifyMeter(&item, at(clock.Add(-tc.age)), tc.reset, clock)
		if item.State != tc.state {
			t.Fatalf("%+v => %+v", tc, item)
		}
		if stale := quotaMeterReason(true, at(clock.Add(-tc.age)), tc.reset, clock) == "listener_meter_stale"; stale != (tc.state == "expired") {
			t.Fatalf("quota and diagnostics disagree at %+v", tc)
		}
	}
	for _, sample := range []string{"2026-03-01T00:02:00garbage", at(clock.Add(2 * time.Minute))} {
		if quotaMeterReason(true, sample, 1, clock) != "listener_meter_stale" || quotaMeterReason(false, sample, 1, clock) != "" {
			t.Fatal("invalid reading admitted or unlimited service restricted")
		}
	}
	var item inventory.MeterHealth
	before := clock.Add(-4 * time.Minute)
	classifyMeter(&item, at(before), 1, before)
	if item.State != "expiring" || !item.ExpiresAt.Equal(clock.Add(-3*time.Minute)) {
		t.Fatal("missed upcoming billing period", item)
	}
}

func TestNodeMeterHealthShared(t *testing.T) {
	ctx := t.Context()
	s := singboxDispatchFixture(t)
	if _, err := s.NodeMeterHealth(ctx, "operator", "node", 10, 0); !errors.Is(err, proxy.ErrForbidden) {
		t.Fatal(err)
	}
	page, err := s.NodeMeterHealth(ctx, "admin", "node", 1, 0)
	if err != nil || page.Total != 2 || len(page.Items) != 1 || page.Items[0].State != "waiting" || page.Items[0].SampledAt != nil {
		t.Fatalf("unmeasured: %+v %v", page, err)
	}
	d := claimSingboxFixture(t, s, "sync")
	states := singboxFixtureStates(d.Engine.SingboxUsers.Changes)
	if err := s.Reply(ctx, "node", "task.result", singboxFixtureReply(d, &v1.EngineSingboxBatchResult{State: "applied", Grants: states})); err != nil {
		t.Fatal(err)
	}
	clock := time.Now().UTC()
	page, err = s.nodeMeterHealth(ctx, "admin", "node", 10, 0, clock.Add(11*time.Minute))
	if err != nil || page.Expired != 2 || page.AffectedLines != 1 || page.AffectedUsers != 2 {
		t.Fatalf("expired: %+v %v", page, err)
	}
	if _, err := s.db.ExecContext(ctx, `UPDATE singbox_grant_meters SET credential_version=credential_version+1,intent_version=intent_version+1 WHERE grant_id='alice'`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.ExecContext(ctx, `UPDATE singbox_grant_meters SET gap=1 WHERE grant_id='bob'`); err != nil {
		t.Fatal(err)
	}
	page, err = s.NodeMeterHealth(ctx, "admin", "node", 10, 0)
	if err != nil || page.Items[0].State != "waiting" || page.Items[1].State != "error" || page.Items[1].Reason != "counter_gap" {
		t.Fatalf("credential rotation and gap: %+v %v", page, err)
	}
}

func TestNodeMeterHealthDedicatedRelay(t *testing.T) {
	ctx := t.Context()
	s, r, edit := relayFixture(t)
	a := auth.AllocationInput{RelayQuota: auth.QuotaConfig{ResetDay: 1, LimitBytes: 500}, SubscriptionQuota: auth.QuotaConfig{ResetDay: 1, LimitBytes: 500}, RelayRouteIDs: []string{r.ID}}
	if _, _, err := createTestMember(ctx, s, "admin", "member", "member", a, &edit); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.ExecContext(ctx, `INSERT INTO service_quota_cursors(engine_id,service_id,user_id,kind,counter_epoch,total_bytes,sampled_at,assigned_at)
		SELECT engine_id,service_id,user_id,kind,'epoch',100,?,assigned_at FROM (`+quotaBindings+`) b`, at(time.Now().Add(-11*time.Minute))); err != nil {
		t.Fatal(err)
	}
	for node, want := range map[string]int{"node": 2, "other": 1} {
		page, err := s.NodeMeterHealth(ctx, "admin", node, 20, 0)
		if err != nil || page.Expired != 1 || page.AffectedUsers != 1 || page.AffectedLines != want {
			t.Fatalf("%s: %+v %v", node, page, err)
		}
	}
}

func TestNodeMeterHealthXrayCurrentVersion(t *testing.T) {
	ctx := t.Context()
	f := publishedSharedDispatch(t)
	if _, err := f.enroll(ctx, "alice"); err != nil {
		t.Fatal(err)
	}
	d := f.claim(t, "ensure")
	if err := f.store.Reply(ctx, "node", "task.result", sharedSuccess(d)); err != nil {
		t.Fatal(err)
	}
	clock := time.Now().UTC()
	g := d.Engine.UserChange
	reading := &v1.TelemetryEngineUserTraffic{EngineID: d.ResourceID, ServiceID: g.ServiceID, GrantID: g.GrantID, Version: g.Version, Generation: "11111111111111111111111111111111", Uplink: 5}
	if err := f.store.RecordServiceUsage(ctx, "node", []*v1.TelemetryFull{{Sequence: 1, SampledAt: clock, UserTraffic: []*v1.TelemetryEngineUserTraffic{reading}}}, 0); err != nil {
		t.Fatal(err)
	}
	page, err := f.store.nodeMeterHealth(ctx, "admin", "node", 10, 0, clock)
	if err != nil || page.Total != 1 || page.Items[0].State != "normal" || page.Items[0].Required || page.NextChangeAt == nil {
		t.Fatalf("unlimited Xray: %+v %v", page, err)
	}
	if _, err := f.store.db.ExecContext(ctx, `UPDATE shared_user_grants SET version=version+1 WHERE id=?`, g.GrantID); err != nil {
		t.Fatal(err)
	}
	page, err = f.store.NodeMeterHealth(ctx, "admin", "node", 10, 0)
	if err != nil || page.Total != 1 || page.Items[0].State != "waiting" || page.Items[0].SampledAt != nil {
		t.Fatalf("old Xray meter: %+v %v", page, err)
	}
}
