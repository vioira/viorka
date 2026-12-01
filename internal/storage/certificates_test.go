package storage

import (
	"bytes"
	"context"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/vioira/viorka/internal/auth"
	v1 "github.com/vioira/viorka/protocol/v1"
)

func TestCertificateVersionStorage(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	const id = "cert_edge"
	key := []byte("test-only-private-key")
	sealed, err := s.sealCertificate(id, 1, key)
	if err != nil {
		t.Fatal(err)
	}
	opened, err := s.openCertificate(id, 1, sealed)
	if err != nil || !bytes.Equal(opened, key) {
		t.Fatal("certificate round trip failed", err)
	}
	if _, err = s.openCertificate(id, 2, sealed); err == nil {
		t.Fatal("accepted another version's ciphertext")
	}
	if _, err = s.openCertificate("cert_other", 1, sealed); err == nil {
		t.Fatal("accepted another certificate's ciphertext")
	}
	if _, err = s.openEngine(id, sealed); err == nil {
		t.Fatal("accepted certificate ciphertext in the engine domain")
	}
	digest := strings.Repeat("a", 64)
	insertVersion := `INSERT INTO certificate_versions(certificate_id,version,leaf_sha256,content_sha256,san_json,not_before,not_after,fullchain_pem,privkey_encrypted,created_at) VALUES(?,1,?,?,'["edge.example"]',?,?,?, ?,?)`
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if _, err = tx.Exec(`INSERT INTO certificates(id,name,source,created_at,updated_at) VALUES(?,'edge','manual',?,?)`, id, now(), now()); err != nil {
		t.Fatal(err)
	}
	if _, err = tx.Exec(insertVersion, id, digest, digest, now(), now(), "test-chain", sealed, now()); err != nil {
		t.Fatal(err)
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	for _, stmt := range []string{
		`UPDATE certificate_versions SET privkey_encrypted='replacement'`,
		`UPDATE certificates SET source='directory'`,
		`UPDATE certificates SET target_version=2`,
		`INSERT INTO certificate_node_grants VALUES('cert_edge','missing','admin','now')`,
	} {
		if _, err = s.db.Exec(stmt); err == nil {
			t.Fatal("constraint ignored", stmt)
		}
	}
	if _, err = s.db.Exec(`UPDATE certificate_versions SET revoked_at=?`, now()); err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.Exec(`UPDATE certificate_versions SET revoked_at=''`); err == nil {
		t.Fatal("revocation undone")
	}

	if _, err = s.db.Exec(`INSERT INTO nodes(id,name,kind,created_at) VALUES('edge','edge','vps',?)`, now()); err != nil {
		t.Fatal(err)
	}
	for _, capable := range []bool{true, false, true} {
		hello := v1.Hello{OS: "linux", Capabilities: []string{v1.EngineCapability}}
		if capable {
			hello.Capabilities = append(hello.Capabilities, v1.CertificateCapability)
		}
		if err = s.Online(ctx, "edge", hello); err != nil {
			t.Fatal(err)
		}
		var got bool
		if err = s.db.QueryRow("SELECT certificate_capable FROM nodes WHERE id='edge'").Scan(&got); err != nil || got != capable {
			t.Fatal("hello capability", got, err)
		}
	}
	if _, err = s.db.Exec(`INSERT INTO certificate_deployments(certificate_id,node_id,desired_version,observed_version,state,attempts,active_task_id,updated_at) VALUES(?,'edge',1,1,'syncing',3,'old-task',?)`, id, now()); err != nil {
		t.Fatal(err)
	}
	snapshot := filepath.Join(t.TempDir(), "snapshot.db")
	if err = s.Backup(ctx, snapshot); err != nil {
		t.Fatal(err)
	}
	if err = ValidateSnapshot(ctx, snapshot); err != nil {
		t.Fatal(err)
	}
	if err = PrepareRestoredSnapshot(ctx, snapshot); err != nil {
		t.Fatal(err)
	}
	if err = ValidateSnapshot(ctx, snapshot); err != nil {
		t.Fatal(err)
	}
	db, err := snapshotDB(snapshot, false)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var restored bool
	err = db.QueryRow(`SELECT EXISTS(SELECT 1 FROM certificate_deployments d JOIN nodes n ON n.id=d.node_id
 WHERE d.certificate_id=? AND d.state='restore_pending' AND d.attempts=0 AND d.active_task_id='' AND n.certificate_capable=0)`, id).Scan(&restored)
	if err != nil || !restored {
		t.Fatal("restored deployment was not fenced", err)
	}
	if s.postgres {
		if err = s.RestorePostgresSnapshot(ctx, snapshot); err != nil {
			t.Fatal(err)
		}
		var ciphertext string
		if err = s.db.QueryRow(`SELECT v.privkey_encrypted FROM certificate_versions v JOIN certificate_deployments d ON d.certificate_id=v.certificate_id
WHERE v.certificate_id=? AND d.state='restore_pending' AND d.active_task_id=''`, id).Scan(&ciphertext); err != nil {
			t.Fatal(err)
		}
		if raw, err := s.openCertificate(id, 1, ciphertext); err != nil || !bytes.Equal(raw, key) {
			t.Fatal("restored ciphertext does not match original key", err)
		}
	}
	if _, err = db.Exec(`UPDATE certificates SET latest_version=2`); err != nil {
		t.Fatal(err)
	}
	if err = ValidateSnapshot(ctx, snapshot); err == nil {
		t.Fatal("accepted missing latest version")
	}
	if reopened, err := Open(ctx, snapshot); err == nil {
		reopened.Close()
		t.Fatal("generated a key over certificate ciphertext")
	} else if !strings.Contains(err.Error(), "certificate encryption key missing") {
		t.Fatal(err)
	}
	if _, err = os.Stat(snapshot + ".engine-key"); !os.IsNotExist(err) {
		t.Fatal("replacement key written", err)
	}
	if s.postgres {
		var schema string
		if err := s.db.QueryRow("SELECT current_schema()").Scan(&schema); err != nil {
			t.Fatal(err)
		}
		u, err := url.Parse(os.Getenv("VIORKA_TEST_POSTGRES"))
		if err != nil {
			t.Fatal(err)
		}
		q := u.Query()
		q.Set("search_path", schema)
		u.RawQuery = q.Encode()
		path := filepath.Join(t.TempDir(), "pg")
		if reopened, err := OpenPostgres(ctx, u.String(), path); err == nil {
			reopened.Close()
			t.Fatal("generated a key over PostgreSQL ciphertext")
		} else if !strings.Contains(err.Error(), "certificate encryption key missing") {
			t.Fatal(err)
		}
		if _, err = os.Stat(path + ".engine-key"); !os.IsNotExist(err) {
			t.Fatal("replacement PostgreSQL key written", err)
		}
	}
}

func TestCertificateResultRejectedForExistingTasks(t *testing.T) {
	s := testStore(t)
	for _, r := range []v1.TaskReply{{CertificateSyncResult: &v1.CertificateSyncResult{}}, {CertificateInspectResult: &v1.CertificateInspectResult{}}} {
		if err := s.Reply(context.Background(), "node", "task.result", r); !errors.Is(err, auth.ErrInvalid) {
			t.Fatal("accepted unnegotiated certificate result", err)
		}
	}
}

func TestCertificateMigrationRollback(t *testing.T) {
	s := testStore(t)
	migration := "../../migrations/0044_certificates"
	if s.postgres {
		migration = "../../migrations/postgres/0023_certificates"
	}
	tx, err := s.db.BeginTx(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`INSERT INTO nodes(id,name,kind,certificate_capable,created_at) VALUES('edge','Existing node','vps',1,?)`, now()); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(`INSERT INTO certificate_alerts(id,kind,subject,state,title,message,updated_at) VALUES('test','certificate_expiring','edge','trigger','expiry','test',?)`, now()); err != nil {
		t.Fatal(err)
	}
	for _, file := range []string{migration + ".down.sql", migration + ".up.sql"} {
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = tx.Exec(string(data)); err != nil {
			t.Fatalf("migration %s: %v", file, err)
		}
	}
	var alerts, staged, queued int
	if err := tx.QueryRow(`SELECT (SELECT count(*) FROM certificate_alerts),count(staged_version),count(queued_version) FROM certificate_deployments`).Scan(&alerts, &staged, &queued); err != nil || alerts != 0 || staged != 0 || queued != 0 {
		t.Fatal("certificate alerts and deployment columns were not rebuilt", err)
	}
	var name string
	var capable bool
	if err := tx.QueryRow(`SELECT name,certificate_capable FROM nodes WHERE id='edge'`).Scan(&name, &capable); err != nil || name != "Existing node" || capable {
		t.Fatal("legacy node was not preserved with safe defaults", err)
	}
	var enabled bool
	var daily, zone string
	if err := tx.QueryRow(`SELECT enabled,daily_time,timezone FROM certificate_scan_settings WHERE id=1`).Scan(&enabled, &daily, &zone); err != nil || !enabled || daily != "03:30" || zone != "UTC" {
		t.Fatal("scanner defaults were not restored", err)
	}
}
