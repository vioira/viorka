package storage

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/vioira/viorka/internal/auth"
	"github.com/vioira/viorka/internal/settings"
	"github.com/vioira/viorka/migrations"
)

func TestTurnstileSettings(t *testing.T) {
	store := testStore(t)
	service := settings.New(store)
	ctx := t.Context()
	initial, err := service.Turnstile(ctx)
	if err != nil || initial != (settings.TurnstileConfig{Revision: 1}) {
		t.Fatal("unexpected default settings", initial, err)
	}
	checkKeys := func(wantSite, wantSecret string) {
		t.Helper()
		p, err := store.TurnstilePolicy(ctx, true)
		if err != nil || p.SiteKey != wantSite || p.Secret != wantSecret {
			t.Fatal("unexpected effective login keys", err)
		}
	}
	checkKeys("", "")
	on, off := true, false
	edit := settings.TurnstileEdit{Revision: 1, Enabled: &on, LoginEnabled: &on, SiteKey: "site"}
	if _, err := service.SaveTurnstile(ctx, "admin", edit); !errors.Is(err, auth.ErrInvalid) {
		t.Fatal("enabled without secret", err)
	}
	edit.SecretKey = "test-secret"
	edit.Enabled = &off
	c, err := service.SaveTurnstile(ctx, "admin", edit)
	if err != nil || c.Enabled || !c.LoginEnabled || !c.SecretConfigured {
		t.Fatal("failed to stage keys", c, err)
	}
	checkKeys("site", "test-secret")
	var encrypted string
	if err := store.db.QueryRowContext(ctx, `SELECT secret_encrypted FROM turnstile_settings`).Scan(&encrypted); err != nil || encrypted == "" || strings.Contains(encrypted, edit.SecretKey) {
		t.Fatal("secret not encrypted", err)
	}
	if _, err := service.SaveTurnstile(ctx, "admin", edit); !errors.Is(err, auth.ErrConflict) {
		t.Fatal("stale edit accepted", err)
	}
	edit.Revision, edit.Enabled, edit.SecretKey = c.Revision, &on, ""
	c, err = service.SaveTurnstile(ctx, "admin", edit)
	if err != nil {
		t.Fatal(err)
	}
	checkKeys("site", "test-secret")
	edit.Revision, edit.LoginEnabled = c.Revision, &off
	if _, err := service.SaveTurnstile(ctx, "admin", edit); err != nil {
		t.Fatal(err)
	}
	checkKeys("site", "test-secret")
}

func TestTurnstileRestoreGuards(t *testing.T) {
	store := testStore(t)
	service := settings.New(store)
	ctx := t.Context()
	on := true
	edit := settings.TurnstileEdit{Revision: 1, Enabled: &on, LoginEnabled: &on, SiteKey: "site", SecretKey: "old"}
	c, err := service.SaveTurnstile(ctx, "admin", edit)
	if err != nil {
		t.Fatal(err)
	}
	old := filepath.Join(t.TempDir(), "old")
	if err := store.Backup(ctx, old); err != nil {
		t.Fatal(err)
	}
	edit.Revision, edit.SecretKey = c.Revision, "rotated"
	if _, err := service.SaveTurnstile(ctx, "admin", edit); err != nil {
		t.Fatal(err)
	}
	current := filepath.Join(t.TempDir(), "current")
	if err := store.Backup(ctx, current); err != nil {
		t.Fatal(err)
	}
	if err := PreserveRestoreRevocations(ctx, old, current); err != nil {
		t.Fatal(err)
	}
	if err := ValidateSnapshot(ctx, old); err != nil {
		t.Fatal(err)
	}
	if err := PrepareRestoredSnapshot(ctx, old); err != nil {
		t.Fatal(err)
	}
	db, err := snapshotDB(old, false)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	restored := &Store{db: db, engineKey: store.engineKey}
	policy, err := restored.TurnstilePolicy(ctx, true)
	if err != nil || policy.Secret != "rotated" {
		t.Fatal("restored stale login credentials", err)
	}
	// A pending restore may see the live database before its first upgraded start.
	legacy, err := snapshotDB(current, false)
	if err != nil {
		t.Fatal(err)
	}
	_, err = legacy.ExecContext(ctx, "DELETE FROM schema_migrations WHERE version='0029_turnstile_access.up.sql'")
	legacy.Close()
	if err != nil {
		t.Fatal(err)
	}
	if err = PreserveRestoreRevocations(ctx, old, current); err != nil {
		t.Fatal(err)
	}
	policy, err = restored.TurnstilePolicy(ctx, true)
	if err != nil || policy.Global || !policy.Login || policy.Secret != "rotated" {
		t.Fatal("incorrect legacy restore policy", err)
	}
	if _, err := db.ExecContext(ctx, "DELETE FROM turnstile_settings"); err != nil {
		t.Fatal(err)
	}
	if err := ValidateSnapshot(ctx, old); err == nil {
		t.Fatal("accepted missing Turnstile settings")
	}
}

// Exercise the same migration SQL on all four legacy configurations. The PostgreSQL
// contract suite runs this case against its own driver.
func TestTurnstileMigration(t *testing.T) {
	store := testStore(t)
	ctx := t.Context()
	files, prefix := migrations.Files, ""
	if store.DriverName() == "postgres" {
		files, prefix = migrations.PostgresFiles, "postgres/"
	}
	read := func(name string) string {
		sql, err := files.ReadFile(prefix + name)
		if err != nil {
			t.Fatal(err)
		}
		return string(sql)
	}
	old, newSQL := read("0025_turnstile.up.sql"), read("0029_turnstile_access.up.sql")
	for _, global := range []int{0, 1} {
		for _, login := range []int{0, 1} {
			t.Run(fmt.Sprintf("%d-%d", global, login), func(t *testing.T) {
				tx, err := store.db.BeginTx(ctx, nil)
				if err != nil {
					t.Fatal(err)
				}
				defer tx.Rollback()
				for _, stmt := range []string{"DROP TABLE turnstile_settings", old} {
					if _, err := tx.ExecContext(ctx, stmt); err != nil {
						t.Fatal(err)
					}
				}
				if _, err = tx.ExecContext(ctx, `UPDATE turnstile_settings SET enabled=?, login_enabled=?, revision=7,site_key='site',secret_encrypted='ciphertext'`, global, login); err != nil {
					t.Fatal(err)
				}
				if _, err = tx.ExecContext(ctx, newSQL); err != nil {
					t.Fatal(err)
				}
				var g, l, revision int
				var site, secret string
				if err = tx.QueryRowContext(ctx, `SELECT enabled,login_enabled,revision,site_key,secret_encrypted FROM turnstile_settings WHERE id=1`).Scan(&g, &l, &revision, &site, &secret); err != nil || g != 0 || l != global*login || revision < 7 || site != "site" || secret != "ciphertext" {
					t.Fatal("incorrect migration", err)
				}
				if _, err = tx.ExecContext(ctx, `UPDATE turnstile_settings SET login_enabled=1,secret_encrypted=''`); err == nil {
					t.Fatal("allowed login-only without a secret")
				}
			})
		}
	}
}
