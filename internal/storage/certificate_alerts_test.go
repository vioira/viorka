package storage

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/vioira/viorka/internal/alerts"
	"github.com/vioira/viorka/internal/proxy"
)

func TestCertificateAlertTransitionsAndScope(t *testing.T) {
	ctx := t.Context()
	s := engineFixture(t)
	cfg, err := s.AlertSettings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Config.Channels = []alerts.Channel{{ID: "ops", Name: "运维", Kind: "telegram", Target: "-123"}}
	if err := s.SaveAlertSettings(ctx, "admin", alerts.Edit{Config: cfg.Config, Secrets: map[string]string{"ops": "123:test"}}); err != nil {
		t.Fatal(err)
	}
	record := func(active, commit bool) {
		t.Helper()
		tx, err := s.db.BeginTx(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback()
		if _, err = recordCertificateAlert(ctx, tx, "certificate_deploy_failed", "cert/node", "node", "测试", "节点证书", active); err != nil {
			t.Fatal(err)
		}
		if commit {
			if err = tx.Commit(); err != nil {
				t.Fatal(err)
			}
		}
	}
	record(true, false)
	record(true, true)
	record(true, true)
	record(false, true)
	record(false, true)
	var count int
	if err := s.db.QueryRow("SELECT count(*) FROM alert_deliveries WHERE channel_id='ops'").Scan(&count); err != nil || count != 2 {
		t.Fatalf("outbox count %d, want one trigger and one recovery: %v", count, err)
	}
	status, err := s.CertificateScanner(ctx, "admin")
	if err != nil || len(status.RecentAlerts) != 1 || status.RecentAlerts[0].State != "recovery" {
		t.Fatal(status.RecentAlerts, err)
	}
	status, err = s.CertificateScanner(ctx, "viewer")
	if err != nil || len(status.RecentAlerts) != 0 {
		t.Fatal(status.RecentAlerts, err)
	}
}

func TestCertificateExpiryUsesPublishedVersions(t *testing.T) {
	ctx := t.Context()
	s := engineFixture(t)
	current := time.Now().UTC().Truncate(time.Second)
	m := proxy.CertificateMaterial{
		Meta:  proxy.CertificateVersionMeta{LeafSHA256: strings.Repeat("a", 64), Domains: []string{"edge.example"}, NotBefore: at(current.Add(-time.Hour)), NotAfter: at(current.Add(48 * time.Hour))},
		Chain: []byte("fixture-chain"), Key: []byte("fixture-key"), ContentSHA256: strings.Repeat("b", 64),
	}
	first, err := s.CreateCertificate(ctx, "admin", "edge", nil, m)
	if err != nil {
		t.Fatal(err)
	}
	id := first.Certificate.ID
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	m.Meta.NotAfter = at(current.Add(90 * 24 * time.Hour))
	if err := s.insertCertificateVersion(ctx, tx, id, 2, m, "admin", "manual_upload"); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec("UPDATE certificates SET latest_version=2,target_version=2 WHERE id=?", id); err != nil {
		t.Fatal(err)
	}
	draft, err := json.Marshal(proxy.Draft{Services: []proxy.Service{{ID: "hy", CertificateSource: "panel", CertificateID: id}}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(`INSERT INTO engine_targets(engine_id,revision,command_encrypted,public_snapshot,credential_encrypted,updated_by,requires_certificate)
 VALUES('sing',1,'fixture',?,'fixture','admin',1)`, string(draft)); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(`INSERT INTO certificate_deployments(certificate_id,node_id,desired_version,observed_version,state,updated_at) VALUES(?,'node',2,1,'pending',?)`, id, at(current)); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	assertState := func(expected string) {
		t.Helper()
		if err := s.evaluateCertificateExpiry(ctx, current); err != nil {
			t.Fatal(err)
		}
		status, err := s.CertificateScanner(ctx, "admin")
		if err != nil || len(status.RecentAlerts) != 1 || status.RecentAlerts[0].Kind != "certificate_expiring" || status.RecentAlerts[0].State != expected {
			t.Fatal(status.RecentAlerts, err)
		}
	}
	assertState("trigger")
	if _, err := s.db.Exec("UPDATE certificate_deployments SET observed_version=2,state='active' WHERE certificate_id=?", id); err != nil {
		t.Fatal(err)
	}
	assertState("recovery")
}
