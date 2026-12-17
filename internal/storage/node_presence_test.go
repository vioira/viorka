package storage

import (
	"context"
	"testing"
	"time"

	"github.com/vioira/viorka/internal/alerts"
	v1 "github.com/vioira/viorka/protocol/v1"
)

func TestOfflineBatchPrioritizesMissingHeartbeat(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	if err := s.InitSettings(ctx, "https://example.com"); err != nil {
		t.Fatal(err)
	}
	// Fill one batch with expired heartbeats plus one node with no heartbeat.
	_, err := s.db.Exec(`WITH RECURSIVE seq(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM seq WHERE i<100)
		INSERT INTO nodes(id,name,kind,state,created_at,last_seen_at)
		SELECT 'old-'||i,'old','vps','online',?,? FROM seq`, now(), at(time.Now().Add(-time.Hour)))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`INSERT INTO nodes(id,name,kind,state,created_at) VALUES('missing','missing','vps','online',?)`, now()); err != nil {
		t.Fatal(err)
	}
	if err := s.ExpireOffline(ctx, time.Now()); err != nil {
		t.Fatal(err)
	}
	node, err := s.Node(ctx, "missing")
	if err != nil || node.State != "offline" {
		t.Fatalf("node without heartbeat: state=%q err=%v", node.State, err)
	}
}

func TestOfflineWindowAndRecovery(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	if err := s.InitSettings(ctx, "https://example.com"); err != nil {
		t.Fatal(err)
	}
	last := time.Now().UTC()
	if _, err := s.db.Exec(`INSERT INTO nodes(id,name,kind,state,created_at,last_seen_at) VALUES('node','node','vps','online',?,?)`, at(last), at(last)); err != nil {
		t.Fatal(err)
	}
	check := func(state string, count int) {
		t.Helper()
		n, err := s.Node(ctx, "node")
		if err != nil || n.State != state {
			t.Fatalf("node: %+v %v", n, err)
		}
		items, err := s.Notifications(ctx, "admin")
		if err != nil || len(items) != count {
			t.Fatalf("notifications: %d %v", len(items), err)
		}
	}
	expire := func(age time.Duration) {
		t.Helper()
		if err := s.ExpireOffline(ctx, last.Add(age)); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Recover(ctx); err != nil {
		t.Fatal(err)
	}
	check("online", 0)
	expire(60 * time.Second)
	check("online", 0)
	if _, err := s.db.Exec(`UPDATE system_settings SET heartbeat_timeout_seconds=600`); err != nil {
		t.Fatal(err)
	}
	expire(301 * time.Second)
	check("online", 0)
	if _, err := s.db.Exec(`UPDATE system_settings SET heartbeat_timeout_seconds=60`); err != nil {
		t.Fatal(err)
	}
	expire(61 * time.Second)
	check("offline", 0)
	expire(360 * time.Second)
	check("offline", 0)
	expire(361 * time.Second)
	check("offline", 1)
	expire(362 * time.Second)
	check("offline", 1)
	if err := s.Online(ctx, "node", v1.Hello{}); err != nil {
		t.Fatal(err)
	}
	if err := s.Heartbeat(ctx, "node"); err != nil {
		t.Fatal(err)
	}
	if err := s.ExpireOffline(ctx, time.Now()); err != nil {
		t.Fatal(err)
	}
	check("online", 2)
	if _, err := s.db.Exec(`UPDATE system_settings SET offline_alert_minutes=0`); err != nil {
		t.Fatal(err)
	}
	expire(time.Hour)
	check("offline", 2)
}

func TestOfflineAlertPolicyChanges(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	if err := s.InitSettings(ctx, "https://example.com"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec("INSERT INTO nodes(id,name,kind,state,created_at) VALUES('node','node','vps','online',?)", now()); err != nil {
		t.Fatal(err)
	}
	current := time.Now()
	tick := func(after time.Duration, want int) {
		t.Helper()
		if err := s.ExpireOffline(ctx, current.Add(after)); err != nil {
			t.Fatal(err)
		}
		items, err := s.Notifications(ctx, "admin")
		if err != nil || len(items) != want {
			t.Fatalf("after %v: got %d notifications, want %d: %v", after, len(items), want, err)
		}
	}
	setDelay := func(minutes int) {
		t.Helper()
		cfg, err := s.Settings(ctx)
		if err != nil {
			t.Fatal(err)
		}
		cfg.OfflineAlertMinutes = minutes
		if err := s.SaveSettings(ctx, "admin", cfg); err != nil {
			t.Fatal(err)
		}
	}
	reconnect := func() {
		t.Helper()
		if err := s.Online(ctx, "node", v1.Hello{}); err != nil {
			t.Fatal(err)
		}
	}
	checkStatus := func(rule, want string) {
		t.Helper()
		page, err := s.AlertRuleStatus(ctx, rule, 0, 50)
		if err != nil || len(page.Items) != 1 || page.Items[0].State != want || page.Items[0].Active != (want == "high") {
			t.Fatalf("offline rule %s status = %+v, want %s: %v", rule, page.Items, want, err)
		}
	}
	v, err := s.AlertSettings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	// An explicit opt-out must survive saving the rule and changing its window.
	v.Config.Rules[0].Recovery = false
	v.Config.Rules = append(v.Config.Rules, alerts.Rule{
		ID: "custom", Name: "长时间离线", Enabled: true, Metric: "offline", Mode: "duration", WindowMinutes: 60,
		Template: alerts.OfflineTemplate, Nodes: []string{}, Channels: []string{},
	})
	if err := s.SaveAlertSettings(ctx, "admin", alerts.Edit{Config: v.Config}); err != nil {
		t.Fatal(err)
	}
	tick(0, 0)
	checkStatus(alerts.Builtin, "waiting")
	reconnect()
	checkStatus(alerts.Builtin, "normal")
	tick(5*time.Minute, 0) // New outage starts now; the old timer was cancelled.
	setDelay(10)
	tick(10*time.Minute, 0)
	setDelay(6)
	tick(11*time.Minute, 1)
	checkStatus(alerts.Builtin, "high")
	tick(12*time.Minute, 1)
	reconnect()
	tick(13*time.Minute, 1)
	setDelay(0)
	checkStatus(alerts.Builtin, "disabled")
	setDelay(5)
	tick(20*time.Minute, 1) // Disabling cancelled the pending notification.
	checkStatus(alerts.Builtin, "skipped")
	checkStatus("custom", "waiting")
	reconnect()
	tick(21*time.Minute, 1) // A late stop frame must preserve the original outage.
	checkStatus(alerts.Builtin, "waiting")
	if err := s.AgentStopped(ctx, "node"); err != nil {
		t.Fatal(err)
	}
	tick(26*time.Minute-time.Second, 1)
	tick(26*time.Minute, 2)
	checkStatus(alerts.Builtin, "high")
	checkStatus("custom", "waiting")
	tick(81*time.Minute, 3)
	checkStatus("custom", "high")
}

func TestOfflineShutdownAndRecovery(t *testing.T) {
	ctx := t.Context()
	s := testStore(t)
	if err := s.InitSettings(ctx, "https://example.com"); err != nil {
		t.Fatal(err)
	}
	metricNode(t, s, "vps")
	view, err := s.AlertSettings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	cfg := view.Config
	if len(cfg.Rules) != 1 || cfg.Rules[0].ID != alerts.Builtin || !cfg.Rules[0].Recovery {
		t.Fatalf("expected default offline rule with recovery enabled, got %+v", cfg.Rules)
	}
	cfg.Timezone = "Asia/Shanghai"
	cfg.Channels = []alerts.Channel{{ID: "bark", Name: "Bark", Kind: "bark", Target: "https://api.day.app"}}
	cfg.Rules[0].Channels = []string{"bark"}
	if err := s.SaveAlertSettings(ctx, "admin", alerts.Edit{Config: cfg, Secrets: map[string]string{"bark": "test-key"}}); err != nil {
		t.Fatal(err)
	}
	online := func() {
		t.Helper()
		if err := s.Online(ctx, "vps", v1.Hello{}); err != nil {
			t.Fatal(err)
		}
	}
	check := func(kinds ...string) {
		t.Helper()
		items, err := s.Notifications(ctx, "admin")
		if err != nil || len(items) != len(kinds) {
			t.Fatalf("inbox: got %v, want %v: %v", items, kinds, err)
		}
		for i, kind := range kinds {
			if items[i].EventKind != kind || items[i].NodeID != "vps" {
				t.Fatalf("notification %d: got %+v, want %s for vps", i, items[i], kind)
			}
		}
		v, err := s.AlertSettings(ctx)
		if err != nil || v.Queues["bark"].Pending != len(kinds) {
			t.Fatalf("Bark queue: got %+v, want %d messages: %v", v.Queues, len(kinds), err)
		}
	}
	online()
	if err := s.AgentStopped(ctx, "vps"); err != nil {
		t.Fatal(err)
	}
	online() // A short restart is silent in both directions.
	check()
	if err := s.AgentStopped(ctx, "vps"); err != nil {
		t.Fatal(err)
	}
	stopped := time.Now()
	if err := s.ExpireOffline(ctx, stopped.Add(4*time.Minute)); err != nil {
		t.Fatal(err)
	}
	check()
	for _, delay := range []time.Duration{5 * time.Minute, 10 * time.Minute} {
		if err := s.ExpireOffline(ctx, stopped.Add(delay)); err != nil {
			t.Fatal(err)
		}
		check("trigger")
	}
	online()
	online()
	check("recovery", "trigger")
}

func TestOfflineReconnectBeforeNextTick(t *testing.T) {
	ctx := t.Context()
	s := testStore(t)
	if err := s.InitSettings(ctx, "https://example.com"); err != nil {
		t.Fatal(err)
	}
	view, err := s.AlertSettings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	cfg := view.Config
	silent := cfg.Rules[0]
	silent.ID = "maintenance"
	cfg.Rules = append(cfg.Rules, silent)
	cfg.Silences = []alerts.Silence{{
		ID: "planned", Name: "维护", RuleID: silent.ID, Recurrence: "once",
		StartsAt: time.Now().Add(-time.Hour), EndsAt: time.Now().Add(time.Hour),
	}}
	if err := s.SaveAlertSettings(ctx, "admin", alerts.Edit{Config: cfg}); err != nil {
		t.Fatal(err)
	}
	start := time.Now().Add(-5 * time.Minute)
	if _, err := s.db.Exec("INSERT INTO nodes(id,name,kind,state,created_at) VALUES('vps','vps','vps','online',?)", at(start)); err != nil {
		t.Fatal(err)
	}
	// The heartbeat timed out five minutes ago, but no tick has evaluated
	// the completed window yet. Only the unsilenced rule should fire.
	if err := s.ExpireOffline(ctx, start); err != nil {
		t.Fatal(err)
	}
	if err := s.Online(ctx, "vps", v1.Hello{}); err != nil {
		t.Fatal(err)
	}
	items, err := s.Notifications(ctx, "admin")
	if err != nil || len(items) != 2 || items[0].EventKind != "recovery" || items[1].EventKind != "trigger" {
		t.Fatalf("missed completed window: %+v %v", items, err)
	}
}
