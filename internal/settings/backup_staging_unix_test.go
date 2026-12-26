//go:build unix

package settings

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestBackupStartupCleansOnlyPrivateStaging(t *testing.T) {
	b, store := testBackups(t)
	path := strings.TrimSuffix(b.dir, ".backups")
	saved, err := b.Create(t.Context(), "admin")
	if err != nil {
		t.Fatal(err)
	}
	if err = b.PrepareRestore(t.Context(), "admin", saved.ID); err != nil {
		t.Fatal(err)
	}
	token := strings.Repeat("f", 64)
	old := filepath.Join(b.dir, "validate-"+token+".sqlite")
	capture := filepath.Join(b.dir, ".capture-174321")
	restore := path + ".restoring-121"
	mixed := filepath.Join(b.dir, ".capture-789")
	outside := filepath.Join(t.TempDir(), "verify.sqlite")
	remove := []string{
		old, old + "-journal", path + ".restoring-" + token, path + ".restoring-" + token + "-shm",
		filepath.Join(b.dir, ".pending-12"), filepath.Join(b.dir, ".record-345"),
		filepath.Join(capture, saved.ID+".sqlite"), filepath.Join(capture, "verify.sqlite-wal"),
		filepath.Join(restore, ".pending-5"), filepath.Join(restore, "verify.sqlite"),
		filepath.Join(mixed, "verify.sqlite"),
	}
	keep := []string{
		outside, path, path + ".before-restore-20261010T123456.000000100",
		path + ".restoring-other", filepath.Join(filepath.Dir(path), ".pending-12"),
		filepath.Join(b.dir, ".capture-custom", "verify.sqlite"),
		filepath.Join(b.dir, "validate-manual.sqlite"), filepath.Join(mixed, "unknown.txt"),
		filepath.Join(mixed, "nested", "verify.sqlite"),
	}
	for _, f := range append(keep, remove...) {
		if err = os.MkdirAll(filepath.Dir(f), 0700); err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(f, []byte("test"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	public := filepath.Join(b.dir, ".pending-77")
	if err = os.WriteFile(public, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err = os.Chmod(public, 0644); err != nil {
		t.Fatal(err)
	}
	dirLink := filepath.Join(b.dir, ".capture-123")
	fileLink := filepath.Join(b.dir, ".pending-123")
	if err = os.Symlink(filepath.Dir(outside), dirLink); err != nil {
		t.Fatal(err)
	}
	if err = os.Symlink(outside, fileLink); err != nil {
		t.Fatal(err)
	}
	// Only the startup reader may collect abandoned work.
	if _, err = NewBackups(path, store, b.validate); err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(old); err != nil {
		t.Fatal("removed staging during normal operation", err)
	}
	for range 2 {
		if _, err = NewBackups(path, nil, b.validate); err != nil {
			t.Fatal(err)
		}
	}
	for _, f := range append(remove, capture, restore) {
		if _, err := os.Lstat(f); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("abandoned %s still present: %v", f, err)
		}
	}
	for _, f := range append(keep, dirLink, fileLink, public, filepath.Join(b.dir, "encryption.key"),
		filepath.Join(b.dir, saved.Filename), filepath.Join(b.dir, saved.ID+".record")) {
		if _, err := os.Lstat(f); err != nil {
			t.Error(err)
		}
	}
	if id, err := b.Pending(); err != nil || id != saved.ID {
		t.Fatal("lost pending restore", id, err)
	}
}
