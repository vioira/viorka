package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/vioira/viorka/internal/auth"
	"github.com/vioira/viorka/internal/platform/config"
)

func TestPendingRestorePreservesMissingEngineKey(t *testing.T) {
	ctx := t.Context()
	cfg := config.Config{DatabasePath: filepath.Join(t.TempDir(), "panel.db")}
	store, backups, err := openStorage(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	if err = store.Bootstrap(ctx, auth.User{ID: "admin", Username: "owner", Role: "admin", PasswordHash: "test-hash"}); err != nil {
		t.Fatal(err)
	}
	if err = store.InitSettings(ctx, "https://example.test"); err != nil {
		t.Fatal(err)
	}
	if _, err = auth.NewAgents(store).CreateRegistrationToken(ctx, "admin", auth.RegistrationOptions{Name: "batch", Kind: "nat", NamePrefix: "node-", ExpiresInHours: 24, MaxUses: 2}); err != nil {
		t.Fatal(err)
	}
	snapshot, err := backups.Create(ctx, "admin")
	if err != nil {
		t.Fatal(err)
	}
	if err = backups.PrepareRestore(ctx, "admin", snapshot.ID); err != nil {
		t.Fatal(err)
	}
	store.Close()
	// Restore uses the archive header even if the rollback writer now emits V2.
	cfg.BackupV2 = true
	keyPath := cfg.DatabasePath + ".engine-key"
	if err = os.Rename(keyPath, keyPath+".saved"); err != nil {
		t.Fatal(err)
	}
	// An empty PostgreSQL destination must not be opened before checking the
	// archived ciphertext. An invalid URL also proves no network is required.
	for _, driver := range []string{"postgres", "sqlite"} {
		cfg.DatabaseDriver = driver
		if s, _, err := openStorage(ctx, cfg); err == nil {
			s.Close()
			t.Fatal(driver, "accepted archive without engine key")
		} else if !strings.Contains(err.Error(), "encryption key missing") {
			t.Fatal(driver, err)
		}
		if _, err = os.Stat(keyPath); !os.IsNotExist(err) {
			t.Fatal(driver, "generated a replacement key", err)
		}
		if id, err := backups.Pending(); err != nil || id != snapshot.ID {
			t.Fatal(driver, id, err)
		}
	}
	if err = os.Rename(keyPath+".saved", keyPath); err != nil {
		t.Fatal(err)
	}
	restored, backups, err := openStorage(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer restored.Close()
	if id, err := backups.Pending(); id != "" || err != nil {
		t.Fatal(id, err)
	}
}
