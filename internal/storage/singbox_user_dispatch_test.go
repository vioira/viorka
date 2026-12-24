package storage

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/vioira/viorka/internal/auth"
	"github.com/vioira/viorka/internal/proxy"
	v1 "github.com/vioira/viorka/protocol/v1"
)

const singboxTestEpoch = "11111111111111111111111111111111"

func singboxDispatchFixture(t *testing.T) *Store {
	t.Helper()
	s := engineFixture(t)
	ctx := t.Context()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	for _, query := range []string{
		`UPDATE nodes SET singbox_users_capable=1 WHERE id='node'`,
		`UPDATE engines SET singbox_metering=1,status='running',run_intent='running',desired_revision=5,observed_revision=5 WHERE id='sing'`,
		`UPDATE users SET role='member',password_hash=NULL WHERE id IN ('viewer','operator')`,
		`INSERT INTO user_quotas(user_id,kind,limit_bytes,reset_day) VALUES('viewer','subscription',10000,1),('operator','subscription',10000,1)`,
	} {
		if _, err := tx.ExecContext(ctx, query); err != nil {
			t.Fatal(err)
		}
	}
	svc := &v1.EngineService{ID: "shared", Name: "Shared SOCKS", Enabled: true, ListenHost: "127.0.0.1", ListenPort: 1080, Protocol: "socks5", SharedUsers: true}
	cmd := v1.EngineCommand{Name: "sing-box", Version: v1.EngineMinimumVersion("sing-box"), Revision: 5, RunIntent: "running", SingboxMetering: true, Services: []*v1.EngineService{svc}}
	draft := proxy.Draft{Services: []proxy.Service{{ID: "shared", Name: "Shared SOCKS", Enabled: true, ListenHost: "127.0.0.1", ListenPort: 1080, Protocol: "socks5", SharedUsers: true}}}
	if err := s.writeTarget(ctx, tx, engineTarget{ID: "sing", Node: "node", Actor: "admin", Revision: 5, Command: cmd, Draft: draft, Credentials: map[string]engineCredential{}}, false); err != nil {
		t.Fatal(err)
	}
	for i, user := range []string{"viewer", "operator"} {
		grant := []string{"alice", "bob"}[i]
		secret, err := json.Marshal(singboxSharedCredential{Username: grant + "-account", Password: grant + "-password"})
		if err != nil {
			t.Fatal(err)
		}
		sealed, err := s.sealEngine("shared-grant:"+grant, secret)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO shared_user_grants(id,user_id,engine_id,service_id,version,credential_encrypted,linked,desired_present)
 VALUES(?,?,'sing','shared',1,?,1,1)`, grant, user, sealed); err != nil {
			t.Fatal(err)
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	return s
}

func claimSingboxFixture(t *testing.T, s *Store, action string) *v1.TaskDispatch {
	t.Helper()
	d, err := s.ClaimEngineCapabilities(t.Context(), "node", []string{v1.EngineSingboxUserCapability, v1.EngineCapability}, false)
	if err != nil {
		t.Fatal(err)
	}
	if action == "" {
		if d != nil {
			t.Fatalf("unexpected pending task %s", d.Operation)
		}
		return nil
	}
	if d == nil || d.Engine == nil || d.Engine.SingboxUsers == nil || d.Engine.SingboxUsers.Action != action {
		t.Fatalf("expected sing-box %s dispatch", action)
	}
	return d
}

func singboxFixtureReply(d *v1.TaskDispatch, result *v1.EngineSingboxBatchResult) v1.TaskReply {
	result.BatchID = d.Engine.SingboxUsers.BatchID
	return v1.TaskReply{TaskID: d.TaskID, Attempt: *d.Attempt, ResourceID: d.ResourceID, State: "succeeded", Engine: &v1.EngineResult{
		Name: "sing-box", Version: v1.EngineMinimumVersion("sing-box"), Revision: d.Engine.Revision, Status: d.Engine.RunIntent, SingboxUsers: result,
	}}
}

func singboxFixtureStates(changes []*v1.EngineSingboxGrantChange) []*v1.EngineSingboxGrantState {
	var states []*v1.EngineSingboxGrantState
	for _, c := range changes {
		state := &v1.EngineSingboxGrantState{ServiceID: c.ServiceID, GrantID: c.GrantID, Version: c.Version, CredentialVersion: c.CredentialVersion, Present: c.Action == "ensure"}
		if state.Present {
			state.Meter = &v1.EngineSingboxCounter{ServiceID: c.ServiceID, GrantID: c.GrantID, CredentialVersion: c.CredentialVersion, Generation: singboxTestEpoch}
		}
		states = append(states, state)
	}
	return states
}

func TestSingboxSharedBatchLostResult(t *testing.T) {
	s := singboxDispatchFixture(t)
	ctx := t.Context()
	if d, err := s.ClaimEngineCapabilities(ctx, "node", nil, false); err != nil || d != nil {
		t.Fatal("batch escaped negotiated capability", err)
	}
	d := claimSingboxFixture(t, s, "sync")
	batch := d.Engine.SingboxUsers
	if len(batch.Changes) != 2 {
		t.Fatalf("expected one batch with both accounts, got %d", len(batch.Changes))
	}
	var sealed, public string
	if err := s.db.QueryRowContext(ctx, `SELECT j.command_encrypted,coalesce(t.payload_json,'') FROM singbox_user_jobs j JOIN tasks t ON t.id=j.task_id WHERE j.task_id=?`, d.TaskID).Scan(&sealed, &public); err != nil {
		t.Fatal(err)
	}
	if (public != "" && public != "null" && public != "{}") || strings.Contains(sealed, "alice-password") {
		t.Fatal("batch exposed private credentials")
	}
	claimSingboxFixture(t, s, "")
	if _, err := s.db.ExecContext(ctx, `UPDATE tasks SET lease_until=? WHERE id=?`, at(time.Now().Add(-time.Minute)), d.TaskID); err != nil {
		t.Fatal(err)
	}
	inspect := claimSingboxFixture(t, s, "inspect")
	if inspect.Engine.SingboxUsers.BatchID != batch.BatchID || len(inspect.Engine.SingboxUsers.Changes) != 0 {
		t.Fatal("uncertain mutation must be inspected without credentials")
	}
	states := singboxFixtureStates(batch.Changes)
	bad := singboxFixtureReply(inspect, &v1.EngineSingboxBatchResult{State: "applied", Grants: states[:1]})
	if err := s.Reply(ctx, "node", "task.result", bad); !errors.Is(err, auth.ErrInvalid) {
		t.Fatalf("incomplete observation accepted: %v", err)
	}
	good := singboxFixtureReply(inspect, &v1.EngineSingboxBatchResult{State: "applied", Grants: states})
	for _, wrong := range []v1.TaskReply{func() v1.TaskReply { r := good; r.Attempt++; return r }(), func() v1.TaskReply { r := good; r.ResourceID = "xray"; return r }()} {
		if err := s.Reply(ctx, "node", "task.result", wrong); !errors.Is(err, auth.ErrConflict) {
			t.Fatalf("conflicting identity accepted: %v", err)
		}
	}
	if err := s.Reply(ctx, "other", "task.result", good); !errors.Is(err, auth.ErrNotFound) {
		t.Fatalf("wrong node accepted: %v", err)
	}
	if _, err := s.db.ExecContext(ctx, `UPDATE shared_user_grants SET version=2,desired_present=0,linked=0 WHERE id='alice'`); err != nil {
		t.Fatal(err)
	}
	if err := s.Reply(ctx, "node", "task.result", good); err != nil {
		t.Fatal(err)
	}
	var observed, meters int
	if err := s.db.QueryRowContext(ctx, `SELECT (SELECT count(*) FROM shared_user_grants WHERE observed_version=1 AND observed_present=1),
 (SELECT count(*) FROM singbox_grant_meters WHERE active=1)`).Scan(&observed, &meters); err != nil || observed != 1 || meters != 2 {
		t.Fatalf("observed=%d metered=%d: %v", observed, meters, err)
	}
	newest := claimSingboxFixture(t, s, "sync").Engine.SingboxUsers
	if len(newest.Changes) != 1 || newest.Changes[0].Action != "revoke" || newest.Changes[0].Version != 2 {
		t.Fatal("latest revocation was not dispatched")
	}
}

func TestSingboxSharedTailSettlement(t *testing.T) {
	s := singboxDispatchFixture(t)
	ctx := t.Context()
	apply := func(d *v1.TaskDispatch, state string, grants []*v1.EngineSingboxGrantState, counters []*v1.EngineSingboxCounter) {
		t.Helper()
		reply := singboxFixtureReply(d, &v1.EngineSingboxBatchResult{State: state, Grants: grants, Counters: counters})
		if err := s.Reply(ctx, "node", "task.result", reply); err != nil {
			t.Fatal(err)
		}
	}
	d := claimSingboxFixture(t, s, "sync")
	apply(d, "applied", singboxFixtureStates(d.Engine.SingboxUsers.Changes), nil)
	cred, base := uint64(1), d.Engine.Revision
	when := time.Now().Add(time.Second)
	const replacement = "22222222222222222222222222222222"
	charge := func(node, epoch string, sampled time.Time, up, down uint64) {
		t.Helper()
		sample := &v1.TelemetryFull{Sequence: 1, SampledAt: sampled, UserTraffic: []*v1.TelemetryEngineUserTraffic{{EngineID: "sing", ServiceID: "shared", GrantID: "alice", Version: 1, EngineRevision: &base, CredentialVersion: &cred, Generation: epoch, Uplink: up, Downlink: down}}}
		if err := s.RecordServiceUsage(ctx, node, []*v1.TelemetryFull{sample}, 0); err != nil {
			t.Fatal(err)
		}
	}
	charge("other", singboxTestEpoch, when, 500, 500)
	charge("node", singboxTestEpoch, when, 100, 50)
	charge("node", singboxTestEpoch, when, 100, 50)
	charge("node", replacement, when.Add(time.Second), 4, 6) // new generation establishes a baseline
	charge("node", singboxTestEpoch, when.Add(2*time.Second), 1000, 1000)
	charge("node", replacement, when.Add(3*time.Second), 6, 9)
	if _, err := s.db.ExecContext(ctx, `UPDATE shared_user_grants SET version=2,desired_present=0,linked=0 WHERE id='alice'`); err != nil {
		t.Fatal(err)
	}
	d = claimSingboxFixture(t, s, "sync")
	apply(d, "rolled_back", singboxFixtureStates(d.Engine.SingboxUsers.Changes), nil)
	d = claimSingboxFixture(t, s, "collect")
	tail := &v1.EngineSingboxCounter{ServiceID: "shared", GrantID: "alice", CredentialVersion: cred, Generation: replacement, Uplink: 8, Downlink: 12}
	wrong := *tail
	wrong.ServiceID = "other"
	if err := s.Reply(ctx, "node", "task.result", singboxFixtureReply(d, &v1.EngineSingboxBatchResult{State: "collected", Counters: []*v1.EngineSingboxCounter{&wrong}})); !errors.Is(err, auth.ErrConflict) {
		t.Fatalf("tail with mismatched service accepted: %v", err)
	}
	// A failed history write must leave both the tail receipt and usage replayable.
	liveQuotaSQL(t, s, `ALTER TABLE member_traffic_hourly RENAME TO unavailable_traffic`)
	if err := s.Reply(ctx, "node", "task.result", singboxFixtureReply(d, &v1.EngineSingboxBatchResult{State: "collected", Counters: []*v1.EngineSingboxCounter{tail}})); err == nil {
		t.Fatal("history failure accepted a final receipt")
	}
	liveQuotaSQL(t, s, `ALTER TABLE unavailable_traffic RENAME TO member_traffic_hourly`)
	var before int64
	var final bool
	if err := s.db.QueryRowContext(ctx, `SELECT used_bytes,(SELECT final FROM singbox_grant_meters WHERE grant_id='alice' AND generation=?) FROM user_quotas WHERE user_id='viewer' AND kind='subscription'`, replacement).Scan(&before, &final); err != nil || before != 155 || final {
		t.Fatal("failed tail advanced quota or receipt", before, final, err)
	}
	assertTrafficBytes(t, s, "viewer", "subscription", trafficBytes{upload: 102, download: 53}, 0)
	apply(d, "collected", nil, []*v1.EngineSingboxCounter{tail})
	apply(d, "collected", nil, []*v1.EngineSingboxCounter{tail})
	var used, settled int
	if err := s.db.QueryRowContext(ctx, `SELECT used_bytes,(SELECT count(*) FROM singbox_grant_meters WHERE settled=1) FROM user_quotas WHERE user_id='viewer' AND kind='subscription'`).Scan(&used, &settled); err != nil || used != 160 || settled != 0 {
		t.Fatalf("usage=%d settled=%d before ack: %v", used, settled, err)
	}
	assertTrafficBytes(t, s, "viewer", "subscription", trafficBytes{upload: 104, download: 56}, 5)
	d = claimSingboxFixture(t, s, "settle")
	if len(d.Engine.SingboxUsers.Settled) != 1 || *d.Engine.SingboxUsers.Settled[0] != *tail {
		t.Fatal("settlement does not confirm the exact committed tail")
	}
	apply(d, "settled", nil, nil)
	if err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM singbox_grant_meters WHERE settled=1`).Scan(&settled); err != nil || settled != 1 {
		t.Fatalf("settlement was not persisted: %v", err)
	}
}

func TestSingboxSharedStoppedStartWaitsForGrants(t *testing.T) {
	s := singboxDispatchFixture(t)
	ctx := t.Context()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	target, err := s.readTarget(ctx, tx, "sing")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.ExecContext(ctx, `UPDATE engines SET status='stopped',run_intent='stopped' WHERE id='sing'`); err != nil {
		t.Fatal(err)
	}
	target.Command.RunIntent = "stopped"
	if err := s.writeTarget(ctx, tx, target, false); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	task, err := s.EngineAction(ctx, "admin", "sing", proxy.Action{Operation: "engine.start", IdempotencyKey: "start-shared", Confirm: true})
	if err != nil {
		t.Fatal(err)
	}
	grantBatch := claimSingboxFixture(t, s, "sync")
	if grantBatch.Engine.RunIntent != "stopped" || len(grantBatch.Engine.SingboxUsers.Changes) != 2 {
		t.Fatal("start overtook pending stopped grants")
	}
	result := singboxFixtureReply(grantBatch, &v1.EngineSingboxBatchResult{State: "applied", Grants: singboxFixtureStates(grantBatch.Engine.SingboxUsers.Changes)})
	if err := s.Reply(ctx, "node", "task.result", result); err != nil {
		t.Fatal(err)
	}
	start, err := s.ClaimEngineCapabilities(ctx, "node", []string{v1.EngineSingboxUserCapability, v1.EngineCapability}, false)
	if err != nil || start == nil || start.TaskID != task.ID || start.Operation != "engine.start" {
		t.Fatalf("stopped grants did not unblock the queued start: %v", err)
	}
}

func TestSingboxSharedRotationRollbackFinalizesUnobservedEpoch(t *testing.T) {
	s := singboxDispatchFixture(t)
	ctx := t.Context()
	d := claimSingboxFixture(t, s, "sync")
	result := singboxFixtureReply(d, &v1.EngineSingboxBatchResult{State: "applied", Grants: singboxFixtureStates(d.Engine.SingboxUsers.Changes)})
	if err := s.Reply(ctx, "node", "task.result", result); err != nil {
		t.Fatal(err)
	}
	sealed, err := s.sealEngine("shared-grant:alice", []byte(`{"username":"alice-new","password":"rotated"}`))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.ExecContext(ctx, `UPDATE shared_user_grants SET version=2,credential_version=2,credential_encrypted=?,next_check='' WHERE id='alice'`, sealed); err != nil {
		t.Fatal(err)
	}
	d = claimSingboxFixture(t, s, "sync")
	change := d.Engine.SingboxUsers.Changes[0]
	if len(d.Engine.SingboxUsers.Changes) != 1 || change.Action != "ensure" || change.CredentialVersion != 2 {
		t.Fatal("expected the rotation to carry the new credential")
	}
	rolledBack := &v1.EngineSingboxGrantState{ServiceID: change.ServiceID, GrantID: change.GrantID, Version: change.Version, CredentialVersion: change.CredentialVersion}
	if err := s.Reply(ctx, "node", "task.result", singboxFixtureReply(d, &v1.EngineSingboxBatchResult{State: "rolled_back", Grants: []*v1.EngineSingboxGrantState{rolledBack}})); err != nil {
		t.Fatal(err)
	}
	d = claimSingboxFixture(t, s, "collect")
	// The kernel was recreated and the user was revoked before Panel saw
	// this fresh epoch in an active report. Confirm it as an unknown gap.
	sample := &v1.EngineSingboxCounter{ServiceID: change.ServiceID, GrantID: change.GrantID, CredentialVersion: 1, Generation: "eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee", Uplink: 700, Downlink: 800}
	if err := s.Reply(ctx, "node", "task.result", singboxFixtureReply(d, &v1.EngineSingboxBatchResult{State: "collected", Counters: []*v1.EngineSingboxCounter{sample}})); err != nil {
		t.Fatal(err)
	}
	var accounted, gap, active int
	if err := s.db.QueryRowContext(ctx, `SELECT sum(accounted),sum(gap),sum(active) FROM singbox_grant_meters WHERE grant_id='alice'`).Scan(&accounted, &gap, &active); err != nil || accounted != 0 || gap != 2 || active != 0 {
		t.Fatalf("roll back left invalid meter state: accounted=%d gap=%d active=%d: %v", accounted, gap, active, err)
	}
	d = claimSingboxFixture(t, s, "settle")
	if d.Engine.SingboxUsers.Settled == nil || *d.Engine.SingboxUsers.Settled[0] != *sample {
		t.Fatal("unknown epoch was not settled exactly")
	}
	if err := s.Reply(ctx, "node", "task.result", singboxFixtureReply(d, &v1.EngineSingboxBatchResult{State: "settled"})); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.ExecContext(ctx, `UPDATE shared_user_grants SET next_check='' WHERE id='alice'`); err != nil {
		t.Fatal(err)
	}
	d = claimSingboxFixture(t, s, "sync")
	if len(d.Engine.SingboxUsers.Changes) != 1 || *d.Engine.SingboxUsers.Changes[0] != *change {
		t.Fatal("retry failed to respect the confirmed old-credential withdrawal")
	}
}

func TestSingboxSharedDispatchWakeup(t *testing.T) {
	s := singboxDispatchFixture(t)
	ctx := t.Context()
	start := time.Now()
	next := start.Add(3 * time.Second)
	if _, err := s.db.ExecContext(ctx, `UPDATE shared_user_grants SET next_check=? WHERE engine_id='sing'`, at(next)); err != nil {
		t.Fatal(err)
	}
	if due, err := s.NextAgentTaskDeadline(ctx, "node", start); err != nil || !due.Equal(next) {
		t.Fatalf("expected sing-box quota wakeup, got %s: %v", due, err)
	}
	d := claimSingboxFixture(t, s, "sync")
	inspectDue := start.Add(time.Second)
	if _, err := s.db.ExecContext(ctx, `UPDATE singbox_user_jobs SET next_check=? WHERE task_id=?`, at(inspectDue), d.TaskID); err != nil {
		t.Fatal(err)
	}
	if due, err := s.NextAgentTaskDeadline(ctx, "node", start); err != nil || !due.Equal(inspectDue) {
		t.Fatalf("expected mutation inspection wakeup, got %s: %v", due, err)
	}
}
