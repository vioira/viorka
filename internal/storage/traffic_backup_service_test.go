package storage

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/vioira/viorka/internal/settings"
)

// Exercise the version switch, staged verification, scheduling and restart
// reader with actual business rows. This test only owns temporary databases.
func TestMemberTrafficBackupService(t *testing.T) {
	ctx, s := t.Context(), testStore(t)
	if err := s.InitSettings(ctx, "https://panel.example.com"); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "recovery.db")
	want := seedArchiveHours(t, s, 1, true)
	const coverage = "SELECT enabled_at_ms FROM member_traffic_coverage WHERE id=1"
	first := archiveTestInt(t, s.db, coverage)
	newService := func(writeV3 bool) *settings.Backups {
		b, err := settings.NewVersionedBackups(path, s, ValidateBackupSnapshot, ExpandPackedSnapshot, writeV3)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	v2 := newService(false)
	old, err := v2.Create(ctx, "admin")
	if err != nil {
		t.Fatal(err)
	}
	v3 := newService(true)
	if err = v3.PrepareRestore(ctx, "admin", old.ID); err != nil {
		t.Fatal(err)
	}
	if err = v3.CancelRestore(ctx, "admin"); err != nil {
		t.Fatal(err)
	}
	record, err := v3.Create(ctx, "admin")
	if err != nil {
		t.Fatal(err)
	}
	file, err := v3.Download(record.ID)
	if err != nil {
		t.Fatal(err)
	}
	var magic [14]byte
	_, err = io.ReadFull(file, magic[:])
	file.Close()
	if err != nil || string(magic[:]) != "VIORKA-BACKUP\x03" {
		t.Fatal("wrong archive version", err)
	}
	legacy, err := settings.NewBackups(path, s, ValidateBackupSnapshot)
	if err != nil {
		t.Fatal(err)
	}
	if err = legacy.PrepareRestore(ctx, "admin", record.ID); err == nil {
		t.Fatal("reader missing the expansion callback accepted V3")
	}
	if err = v2.PrepareRestore(ctx, "admin", record.ID); err != nil {
		t.Fatal("writer switch disabled V3 restore", err)
	}
	startup, err := settings.NewVersionedBackups(path, nil, ValidateBackupSnapshot, ExpandPackedSnapshot, false)
	if err != nil {
		t.Fatal(err)
	}
	const count = "SELECT count(*) FROM member_traffic_hourly"
	if s.postgres {
		if _, err = s.db.ExecContext(ctx, "DELETE FROM member_traffic_hourly"); err != nil {
			t.Fatal(err)
		}
		if err = startup.ApplyPendingDatabase(ctx, path, PrepareRestoredSnapshot, s.RestorePostgresSnapshot); err != nil {
			t.Fatal(err)
		}
		if archiveTestInt(t, s.db, coverage) != first || archiveTestInt(t, s.db, count) != want {
			t.Fatal("PG restore lost traffic")
		}
	} else {
		// The destination is a new, unopened database. The source stays available
		// for a field-by-field comparison after the atomic rename.
		if err = startup.ApplyPending(ctx, path, PrepareRestoredSnapshot, CheckpointBeforeRestore); err != nil {
			t.Fatal(err)
		}
		dst, err := snapshotDB(path, true)
		if err != nil {
			t.Fatal(err)
		}
		defer dst.Close()
		seen := archiveCompareMember(t, s.db, dst, archiveMemberID(1), "relay")
		seen += archiveCompareMember(t, s.db, dst, archiveMemberID(1), "subscription")
		if archiveTestInt(t, dst, coverage) != first || seen != want {
			t.Fatal("SQLite restore lost traffic")
		}
	}
	if id, err := startup.Pending(); err != nil || id != "" {
		t.Fatal("plan not cleared", err)
	}
	dir := path + ".backups"
	reject := func(context.Context, string) error { return errors.New("verification failed") }
	bad, err := settings.NewVersionedBackups(path, s, ValidateBackupSnapshot, reject, true)
	if err != nil {
		t.Fatal(err)
	}
	failed, err := bad.Create(ctx, "admin")
	if err == nil || failed.Status != "failed" || failed.Phase != "failed" || failed.ErrorCode != "verification_failed" {
		t.Fatal("bad restore verifier accepted", err)
	}
	if _, err := os.Stat(filepath.Join(dir, failed.ID+".backup")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("archive published despite verification failure", err)
	}
}
