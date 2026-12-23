package storage

import (
	"crypto/sha256"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/vioira/viorka/internal/monitoring"
	"github.com/vioira/viorka/migrations"
)

func TestLegacyBackupUpgrade(t *testing.T) {
	path := filepath.Join(t.TempDir(), "snapshot")
	db, err := snapshotDB(path, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec("CREATE TABLE schema_migrations(version TEXT PRIMARY KEY,sha256 TEXT NOT NULL)"); err != nil {
		t.Fatal(err)
	}
	files, err := migrations.Files.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range files {
		if file.Name() > "0015_engine_musl.up.sql" {
			break
		}
		raw, err := migrations.Files.ReadFile(file.Name())
		if err != nil {
			t.Fatal(err)
		}
		if _, err = db.Exec(string(raw)); err != nil {
			t.Fatal(err)
		}
		if _, err = db.Exec("INSERT INTO schema_migrations VALUES(?,?)", file.Name(), fmt.Sprintf("%x", sha256.Sum256(raw))); err != nil {
			t.Fatal(err)
		}
	}
	const orphan = `INSERT INTO subscription_service_links(subscription_id,node_id,engine_id,service_id,position,invalidated,assigned_at)
		VALUES('sub','deleted','engine','service',0,1,'now')`
	if _, err = db.Exec(`INSERT INTO users(id,username,password_hash,role,created_at) VALUES
		('admin','admin','hash','admin','now'),('member','member',NULL,'member','now');
		INSERT INTO subscriptions(id,user_id,owner_id,name,mihomo_port,created_at,updated_at)
		VALUES('sub','member','admin','sub',7890,'now','now');` + orphan); err != nil {
		t.Fatal(err)
	}
	db.Close()
	if err = ValidateBackupSnapshot(t.Context(), path); err != nil {
		t.Fatal(err)
	}
	if err = ValidateSnapshot(t.Context(), path); err != nil {
		t.Fatal(err)
	}
	db, err = snapshotDB(path, false)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err = db.Exec(orphan); err != nil {
		t.Fatal(err)
	}
	if err = ValidateSnapshot(t.Context(), path); err == nil || !strings.Contains(err.Error(), "missing node") {
		t.Fatal("current snapshot accepted a deleted node reference", err)
	}
}

func TestBackupExcludesOnlyMonitoringHistory(t *testing.T) {
	s := testStore(t)
	metricNode(t, s, "n")
	now := time.Now().UTC()
	if err := s.SaveTelemetryHistory(t.Context(), []monitoring.NodeHistory{historyFixture("n", now, 1)}, now); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "snapshot")
	if err := s.BackupWithoutHistory(t.Context(), path); err != nil {
		t.Fatal(err)
	}
	db, err := snapshotDB(path, true)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var history, system int
	if err = db.QueryRow("SELECT (SELECT count(*) FROM metrics_history),(SELECT count(*) FROM node_system_info)").Scan(&history, &system); err != nil || history != 0 || system != 1 {
		t.Fatal(history, system, err)
	}
}

func TestOpeningPartialSchemaPreservesMissingEngineKey(t *testing.T) {
	for table, column := range map[string]string{"subscriptions": "token_encrypted", "node_registration_tokens": "token_encrypted", "managed_engine_recoveries": "snapshot_encrypted", "singbox_user_jobs": "command_encrypted"} {
		t.Run(table, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "db")
			db, err := sql.Open("sqlite", path)
			if err != nil {
				t.Fatal(err)
			}
			_, err = db.Exec("CREATE TABLE " + table + " (" + column + " TEXT);INSERT INTO " + table + " VALUES('existing-ciphertext')")
			db.Close()
			if err != nil {
				t.Fatal(err)
			}
			if err = os.Chmod(path, 0600); err != nil {
				t.Fatal(err)
			}
			if _, err = Open(t.Context(), path); err == nil || !strings.Contains(err.Error(), "encryption key missing") {
				t.Fatal(err)
			}
			if _, err = os.Stat(path + ".engine-key"); !os.IsNotExist(err) {
				t.Fatal("replacement key created", err)
			}
		})
	}
}

func TestMissingEngineKeyWithOnlyConfigurationRevision(t *testing.T) {
	for _, kind := range []string{"engine", "shared_user"} {
		t.Run(kind, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "db")
			db, err := sql.Open("sqlite", path)
			if err != nil {
				t.Fatal(err)
			}
			if _, err = db.Exec("CREATE TABLE config_revisions(resource_kind TEXT,desired_json TEXT)"); err != nil {
				t.Fatal(err)
			}
			if _, err = db.Exec("INSERT INTO config_revisions VALUES(?,?)", kind, "existing-ciphertext"); err != nil {
				t.Fatal(err)
			}
			db.Close()
			if err = os.Chmod(path, 0600); err != nil {
				t.Fatal(err)
			}
			if _, err = Open(t.Context(), path); err == nil || !strings.Contains(err.Error(), "encryption key missing") {
				t.Fatal(err)
			}
			if _, err = os.Stat(path + ".engine-key"); !os.IsNotExist(err) {
				t.Fatal("created replacement key", err)
			}
		})
	}
}
