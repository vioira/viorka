package storage

import (
	"database/sql"
	"errors"

	"github.com/vioira/viorka/internal/auth"
	"github.com/vioira/viorka/internal/subscription"
	"path/filepath"
	"strings"
	"testing"
)

func TestSnapshotPreservesAccountRetirements(t *testing.T) {
	ctx := t.Context()
	f := publishedSharedDispatch(t)
	s := f.store
	backup := func(name string) string {
		t.Helper()
		path := filepath.Join(t.TempDir(), name)
		if err := s.Backup(ctx, path); err != nil {
			t.Fatal(err)
		}
		return path
	}
	beforeMember := backup("before-member.db")
	for _, id := range []string{"former-member", "surviving-member"} {
		if _, err := f.enroll(ctx, id); err != nil {
			t.Fatal(err)
		}
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO passkeys(id,user_id,name,credential,created_at) VALUES('old-key','operator','old','{}','now'),('good-key','viewer','good','{}','now');
		INSERT INTO engine_node_grants(user_id,node_id,can_export) VALUES('operator','node',1);
		INSERT INTO member_tags(id,name,created_at) VALUES('tag','tag','now');
		INSERT INTO member_tag_bindings(user_id,tag_id,created_at) VALUES('former-member','tag','now');
		INSERT INTO member_traffic_hourly SELECT id,'subscription',1800000000,1,2,3,0,0,1,0,0,1800000010,0 FROM users WHERE role='member';
		UPDATE subscriptions SET owner_id='operator' WHERE user_id='surviving-member'`)
	if err != nil {
		t.Fatal(err)
	}
	beforeRetirement := backup("old.db")
	if _, err := s.TransferSubscriptionOwners(ctx, "admin", "operator", "admin"); err != nil {
		t.Fatal(err)
	}
	if err := s.RemoveAccount(ctx, "admin", "operator"); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteDisabledAccount(ctx, "admin", "operator"); err != nil {
		t.Fatal(err)
	}
	if err := s.SetMemberDisabled(ctx, "admin", "former-member", 1, true); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteDisabledMember(ctx, "admin", "former-member", 2); err != nil {
		t.Fatal(err)
	}
	assertNoTraffic(t, s, "former-member")
	// Reuse the freed name for another existing identity with its own password
	// and passkey. A username-based filter would damage either this user or the
	// historical operator, depending on which backup was restored.
	if _, err = s.db.ExecContext(ctx, `UPDATE users SET username='operator' WHERE id='viewer'`); err != nil {
		t.Fatal(err)
	}
	afterRetirement := backup("current.db")
	check := func(db *sql.DB, q string, want int) {
		t.Helper()
		var got int
		if err := db.QueryRowContext(ctx, q).Scan(&got); err != nil || got != want {
			t.Fatalf("%s: got %d, want %d: %v", q, got, want, err)
		}
	}
	for _, snapshot := range []string{beforeMember, beforeRetirement} {
		if s.postgres {
			if err := PrepareRestoredSnapshot(ctx, snapshot); err != nil {
				t.Fatal(err)
			}
			if err := s.RestorePostgresSnapshot(ctx, snapshot); err != nil {
				t.Fatal(err)
			}
		} else {
			if err := PreserveRestoreRevocations(ctx, snapshot, afterRetirement); err != nil {
				t.Fatal(err)
			}
			if err := PrepareRestoredSnapshot(ctx, snapshot); err != nil {
				t.Fatal(err)
			}
		}
		if err := ValidateSnapshot(ctx, snapshot); err != nil {
			t.Fatal(err)
		}
		afterRetirement = snapshot
		db, err := snapshotDB(snapshot, true)
		if err != nil {
			t.Fatal(err)
		}
		check(db, `SELECT count(*) FROM users WHERE id IN ('former-member','operator') AND username LIKE 'deleted:%' AND deleted_at!='' AND disabled=1 AND email=''`, 2)
		db.Close()
	}
	var db *sql.DB
	if s.postgres {
		db = s.db
	} else {
		db, err = snapshotDB(beforeRetirement, false)
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
	}
	check(db, `SELECT count(*) FROM users WHERE (id='operator' AND password_hash='') OR (id='former-member' AND password_hash IS NULL)`, 2)
	check(db, `SELECT count(*) FROM users WHERE id='viewer' AND username='viewer' AND password_hash='hash' AND disabled=0`, 1)
	check(db, `SELECT count(*) FROM passkeys WHERE user_id='viewer' AND id='good-key'`, 1)
	check(db, `SELECT count(*) FROM passkeys WHERE user_id='operator'`, 0)
	check(db, `SELECT count(*) FROM engine_node_grants WHERE user_id='operator'`, 0)
	check(db, `SELECT count(*) FROM member_tag_bindings WHERE user_id='former-member'`, 0)
	check(db, `SELECT count(*) FROM member_traffic_hourly WHERE user_id='former-member'`, 0)
	check(db, `SELECT count(*) FROM member_traffic_hourly WHERE user_id='surviving-member'`, 1)
	check(db, `SELECT count(*) FROM subscriptions WHERE user_id='former-member'`, 0)
	check(db, `SELECT count(*) FROM subscriptions WHERE user_id='surviving-member' AND owner_id='operator' AND token_hash IS NULL AND token_encrypted=''`, 1)
	check(db, `SELECT count(*) FROM shared_user_grants WHERE user_id IN ('former-member','surviving-member') AND linked=0 AND desired_present=0 AND credential_encrypted='' AND restore_pending=0 AND last_error='verify_restored_version'`, 2)
	recovered := s
	if !s.postgres {
		recovered = &Store{db: db, engineKey: s.engineKey}
	}
	detail, err := recovered.MemberDetail(ctx, "admin", "surviving-member")
	if err != nil || detail.Subscription == nil || !detail.Subscription.OwnerRetired {
		t.Fatal("missing ownership recovery action", err)
	}
	version := detail.Subscription.Version
	if _, err := recovered.RotateMemberSubscription(ctx, "admin", detail.ID, version, false); !errors.Is(err, subscription.ErrConflict) {
		t.Fatal("issued a link before explicit transfer", err)
	}
	if _, _, err := recovered.LockdownMemberSubscription(ctx, "admin", detail.ID, version); !errors.Is(err, subscription.ErrConflict) {
		t.Fatal("issued a link through lockdown before explicit transfer", err)
	}
	if _, err := recovered.ClaimRestoredMemberSubscription(ctx, "viewer", detail.ID, version); !errors.Is(err, subscription.ErrForbidden) {
		t.Fatal("viewer claimed restored owner", err)
	}
	if _, err := recovered.ClaimRestoredMemberSubscription(ctx, "admin", detail.ID, version-1); !errors.Is(err, auth.ErrConflict) {
		t.Fatal("stale version accepted", err)
	}
	detail, err = recovered.ClaimRestoredMemberSubscription(ctx, "admin", detail.ID, version)
	if err != nil || detail.Subscription.OwnerRetired || !detail.Subscription.Revoked || detail.Subscription.Version != version+1 {
		t.Fatal("explicit transfer failed or released an old token", err)
	}
	if _, err := recovered.ClaimRestoredMemberSubscription(ctx, "admin", detail.ID, version+1); !errors.Is(err, auth.ErrConflict) {
		t.Fatal("accepted claim on an active administrator's subscription", err)
	}
	check(db, `SELECT count(*) FROM audit_logs WHERE action='subscription.claim_restored' AND actor_id='admin'`, 1)
	check(db, `SELECT count(*) FROM subscriptions WHERE user_id='surviving-member' AND owner_id='admin' AND token_hash IS NULL`, 1)
}

func TestSnapshotRejectsRetiredLastAdministrator(t *testing.T) {
	ctx := t.Context()
	s := testStore(t)
	old := filepath.Join(t.TempDir(), "old.db")
	if err := s.Backup(ctx, old); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.ExecContext(ctx, `INSERT INTO users(id,username,role,password_hash,created_at) VALUES('current','current','admin','new','now')`); err != nil {
		t.Fatal(err)
	}
	if err := s.RemoveAccount(ctx, "current", "admin"); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteDisabledAccount(ctx, "current", "admin"); err != nil {
		t.Fatal(err)
	}
	live := filepath.Join(t.TempDir(), "live.db")
	if err := s.Backup(ctx, live); err != nil {
		t.Fatal(err)
	}
	if err := PreserveRestoreRevocations(ctx, old, live); err == nil || !strings.Contains(err.Error(), "no active administrator") {
		t.Fatal(err)
	}
	if _, err := s.UserByName(ctx, "current"); err != nil {
		t.Fatal(err)
	}
}
