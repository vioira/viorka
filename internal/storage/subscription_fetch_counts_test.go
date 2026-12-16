package storage

import (
	"errors"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/vioira/viorka/internal/inventory"
	"github.com/vioira/viorka/internal/realtime"
	"github.com/vioira/viorka/internal/subscription"
)

func TestOverviewSubscriptionFetchCounts(t *testing.T) {
	s, edit := publishedSubscriptionFixture(t)
	ctx := t.Context()
	item, token, err := createTestSub(ctx, s, "admin", edit)
	if err != nil {
		t.Fatal(err)
	}
	updates := s.Events().Subscribe(func(change realtime.Change) bool {
		return change.Kind == "subscription.access"
	})
	defer updates.Close()

	ref := edit.Services[0]
	ua := "ExampleClient/1.0\n" + token + " ss://private@example.test:443 vless://abcd@example.test/test 12345678-1234-1234-1234-123456789abc"
	if _, err := s.PortalGrantLink(ctx, token, ref.EngineID, ref.ServiceID, ua); err != nil {
		t.Fatal(err)
	}
	if link, err := s.PortalGrantLink(ctx, token, ref.EngineID, "unassigned", ua); link != "" || !errors.Is(err, subscription.ErrNotFound) {
		t.Fatal("unexpected unassigned service result", err)
	}
	if _, err := s.PortalGrantLink(ctx, strings.Repeat("0", 64), ref.EngineID, ref.ServiceID, ua); !errors.Is(err, subscription.ErrNotFound) {
		t.Fatal("accepted unknown token", err)
	}
	records, err := s.SubscriptionAccess(ctx, "admin", item.ID)
	if err != nil || len(records) != 2 {
		t.Fatal("expected two authenticated portal accesses", len(records), err)
	}
	for i, record := range records {
		if record.Format != "link" || record.RuleID != "" || record.UserAgent != "ExampleClient/1.0 [redacted] [url] [url] [redacted]" || record.Result != []string{"no_services", "ok"}[i] {
			t.Fatal("unexpected portal access metadata", i)
		}
	}
	if changes, reset := updates.Drain(); reset || len(changes) > 0 {
		t.Fatal("portal link affected the download overview")
	}

	expired := time.Now().Add(-subscriptionFetchWindow - time.Minute).Unix()
	if _, err = s.db.Exec(`INSERT INTO subscription_fetch_counts(accessed_at,format,successes) VALUES(?,'mihomo',10)`, expired); err != nil {
		t.Fatal(err)
	}
	for i := range 21 {
		format := subscription.Mihomo
		if i%3 == 0 {
			format = subscription.SingBox
		}
		if _, err = s.FetchSubscription(ctx, token, "test", format); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.flushSubscriptionAccess(ctx); err != nil {
		t.Fatal(err)
	}
	changes, reset := updates.Drain()
	if reset || len(changes) != 1 || changes[0] != (realtime.Change{Kind: "subscription.access"}) {
		t.Fatal("missing batched download invalidation", changes)
	}
	for range 20 {
		if _, err = s.FetchSubscription(ctx, token, "unrecognized", ""); !errors.Is(err, subscription.ErrUnsupported) {
			t.Fatalf("expected failed download: %v", err)
		}
	}
	if changes, reset := updates.Drain(); reset || len(changes) != 0 {
		t.Fatalf("failed downloads changed successful fetches: %+v", changes)
	}
	logs, err := s.SubscriptionAccess(ctx, "admin", item.ID)
	if err != nil || len(logs) != 20 {
		t.Fatalf("bounded access log: %d %v", len(logs), err)
	}
	for _, log := range logs {
		if log.Result != "unrecognized" {
			t.Fatalf("expected failures to displace the successful detail records: %+v", logs)
		}
	}
	var pruned bool
	if err = s.db.QueryRow(`SELECT NOT EXISTS(SELECT 1 FROM subscription_fetch_counts WHERE accessed_at=?)`, expired).Scan(&pruned); err != nil || !pruned {
		t.Fatalf("expired aggregate retained: %v %v", pruned, err)
	}

	want := []inventory.OverviewClientFormatCount{
		{Format: subscription.Mihomo, Count: 14},
		{Format: subscription.SingBox, Count: 7},
	}
	checkOverview := func() {
		t.Helper()
		overview, err := s.Overview(ctx, "admin")
		if err != nil || overview.Members == nil || overview.Members.Fetches24h != 21 || overview.Members.Fetches24hPartial || !reflect.DeepEqual(overview.Members.Clients, want) {
			t.Fatalf("rolling fetches: %+v %v", overview.Members, err)
		}
	}
	checkOverview()
	if err = s.ClearSubscriptionAccess(ctx, "admin", item.ID); err != nil {
		t.Fatal(err)
	}
	checkOverview()
}

func TestOverviewSubscriptionFetchWindow(t *testing.T) {
	s := engineFixture(t)
	ctx := t.Context()
	clock := time.Date(2026, 11, 25, 12, 0, 0, 0, time.UTC)
	start := clock.Add(-subscriptionFetchWindow)
	coverage := start.Add(time.Hour)
	if _, err := s.db.Exec(`UPDATE subscription_fetch_coverage SET complete_since=? WHERE id=1`, coverage.Unix()); err != nil {
		t.Fatal(err)
	}
	for _, bucket := range []struct {
		when  time.Time
		count int
	}{
		{start, 8},
		{start.Add(time.Second), 2},
		{clock, 4},
		{clock.Add(2 * time.Hour), 16},
	} {
		if _, err := s.db.Exec(`INSERT INTO subscription_fetch_counts(accessed_at,format,successes) VALUES(?,'mihomo',?)`, bucket.when.Unix(), bucket.count); err != nil {
			t.Fatal(err)
		}
	}
	check := func(at time.Time, fetches int, partial bool, next time.Time) {
		t.Helper()
		var overview inventory.Overview
		var members inventory.OverviewMemberSummary
		err := s.overviewSubscriptionFetches(ctx, at, &overview, &members)
		if err != nil || members.Fetches24h != fetches || members.Fetches24hPartial != partial || !overview.NextChange.Equal(next) {
			t.Fatalf("at %v: members=%+v next=%v err=%v", at, members, overview.NextChange, err)
		}
	}
	check(clock, 6, true, clock.Add(time.Second))
	check(clock.Add(time.Second), 4, true, clock.Add(time.Hour))
	check(clock.Add(time.Hour), 4, false, clock.Add(subscriptionFetchWindow))
}

func TestOverviewSubscriptionFetchMigrationAndSnapshot(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "db")
	s, err := openRepositoryTestStore(t, path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	clock := time.Now().UTC()
	if _, err = s.db.Exec(dropTaskAttemptSchema(s.postgres) + `
		DROP TABLE agent_rollout_members; DROP TABLE agent_rollout;
		DROP TABLE history_cleanup_policies; DROP TABLE turnstile_settings;
		ALTER TABLE system_settings DROP COLUMN subscription_portal_header;
		ALTER TABLE user_quotas DROP COLUMN upload_bytes;
		ALTER TABLE subscription_templates DROP COLUMN node_name;
		ALTER TABLE subscription_template_history DROP COLUMN node_name;
		DROP TABLE operational_alert_states; DROP TABLE alert_silences;
		DROP INDEX notifications_created;
		DROP TABLE notification_reads; DROP TABLE notifications;
		CREATE TABLE notifications(id TEXT NOT NULL PRIMARY KEY,node_id TEXT NOT NULL REFERENCES nodes(id) ON DELETE CASCADE,created_at TEXT NOT NULL,message TEXT NOT NULL,title TEXT NOT NULL DEFAULT '节点离线',event_kind TEXT NOT NULL DEFAULT 'trigger' CONSTRAINT notifications_event_kind_check CHECK(event_kind IN ('trigger','repeat','recovery')));
		CREATE TABLE notification_reads(user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,notification_id TEXT NOT NULL REFERENCES notifications(id) ON DELETE CASCADE,PRIMARY KEY(user_id,notification_id));
		CREATE INDEX notification_reads_notification ON notification_reads(notification_id);
		DROP TABLE subscription_fetch_counts; DROP TABLE subscription_fetch_coverage;
		CREATE TABLE webauthn_challenges_old(token_hash TEXT NOT NULL PRIMARY KEY,user_id TEXT NOT NULL REFERENCES users(id), kind TEXT NOT NULL,binding TEXT NOT NULL,data TEXT NOT NULL,expires_at TEXT NOT NULL);
		INSERT INTO webauthn_challenges_old SELECT * FROM webauthn_challenges WHERE user_id IS NOT NULL;
		DROP TABLE webauthn_challenges;
		ALTER TABLE webauthn_challenges_old RENAME TO webauthn_challenges;
		ALTER TABLE engine_targets DROP COLUMN export_metadata;
		ALTER TABLE engine_operations DROP COLUMN export_metadata;
		DROP INDEX unprojected_restore_endpoints;
		ALTER TABLE subscription_restore_endpoints DROP COLUMN export_metadata;
		ALTER TABLE users DROP COLUMN deleted_at;
		ALTER TABLE status_publication DROP COLUMN show_billing;
		ALTER TABLE nodes DROP COLUMN engine_download_proxy_capable;
		ALTER TABLE relay_publications DROP COLUMN landing_confirmation;
		DELETE FROM subscription_templates WHERE id IN ('mihomo-url-test','sing-box-url-test','stash-url-test');
		UPDATE subscription_templates SET name='Mihomo 自动测速分流' WHERE id='mihomo';
		DROP INDEX engine_operation_history; DROP INDEX relay_binding_route; DROP INDEX port_allocation_public_port;
		ALTER TABLE nodes DROP COLUMN engine_musl;
		ALTER TABLE engine_operations DROP COLUMN requires_engine_musl;
		ALTER TABLE relay_public_probes DROP COLUMN refresh_failures;
		DROP INDEX tasks_active_deadline; DROP INDEX tasks_terminal_pruning;
		DROP INDEX tasks_created_id; DROP INDEX tasks_state_created_id; DROP INDEX nodes_online_seen; DROP INDEX audit_logs_created_id;
		CREATE INDEX idx_audit_logs_created ON audit_logs(created_at);
		ALTER TABLE subscription_rules DROP COLUMN order_key;
		ALTER TABLE nodes DROP COLUMN engine_profile;
		ALTER TABLE nodes DROP COLUMN outbound_ip_mode_capable;
		ALTER TABLE engines DROP COLUMN outbound_ip_mode;
		ALTER TABLE engine_drafts DROP COLUMN outbound_ip_mode;
		ALTER TABLE engine_operations DROP COLUMN requires_outbound_ip_mode;
		ALTER TABLE engine_targets DROP COLUMN requires_outbound_ip_mode;
		ALTER TABLE system_settings DROP COLUMN tcp_probe_concurrency;
		ALTER TABLE system_settings DROP COLUMN tcp_probe_low_resource_concurrency;
		ALTER TABLE node_telemetry_settings DROP COLUMN probe_concurrency_delivered;
		ALTER TABLE node_telemetry_settings DROP COLUMN probe_delivery;
		DELETE FROM schema_migrations WHERE version>='0014_subscription_fetch_counts.up.sql';
		INSERT INTO users(id,username,password_hash,role,created_at) VALUES('admin','admin','hash','admin','fixture'),('member','member',NULL,'member','fixture');
		INSERT INTO nodes(id,name,kind,state,created_at) VALUES('old-node','旧节点','vps','offline','fixture');
		INSERT INTO notifications(id,node_id,created_at,message) VALUES('old-notice','old-node','fixture','原通知');
		INSERT INTO notification_reads(user_id,notification_id) VALUES('admin','old-notice');
		INSERT INTO subscriptions(id,user_id,owner_id,name,mihomo_port,created_at,updated_at) VALUES('sub','member','admin','sub',7890,'fixture','fixture')`); err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.Exec(`INSERT INTO subscription_accesses(subscription_id,at,user_agent,rule_id,format,result) VALUES
			('sub',?,'','','mihomo','ok'),('sub',?,'','','sing-box','ok'),('sub',?,'','','mihomo','no_services'),
			('sub',?,'','','mihomo','ok'),('sub','now','','','mihomo','ok')`,
		at(clock.Add(-time.Minute)), at(clock.Add(-time.Minute)), at(clock), at(clock.Add(-25*time.Hour))); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if s.postgres {
			err = s.migratePostgres(ctx)
		} else {
			err = s.migrate(ctx, path, true)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	legacy, err := s.Notifications(ctx, "admin")
	if err != nil || len(legacy) != 1 || legacy[0].ID != "old-notice" || !legacy[0].Read || legacy[0].NodeID != "old-node" {
		t.Fatalf("lost migrated notice or read flag: %+v %v", legacy, err)
	}

	var presetName, originalName string
	if err := s.db.QueryRow(`SELECT p.name,t.name FROM subscription_templates p,subscription_templates t WHERE p.id='mihomo-url-test' AND t.id='mihomo'`).Scan(&presetName, &originalName); err != nil || originalName != "Mihomo 自动测速分流" || presetName != "Mihomo 自动测速分流 (2)" {
		t.Fatalf("routing preset upgrade: original=%q, preset=%q, error=%v", originalName, presetName, err)
	}
	overview, err := s.Overview(ctx, "admin")
	if err != nil || overview.Members == nil || overview.Members.Fetches24h != 2 || !overview.Members.Fetches24hPartial {
		t.Fatalf("legacy fetches should count once and remain marked partial: %+v %v", overview.Members, err)
	}
	// Simulate a snapshot made after enough time to have full coverage.
	if _, err = s.db.Exec(`UPDATE subscription_fetch_coverage SET complete_since=0 WHERE id=1`); err != nil {
		t.Fatal(err)
	}
	snapshot := filepath.Join(t.TempDir(), "snapshot.db")
	if err = s.Backup(ctx, snapshot); err != nil {
		t.Fatal(err)
	}
	if err = ValidateSnapshot(ctx, snapshot); err != nil {
		t.Fatal(err)
	}
	beforeRestore := time.Now().Unix()
	if err = PrepareRestoredSnapshot(ctx, snapshot); err != nil {
		t.Fatal(err)
	}
	if err = ValidateSnapshot(ctx, snapshot); err != nil {
		t.Fatal(err)
	}
	restored, err := snapshotDB(snapshot, true)
	if err != nil {
		t.Fatal(err)
	}
	defer restored.Close()
	var completeSince int64
	var successes int
	err = restored.QueryRow(`SELECT complete_since,(SELECT sum(successes) FROM subscription_fetch_counts) FROM subscription_fetch_coverage WHERE id=1`).Scan(&completeSince, &successes)
	if err != nil || completeSince < beforeRestore || successes != 2 {
		t.Fatalf("restored fetch coverage=%d, successes=%d, error=%v", completeSince, successes, err)
	}
}
