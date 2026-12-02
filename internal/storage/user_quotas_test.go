package storage

import (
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
	sub, _, err := s.SaveSubscription(ctx, "admin", "", edit)
	if err != nil {
		t.Fatal(err)
	}
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := s.db.ExecContext(ctx, q, args...); err != nil {
			t.Fatal(err)
		}
	}
	clock := time.Now()
	exec(`UPDATE users SET is_member=1 WHERE id='viewer'`)
	exec(`INSERT INTO user_quotas(user_id,kind,limit_bytes,period_start) VALUES('viewer','relay',100,?),('viewer','subscription',200,?)`, quotaPeriodStart(clock, 1), quotaPeriodStart(clock, 1))
	exec(`UPDATE relay_routes SET quota_user_id='viewer',quota_assigned_at=? WHERE id=?`, at(clock.Add(-time.Minute)), r.ID)
	exec(`INSERT INTO member_subscriptions(subscription_id,user_id,created_at,token_encrypted) VALUES(?,'viewer',?,'')`, sub.ID, at(clock.Add(-time.Minute)))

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
		d, err := s.ClaimEngines(ctx, node)
		if err != nil || d == nil || len(d.Engine.Services) != len(enabled) {
			t.Fatalf("claim %s: %+v %v", node, d, err)
		}
		for i, want := range enabled {
			if d.Engine.Services[i].Enabled != want {
				t.Fatalf("%s service %s enabled=%v", node, d.Engine.Services[i].ID, !want)
			}
		}
		status := "stopped"
		for _, on := range enabled {
			if on {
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
	record("node", "sing", "two", "aaaa", 1000, 1, int64(suspended.Engine.Revision))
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
	claim("other", []bool{false})
	if d, err := s.ClaimEngines(ctx, "node"); err != nil || d != nil {
		t.Fatal("relay cutoff disturbed subscription", d, err)
	}
	exec(`UPDATE user_quotas SET period_start='2000-01-01',expires_at='2000-01-02' WHERE kind='relay'`)
	if d, err := s.ClaimEngines(ctx, "other"); err != nil || d != nil {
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
	exec(`DELETE FROM member_subscriptions`)
	claim("node", []bool{true, true})
}

func TestDualQuotaCounters(t *testing.T) {
	ctx := t.Context()
	s, r, edit := relayFixture(t)
	sub, _, err := s.SaveSubscription(ctx, "admin", "", edit)
	if err != nil {
		t.Fatal(err)
	}
	a := auth.AllocationInput{RelayQuota: auth.QuotaConfig{ResetDay: 1}, SubscriptionQuota: auth.QuotaConfig{ResetDay: 1}, SubscriptionIDs: []string{sub.ID}}
	if err = s.CreateMember(ctx, "admin", auth.Account{ID: "member", Username: "member"}, "hash", a); err != nil {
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
		usage, err := s.MemberAllocation(ctx, "admin", "member")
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

// A relay published while its account is suspended can report "stopped" on
// its first apply. A successful quota recovery must make it probeable again.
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
	replyRelay(t, s, task.ID, 1, "stopped")
	if _, err := s.db.ExecContext(ctx, `UPDATE user_quotas SET expires_at=''`); err != nil {
		t.Fatal(err)
	}
	d, err := s.ClaimEngines(ctx, "other")
	if err != nil || d == nil || !d.Engine.Services[0].Enabled {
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
