package storage

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/vioira/viorka/internal/auth"
	"github.com/vioira/viorka/internal/settings"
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
		site, secret, err := store.TurnstileLogin(ctx)
		if err != nil || site != wantSite || secret != wantSecret {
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
	checkKeys("", "")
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
	checkKeys("", "")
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
	_, secret, err := restored.TurnstileLogin(ctx)
	if err != nil || secret != "rotated" {
		t.Fatal("restored stale login credentials", err)
	}
	if _, err := db.ExecContext(ctx, "DELETE FROM turnstile_settings"); err != nil {
		t.Fatal(err)
	}
	if err := ValidateSnapshot(ctx, old); err == nil {
		t.Fatal("accepted missing Turnstile settings")
	}
}
