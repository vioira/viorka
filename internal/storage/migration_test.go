package storage

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/vioira/viorka/migrations"
)

func TestSQLiteMigrationReceiptFailureRollsBackDDL(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "migration.db")
	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { raw.Close() })
	const first = "0001_accounts.up.sql"
	data, err := migrations.Files.ReadFile(first)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = raw.Exec(string(data) + `
		CREATE TABLE schema_migrations(version TEXT NOT NULL PRIMARY KEY, sha256 TEXT NOT NULL);
		INSERT INTO users (id,username,password_hash,role,created_at) VALUES ('u','preserved','hash','admin','now');
		CREATE TRIGGER fail_migration_receipt BEFORE INSERT ON schema_migrations WHEN NEW.version='0002_nodes.up.sql'
		BEGIN SELECT RAISE(ABORT,'injected receipt failure'); END;
	`); err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256(data)
	if _, err = raw.Exec(`INSERT INTO schema_migrations VALUES (?,?)`, first, hex.EncodeToString(digest[:])); err != nil {
		t.Fatal(err)
	}
	if err = os.Chmod(path, 0600); err != nil {
		t.Fatal(err)
	}
	if reopened, err := Open(ctx, path); err == nil {
		reopened.Close()
		t.Fatal("migration failure reported success")
	} else if !strings.Contains(err.Error(), "injected receipt failure") {
		t.Fatal(err)
	}
	var partial bool
	var receipts int
	if err = raw.QueryRow(`SELECT EXISTS(SELECT 1 FROM sqlite_master WHERE name='nodes'), (SELECT count(*) FROM schema_migrations)`).Scan(&partial, &receipts); err != nil || partial || receipts != 1 {
		t.Fatal("failed migration persisted DDL or a receipt", partial, receipts, err)
	}
	backups, err := filepath.Glob(path + ".before-*.bak")
	if err != nil || len(backups) != 1 {
		t.Fatal("expected a backup before migration", backups, err)
	}
	if _, err = raw.Exec(`DROP TRIGGER fail_migration_receipt`); err != nil {
		t.Fatal(err)
	}
	recovered, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer recovered.Close()
	if err = recovered.db.QueryRow(`SELECT count(*) FROM schema_migrations`).Scan(&receipts); err != nil || receipts != sqliteMigrationCount(t) {
		t.Fatal("retry missing receipts", receipts, err)
	}
	if user, err := recovered.UserByName(ctx, "preserved"); err != nil || user.ID != "u" {
		t.Fatal("retry lost existing data", user.ID, err)
	}
}
