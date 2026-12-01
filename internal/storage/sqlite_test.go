package storage

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/vioira/viorka/internal/auth"
	"github.com/vioira/viorka/migrations"
	v1 "github.com/vioira/viorka/protocol/v1"
)

func testStore(t *testing.T) *Store {
	t.Helper()
	s, e := openRepositoryTestStore(t, filepath.Join(t.TempDir(), "test.db"))
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { s.Close() })
	if e = s.Bootstrap(context.Background(), auth.User{ID: "admin", Username: "admin", Role: "admin", PasswordHash: "not-used"}); e != nil {
		t.Fatal(e)
	}
	return s
}
func TestSQLiteMigrationBackupRestore(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "db")
	s, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	for _, pragma := range []string{"foreign_keys", "busy_timeout"} {
		var n int
		if err = s.db.QueryRow("PRAGMA " + pragma).Scan(&n); err != nil || n == 0 {
			t.Fatalf("%s: %d %v", pragma, n, err)
		}
	}
	if err = s.Bootstrap(ctx, auth.User{ID: "u", Username: "saved", PasswordHash: "hash", Role: "admin"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`INSERT INTO nodes(id,name,kind,state,created_at,domain) VALUES('n','n','vps','offline','now','backup.example.org')`); err != nil {
		t.Fatal(err)
	}
	backup := filepath.Join(t.TempDir(), "snapshot.db")
	if err = s.Backup(ctx, backup); err != nil {
		t.Fatal(err)
	}
	if err = s.Backup(ctx, backup); err == nil {
		t.Fatal("backup overwritten")
	}
	s.Close()
	restored, err := Open(ctx, backup)
	if err != nil {
		t.Fatal(err)
	}
	defer restored.Close()
	if u, err := restored.UserByName(ctx, "saved"); err != nil || u.ID != "u" {
		t.Fatal("restore lost user", err)
	}
	n, err := restored.Node(ctx, "n")
	if err != nil || n.Domain != "backup.example.org" {
		t.Fatal(n.Domain, err)
	}
	if err := ValidateSnapshot(ctx, backup); err != nil {
		t.Fatal(err)
	}
	if _, err := restored.db.Exec(`UPDATE nodes SET domain='bad/host' WHERE id='n'`); err != nil {
		t.Fatal(err)
	}
	if err := ValidateSnapshot(ctx, backup); err == nil {
		t.Fatal("invalid domain in backup accepted")
	}
	s, err = Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.Exec(`UPDATE schema_migrations SET sha256='tampered'`); err != nil {
		t.Fatal(err)
	}
	s.Close()
	if _, err = Open(ctx, path); err == nil {
		t.Fatal("modified history accepted")
	}
}
func sqliteMigrationCount(t *testing.T) int {
	t.Helper()
	files, err := migrations.Files.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	return len(files)
}
func TestUpgradeAndRollback(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "legacy.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	first, _ := migrations.Files.ReadFile("0001_init.up.sql")
	if _, err = db.Exec(string(first)); err != nil {
		t.Fatal(err)
	}
	db.Close()
	os.Chmod(path, 0600)
	s, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	var n int
	if err = s.db.QueryRow(`SELECT count(*) FROM schema_migrations`).Scan(&n); err != nil || n != sqliteMigrationCount(t) {
		t.Fatal(n, err)
	}
	for _, name := range []string{"0049_subscription_clients", "0048_plain_proxy_inbounds", "0047_member_service_usage", "0046_members", "0045_user_quotas"} {
		down, err := os.ReadFile("../../migrations/" + name + ".down.sql")
		if err != nil {
			t.Fatal(err)
		}
		if _, err = s.db.Exec(string(down)); err != nil {
			t.Fatalf("rollback %s: %v", name, err)
		}
	}
	down44, err := os.ReadFile("../../migrations/0044_certificates.down.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.Exec(string(down44)); err != nil {
		t.Fatal(err)
	}
	down43, err := os.ReadFile("../../migrations/0043_quic_inbounds.down.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.Exec(string(down43)); err != nil {
		t.Fatal(err)
	}
	down42, err := os.ReadFile("../../migrations/0042_remove_panel_telemetry.down.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.Exec(string(down42)); err != nil {
		t.Fatal(err)
	}
	down41, err := os.ReadFile("../../migrations/0041_node_probe_method.down.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.Exec(string(down41)); err != nil {
		t.Fatal(err)
	}
	down40, err := os.ReadFile("../../migrations/0040_annual_billing.down.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.Exec(string(down40)); err != nil {
		t.Fatal(err)
	}
	down39, err := os.ReadFile("../../migrations/0039_icmp_probe.down.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.Exec(string(down39)); err != nil {
		t.Fatal(err)
	}
	down38, err := os.ReadFile("../../migrations/0038_shadowsocks_presets.down.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.Exec(string(down38)); err != nil {
		t.Fatal(err)
	}
	down37, err := os.ReadFile("../../migrations/0037_tcp_probe_targets.down.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.Exec(string(down37)); err != nil {
		t.Fatal(err)
	}
	down36, err := os.ReadFile("../../migrations/0036_agent_update_delivery.down.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.Exec(string(down36)); err != nil {
		t.Fatal(err)
	}
	down35, err := os.ReadFile("../../migrations/0035_subscription_links.down.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.Exec(string(down35)); err != nil {
		t.Fatal(err)
	}
	down34, err := os.ReadFile("../../migrations/0034_node_domain.down.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.Exec(string(down34)); err != nil {
		t.Fatal(err)
	}
	down33, err := os.ReadFile("../../migrations/0033_relay_routes.down.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.Exec(string(down33)); err != nil {
		t.Fatal(err)
	}
	down32, err := os.ReadFile("../../migrations/0032_shadowsocks_outbound.down.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.Exec(string(down32)); err != nil {
		t.Fatal(err)
	}
	down31, err := os.ReadFile("../../migrations/0031_agent_updates.down.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.Exec(string(down31)); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile("../../migrations/0030_engine_reenrollment.down.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.Exec(string(data)); err != nil {
		t.Fatal(err)
	}
	down29, err := os.ReadFile("../../migrations/0029_cpu_cores.down.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.Exec(string(down29)); err != nil {
		t.Fatal(err)
	}
	down28, err := os.ReadFile("../../migrations/0028_public_status.down.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.Exec(string(down28)); err != nil {
		t.Fatal(err)
	}
	down27, err := os.ReadFile("../../migrations/0027_node_assets.down.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.Exec(string(down27)); err != nil {
		t.Fatal(err)
	}
	down26, err := os.ReadFile("../../migrations/0026_notification_rules.down.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.Exec(string(down26)); err != nil {
		t.Fatal(err)
	}
	down25, err := os.ReadFile("../../migrations/0025_origin_migration.down.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.Exec(string(down25)); err != nil {
		t.Fatal(err)
	}
	down24, err := os.ReadFile("../../migrations/0024_engine_recovery_capability.down.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.Exec(string(down24)); err != nil {
		t.Fatal(err)
	}
	down23, err := os.ReadFile("../../migrations/0023_offline_alerts.down.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.Exec(string(down23)); err != nil {
		t.Fatal(err)
	}
	down21, err := os.ReadFile("../../migrations/0021_subscriptions.down.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.Exec(string(down21)); err != nil {
		t.Fatal(err)
	}
	down20, err := os.ReadFile("../../migrations/0020_node_registration.down.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.Exec(string(down20)); err != nil {
		t.Fatal(err)
	}
	down19, err := os.ReadFile("../../migrations/0019_node_daily_traffic.down.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.Exec(string(down19)); err != nil {
		t.Fatal(err)
	}
	down18, err := os.ReadFile("../../migrations/0018_tcp_probe_history.down.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.Exec(string(down18)); err != nil {
		t.Fatal(err)
	}
	down17, e := os.ReadFile("../../migrations/0017_tcp_probe_settings.down.sql")
	if e != nil {
		t.Fatal(e)
	}
	if _, e = s.db.Exec(string(down17)); e != nil {
		t.Fatal(e)
	}
	down16, e := os.ReadFile("../../migrations/0016_engine_recovery.down.sql")
	if e != nil {
		t.Fatal(e)
	}
	if _, e = s.db.Exec(string(down16)); e != nil {
		t.Fatal(e)
	}
	down15, e := os.ReadFile("../../migrations/0015_login_security.down.sql")
	if e != nil {
		t.Fatal(e)
	}
	if _, e = s.db.Exec(string(down15)); e != nil {
		t.Fatal(e)
	}
	down14, e := os.ReadFile("../../migrations/0014_outbounds.down.sql")
	if e != nil {
		t.Fatal(e)
	}
	if _, e = s.db.Exec(string(down14)); e != nil {
		t.Fatal(e)
	}
	if _, e = s.db.Exec("SELECT id FROM outbound_configs"); e == nil {
		t.Fatal("outbound rollback failed")
	}
	down13, e := os.ReadFile("../../migrations/0013_node_location.down.sql")
	if e != nil {
		t.Fatal(e)
	}
	if _, e = s.db.Exec(string(down13)); e != nil {
		t.Fatal(e)
	}
	if _, e = s.db.Exec("SELECT geo_country_code FROM nodes"); e == nil {
		t.Fatal("location rollback failed")
	}
	down12, e := os.ReadFile("../../migrations/0012_engine_targets.down.sql")
	if e != nil {
		t.Fatal(e)
	}
	if _, e = s.db.Exec(string(down12)); e != nil {
		t.Fatal(e)
	}
	if _, e = s.db.Exec("SELECT engine_id FROM engine_targets"); e == nil {
		t.Fatal("engine targets rollback failed")
	}
	down11, e := os.ReadFile("../../migrations/0011_protocol_presets.down.sql")
	if e != nil {
		t.Fatal(e)
	}
	if _, e = s.db.Exec(string(down11)); e != nil {
		t.Fatal(e)
	}
	if _, e = s.db.Exec("SELECT id FROM protocol_presets"); e == nil {
		t.Fatal("protocol presets rollback failed")
	}
	down10, e := os.ReadFile("../../migrations/0010_telemetry_settings.down.sql")
	if e != nil {
		t.Fatal(e)
	}
	if _, e = s.db.Exec(string(down10)); e != nil {
		t.Fatal(e)
	}
	if _, e = s.db.Exec("SELECT revision FROM node_telemetry_settings"); e == nil {
		t.Fatal("telemetry settings rollback failed")
	}
	down9, e := os.ReadFile("../../migrations/0009_telemetry_history.down.sql")
	if e != nil {
		t.Fatal(e)
	}
	if _, e = s.db.Exec(string(down9)); e != nil {
		t.Fatal(e)
	}
	if _, e = s.db.Exec("SELECT bucket_start FROM metrics_history"); e == nil {
		t.Fatal("telemetry tables rollback failed")
	}
	down7, e := os.ReadFile("../../migrations/0007_notification_reads.down.sql")
	if e != nil {
		t.Fatal(e)
	}
	if _, e = s.db.Exec(string(down7)); e != nil {
		t.Fatal(e)
	}
	down4, e := os.ReadFile("../../migrations/0004_node_inventory.down.sql")
	if e != nil {
		t.Fatal(e)
	}
	if _, e = s.db.Exec(string(down4)); e != nil {
		t.Fatal(e)
	}
	if _, e = s.db.Exec("SELECT inventory_json FROM nodes"); e == nil {
		t.Fatal("inventory rollback failed")
	}
	down3, e := os.ReadFile("../../migrations/0003_system_settings.down.sql")
	if e != nil {
		t.Fatal(e)
	}
	if _, e = s.db.Exec(string(down3)); e != nil {
		t.Fatal(e)
	}
	down, err := os.ReadFile("../../migrations/0002_auth_and_task_leases.down.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.Exec(string(down)); err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.Exec(`SELECT * FROM web_sessions`); err == nil {
		t.Fatal("rollback did not remove session table")
	}
}

func TestRenamedMigrationPreservesExistingDatabase(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "existing.db")
	s, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.Bootstrap(ctx, auth.User{ID: "saved", Username: "saved", PasswordHash: "hash", Role: "admin"}); err != nil {
		s.Close()
		t.Fatal(err)
	}
	if _, err = s.db.Exec(`UPDATE schema_migrations SET version=? WHERE version=?`, "0002_m0.up.sql", "0002_auth_and_task_leases.up.sql"); err != nil {
		s.Close()
		t.Fatal(err)
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	if user, err := s.UserByName(ctx, "saved"); err != nil || user.ID != "saved" {
		s.Close()
		t.Fatal("renaming migration lost existing data", err)
	}
	var count int
	if err = s.db.QueryRow(`SELECT count(*) FROM schema_migrations`).Scan(&count); err != nil || count != sqliteMigrationCount(t) {
		s.Close()
		t.Fatal("migration history was duplicated", count, err)
	}
	if _, err = s.db.Exec(`UPDATE schema_migrations SET sha256='modified' WHERE version=?`, "0002_m0.up.sql"); err != nil {
		s.Close()
		t.Fatal(err)
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	if reopened, err := Open(ctx, path); err == nil {
		reopened.Close()
		t.Fatal("legacy filename bypassed checksum validation")
	}
}

func TestAtomicEnrollmentAndExpiry(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	a := auth.NewAgents(s)
	v, err := a.CreateEnrollment(ctx, "admin", "node", "nat")
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	results := make(chan error, 8)
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := s.Enroll(ctx, auth.Hash(v.Token), auth.Random())
			results <- err
		}()
	}
	wg.Wait()
	close(results)
	success := 0
	for e := range results {
		if e == nil {
			success++
		}
	}
	if success != 1 {
		t.Fatalf("consumed %d times", success)
	}
	var nodes int
	if err = s.db.QueryRow(`SELECT count(*) FROM nodes`).Scan(&nodes); err != nil || nodes != 1 {
		t.Fatal("not atomic", nodes, err)
	}
	v, err = a.CreateEnrollment(ctx, "admin", "expired", "nat")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.Exec(`UPDATE nodes SET enrollment_expires_at=? WHERE id=?`, at(time.Now().Add(-time.Second)), v.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Enroll(ctx, auth.Hash(v.Token), "key"); err == nil {
		t.Fatal("expired token accepted")
	}
}
func TestTaskLeaseAttemptFencingAndRecovery(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	if _, err := s.db.Exec(`INSERT INTO nodes(id,name,kind,state,created_at) VALUES('n','node','nat','online',?)`, now()); err != nil {
		t.Fatal(err)
	}
	task, err := s.CreateTask(ctx, "admin", "n", "key")
	if err != nil {
		t.Fatal(err)
	}
	d, err := s.Claim(ctx, "n")
	if err != nil || d == nil {
		t.Fatal(err)
	}
	var lease string
	if err = s.db.QueryRowContext(ctx, "SELECT lease_until FROM tasks WHERE id=?", task.ID).Scan(&lease); err != nil {
		t.Fatal(err)
	}
	if due, err := s.NextAgentTaskDeadline(ctx, "n", time.Now()); err != nil || at(due) != lease {
		t.Fatal("next wake must honor the persisted lease", due, lease, err)
	}
	if other, err := s.Claim(ctx, "n"); err != nil || other != nil {
		t.Fatal("lease claimed twice")
	}
	if _, err = s.db.Exec(`UPDATE tasks SET lease_until=? WHERE id=?`, at(time.Now().Add(-time.Second)), task.ID); err != nil {
		t.Fatal(err)
	}
	d2, err := s.Claim(ctx, "n")
	if err != nil || d2 == nil || *d2.Attempt != 2 {
		t.Fatal("expired lease not recovered", err)
	}
	reply := v1.TaskReply{TaskID: task.ID, ResourceID: "n", Attempt: 1, State: "succeeded", Inspection: &v1.Inspection{OS: "linux", Arch: "amd64", Hostname: "real"}}
	if err = s.Reply(ctx, "n", "task.result", reply); err != auth.ErrConflict {
		t.Fatal("stale attempt accepted", err)
	}
	reply.Attempt = 2
	if err = s.Reply(ctx, "other", "task.result", reply); err == nil {
		t.Fatal("cross-node reply accepted")
	}
	if err = s.Reply(ctx, "n", "task.result", reply); err != nil {
		t.Fatal(err)
	}
	got, err := s.Task(ctx, task.ID)
	if err != nil || got.State != "succeeded" {
		t.Fatal(got, err)
	}
	if err = s.Recover(ctx); err != nil {
		t.Fatal(err)
	}
	nodes, err := s.Nodes(ctx, 50, "")
	if err != nil || nodes[0].State != "offline" {
		t.Fatal(nodes, err)
	}
}

func TestExpiredCredentialsAndOfflineTaskExpiry(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	session := auth.Session{User: auth.User{ID: "admin", PasswordHash: "not-used"}, CSRF: "csrf", ExpiresAt: time.Now().Add(-time.Minute)}
	if err := s.SaveSession(ctx, "hash", session); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Session(ctx, "hash"); err != auth.ErrUnauthorized {
		t.Fatal("expired session accepted", err)
	}
	if _, err := s.db.Exec(`INSERT INTO nodes(id,name,kind,state,created_at) VALUES('n','node','nat','offline',?)`, now()); err != nil {
		t.Fatal(err)
	}
	task, err := s.CreateTask(ctx, "admin", "n", "expire")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.Exec(`UPDATE tasks SET deadline_at=? WHERE id=?`, at(time.Now().Add(-time.Minute)), task.ID); err != nil {
		t.Fatal(err)
	}
	if err = s.Expire(ctx); err != nil {
		t.Fatal(err)
	}
	got, err := s.Task(ctx, task.ID)
	if err != nil || got.State != "failed" {
		t.Fatal("offline task not expired", got, err)
	}
}

func TestEnrollmentBelongsToPendingNode(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	a := auth.NewAgents(s)
	v, err := a.CreateEnrollment(ctx, "admin", "first", "nat")
	if err != nil {
		t.Fatal(err)
	}
	nodes, err := s.Nodes(ctx, 50, "")
	if err != nil || len(nodes) != 1 || nodes[0].ID != v.ID || nodes[0].Name != "first" || nodes[0].Kind != "nat" || nodes[0].State != "pending" {
		t.Fatal(nodes, err)
	}
	var tables int
	if err = s.db.QueryRow("SELECT count(*) FROM sqlite_master WHERE type='table' AND name='enrollment_tokens'").Scan(&tables); err != nil || tables != 0 {
		t.Fatal("separate enrollment table remains", err)
	}
	var stored string
	if err = s.db.QueryRow("SELECT enrollment_token_hash FROM nodes WHERE id=?", v.ID).Scan(&stored); err != nil || stored != auth.Hash(v.Token) || stored == v.Token {
		t.Fatal("token storage", err)
	}
	id, err := s.Enroll(ctx, auth.Hash(v.Token), "key")
	if err != nil || id != v.ID {
		t.Fatal("enrollment changed node identity", id, err)
	}
	if again, err := s.Enroll(ctx, auth.Hash(v.Token), "key"); err != nil || again != id {
		t.Fatal("lost response recovery", again, err)
	}
	if _, err := s.Enroll(ctx, auth.Hash(v.Token), "other-key"); !errors.Is(err, auth.ErrUnauthorized) {
		t.Fatal("replay accepted", err)
	}
	nodes, err = s.Nodes(ctx, 50, "")
	if err != nil || len(nodes) != 1 || nodes[0].State != "offline" {
		t.Fatal("registration must not imply online", nodes, err)
	}

	second, err := a.CreateEnrollment(ctx, "admin", "second", "vps")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.Enroll(ctx, auth.Hash(second.Token), "key"); !errors.Is(err, auth.ErrConflict) {
		t.Fatal("duplicate key accepted", err)
	}
	var used sql.NullString
	var state string
	if err = s.db.QueryRow("SELECT state,enrollment_used_at FROM nodes WHERE id=?", second.ID).Scan(&state, &used); err != nil || state != "pending" || used.Valid {
		t.Fatal("failed binding consumed token", state, used, err)
	}
	if id, err = s.Enroll(ctx, auth.Hash(second.Token), "new-key"); err != nil || id != second.ID {
		t.Fatal("rolled-back token cannot register", id, err)
	}

	for _, revoke := range []func(context.Context, string, string) error{s.RevokeEnrollment, s.RevokeNode} {
		v, err := a.CreateEnrollment(ctx, "admin", "revoked", "vps")
		if err != nil {
			t.Fatal(err)
		}
		if err = revoke(ctx, "admin", v.ID); err != nil {
			t.Fatal(err)
		}
		if _, err = s.Enroll(ctx, auth.Hash(v.Token), auth.Random()); !errors.Is(err, auth.ErrUnauthorized) {
			t.Fatal("revoked node token accepted", err)
		}
	}
	if _, err = a.CreateEnrollment(ctx, "missing-user", "invalid", "vps"); err == nil {
		t.Fatal("invalid actor accepted")
	}
	nodes, err = s.Nodes(ctx, 50, "")
	if err != nil || len(nodes) != 4 {
		t.Fatal("failed creation left a node", nodes, err)
	}
}

func TestLegacyMonitoringDatabaseRejectedWithoutReset(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "old.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(`CREATE TABLE metric_rollups(value TEXT); CREATE TABLE preserved_account(value TEXT); INSERT INTO preserved_account VALUES('keep')`); err != nil {
		t.Fatal(err)
	}
	db.Close()
	if err = os.Chmod(path, 0600); err != nil {
		t.Fatal(err)
	}
	if s, err := Open(ctx, path); err == nil {
		s.Close()
		t.Fatal("old monitoring database accepted")
	}
	db, err = sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var value string
	if err = db.QueryRow(`SELECT value FROM preserved_account`).Scan(&value); err != nil || value != "keep" {
		t.Fatal("unrelated data changed", value, err)
	}
	var count int
	if err = db.QueryRow(`SELECT count(*) FROM sqlite_master WHERE name='schema_migrations'`).Scan(&count); err != nil || count != 0 {
		t.Fatal("migration started on unsupported database", count, err)
	}
}

func TestOfflineAlertSettingsMigration(t *testing.T) {
	for _, tc := range []struct{ revision, timeout, enabled, wantTimeout, wantMinutes int }{
		{1, 300, 1, 60, 5}, {2, 300, 0, 300, 0}, {3, 120, 1, 120, 5},
	} {
		db, err := sql.Open("sqlite", ":memory:")
		if err != nil {
			t.Fatal(err)
		}
		func() {
			defer db.Close()
			old, err := migrations.Files.ReadFile("0003_system_settings.up.sql")
			if err != nil {
				t.Fatal(err)
			}
			if _, err = db.Exec("CREATE TABLE nodes(id TEXT PRIMARY KEY,state TEXT); CREATE TABLE users(id TEXT PRIMARY KEY);" + string(old)); err != nil {
				t.Fatal(err)
			}
			if _, err = db.Exec("INSERT INTO system_settings VALUES(1,?,'Viorka','https://example.org',?,1,?,0,0)", tc.revision, tc.timeout, tc.enabled); err != nil {
				t.Fatal(err)
			}
			migration, err := migrations.Files.ReadFile("0023_offline_alerts.up.sql")
			if err != nil {
				t.Fatal(err)
			}
			if _, err = db.Exec(string(migration)); err != nil {
				t.Fatal(err)
			}
			var timeout, minutes int
			err = db.QueryRow("SELECT heartbeat_timeout_seconds,offline_alert_minutes FROM system_settings").Scan(&timeout, &minutes)
			if err != nil || timeout != tc.wantTimeout || minutes != tc.wantMinutes {
				t.Fatalf("%+v: timeout %d, delay %d: %v", tc, timeout, minutes, err)
			}
		}()
	}
}
