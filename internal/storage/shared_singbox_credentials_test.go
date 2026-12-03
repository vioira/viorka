package storage

import (
	"bytes"
	"encoding/base64"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/vioira/viorka/internal/proxy"
	v1 "github.com/vioira/viorka/protocol/v1"
)

func TestSingboxSharedCredentialProtocols(t *testing.T) {
	for _, tc := range []struct {
		name, protocol, method string
	}{
		{name: "vless"},
		{name: "hysteria2", protocol: "hysteria2"},
		{name: "tuic", protocol: "tuic"},
		{name: "http", protocol: "http"},
		{name: "socks5", protocol: "socks5"},
		{name: "ss-aes-128", protocol: "shadowsocks", method: "aes-128-gcm"},
		{name: "ss-aes-256", protocol: "shadowsocks", method: "aes-256-gcm"},
		{name: "ss-chacha20", protocol: "shadowsocks", method: "chacha20-ietf-poly1305"},
		{name: "ss2022-aes-128", protocol: "shadowsocks", method: "2022-blake3-aes-128-gcm"},
		{name: "ss2022-aes-256", protocol: "shadowsocks", method: "2022-blake3-aes-256-gcm"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			service := &v1.EngineService{SharedUsers: true, Protocol: tc.protocol, Method: tc.method}
			if size := v1.ShadowsocksKeySize(tc.method); size > 0 {
				service.Password = base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{0xfb}, size))
			}
			first, err := newSingboxSharedCredential(service)
			if err != nil {
				t.Fatal(err)
			}
			second, err := newSingboxSharedCredential(service)
			if err != nil {
				t.Fatal(err)
			}
			if !v1.ValidSingboxSharedCredentials(service, &v1.EngineSingboxGrantChange{
				Username: first.Username, Password: first.Password, Uuid: first.UUID,
			}) {
				t.Fatal("generated credential does not match the published service")
			}
			if (first.Password != "" && first.Password == second.Password) || (first.UUID != "" && first.UUID == second.UUID) ||
				(first.Username != "" && first.Username == second.Username) {
				t.Fatal("personal credential was reused")
			}
			if service.Password != "" && strings.Contains(first.Password, service.Password) {
				t.Fatal("service identity key was included in stored personal material")
			}
		})
	}
	for _, service := range []*v1.EngineService{
		nil,
		{Protocol: "http"},
		{SharedUsers: true, Protocol: "udp"},
		{SharedUsers: true, Protocol: "shadowsocks", Method: "2022-blake3-chacha20-poly1305"},
	} {
		if credential, err := newSingboxSharedCredential(service); !errors.Is(err, proxy.ErrInvalid) || credential != (singboxSharedCredential{}) {
			t.Fatal("generated credentials for an unsupported shared service")
		}
	}
}

func TestSharedCredentialVersionLifecycle(t *testing.T) {
	ctx := t.Context()
	f := publishedSharedDispatch(t)
	subID, err := f.enroll(ctx, "alice")
	if err != nil {
		t.Fatal(err)
	}
	apply := func(action string) *v1.EngineUserChange {
		t.Helper()
		dispatch := f.claim(t, action)
		if err := f.store.Reply(ctx, "node", "task.result", sharedSuccess(dispatch)); err != nil {
			t.Fatal(err)
		}
		return dispatch.Engine.UserChange
	}
	first := apply("ensure")
	check := func(version, credentialVersion int64) string {
		t.Helper()
		var gotVersion, gotCredential int64
		var encrypted string
		if err := f.store.db.QueryRowContext(ctx, `SELECT version,credential_version,credential_encrypted FROM shared_user_grants WHERE id=?`, first.GrantID).
			Scan(&gotVersion, &gotCredential, &encrypted); err != nil {
			t.Fatal(err)
		}
		if gotVersion != version || gotCredential != credentialVersion {
			t.Fatalf("intent version %d and credential version %d, wanted %d and %d", gotVersion, gotCredential, version, credentialVersion)
		}
		return encrypted
	}
	sealed := check(1, 1)
	setExpiry := func(expires string) {
		t.Helper()
		if _, err := f.store.db.ExecContext(ctx, `UPDATE user_quotas SET expires_at=? WHERE user_id='alice' AND kind='subscription'`, expires); err != nil {
			t.Fatal(err)
		}
		if _, err := f.store.db.ExecContext(ctx, `UPDATE shared_user_grants SET next_check='' WHERE id=?`, first.GrantID); err != nil {
			t.Fatal(err)
		}
	}
	setExpiry(time.Now().UTC().AddDate(0, 0, -1).Format(time.DateOnly))
	apply("revoke")
	if check(2, 1) != sealed {
		t.Fatal("quota expiration replaced the stored credential")
	}
	setExpiry("")
	if apply("ensure").Uuid != first.Uuid || check(3, 1) != sealed {
		t.Fatal("quota recovery replaced the stored credential")
	}
	if err := f.store.RotateSharedGrant(ctx, "admin", subID, f.service.EngineID, f.service.ServiceID, 3); err != nil {
		t.Fatal(err)
	}
	rotated := apply("ensure")
	if rotated.Uuid == first.Uuid || check(4, 2) == sealed {
		t.Fatal("individual rotation kept the old credential")
	}
	item, err := f.store.Subscription(ctx, "admin", subID)
	if err != nil {
		t.Fatal(err)
	}
	if _, n, err := f.store.LockdownMemberSubscription(ctx, "admin", "alice", item.Version); err != nil || n != 1 {
		t.Fatalf("lockdown: rotated=%d err=%v", n, err)
	}
	lockdown := apply("ensure")
	if lockdown.Uuid == rotated.Uuid || check(5, 3) == sealed {
		t.Fatal("lockdown kept the old credential")
	}
	if _, err := f.store.RemoveMemberGrant(ctx, "admin", "alice", f.service.EngineID, f.service.ServiceID); err != nil {
		t.Fatal(err)
	}
	apply("revoke")
	if check(6, 3) != "" {
		t.Fatal("unlink retained the credential")
	}
	if _, err := f.store.AddMemberGrant(ctx, "admin", "alice", f.service); err != nil {
		t.Fatal(err)
	}
	if apply("ensure").Uuid == lockdown.Uuid || check(7, 4) == "" {
		t.Fatal("relink resurrected or lost the credential")
	}
}

func TestSharedCredentialVersionConstraintAndSnapshot(t *testing.T) {
	ctx := t.Context()
	f := publishedSharedDispatch(t)
	if _, err := f.enroll(ctx, "alice"); err != nil {
		t.Fatal(err)
	}
	var want string
	if err := f.store.db.QueryRowContext(ctx, `SELECT credential_encrypted FROM shared_user_grants WHERE user_id='alice'`).Scan(&want); err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.db.ExecContext(ctx, `UPDATE shared_user_grants SET version=11 WHERE user_id='alice'`); err != nil {
		t.Fatal(err)
	}
	assertExisting := func(credentialVersion, intentVersion int64, encrypted string) {
		t.Helper()
		if credentialVersion != 1 || intentVersion != 11 || encrypted != want || encrypted == "" {
			t.Fatal("grant version or encrypted credential is inconsistent")
		}
	}
	var credentialVersion, intentVersion int64
	var encrypted string
	const query = `SELECT credential_version,version,credential_encrypted FROM shared_user_grants WHERE user_id='alice'`
	if err := f.store.db.QueryRowContext(ctx, query).Scan(&credentialVersion, &intentVersion, &encrypted); err != nil {
		t.Fatal(err)
	}
	assertExisting(credentialVersion, intentVersion, encrypted)
	for _, invalid := range []int64{0, 12} {
		if _, err := f.store.db.ExecContext(ctx, `UPDATE shared_user_grants SET credential_version=? WHERE user_id='alice'`, invalid); err == nil {
			t.Fatal("accepted a credential version outside its authorization history")
		}
	}
	path := filepath.Join(t.TempDir(), "restored.db")
	if err := f.store.Backup(ctx, path); err != nil {
		t.Fatal(err)
	}
	if err := PrepareRestoredSnapshot(ctx, path); err != nil {
		t.Fatal(err)
	}
	if err := ValidateSnapshot(ctx, path); err != nil {
		t.Fatal(err)
	}
	snapshot, err := snapshotDB(path, true)
	if err != nil {
		t.Fatal(err)
	}
	defer snapshot.Close()
	if err := snapshot.QueryRowContext(ctx, query).Scan(&credentialVersion, &intentVersion, &encrypted); err != nil {
		t.Fatal(err)
	}
	assertExisting(credentialVersion, intentVersion, encrypted)
}
