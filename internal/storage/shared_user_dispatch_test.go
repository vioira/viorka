package storage

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/vioira/viorka/internal/auth"
	"github.com/vioira/viorka/internal/proxy"
	"github.com/vioira/viorka/internal/subscription"
	v1 "github.com/vioira/viorka/protocol/v1"
)

type sharedDispatchFixture struct {
	store   *Store
	service subscription.ServiceRef
	draft   proxy.Draft
}

func publishedSharedDispatch(t *testing.T) sharedDispatchFixture {
	t.Helper()
	ctx := t.Context()
	s := engineFixture(t)
	if err := s.Online(ctx, "node", v1.Hello{OS: "linux", Arch: "amd64", Capabilities: []string{v1.EngineCapability, v1.EngineUserCapability}}); err != nil {
		t.Fatal(err)
	}
	service := sampleService("shared", 8443)
	service.SharedUsers = true
	draft := saveEngine(t, s, "xray", proxy.Draft{Services: []proxy.Service{service}})
	task, err := s.reviewedAction(ctx, "admin", "xray", proxy.Action{Operation: "engine.apply", DraftVersion: draft.Version, IdempotencyKey: "publish-shared", Confirm: true})
	if err != nil {
		t.Fatal(err)
	}
	d, err := s.ClaimEngineCapabilities(ctx, "node", []string{v1.EngineCapability, v1.EngineUserCapability}, false)
	if err != nil || d == nil || d.TaskID != task.ID {
		t.Fatal("missing base engine publication", err)
	}
	replyEngine(t, s, d, "running")
	return sharedDispatchFixture{s, subscription.ServiceRef{NodeID: "node", EngineID: "xray", ServiceID: service.ID}, draft}
}

func sharedTestAllocation() auth.AllocationInput {
	return auth.AllocationInput{RelayQuota: auth.QuotaConfig{ResetDay: 1}, SubscriptionQuota: auth.QuotaConfig{ResetDay: 1}}
}

func (f sharedDispatchFixture) enroll(ctx context.Context, user string) (string, error) {
	edit := subscription.Edit{Name: user, Port: 7890, RuleIDs: []string{subscription.Generic}, Services: []subscription.ServiceRef{f.service}}
	sub, _, err := createTestMember(ctx, f.store, "admin", user, user, sharedTestAllocation(), &edit)
	return sub.ID, err
}

func (f sharedDispatchFixture) claim(t *testing.T, action string) *v1.TaskDispatch {
	t.Helper()
	d, err := f.store.ClaimEngineCapabilities(t.Context(), "node", []string{v1.EngineCapability, v1.EngineUserCapability}, false)
	if err != nil {
		t.Fatal(err)
	}
	if action == "" {
		if d != nil {
			t.Fatalf("unexpected queued task %s", d.Operation)
		}
		return nil
	}
	if d == nil || d.Operation != v1.EngineUserOperation || d.Engine == nil || d.Engine.UserChange == nil || d.Engine.UserChange.Action != action {
		t.Fatalf("expected shared user %s", action)
	}
	if (d.Engine.UserChange.Uuid != "") != (action == "ensure") {
		t.Fatal("incorrect credential scope")
	}
	return d
}

func sharedSuccess(d *v1.TaskDispatch) v1.TaskReply {
	c := d.Engine.UserChange
	return v1.TaskReply{TaskID: d.TaskID, ResourceID: d.ResourceID, Attempt: *d.Attempt, State: "succeeded",
		Engine: &v1.EngineResult{Name: "xray", Version: d.Engine.Version, Revision: d.Engine.Revision, Status: "running",
			UserState: &v1.EngineUserState{GrantID: c.GrantID, ServiceID: c.ServiceID, Version: c.Version, Present: c.Action == "ensure"}}}
}

func (f sharedDispatchFixture) checkObservation(t *testing.T, grant string, version, base uint64, present bool) {
	t.Helper()
	var obsVersion, obsBase uint64
	var obsPresent bool
	if err := f.store.db.QueryRowContext(t.Context(), `SELECT observed_version,observed_revision,observed_present FROM shared_user_grants WHERE id=?`, grant).Scan(&obsVersion, &obsBase, &obsPresent); err != nil {
		t.Fatal(err)
	}
	if version != obsVersion || base != obsBase || present != obsPresent {
		t.Fatalf("observed version %d, base %d, present %t; wanted %d, %d, %t", obsVersion, obsBase, obsPresent, version, base, present)
	}
}

func TestSharedDispatchInspectAfterUncertainMutation(t *testing.T) {
	for _, lost := range []bool{false, true} {
		name := "failed mutation requires repair"
		if lost {
			name = "lost acknowledgment of applied mutation"
		}
		t.Run(name, func(t *testing.T) {
			ctx := t.Context()
			f := publishedSharedDispatch(t)
			if _, err := f.enroll(ctx, "alice"); err != nil {
				t.Fatal(err)
			}
			initial := f.claim(t, "ensure")
			c := initial.Engine.UserChange
			if lost {
				// Advance the persisted deadline, then run the same expiry path as the scheduler.
				if _, err := f.store.db.ExecContext(ctx, `UPDATE tasks SET deadline_at=? WHERE id=?`, at(time.Now().Add(-time.Second)), initial.TaskID); err != nil {
					t.Fatal(err)
				}
				if err := f.store.Expire(ctx); err != nil {
					t.Fatal(err)
				}
			} else {
				r := sharedSuccess(initial)
				r.State, r.ErrorCode = "failed", "engine_result_unknown"
				r.Engine.UserState, r.Engine.ErrorCode = nil, r.ErrorCode
				if err := f.store.Reply(ctx, "node", "task.result", r); err != nil {
					t.Fatal(err)
				}
			}
			f.checkObservation(t, c.GrantID, 0, 0, false)
			// Make the scheduled inspection due without a wall-clock sleep.
			if _, err := f.store.db.ExecContext(ctx, `UPDATE shared_user_grants SET next_check='' WHERE id=?`, c.GrantID); err != nil {
				t.Fatal(err)
			}
			inspection := f.claim(t, "inspect")
			if inspection.TaskID == initial.TaskID || inspection.Engine.UserChange.GrantID != c.GrantID || inspection.Engine.UserChange.Version != c.Version {
				t.Fatal("inspection did not target the uncertain identity and version")
			}
			if err := f.store.Reply(ctx, "node", "task.result", sharedSuccess(initial)); err != nil {
				t.Fatal(err)
			}
			f.checkObservation(t, c.GrantID, 0, 0, false)
			if lost {
				replyUserState(t, f.store, inspection, c.Version, true)
			} else {
				replyUserState(t, f.store, inspection, 0, false)
				retry := f.claim(t, "ensure")
				if retry.TaskID == initial.TaskID || *retry.Engine.UserChange != *c {
					t.Fatal("repair did not retry the same desired identity after confirmed absence")
				}
				replyUserState(t, f.store, retry, c.Version, true)
			}
			f.checkObservation(t, c.GrantID, c.Version, initial.Engine.Revision, true)
			f.claim(t, "")
		})
	}
}

func TestSharedDispatchReplyFences(t *testing.T) {
	ctx := t.Context()
	f := publishedSharedDispatch(t)
	sub, err := f.enroll(ctx, "alice")
	if err != nil {
		t.Fatal(err)
	}
	first := f.claim(t, "ensure")
	c := first.Engine.UserChange
	for _, tc := range []struct {
		name, node string
		mutate     func(*v1.TaskReply)
		want       error
	}{
		{"node", "other", func(*v1.TaskReply) {}, auth.ErrNotFound},
		{"engine", "node", func(r *v1.TaskReply) { r.ResourceID = "sing" }, auth.ErrConflict},
		{"attempt", "node", func(r *v1.TaskReply) { r.Attempt++ }, auth.ErrConflict},
		{"base revision", "node", func(r *v1.TaskReply) { r.Engine.Revision++ }, auth.ErrInvalid},
		{"grant", "node", func(r *v1.TaskReply) { r.Engine.UserState.GrantID = auth.Random() }, auth.ErrInvalid},
		{"service", "node", func(r *v1.TaskReply) { r.Engine.UserState.ServiceID = "another" }, auth.ErrInvalid},
		{"grant version", "node", func(r *v1.TaskReply) { r.Engine.UserState.Version++ }, auth.ErrInvalid},
		{"wrong state", "node", func(r *v1.TaskReply) { r.Engine.UserState.Present = false }, auth.ErrInvalid},
		{"not durable", "node", func(r *v1.TaskReply) { r.Engine.UserState.PersistencePending = true }, auth.ErrInvalid},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := sharedSuccess(first)
			tc.mutate(&r)
			if err := f.store.Reply(ctx, tc.node, "task.result", r); !errors.Is(err, tc.want) {
				t.Fatalf("mismatched response returned %v, want %v", err, tc.want)
			}
			f.checkObservation(t, c.GrantID, 0, 0, false)
		})
	}
	ack := v1.TaskReply{TaskID: first.TaskID, ResourceID: first.ResourceID, Attempt: *first.Attempt, State: "accepted"}
	if err := f.store.Reply(ctx, "node", "task.ack", ack); err != nil {
		t.Fatal(err)
	}
	f.checkObservation(t, c.GrantID, 0, 0, false)
	if err := f.store.RotateSharedGrant(ctx, "admin", sub, first.ResourceID, c.ServiceID, int64(c.Version)); err != nil {
		t.Fatal(err)
	}
	// The Agent may have completed version one despite the missing result. Its
	// lease stops blocking newer work while the old result is still in flight.
	if _, err := f.store.db.ExecContext(ctx, `UPDATE tasks SET lease_until=? WHERE id=?`, at(time.Now().Add(-time.Second)), first.TaskID); err != nil {
		t.Fatal(err)
	}
	rotated := f.claim(t, "ensure")
	next := rotated.Engine.UserChange
	if next.GrantID != c.GrantID || next.Version != c.Version+1 || next.Uuid == c.Uuid {
		t.Fatal("rotation did not queue an independent credential version")
	}
	replyUserState(t, f.store, rotated, next.Version, true)
	replyUserState(t, f.store, first, c.Version, true)
	if err := f.store.Reply(ctx, "node", "task.ack", ack); err != nil {
		t.Fatal(err)
	}
	f.checkObservation(t, c.GrantID, next.Version, rotated.Engine.Revision, true)
	f.claim(t, "")
}

func TestSharedDispatchCapabilityDowngrade(t *testing.T) {
	ctx := t.Context()
	f := publishedSharedDispatch(t)
	if _, err := f.enroll(ctx, "alice"); err != nil {
		t.Fatal(err)
	}
	if d, err := f.store.ClaimEngineCapabilities(ctx, "node", []string{v1.EngineCapability}, false); err != nil || d != nil {
		t.Fatal("session without user management received a grant", err)
	}
	h := v1.Hello{OS: "linux", Arch: "amd64", Capabilities: []string{v1.EngineCapability}}
	if err := f.store.Online(ctx, "node", h); err != nil {
		t.Fatal(err)
	}
	f.claim(t, "")
	h.Capabilities = append(h.Capabilities, v1.EngineUserCapability)
	if err := f.store.Online(ctx, "node", h); err != nil {
		t.Fatal(err)
	}
	d := f.claim(t, "ensure")
	if *d.Attempt != 1 {
		t.Fatal("downgraded Agent consumed the queued attempt")
	}
	replyUserState(t, f.store, d, d.Engine.UserChange.Version, true)
}

func (f sharedDispatchFixture) checkIntent(t *testing.T, want v1.EngineUserChange) string {
	t.Helper()
	var ciphertext, digest string
	if err := f.store.db.QueryRowContext(t.Context(), `SELECT desired_json,sha256 FROM config_revisions WHERE node_id='node' AND resource_kind='shared_user' AND resource_id=? AND revision=?`, want.GrantID, want.Version).Scan(&ciphertext, &digest); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(ciphertext, want.GrantID) || want.Uuid != "" && strings.Contains(ciphertext, want.Uuid) {
		t.Fatal("plaintext in stored intent")
	}
	raw, err := f.store.openEngine("shared-intent:"+want.GrantID, ciphertext)
	if err != nil {
		t.Fatal(err)
	}
	hash := sha256.Sum256(raw)
	if hex.EncodeToString(hash[:]) != digest {
		t.Fatal("intent digest does not match the immutable encrypted payload")
	}
	var observed v1.EngineUserChange
	if err := json.Unmarshal(raw, &observed); err != nil || observed != want {
		t.Fatal("recorded intent does not contain the dispatched action, scope, version and credential")
	}
	if want.Action == "revoke" && bytes.Contains(raw, []byte(`"uuid"`)) {
		t.Fatal("revocation intent retained a credential")
	}
	return ciphertext
}

func TestSharedDispatchConcurrentEnrollment(t *testing.T) {
	ctx := t.Context()
	f := publishedSharedDispatch(t)
	start := make(chan struct{})
	errs := make(chan error, 2)
	for _, user := range []string{"alice", "bob"} {
		go func() {
			<-start
			_, err := f.enroll(ctx, user)
			errs <- err
		}()
	}
	close(start)
	for range 2 {
		if err := <-errs; err != nil {
			t.Fatal(err)
		}
	}
	// Simultaneous dispatch requests must not lease the same identity twice.
	type claimResult struct {
		dispatch *v1.TaskDispatch
		err      error
	}
	start = make(chan struct{})
	claims := make(chan claimResult, 2)
	for range 2 {
		go func() {
			<-start
			d, err := f.store.ClaimEngineCapabilities(ctx, "node", []string{v1.EngineCapability, v1.EngineUserCapability}, false)
			claims <- claimResult{d, err}
		}()
	}
	close(start)
	var active *v1.TaskDispatch
	for range 2 {
		r := <-claims
		if r.err != nil {
			t.Fatal(r.err)
		}
		if r.dispatch != nil {
			if active != nil {
				t.Fatal("overlapping leases on the same node")
			}
			active = r.dispatch
		}
	}
	if active == nil {
		t.Fatal("concurrent dispatch did not lease a task")
	}
	users := map[string]v1.EngineUserChange{}
	intents := map[string]string{}
	for i := 0; i < 2; i++ {
		if i == 1 {
			active = f.claim(t, "ensure")
		}
		c := active.Engine.UserChange
		if c == nil || c.Action != "ensure" || c.Uuid == "" {
			t.Fatal("enrollment returned an incomplete user change")
		}
		var user string
		if err := f.store.db.QueryRowContext(ctx, `SELECT user_id FROM shared_user_grants WHERE id=?`, c.GrantID).Scan(&user); err != nil {
			t.Fatal(err)
		}
		users[user] = *c
		intents[user] = f.checkIntent(t, *c)
		replyUserState(t, f.store, active, c.Version, true)
	}
	alice, bob := users["alice"], users["bob"]
	if alice.GrantID == "" || bob.GrantID == "" || alice.GrantID == bob.GrantID || alice.ServiceID != bob.ServiceID || alice.Uuid == bob.Uuid {
		t.Fatal("expected distinct identities on a shared service")
	}
	if _, err := f.store.RemoveMemberGrant(ctx, "admin", "alice", f.service.EngineID, f.service.ServiceID); err != nil {
		t.Fatal(err)
	}
	revoke := f.claim(t, "revoke")
	r := revoke.Engine.UserChange
	if r.GrantID != alice.GrantID || r.Version != alice.Version+1 || r.Uuid != "" {
		t.Fatal("unassigning Alice changed the wrong identity")
	}
	f.checkIntent(t, *r)
	replyUserState(t, f.store, revoke, r.Version, false)
	f.checkObservation(t, alice.GrantID, r.Version, revoke.Engine.Revision, false)
	f.checkObservation(t, bob.GrantID, bob.Version, revoke.Engine.Revision, true)
	for user, c := range users {
		if f.checkIntent(t, c) != intents[user] {
			t.Fatal("a later intent rewrote a previous immutable revision")
		}
	}
	f.claim(t, "")
}

func TestSharedDispatchSupersededBase(t *testing.T) {
	ctx := t.Context()
	f := publishedSharedDispatch(t)
	if _, err := f.enroll(ctx, "alice"); err != nil {
		t.Fatal(err)
	}
	first := f.claim(t, "ensure")
	c := first.Engine.UserChange
	if _, err := f.store.db.ExecContext(ctx, `UPDATE tasks SET lease_until=? WHERE id=?`, at(time.Now().Add(-time.Second)), first.TaskID); err != nil {
		t.Fatal(err)
	}
	f.draft.Services[0].Name = "new service name"
	updated := saveEngine(t, f.store, "xray", f.draft)
	task, err := f.store.reviewedAction(ctx, "admin", "xray", proxy.Action{Operation: "engine.apply", DraftVersion: updated.Version, IdempotencyKey: "updated-shared-base", Confirm: true})
	if err != nil {
		t.Fatal(err)
	}
	publication, err := f.store.ClaimEngineCapabilities(ctx, "node", []string{v1.EngineCapability, v1.EngineUserCapability}, false)
	if err != nil || publication == nil || publication.TaskID != task.ID || publication.Engine.Revision <= first.Engine.Revision {
		t.Fatal("new base publication was unavailable", err)
	}
	replyEngine(t, f.store, publication, "running")
	replyUserState(t, f.store, first, c.Version, true)
	f.checkObservation(t, c.GrantID, 0, 0, false)
	if _, err = f.store.db.ExecContext(ctx, `UPDATE shared_user_grants SET next_check='' WHERE id=?`, c.GrantID); err != nil {
		t.Fatal(err)
	}
	inspection := f.claim(t, "inspect")
	if inspection.Engine.Revision != publication.Engine.Revision || inspection.Engine.UserChange.Version != c.Version {
		t.Fatal("inspection did not target the new published base")
	}
	replyUserState(t, f.store, inspection, c.Version, true)
	f.checkObservation(t, c.GrantID, c.Version, publication.Engine.Revision, true)
	f.claim(t, "")
}
