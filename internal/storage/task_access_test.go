package storage

import (
	"errors"
	"testing"
	"time"

	"github.com/vioira/viorka/internal/auth"
	"github.com/vioira/viorka/internal/proxy"
	"github.com/vioira/viorka/internal/subscription"
	v1 "github.com/vioira/viorka/protocol/v1"
)

func TestExpirePreservesObservedForUnsentAndInspect(t *testing.T) {
	s := engineFixture(t)
	ctx := t.Context()
	inspect := actionEngine(t, s, "sing", "inspect", "engine.inspect", 0)
	queued, err := s.EngineAction(ctx, "admin", "xray", proxy.Action{Operation: "engine.stop", IdempotencyKey: "queued-stop", Confirm: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.Exec(`UPDATE tasks SET deadline_at=? WHERE id IN (?,?)`, at(time.Now().Add(-time.Minute)), inspect.TaskID, queued.ID); err != nil {
		t.Fatal(err)
	}
	due, err := s.nextTaskExpiry(ctx)
	if err != nil || !due.Before(time.Now()) {
		t.Fatal(due, err)
	}
	if err = s.Expire(ctx); err != nil {
		t.Fatal(err)
	}
	for _, engine := range []string{"xray", "sing"} {
		e := engineAt(t, s, engine)
		if e.Status != "installed" || e.ActiveTaskState != "" {
			t.Fatal(engine, e.Status, e.ActiveTaskState)
		}
	}
	for _, id := range []string{inspect.TaskID, queued.ID} {
		task, err := s.Task(ctx, id)
		if err != nil || task.State != "failed" {
			t.Fatal(task, err)
		}
	}
	due, err = s.nextTaskExpiry(ctx)
	if err != nil || !due.IsZero() {
		t.Fatal(due, err)
	}
}

func TestTaskCancelAndForceFinish(t *testing.T) {
	s := engineFixture(t)
	ctx := t.Context()
	q, err := s.CreateTask(ctx, "operator", "node", "read-only")
	if err != nil {
		t.Fatal(err)
	}
	if err = s.CancelTask(ctx, "viewer", q.ID, false); !errors.Is(err, proxy.ErrForbidden) {
		t.Fatal(err)
	}
	if err = s.CancelTask(ctx, "operator", q.ID, false); err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.Exec(`INSERT INTO tasks(id,node_id,task_type,idempotency_key,state,payload_json,attempt,created_at,updated_at,deadline_at) VALUES('update','node','agent.update','upgrade','accepted','{}',1,?,?,?)`, now(), now(), at(time.Now().Add(time.Hour))); err != nil {
		t.Fatal(err)
	}
	if err = s.CancelTask(ctx, "admin", "update", true); !errors.Is(err, auth.ErrConflict) {
		t.Fatal(err)
	}
	if _, err = s.db.Exec(`UPDATE tasks SET deadline_at=? WHERE id='update'`, at(time.Now().Add(-time.Minute))); err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.Exec(`UPDATE nodes SET agent_management_connected=1 WHERE id='node'`); err != nil {
		t.Fatal(err)
	}
	if err = s.CancelTask(ctx, "admin", "update", true); !errors.Is(err, auth.ErrConflict) {
		t.Fatal(err)
	}
	if _, err = s.db.Exec(`UPDATE nodes SET agent_management_connected=0 WHERE id='node'`); err != nil {
		t.Fatal(err)
	}
	if err = s.CancelTask(ctx, "operator", "update", true); !errors.Is(err, proxy.ErrForbidden) {
		t.Fatal(err)
	}
	if err = s.CancelTask(ctx, "admin", "update", true); err != nil {
		t.Fatal(err)
	}
	task, err := s.Task(ctx, "update")
	if err != nil || task.State != "failed" || task.ErrorCode != "update_result_unknown" || task.Result != nil {
		t.Fatal(task, err)
	}
	if busy, err := s.NodeHasUnfinishedTasks(ctx, "node"); err != nil || busy {
		t.Fatal(busy, err)
	}
	if _, err = s.db.Exec(`UPDATE tasks SET updated_at=?`, at(time.Now().Add(-100*24*time.Hour))); err != nil {
		t.Fatal(err)
	}
	if err = s.runDueCleanup(ctx, "tasks", time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Task(ctx, q.ID); !errors.Is(err, auth.ErrNotFound) {
		t.Fatal(err)
	}
	if _, err = s.Task(ctx, "update"); err != nil {
		t.Fatal("latest receipt missing", err)
	}
}

func TestEngineGrantRevocationAndRoleChecks(t *testing.T) {
	s := engineFixture(t)
	ctx := t.Context()
	if _, err := s.db.Exec(`INSERT INTO users(id,username,password_hash,role,created_at) VALUES('member','member',NULL,'member','now')`); err != nil {
		t.Fatal(err)
	}
	for _, g := range []proxy.Grant{{UserID: "member"}, {UserID: "viewer", CanManage: true}} {
		if err := s.SetEngineGrant(ctx, "admin", "node", g); !errors.Is(err, auth.ErrInvalid) {
			t.Fatal(g, err)
		}
	}
	if err := s.SetEngineGrant(ctx, "admin", "node", proxy.Grant{UserID: "viewer", CanExport: true}); err != nil {
		t.Fatal(err)
	}
	for _, ids := range [][2]string{{"node", ""}, {"", "viewer"}} {
		items, err := s.EngineGrants(ctx, "admin", ids[0], ids[1])
		if err != nil || len(items) != 1 || items[0].UserID != "viewer" || !items[0].CanExport {
			t.Fatal(items, err)
		}
	}
	if err := s.DeleteEngineGrant(ctx, "operator", "node", "viewer"); !errors.Is(err, proxy.ErrForbidden) {
		t.Fatal(err)
	}
	if err := s.DeleteEngineGrant(ctx, "admin", "node", "viewer"); err != nil {
		t.Fatal(err)
	}
	if err := engineAccess(ctx, s.db, "viewer", "node", false); !errors.Is(err, proxy.ErrForbidden) {
		t.Fatal(err)
	}
	var target string
	if err := s.db.QueryRow(`SELECT json_extract(summary_json,'$.user_id') FROM audit_logs WHERE action='engine.access.revoke'`).Scan(&target); err != nil || target != "viewer" {
		t.Fatal(target, err)
	}
}

func TestSubscriptionOwnershipTransferOnAdminDeparture(t *testing.T) {
	for _, action := range []string{"demote", "remove", "transfer"} {
		t.Run(action, func(t *testing.T) {
			s := testStore(t)
			ctx := t.Context()
			if _, err := s.db.Exec(`INSERT INTO users(id,username,password_hash,role,created_at) VALUES('next','next','hash','admin','now')`); err != nil {
				t.Fatal(err)
			}
			created, err := s.OnboardMember(ctx, "admin", subscription.MemberOnboardRequest{Username: "customer", Subscription: &subscription.MemberOnboardSubscription{Activate: true, Port: 7890}})
			if err != nil {
				t.Fatal(err)
			}
			var oldHash string
			if err = s.db.QueryRow(`SELECT token_hash FROM subscriptions WHERE id=?`, created.Member.Subscription.ID).Scan(&oldHash); err != nil {
				t.Fatal(err)
			}
			switch action {
			case "demote":
				err = s.ChangeRole(ctx, "next", "admin", "viewer")
			case "remove":
				err = s.RemoveAccount(ctx, "next", "admin")
			case "transfer":
				var count int64
				count, err = s.TransferSubscriptionOwners(ctx, "admin", "admin", "next")
				if count != 1 {
					t.Fatal(count, err)
				}
			}
			if err != nil {
				t.Fatal(err)
			}
			var owner, hash string
			var version int64
			if err = s.db.QueryRow(`SELECT owner_id,token_hash,version FROM subscriptions WHERE id=?`, created.Member.Subscription.ID).Scan(&owner, &hash, &version); err != nil || owner != "next" || hash != oldHash || version != created.Member.Subscription.Version+1 {
				t.Fatal(owner, version, err)
			}
			var rows int
			if err = s.db.QueryRow(`SELECT count(*) FROM audit_logs WHERE action='subscription.transfer' AND resource_id='admin' AND json_extract(summary_json,'$.recipient_id')='next'`).Scan(&rows); err != nil || rows != 1 {
				t.Fatal(rows, err)
			}
		})
	}
}

func TestCancellingQueuedGrantKeepsIntentAndRecoveryCanRestart(t *testing.T) {
	ctx := t.Context()
	f := publishedSharedDispatch(t)
	s := f.store
	if _, err := f.enroll(ctx, "customer"); err != nil {
		t.Fatal(err)
	}
	var queued, grant string
	if err := s.db.QueryRow(`SELECT t.id,j.grant_id FROM tasks t JOIN shared_user_jobs j ON j.task_id=t.id WHERE t.state='queued'`).Scan(&queued, &grant); err != nil {
		t.Fatal(err)
	}
	if err := s.CancelTask(ctx, "admin", queued, false); err != nil {
		t.Fatal(err)
	}
	f.checkObservation(t, grant, 0, 0, false)
	check := f.claim(t, "inspect")
	if check.TaskID == queued || check.Engine.UserChange.GrantID != grant {
		t.Fatal("lost desired identity", check.TaskID)
	}
	if err := s.CancelTask(ctx, "admin", check.TaskID, false); !errors.Is(err, auth.ErrConflict) {
		t.Fatal("in-flight inspect cancelled", err)
	}

	caps := []string{v1.EngineCapability, v1.EngineRecoveryCapability}
	if err := s.Online(ctx, "other", v1.Hello{OS: "linux", Arch: "amd64", Capabilities: caps}); err != nil {
		t.Fatal(err)
	}
	preview, err := s.StartManagedRecovery(ctx, "admin", "other", "sing-box", "first")
	if err != nil {
		t.Fatal(err)
	}
	if err = s.CancelTask(ctx, "admin", preview.ID, false); err != nil {
		t.Fatal(err)
	}
	if _, err = s.ConfirmManagedRecovery(ctx, "admin", "other", preview.ID); !errors.Is(err, proxy.ErrConflict) {
		t.Fatal("cancelled preview reusable", err)
	}
	next, err := s.StartManagedRecovery(ctx, "admin", "other", "sing-box", "second")
	if err != nil || next.ID == preview.ID {
		t.Fatal(next, err)
	}
}

func TestRevokingOwnerExportReconcilesPersonalGrant(t *testing.T) {
	ctx := t.Context()
	f := publishedSharedDispatch(t)
	s := f.store
	if err := s.SetEngineGrant(ctx, "admin", "node", proxy.Grant{UserID: "operator", CanExport: true}); err != nil {
		t.Fatal(err)
	}
	sub, err := f.enroll(ctx, "customer")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.Exec(`UPDATE subscriptions SET owner_id='operator' WHERE id=?`, sub); err != nil {
		t.Fatal(err)
	}
	dispatch := f.claim(t, "ensure")
	if err = s.Reply(ctx, "node", "task.result", sharedSuccess(dispatch)); err != nil {
		t.Fatal(err)
	}
	if err = s.DeleteEngineGrant(ctx, "admin", "node", "operator"); err != nil {
		t.Fatal(err)
	}
	// Desired revocation and the queued mutation are atomic. Only an Agent
	// result is allowed to clear our previous observation.
	var linked, desired, observed bool
	if err = s.db.QueryRow(`SELECT linked,desired_present,observed_present FROM shared_user_grants WHERE id=?`, dispatch.Engine.UserChange.GrantID).Scan(&linked, &desired, &observed); err != nil || linked || desired || !observed {
		t.Fatal(linked, desired, observed, err)
	}
	revoke := f.claim(t, "revoke")
	if revoke.Engine.UserChange.GrantID != dispatch.Engine.UserChange.GrantID {
		t.Fatal("revoked unrelated identity")
	}
}
