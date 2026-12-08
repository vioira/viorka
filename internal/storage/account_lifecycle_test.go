package storage

import (
	"database/sql"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/vioira/viorka/internal/auth"
	"github.com/vioira/viorka/internal/subscription"
)

func TestAccountRestoreAndPermanentDeletion(t *testing.T) {
	s := testStore(t)
	ctx := t.Context()
	if _, err := s.db.ExecContext(ctx, `INSERT INTO users(id,username,email,password_hash,role,created_at) VALUES('ops','ops','ops@example.com','hash','operator',?)`, now()); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteDisabledAccount(ctx, "admin", "ops"); !errors.Is(err, auth.ErrConflict) {
		t.Fatalf("deleted active operator: %v", err)
	}
	if err := s.RemoveAccount(ctx, "admin", "ops"); err != nil {
		t.Fatal(err)
	}
	rows, err := s.Accounts(ctx, 10, "admin")
	if err != nil || len(rows) != 1 || rows[0].Status != "disabled" {
		t.Fatalf("disabled accounts: %+v %v", rows, err)
	}
	if err := s.RestoreAccount(ctx, "admin", "ops"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.UserByName(ctx, "ops"); err != nil {
		t.Fatal(err)
	}
	if err := s.RemoveAccount(ctx, "admin", "ops"); err != nil {
		t.Fatal(err)
	}
	sub, err := s.OnboardMember(ctx, "admin", subscription.MemberOnboardRequest{Username: "customer", Subscription: &subscription.MemberOnboardSubscription{Activate: true}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.ExecContext(ctx, `UPDATE subscriptions SET owner_id='ops' WHERE user_id=?`, sub.Member.ID); err != nil {
		t.Fatal(err)
	}
	if err = s.DeleteDisabledAccount(ctx, "admin", "ops"); !errors.Is(err, auth.ErrAccountOwnsSubscriptions) {
		t.Fatalf("deleted account owning subscriptions: %v", err)
	}
	if total, err := s.TransferSubscriptionOwners(ctx, "admin", "ops", "admin"); err != nil || total != 1 {
		t.Fatalf("transfer subscriptions: %d %v", total, err)
	}
	if err := s.DeleteDisabledAccount(ctx, "admin", "ops"); err != nil {
		t.Fatal(err)
	}
	if err := s.RestoreAccount(ctx, "admin", "ops"); !errors.Is(err, auth.ErrConflict) {
		t.Fatalf("restored deleted account: %v", err)
	}
	if _, err = s.OnboardMember(ctx, "admin", subscription.MemberOnboardRequest{Username: "ops"}); err != nil {
		t.Fatal(err)
	}
}

func TestDisabledMemberDeletionAndProfileVersion(t *testing.T) {
	s := testStore(t)
	ctx := t.Context()
	created, err := s.OnboardMember(ctx, "admin", subscription.MemberOnboardRequest{Username: "old", Subscription: &subscription.MemberOnboardSubscription{Activate: true}})
	if err != nil {
		t.Fatal(err)
	}
	m := created.Member
	in := subscription.MemberProfileRequest{Version: m.Version, Username: "new", Email: "new@example.com"}
	m, err = s.UpdateMemberProfile(ctx, "admin", m.ID, in)
	if err != nil || m.Username != "new" || m.Email != in.Email {
		t.Fatal(m, err)
	}
	if _, err = s.UpdateMemberProfile(ctx, "admin", m.ID, in); !errors.Is(err, auth.ErrConflict) {
		t.Fatal(err)
	}
	if err = s.DeleteDisabledMember(ctx, "admin", m.ID, m.Version); !errors.Is(err, auth.ErrConflict) {
		t.Fatal(err)
	}
	if err = s.SetMemberDisabled(ctx, "admin", m.ID, m.Version, true); err != nil {
		t.Fatal(err)
	}
	if err = s.DeleteDisabledMember(ctx, "admin", m.ID, m.Version+1); err != nil {
		t.Fatal(err)
	}
	if _, err = s.MemberDetail(ctx, "admin", m.ID); !errors.Is(err, auth.ErrNotFound) {
		t.Fatal(err)
	}
	if err = s.SetMemberDisabled(ctx, "admin", m.ID, m.Version+2, false); !errors.Is(err, auth.ErrNotFound) {
		t.Fatal(err)
	}
	if _, err = s.OnboardMember(ctx, "admin", subscription.MemberOnboardRequest{Username: "new"}); err != nil {
		t.Fatal(err)
	}
}

func TestLoginIPRetentionAndTouchThrottle(t *testing.T) {
	s := testStore(t)
	ctx := t.Context()
	if err := s.SaveSession(ctx, "sess", auth.Session{User: auth.User{ID: "admin", PasswordHash: "not-used"}, ExpiresAt: time.Now().Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	for i := range 104 {
		m := auth.LoginMetadata{IP: fmt.Sprintf("192.0.2.%d", i+1)}
		if err := s.TouchSession(ctx, "sess", m); err != nil {
			t.Fatal(err)
		}
		var before, after string
		get := func(out *string) {
			if err := s.db.QueryRowContext(ctx, `SELECT last_active_at FROM login_history WHERE token_hash='sess'`).Scan(out); err != nil {
				t.Fatal(err)
			}
		}
		get(&before)
		if err := s.TouchSession(ctx, "sess", m); err != nil {
			t.Fatal(err)
		}
		get(&after)
		if before != after {
			t.Fatalf("duplicate touch for %s", m.IP)
		}
	}
	var count int
	if err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM login_ips`).Scan(&count); err != nil || count != 100 {
		t.Fatal(count, err)
	}
}

func TestMemberSummaryWithoutSecretsAndScopedExportFence(t *testing.T) {
	s, edit := publishedSubscriptionFixture(t)
	ctx := t.Context()
	sub, _, err := createTestSub(ctx, s, "admin", edit)
	if err != nil {
		t.Fatal(err)
	}
	clock := time.Now()
	fingerprint := func() [32]byte {
		t.Helper()
		tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback()
		fingerprint, err := s.subscriptionFingerprint(ctx, tx, sub.ID, clock)
		if err != nil {
			t.Fatal(err)
		}
		return fingerprint
	}
	initial := fingerprint()
	if _, err := s.db.ExecContext(ctx, `INSERT INTO subscription_accesses(subscription_id,at,user_agent,rule_id,format,result) VALUES(?,?,'test','','mihomo','ok')`, sub.ID, now()); err != nil {
		t.Fatal(err)
	}
	if fingerprint() != initial {
		t.Fatal("access logging invalidated export")
	}
	if _, err := s.db.ExecContext(ctx, `UPDATE subscription_templates SET version=version+1 WHERE id='mihomo'`); err != nil {
		t.Fatal(err)
	}
	if fingerprint() == initial {
		t.Fatal("template change passed render fence")
	}
	if _, err := s.db.ExecContext(ctx, `UPDATE engine_targets SET credential_encrypted='intentionally unreadable'`); err != nil {
		t.Fatal(err)
	}
	summary, err := s.Members(ctx, "admin", subscription.MemberListQuery{Limit: 10})
	if err != nil || len(summary.Items) != 1 || summary.Items[0].ServiceAvailable != len(edit.Services) {
		t.Fatal(summary, err)
	}
}

func checkSingleMemberAvailability(t *testing.T, s *Store, available bool) {
	t.Helper()
	page, err := s.Members(t.Context(), "admin", subscription.MemberListQuery{Limit: 10})
	if err != nil || len(page.Items) != 1 || (page.Items[0].ServiceAvailable == 1) != available || page.Items[0].ServiceTotal != 1 {
		t.Fatalf("member service availability %v, got %+v: %v", available, page, err)
	}
}

func TestMemberRelayMetadataAfterUpgradeAndMappingChange(t *testing.T) {
	s, r, edit := relayFixture(t)
	ctx := t.Context()
	task, err := s.PublishRelay(ctx, "admin", r.ID, reviewRelay(r, "first"))
	if err != nil {
		t.Fatal(err)
	}
	replyRelay(t, s, task.ID, 1, "running")
	r, err = s.RelayRoute(ctx, "admin", r.ID)
	if err != nil {
		t.Fatal(err)
	}
	passPublicProbe(t, s, r)
	edit.Services = []subscription.ServiceRef{{NodeID: "other", EngineID: "realm", ServiceID: r.ID}}
	if _, _, err := createTestSub(ctx, s, "admin", edit); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{`UPDATE engine_targets SET export_metadata=''`, `UPDATE engine_operations SET export_metadata=''`} {
		if _, err = s.db.ExecContext(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	if err = s.backfillExportMetadata(ctx); err != nil {
		t.Fatal(err)
	}
	// Prove both the landing and Realm summary paths consume only metadata.
	for _, q := range []string{`UPDATE engine_targets SET command_encrypted='not decryptable',credential_encrypted='not decryptable'`, `UPDATE engine_operations SET command_encrypted='not decryptable',credential_encrypted='not decryptable'`} {
		if _, err = s.db.ExecContext(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	checkSingleMemberAvailability(t, s, true)
	if _, err = s.db.ExecContext(ctx, `UPDATE port_allocations SET state='inactive' WHERE id='fixture-public'`); err != nil {
		t.Fatal(err)
	}
	checkSingleMemberAvailability(t, s, false)
}

func TestMemberSummaryDisabledOrRemovedSharedService(t *testing.T) {
	f := publishedSharedDispatch(t)
	ctx := t.Context()
	if _, err := f.enroll(ctx, "alice"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.db.ExecContext(ctx, `INSERT INTO subscription_restore_engines(engine_id,restored_at,state) VALUES('xray',?,'pending')`, now()); err != nil {
		t.Fatal(err)
	}
	if err := f.store.SetMemberDisabled(ctx, "admin", "alice", 1, true); err != nil {
		t.Fatal(err)
	}
	check := func(want string) {
		t.Helper()
		d, err := f.store.MemberDetail(ctx, "admin", "alice")
		if err != nil || d.Subscription.Services[0].Status != want {
			t.Fatal(d, err)
		}
		list, err := f.store.Members(ctx, "admin", subscription.MemberListQuery{Limit: 10})
		if err != nil || len(list.Items) != 1 || list.Items[0].ServiceAttention != 1 {
			t.Fatal(list, err)
		}
	}
	check("unavailable")
	if _, err := f.store.db.ExecContext(ctx, `UPDATE engine_targets SET public_snapshot='{"services":[]}' WHERE engine_id='xray'; UPDATE engine_drafts SET services_json='[]' WHERE engine_id='xray'`); err != nil {
		t.Fatal(err)
	}
	check("invalid")
}
