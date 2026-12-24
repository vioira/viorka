package storage

import (
	"errors"
	"github.com/vioira/viorka/internal/proxy"
	"github.com/vioira/viorka/internal/subscription"
	"math"
	"testing"
	"time"

	"github.com/vioira/viorka/internal/auth"

	v1 "github.com/vioira/viorka/protocol/v1"
)

func TestQuotaCalendar(t *testing.T) {
	for _, c := range []struct {
		date, period string
		day          int
	}{
		{"2024-02-29", "2024-02-29", 31},
		{"2024-03-01", "2024-02-29", 31},
		{"2025-02-27", "2025-01-31", 31},
		{"2025-02-28", "2025-02-28", 31},
		{"2025-01-01", "2024-12-15", 15},
	} {
		when, err := time.Parse(time.DateOnly, c.date)
		if err != nil {
			t.Fatal(err)
		}
		if got := quotaPeriodStart(when, c.day); got != c.period {
			t.Errorf("%s day %d = %s, want %s", c.date, c.day, got, c.period)
		}
		if quotaStatus(0, 25, c.date, when) != "active" || quotaStatus(0, 0, c.date, when.AddDate(0, 0, 1)) != "expired" {
			t.Fatal("expiry must be inclusive")
		}
	}
}

func TestMemberQuotaEnforcement(t *testing.T) {
	ctx := t.Context()
	s, r, edit := relayFixture(t)
	task, err := s.PublishRelay(ctx, "admin", r.ID, reviewRelay(r, "quota-test"))
	if err != nil {
		t.Fatal(err)
	}
	replyRelay(t, s, task.ID, 1, "running")
	edit.Services[0].ServiceID = "two" // The relay landing and the subscription listener are independent.
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := s.db.ExecContext(ctx, q, args...); err != nil {
			t.Fatal(err)
		}
	}
	clock := time.Now()
	exec(`UPDATE users SET role='member',password_hash=NULL WHERE id='viewer'`)
	exec(`INSERT INTO user_quotas(user_id,kind,limit_bytes,period_start) VALUES('viewer','relay',100,?),('viewer','subscription',200,?)`, quotaPeriodStart(clock, 1), quotaPeriodStart(clock, 1))
	exec(`UPDATE relay_routes SET quota_user_id='viewer',quota_assigned_at=? WHERE id=?`, at(clock.Add(-time.Minute)), r.ID)
	sub, _, err := createSubForExistingMember(ctx, s, "admin", "viewer", edit)
	if err != nil {
		t.Fatal(err)
	}
	exec(`UPDATE subscription_service_links SET assigned_at=? WHERE subscription_id=?`, at(clock.Add(-time.Minute)), sub.ID)

	record := func(node, engine, service, epoch string, total uint64, sequence uint64, revision int64) {
		t.Helper()
		item := &v1.TelemetryEngineServiceActivity{EngineID: engine, ServiceID: service, Revision: uint64(revision), CounterEpoch: epoch, Bytes: &total}
		full := &v1.TelemetryFull{Sequence: sequence, SampledAt: clock.Add(time.Duration(sequence) * time.Millisecond), ServiceActivity: []*v1.TelemetryEngineServiceActivity{item}}
		if err := s.RecordServiceUsage(ctx, node, []*v1.TelemetryFull{full}, 0); err != nil {
			t.Fatal(err)
		}
	}
	claim := func(node string, enabled []bool) *v1.TaskDispatch {
		t.Helper()
		d, err := s.ClaimEngineCapabilities(ctx, node, []string{v1.EngineCapability, v1.EngineRelayAdmissionCapability}, false)
		if err != nil || d == nil || len(d.Engine.Services) != len(enabled) {
			t.Fatalf("claim %s: %+v %v", node, d, err)
		}
		for i, want := range enabled {
			if (d.Engine.Services[i].Enabled && !d.Engine.Services[i].AdmissionBlocked) != want {
				t.Fatalf("%s service %s enabled=%v", node, d.Engine.Services[i].ID, !want)
			}
		}
		status := "stopped"
		for _, on := range enabled {
			if on || d.Engine.Name == "realm" {
				status = "running"
			}
		}
		if err = s.ReplyEngine(ctx, node, "task.result", v1.TaskReply{TaskID: d.TaskID, ResourceID: d.ResourceID, Attempt: *d.Attempt, State: "succeeded", Engine: &v1.EngineResult{Name: d.Engine.Name, Revision: d.Engine.Revision, Version: d.Engine.Version, Status: status}}); err != nil {
			t.Fatal(err)
		}
		return d
	}
	// Finite cap with no meter closes the dedicated listener while retaining
	// the independently published second service.
	suspended := claim("node", []bool{true, false})
	member, err := s.MemberDetail(ctx, "admin", "viewer")
	if err != nil || member.Subscription == nil || len(member.Subscription.Services) != 1 {
		t.Fatal("missing service during quota pause", err)
	}
	if svc := member.Subscription.Services[0]; svc.Reason != "listener_meter_waiting" || svc.Status != "pending" || svc.ServiceName != "two" || svc.PublicHost != "example.net" {
		t.Fatalf("masked listener confused with a manual stop: %+v", svc)
	}
	record("node", "sing", "two", "aaaa", 1000, 1, int64(suspended.Engine.Revision))
	member, err = s.MemberDetail(ctx, "admin", "viewer")
	if err != nil || member.Subscription.Services[0].Reason != "listener_disabled" || member.Subscription.Services[0].MeterSampledAt == "" {
		t.Fatal("new meter should clear the waiting reason without enabling export before the apply", err)
	}
	resumed := claim("node", []bool{true, true})
	realm := engineAt(t, s, "realm")
	record("other", "realm", r.ID, "bbbb", 2000, 1, realm.ObservedRevision)
	record("node", "realm", r.ID, "bbbb", 2200, 2, realm.ObservedRevision) // foreign node
	record("other", "realm", r.ID, "bbbb", 2090, 2, realm.ObservedRevision)
	record("other", "realm", r.ID, "bbbb", 2090, 2, realm.ObservedRevision) // replay
	record("other", "realm", r.ID, "cccc", 10, 3, realm.ObservedRevision)   // counter recreated
	record("node", "sing", "two", "aaaa", 1020, 2, int64(resumed.Engine.Revision))
	var relayUsed, subUsed int64
	if err = s.db.QueryRow(`SELECT (SELECT used_bytes FROM user_quotas WHERE kind='relay'),(SELECT used_bytes FROM user_quotas WHERE kind='subscription')`).Scan(&relayUsed, &subUsed); err != nil || relayUsed != 100 || subUsed != 20 {
		t.Fatalf("buckets=%d,%d %v", relayUsed, subUsed, err)
	}
	blockedRelay := claim("other", []bool{false})
	// Existing Realm sessions can still transfer after the new-connection
	// gate is confirmed. Their measured bytes continue to belong to the owner.
	record("other", "realm", r.ID, "cccc", 22, 4, int64(blockedRelay.Engine.Revision))
	if err = s.db.QueryRow(`SELECT used_bytes FROM user_quotas WHERE kind='relay'`).Scan(&relayUsed); err != nil || relayUsed != 112 {
		t.Fatalf("restricted entry bytes=%d: %v", relayUsed, err)
	}
	assertTrafficBytes(t, s, "viewer", "relay", trafficBytes{undirected: 112}, 10)
	assertTrafficBytes(t, s, "viewer", "subscription", trafficBytes{undirected: 20}, 0)
	if d, err := s.ClaimEngineCapabilities(ctx, "node", []string{v1.EngineCapability}, false); err != nil || d != nil {
		t.Fatal("relay cutoff disturbed subscription", d, err)
	}
	exec(`UPDATE user_quotas SET period_start='2000-01-01',expires_at='2000-01-02' WHERE kind='relay'`)
	if d, err := s.ClaimEngineCapabilities(ctx, "other", []string{v1.EngineCapability, v1.EngineRelayAdmissionCapability}, false); err != nil || d != nil {
		t.Fatal("expired route restored after monthly reset", d, err)
	}
	exec(`UPDATE user_quotas SET expires_at='' WHERE kind='relay'`)
	claim("other", []bool{true})
	exec(`UPDATE users SET disabled=1 WHERE id='viewer'`)
	masked := claim("node", []bool{true, false})
	// The restored snapshot has an overlay. Adoption can verify that overlay
	// or discover the listener enabled on the node. Both must reconcile.
	for _, enabled := range []bool{false, true} {
		masked.Engine.Revision++
		masked.Engine.Services[1].Enabled = enabled
		observation := &v1.EngineRecovery{EngineID: "sing", Command: masked.Engine, Status: "running"}
		tx, err := s.db.BeginTx(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		if err = s.adoptRecoveryTx(ctx, tx, "admin", "node", "sing", observation, false); err != nil {
			tx.Rollback()
			t.Fatal(err)
		}
		if err = tx.Commit(); err != nil {
			t.Fatal(err)
		}
	}
	claim("node", []bool{true, false})
	exec(`DELETE FROM subscriptions`)
	claim("node", []bool{true, true})
}

func TestDualQuotaCounters(t *testing.T) {
	ctx := t.Context()
	s, r, edit := relayFixture(t)
	a := auth.AllocationInput{RelayQuota: auth.QuotaConfig{ResetDay: 1}, SubscriptionQuota: auth.QuotaConfig{ResetDay: 1}, RelayRouteIDs: []string{r.ID}}
	if _, _, err := createTestMember(ctx, s, "admin", "member", "member", a, &edit); err != nil {
		t.Fatal(err)
	}
	task, err := s.PublishRelay(ctx, "admin", r.ID, reviewRelay(r, "meter-both"))
	if err != nil {
		t.Fatal(err)
	}
	replyRelay(t, s, task.ID, 1, "running")
	start := time.Now()
	record := func(node, engine, service string, total, seq uint64) {
		t.Helper()
		meter := &v1.TelemetryEngineServiceActivity{EngineID: engine, ServiceID: service, Revision: uint64(engineAt(t, s, engine).ObservedRevision), CounterEpoch: "epoch", Bytes: &total}
		sample := &v1.TelemetryFull{Sequence: seq, SampledAt: start.Add(time.Duration(seq) * time.Second), ServiceActivity: []*v1.TelemetryEngineServiceActivity{meter}}
		if err := s.RecordServiceUsage(ctx, node, []*v1.TelemetryFull{sample}, 0); err != nil {
			t.Fatal(err)
		}
	}
	check := func(subscription, relay int64) {
		t.Helper()
		usage, err := s.MemberDetail(ctx, "admin", "member")
		if err != nil || usage.SubscriptionQuota.UsedBytes != subscription || usage.RelayQuota.UsedBytes != relay {
			t.Fatalf("usage subscription=%d relay=%d err=%v", usage.SubscriptionQuota.UsedBytes, usage.RelayQuota.UsedBytes, err)
		}
	}
	record("node", "sing", "one", 100, 1)
	record("other", "realm", r.ID, 200, 1)
	record("node", "sing", "one", 114, 2)
	check(14, 0)
	record("node", "sing", "one", 138, 3)
	record("other", "realm", r.ID, 229, 3)
	record("other", "realm", r.ID, 229, 3)
	check(38, 29)
	assertTrafficBytes(t, s, "member", "subscription", trafficBytes{undirected: 38}, 0)
	assertTrafficBytes(t, s, "member", "relay", trafficBytes{undirected: 29}, 0)
	for _, tc := range []struct {
		subLimit, relayLimit int64
		landing, entry       bool
	}{
		{0, 29, false, true}, {38, 0, true, true}, {38, 29, true, true}, {0, 0, false, false},
	} {
		_, err = s.db.Exec(`UPDATE user_quotas SET limit_bytes=CASE WHEN kind='subscription' THEN CAST(? AS BIGINT) ELSE CAST(? AS BIGINT) END WHERE user_id='member'`, tc.subLimit, tc.relayLimit)
		if err != nil {
			t.Fatal(err)
		}
		tx, err := s.db.BeginTx(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		for _, want := range []struct {
			engine, id string
			blocked    bool
		}{{"sing", "one", tc.landing}, {"realm", r.ID, tc.entry}} {
			mask, err := blockedQuotaServices(ctx, tx, want.engine, start)
			if err != nil || mask[want.id] != want.blocked {
				tx.Rollback()
				t.Fatalf("%s mask=%v err=%v", want.engine, mask, err)
			}
		}
		tx.Rollback()
	}
}

// A suspended relay keeps listening. An independently confirmed admission
// change and a fresh public probe are required before exporting it again.
func TestRelayFirstPublishedWhileQuotaSuspended(t *testing.T) {
	ctx := t.Context()
	s, route, _ := relayFixture(t)
	if _, err := s.db.ExecContext(ctx, `INSERT INTO user_quotas(user_id,kind,expires_at) VALUES('viewer','relay','2020-01-01')`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.ExecContext(ctx, `UPDATE relay_routes SET quota_user_id='viewer' WHERE id=?`, route.ID); err != nil {
		t.Fatal(err)
	}
	task, err := s.PublishRelay(ctx, "admin", route.ID, reviewRelay(route, "expired"))
	if err != nil {
		t.Fatal(err)
	}
	replyRelay(t, s, task.ID, 1, "running")
	if _, err := s.db.ExecContext(ctx, `UPDATE user_quotas SET expires_at=''`); err != nil {
		t.Fatal(err)
	}
	d, err := s.ClaimEngineCapabilities(ctx, "other", []string{v1.EngineCapability, v1.EngineRelayAdmissionCapability}, false)
	if err != nil || d == nil || !d.Engine.RelayAdmissionOnly || !d.Engine.Services[0].Enabled || d.Engine.Services[0].AdmissionBlocked {
		t.Fatalf("expected recovery: %v %+v", err, d)
	}
	if err = s.ReplyEngine(ctx, "other", "task.result", v1.TaskReply{TaskID: d.TaskID, ResourceID: d.ResourceID, Attempt: *d.Attempt, State: "succeeded", Engine: &v1.EngineResult{Name: d.Engine.Name, Revision: d.Engine.Revision, Version: d.Engine.Version, Status: "running"}}); err != nil {
		t.Fatal(err)
	}
	view, err := s.RelayRoute(ctx, "admin", route.ID)
	if err != nil || view.Reason != "awaiting_public" {
		t.Fatalf("restored route: %v %+v", err, view)
	}
	passPublicProbe(t, s, view)
	view, err = s.RelayRoute(ctx, "admin", route.ID)
	if err != nil || view.Reason != "available" {
		t.Fatalf("re-verified route: %v %+v", err, view)
	}
}

func TestSharedGrantQuotaMeters(t *testing.T) {
	ctx := t.Context()
	s := engineFixture(t)
	start := time.Date(2026, 2, 28, 0, 0, 0, 0, time.UTC)
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := s.db.ExecContext(ctx, query, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`UPDATE engines SET desired_revision=1,observed_revision=1 WHERE id='xray'`)
	exec(`UPDATE member_traffic_coverage SET enabled_at_ms=?`, start.Add(-time.Hour).UnixMilli())
	exec(`UPDATE users SET role='member',password_hash=NULL WHERE id IN ('viewer','operator')`)
	exec(`INSERT INTO shared_user_services(engine_id,service_id) VALUES('xray','one')`)
	exec(`INSERT INTO user_quotas(user_id,kind,limit_bytes,reset_day,period_start) VALUES('viewer','subscription',500,31,'2026-01-31'),('operator','subscription',500,31,'2026-01-31')`)
	exec(`INSERT INTO shared_user_grants(id,user_id,engine_id,service_id,version,credential_encrypted,linked,desired_present,observed_version,observed_revision)
	VALUES('ga','viewer','xray','one',1,'cipher',1,0,1,1),('gb','operator','xray','one',1,'cipher',1,0,1,1)`)
	const first = "11111111111111111111111111111111"
	const second = "22222222222222222222222222222222"
	report := func(node, id, generation string, version, up, down uint64, when time.Time) {
		t.Helper()
		tx, err := s.db.BeginTx(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback()
		sample := &v1.TelemetryEngineUserTraffic{EngineID: "xray", ServiceID: "one", GrantID: id, Version: version, Generation: generation, Uplink: up, Downlink: down}
		if _, err = recordGrantUsage(ctx, tx, node, sample, when, when); err != nil {
			t.Fatal(err)
		}
		if err = tx.Commit(); err != nil {
			t.Fatal(err)
		}
	}
	used := func(user string, want int64) {
		t.Helper()
		var n int64
		if err := s.db.QueryRow(`SELECT used_bytes FROM user_quotas WHERE user_id=? AND kind='subscription'`, user).Scan(&n); err != nil || n != want {
			t.Fatalf("%s used=%d want=%d: %v", user, n, want, err)
		}
	}
	eligible := func(id, user string, when time.Time, dispatch, export bool) {
		t.Helper()
		tx, err := s.db.BeginTx(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback()
		if ok, err := sharedGrantQuotaAllows(ctx, tx, id, user, when); err != nil || ok != dispatch {
			t.Fatalf("dispatch %s=%v want=%v: %v", id, ok, dispatch, err)
		}
		if ok, err := sharedGrantExportQuotaAllows(ctx, tx, id, user, when); err != nil || ok != export {
			t.Fatalf("export %s=%v want=%v: %v", id, ok, export, err)
		}
	}
	eligible("ga", "viewer", start, false, false)
	report("node", "ga", first, 1, 90, 100, start.Add(-time.Minute))
	eligible("ga", "viewer", start, false, false) // the previous period cannot authorize this month
	report("node", "ga", first, 1, 100, 130, start)
	used("viewer", 0)
	assertNoTraffic(t, s, "viewer")
	eligible("ga", "viewer", start, true, true)
	eligible("ga", "operator", start, false, false)
	report("node", "gb", first, 1, 0, 0, start)
	report("node", "ga", first, 1, 105, 140, start.Add(time.Second))
	report("other", "ga", first, 1, 105, 999, start.Add(2*time.Second))
	report("node", "ga", first, 1, 105, 140, start.Add(time.Second))   // repeated
	report("node", "ga", first, 1, 103, 142, start.Add(2*time.Second)) // one direction regresses
	report("node", "gb", first, 1, 2, 3, start.Add(time.Second))
	used("viewer", 15)
	used("operator", 5)
	report("node", "ga", second, 1, 4, 6, start.Add(3*time.Second))
	report("node", "ga", first, 1, 106, 145, start.Add(4*time.Second)) // retired generation
	used("viewer", 25)
	exec(`UPDATE shared_user_grants SET version=2,observed_version=2 WHERE id='ga'`)
	exec(`INSERT INTO config_revisions(id,node_id,resource_kind,resource_id,revision,sha256,desired_json,created_at) VALUES('rev2','node','shared_user','ga',2,'sha','cipher',?)`, at(start.Add(4*time.Second)))
	eligible("ga", "viewer", start.Add(5*time.Second), true, false)
	report("node", "ga", second, 2, 1, 1, start.Add(5*time.Second))
	eligible("ga", "viewer", start.Add(6*time.Second), true, true)
	report("node", "ga", second, 1, 8, 12, start.Add(6*time.Second)) // established old session
	report("node", "ga", second, 2, 2, 3, start.Add(7*time.Second))
	used("viewer", 38)
	eligible("ga", "viewer", start.Add(11*time.Minute), false, false)
	exec(`UPDATE user_quotas SET limit_bytes=38 WHERE user_id='viewer'`)
	eligible("ga", "viewer", start.Add(7*time.Second), false, false)
	eligible("gb", "operator", start.Add(7*time.Second), true, true)
	// A contradictory recovery report must never advance the old cursor.
	exec(`UPDATE shared_user_grants SET restore_pending=1 WHERE id='ga'`)
	report("node", "ga", second, 2, 12, 18, start.Add(9*time.Second))
	used("viewer", 38)
	assertTrafficBytes(t, s, "viewer", "subscription", trafficBytes{upload: 14, download: 24}, 10)
	assertTrafficBytes(t, s, "operator", "subscription", trafficBytes{upload: 2, download: 3}, 0)
	// The existing quota logic fills upload first, then the remaining download.
	exec(`UPDATE user_quotas SET limit_bytes=0,used_bytes=? WHERE user_id='operator'`, int64(math.MaxInt64-4))
	report("node", "gb", first, 1, 5, 14, start.Add(10*time.Second))
	used("operator", math.MaxInt64)
	assertTrafficBytes(t, s, "operator", "subscription", trafficBytes{upload: 5, download: 4}, 0)
	report("node", "gb", first, 1, 7, 15, start.Add(11*time.Second))
	used("operator", math.MaxInt64)
	assertTrafficBytes(t, s, "operator", "subscription", trafficBytes{upload: 5, download: 4}, 0)
	// Reset the quota, then establish a new baseline without inventing usage.
	nextPeriod := start.AddDate(0, 1, 3)
	report("node", "gb", first, 1, 300, 400, nextPeriod)
	used("operator", 0)
	assertTrafficBytes(t, s, "operator", "subscription", trafficBytes{upload: 5, download: 4}, 0)
	report("node", "gb", first, 1, 301, 409, nextPeriod.Add(time.Minute))
	used("operator", 10)
	assertTrafficBytes(t, s, "operator", "subscription", trafficBytes{upload: 6, download: 13}, 0)
}

func TestRealmAdmissionIsolation(t *testing.T) {
	ctx := t.Context()
	s, alice, _ := relayFixture(t)
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := s.db.ExecContext(ctx, q, args...); err != nil {
			t.Fatal(err)
		}
	}
	publish := func(route proxy.RelayRoute, count int) {
		t.Helper()
		r, err := s.RelayRoute(ctx, "admin", route.ID)
		if err != nil {
			t.Fatal(err)
		}
		task, err := s.PublishRelay(ctx, "admin", r.ID, reviewRelay(r, "admission"))
		if err != nil {
			t.Fatal(err)
		}
		replyRelay(t, s, task.ID, count, "running")
	}
	publish(alice, 1)
	edit := alice.Draft.RelayEdit
	edit.Version = 0
	edit.Name = "second relay"
	edit.Listen.Port++
	edit.Public.Port++
	exec(`INSERT INTO port_allocations(id,node_id,public_host,public_port,private_host,private_port,transport,owner,created_at) VALUES('second-public','other','93.184.216.34',?,'10.0.0.8',?,'tcp','provider',?)`, edit.Public.Port, edit.Listen.Port, now())
	bob, err := s.SaveRelay(ctx, "admin", "", edit)
	if err != nil {
		t.Fatal(err)
	}
	publish(bob, 2)
	allocation := auth.AllocationInput{RelayRouteIDs: []string{alice.ID}, RelayQuota: auth.QuotaConfig{ResetDay: 1}, SubscriptionQuota: auth.QuotaConfig{ResetDay: 1}}
	exec(`UPDATE nodes SET relay_admission_capable=0 WHERE id='other'`)
	if _, _, err = createTestMember(ctx, s, "admin", "alice", "alice", allocation, nil); !errors.Is(err, proxy.ErrRelayAdmissionUnavailable) {
		t.Fatalf("old agent accepted allocation: %v", err)
	}
	exec(`UPDATE nodes SET relay_admission_capable=1 WHERE id='other'`)
	if _, _, err = createTestMember(ctx, s, "admin", "alice", "alice", allocation, nil); err != nil {
		t.Fatal(err)
	}
	allocation.RelayRouteIDs = []string{bob.ID}
	if _, _, err = createTestMember(ctx, s, "admin", "bob", "bob", allocation, nil); err != nil {
		t.Fatal(err)
	}
	exec(`UPDATE user_quotas SET expires_at='2000-01-01' WHERE user_id='alice' AND kind='relay'`)

	if legacy, err := s.ClaimEngineCapabilities(ctx, "other", []string{v1.EngineCapability}, false); err != nil || legacy != nil {
		t.Fatalf("unnegotiated admission: %+v %v", legacy, err)
	}
	if v, err := s.RelayRoute(ctx, "admin", alice.ID); err != nil || v.Reason != "quota_suspending" {
		t.Fatalf("unconfirmed restriction: %s %v", v.Reason, err)
	}
	claim := func(blocked bool) {
		t.Helper()
		d, err := s.ClaimEngineCapabilities(ctx, "other", []string{v1.EngineCapability, v1.EngineRelayAdmissionCapability}, false)
		if err != nil || d == nil || !d.Engine.RelayAdmissionOnly || d.Engine.RunIntent != "running" || len(d.Engine.Services) != 2 {
			t.Fatalf("expected running admission-only target: %+v %v", d, err)
		}
		for _, service := range d.Engine.Services {
			if !service.Enabled || service.AdmissionBlocked != (service.ID == alice.ID && blocked) {
				t.Fatalf("wrong admission for %s", service.ID)
			}
		}
		if err = s.ReplyEngine(ctx, "other", "task.result", v1.TaskReply{TaskID: d.TaskID, ResourceID: d.ResourceID, Attempt: *d.Attempt, State: "succeeded", Engine: &v1.EngineResult{Name: "realm", Version: d.Engine.Version, Revision: d.Engine.Revision, Status: "running"}}); err != nil {
			t.Fatal(err)
		}
		tx, err := s.db.BeginTx(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		target, err := s.readTarget(ctx, tx, "realm")
		tx.Rollback()
		if err != nil || target.Command.RelayAdmissionOnly {
			t.Fatalf("confirmed target retains one-shot operation: %v", err)
		}
	}
	claim(true)
	if v, err := s.RelayRoute(ctx, "admin", alice.ID); err != nil || v.Reason != "quota_suspended" {
		t.Fatalf("confirmed restriction: %s %v", v.Reason, err)
	}
	if v, err := s.RelayRoute(ctx, "admin", bob.ID); err != nil || v.Reason == "quota_suspended" || v.Reason == "quota_suspending" {
		t.Fatalf("unrelated relay affected: %s %v", v.Reason, err)
	}
	exec(`UPDATE user_quotas SET expires_at='' WHERE user_id='alice' AND kind='relay'`)
	claim(false)
	exec(`UPDATE nodes SET relay_admission_capable=0 WHERE id='other'`)
	if v, err := s.RelayRoute(ctx, "admin", alice.ID); err != nil || v.Reason != "relay_admission_unavailable" {
		t.Fatalf("downgraded capability still exporting: %s %v", v.Reason, err)
	}
	exec(`UPDATE nodes SET relay_admission_capable=1 WHERE id='other'`)
	update := func(user string, routes ...string) error {
		t.Helper()
		view, err := s.MemberDetail(ctx, "admin", user)
		if err != nil {
			return err
		}
		input := auth.MemberEdit{Version: view.Version, AllocationInput: auth.AllocationInput{
			RelayQuota: view.RelayQuota.QuotaConfig, SubscriptionQuota: view.SubscriptionQuota.QuotaConfig, RelayRouteIDs: routes}}
		_, err = s.UpdateMemberAllocation(ctx, "admin", user, input)
		return err
	}
	charge := func(total uint64, when time.Time) {
		t.Helper()
		meter := &v1.TelemetryEngineServiceActivity{EngineID: "realm", ServiceID: alice.ID, Revision: uint64(engineAt(t, s, "realm").ObservedRevision), CounterEpoch: "closed-entry", Bytes: &total}
		if err := s.RecordServiceUsage(ctx, "other", []*v1.TelemetryFull{{Sequence: 1, SampledAt: when, ServiceActivity: []*v1.TelemetryEngineServiceActivity{meter}}}, 0); err != nil {
			t.Fatal(err)
		}
	}
	used := func(user string, want int64) {
		t.Helper()
		var actual int64
		if err := s.db.QueryRow(`SELECT used_bytes FROM user_quotas WHERE user_id=? AND kind='relay'`, user).Scan(&actual); err != nil || actual != want {
			t.Fatalf("%s billed %d, want %d: %v", user, actual, want, err)
		}
	}
	clock := time.Now()
	charge(1000, clock)
	if err = update("alice"); err != nil {
		t.Fatal(err)
	}
	view, err := s.MemberDetail(ctx, "admin", "alice")
	if err != nil || len(view.RelayRoutes) != 0 {
		t.Fatalf("removed entry still visible: %v", err)
	}
	d, err := s.ClaimEngineCapabilities(ctx, "other", []string{v1.EngineCapability, v1.EngineRelayAdmissionCapability}, false)
	if err != nil || d == nil || !d.Engine.RelayAdmissionOnly {
		t.Fatalf("released dedicated entry did not close: %v", err)
	}
	for _, svc := range d.Engine.Services {
		if svc.AdmissionBlocked != (svc.ID == alice.ID) {
			t.Fatal("released wrong entry")
		}
	}
	if err = update("bob", bob.ID, alice.ID); !errors.Is(err, proxy.ErrRelayAdmissionPending) {
		t.Fatalf("transferred with old restriction in flight: %v", err)
	}
	if err = s.ReplyEngine(ctx, "other", "task.result", v1.TaskReply{TaskID: d.TaskID, ResourceID: d.ResourceID, Attempt: *d.Attempt, State: "succeeded", Engine: &v1.EngineResult{Name: "realm", Version: d.Engine.Version, Revision: d.Engine.Revision, Status: "running"}}); err != nil {
		t.Fatal(err)
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	unassigned, exported, err := s.relaySubscriptionTx(ctx, tx, "admin", subscription.ServiceRef{NodeID: "other", EngineID: "realm", ServiceID: alice.ID})
	tx.Rollback()
	if err != nil || exported != nil || unassigned.Status != "invalid" {
		t.Fatalf("released entry became a public subscription service: %s %v", unassigned.Status, err)
	}
	charge(1020, clock.Add(time.Second))
	used("alice", 20)
	if _, err = s.UpdateMemberAllocation(ctx, "alice", "bob", auth.MemberEdit{Version: 1}); !errors.Is(err, subscription.ErrForbidden) {
		t.Fatalf("member altered another owner's quota: %v", err)
	}
	exec(`UPDATE user_quotas SET limit_bytes=100,used_bytes=100 WHERE user_id='alice' AND kind='relay'`)
	if err = update("bob", bob.ID, alice.ID); err != nil {
		t.Fatal(err)
	}
	claim(false)
	if v, err := s.RelayRoute(ctx, "admin", alice.ID); err != nil || v.Reason == "quota_suspended" || v.Reason == "quota_suspending" {
		t.Fatalf("previous owner's quota affected new assignee: %s %v", v.Reason, err)
	}
	exec(`UPDATE relay_routes SET quota_assigned_at=? WHERE id=?`, at(clock.Add(2*time.Second)), alice.ID)
	charge(1030, clock.Add(1500*time.Millisecond))
	charge(1040, clock.Add(3*time.Second))
	used("bob", 0)
	charge(1055, clock.Add(4*time.Second))
	used("bob", 15)
	used("alice", 100)
	if err = update("bob", bob.ID); err != nil {
		t.Fatal(err)
	}
	if err = update("alice", alice.ID); err != nil {
		t.Fatal(err)
	}
	used("alice", 100)
	claim(true)
	if v, err := s.RelayRoute(ctx, "admin", alice.ID); err != nil || v.Reason != "quota_suspended" {
		t.Fatalf("reassignment bypassed old exhausted quota: %s %v", v.Reason, err)
	}

}
