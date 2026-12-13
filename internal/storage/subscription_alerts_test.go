package storage

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/vioira/viorka/internal/alerts"
	"github.com/vioira/viorka/internal/auth"
	"github.com/vioira/viorka/internal/inventory"
	"github.com/vioira/viorka/internal/subscription"
	v1 "github.com/vioira/viorka/protocol/v1"
)

func TestDownloadMetadataAndSearchGrants(t *testing.T) {
	ctx := t.Context()
	s, route, edit := relayFixture(t)
	item, token, err := createTestSub(ctx, s, "admin", edit)
	if err != nil {
		t.Fatal(err)
	}
	clock := time.Now().UTC()
	expiry := clock.AddDate(0, 0, 2).Format(time.DateOnly)
	if _, err = s.db.Exec("UPDATE user_quotas SET used_bytes=800,upload_bytes=310,expires_at=? WHERE user_id=? AND kind='subscription'", expiry, item.UserID); err != nil {
		t.Fatal(err)
	}
	out, err := s.FetchSubscription(ctx, token, "Mihomo", subscription.Mihomo)
	if err != nil {
		t.Fatal(err)
	}
	expires, _ := time.Parse(time.DateOnly, expiry)
	p := out.Profile
	if p.Upload != 310 || p.Download != 490 || p.Name != edit.Name || p.Expire != expires.AddDate(0, 0, 1).Unix() || p.PortalOrigin != "" {
		t.Fatal("unexpected profile", p)
	}
	if _, err = s.db.Exec("UPDATE user_quotas SET period_start='2000-01-01' WHERE user_id=?", item.UserID); err != nil {
		t.Fatal(err)
	}
	out, err = s.FetchSubscription(ctx, token, "Mihomo", subscription.Mihomo)
	if err != nil || out.Profile.Download+out.Profile.Upload != 0 {
		t.Fatal("stale billing period", err)
	}
	find := func(user, query, kind string, want bool) {
		t.Helper()
		results, err := s.SearchEntities(ctx, user, query)
		if err != nil {
			t.Fatal(err)
		}
		if slices.ContainsFunc(results.Items, func(r inventory.SearchItem) bool { return r.Kind == kind }) != want {
			t.Fatalf("search %s/%s for %s unexpected", query, kind, user)
		}
	}
	find("admin", "node", "node", true)
	find("admin", route.Draft.Name, "relay", true)
	find("viewer", route.ID, "relay", false)
	find("admin", "one", "service", true)
	find("viewer", "one", "service", false)
	find("admin", item.UserID, "member", true)
	find("operator", item.UserID, "member", false)
	if _, err = s.db.Exec("INSERT INTO engine_node_grants(user_id,node_id) VALUES('viewer','node')"); err != nil {
		t.Fatal(err)
	}
	find("viewer", "one", "service", true)
	find("admin", "%", "node", false)
}

func TestOperationalNotificationAudiences(t *testing.T) {
	s, edit := publishedSubscriptionFixture(t)
	ctx := t.Context()
	sub, _, err := createTestSub(ctx, s, "admin", edit)
	if err != nil {
		t.Fatal(err)
	}
	run := func(q string, args ...any) {
		t.Helper()
		if _, err := s.db.Exec(q, args...); err != nil {
			t.Fatal(err)
		}
	}
	run("UPDATE subscriptions SET owner_id='operator' WHERE id=?", sub.ID)
	run("UPDATE user_quotas SET limit_bytes=10,used_bytes=10 WHERE user_id=? AND kind='subscription'", sub.UserID)
	now := time.Now().UTC()
	run("UPDATE nodes SET rental_expires_at=? WHERE id='node'", at(now.Add(time.Hour)))
	run("UPDATE engines SET status='degraded' WHERE id='sing'")
	for range 2 {
		if err = s.EvaluateOperationalAlerts(ctx, now); err != nil {
			t.Fatal(err)
		}
	}
	if err = s.NotifyBackupFailure(ctx); err != nil {
		t.Fatal(err)
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err = audit(ctx, tx, "admin", "password.change", "user", "admin"); err != nil {
		tx.Rollback()
		t.Fatal(err)
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	expected := map[string][]string{"admin": {"backup", "engine", "rental", "security"}, "operator": {"quota"}, "viewer": {}}
	var sensitive string
	for _, user := range []string{"admin", "operator", "viewer"} {
		list, err := s.Notifications(ctx, user)
		if err != nil {
			t.Fatal(err)
		}
		var kinds []string
		for _, n := range list {
			kinds = append(kinds, n.EventKind)
			if n.EventKind == "security" {
				sensitive = n.ID
				if n.NodeID != "" {
					t.Fatal("system event incorrectly has node")
				}
			}
		}
		slices.Sort(kinds)
		if !slices.Equal(kinds, expected[user]) {
			t.Fatalf("%s saw %v", user, kinds)
		}
	}
	for _, read := range []bool{false, true} {
		if err = s.SetNotificationRead(ctx, "viewer", sensitive, read); !errors.Is(err, auth.ErrNotFound) {
			t.Fatal("viewer modified restricted notice", err)
		}
	}
	if err = s.MarkNotificationsRead(ctx, "operator", []string{sensitive}); !errors.Is(err, auth.ErrNotFound) {
		t.Fatal("batch leaked restricted notice", err)
	}
	if err = s.MarkNotificationsRead(ctx, "admin", []string{sensitive}); err != nil {
		t.Fatal(err)
	}
	run("UPDATE users SET role='viewer' WHERE id='operator'")
	if list, err := s.Notifications(ctx, "operator"); err != nil || len(list) != 0 {
		t.Fatal("demoted recipient retained access", err)
	}
}

func TestCategoryAlertsAndSilences(t *testing.T) {
	s := engineFixture(t)
	ctx := t.Context()
	catalog, err := s.CategoryCatalog(ctx)
	if err != nil {
		t.Fatal(err)
	}
	catalog.Items = append(catalog.Items, inventory.NodeCategory{ID: "edge", Kind: "tag", Name: "边缘"})
	if err = s.SaveCategories(ctx, "admin", catalog); err != nil {
		t.Fatal(err)
	}
	assign := func(action string) {
		t.Helper()
		v, e := s.CategoryCatalog(ctx)
		if e != nil {
			t.Fatal(e)
		}
		if e = s.AssignCategories(ctx, "admin", inventory.CategoryAssignment{Revision: v.Revision, Nodes: []string{"node"}, Action: action, Category: "edge"}); e != nil {
			t.Fatal(e)
		}
	}
	assign("add")
	c, err := s.AlertSettings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now().UTC().Add(time.Second).Truncate(time.Millisecond)
	rule := alerts.Rule{ID: "probe", Name: "延迟", Metric: "probe_latency", Mode: "all", Threshold: 90, WindowMinutes: 1, Enabled: true, Template: "default", Nodes: []string{}, Channels: []string{}, Categories: []string{"edge"}}
	c.Config.Rules = append(c.Config.Rules, rule)
	c.Config.Silences = []alerts.Silence{{ID: "daily", Name: "维护", RuleID: rule.ID, StartsAt: start, EndsAt: start.Add(time.Hour), Recurrence: "daily"}}
	if err = s.SaveAlertSettings(ctx, "admin", alerts.Edit{Config: c.Config}); err != nil {
		t.Fatal(err)
	}
	saved, err := s.AlertSettings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !saved.Config.Silenced("probe", start.Add(24*time.Hour)) || saved.Config.Silenced("probe", start.Add(25*time.Hour)) || saved.Config.Silenced("other", start) {
		t.Fatal("recurrence or rule boundary incorrect")
	}
	cfg := v1.DefaultTelemetrySettings()
	cfg.TcpProbe = &v1.TelemetryTCPProbeSettings{Targets: []string{"probe.test:443"}}
	windows := map[string]*alerts.Windows{"node": {}, "other": {}}
	sample := func(at time.Time, seq uint64) {
		t.Helper()
		for id, w := range windows {
			probe := v1.TelemetryTCPProbeBatch{SampledAt: at, Targets: []*v1.TelemetryTCPProbe{{Target: "PROBE.TEST.:443", Ping: 140}}}
			data := v1.TelemetryBatch{NodeID: id, RunID: "run", Full: []*v1.TelemetryFull{{Sequence: seq, SampledAt: at, TcpProbes: &probe}}}
			if err := s.EvaluateAlerts(ctx, data, cfg, true, [3]uint64{}, at, w); err != nil {
				t.Fatal(err)
			}
		}
	}
	sample(start, 1)
	sample(start.Add(time.Minute), 2)
	if list, err := s.Notifications(ctx, "admin"); err != nil || len(list) != 0 {
		t.Fatal("maintenance failed to suppress the trigger", err)
	}
	sample(start.Add(time.Hour), 3)
	sample(start.Add(time.Hour+time.Minute), 4)
	if list, err := s.Notifications(ctx, "admin"); err != nil || len(list) != 1 || list[0].NodeID != "node" {
		t.Fatalf("expected one in-scope incident after maintenance: %+v %v", list, err)
	}
	assign("remove")
	sample(start.Add(time.Hour+2*time.Minute), 5)
	sample(start.Add(time.Hour+3*time.Minute), 6)
	if list, err := s.Notifications(ctx, "admin"); err != nil || len(list) != 1 {
		t.Fatalf("removed category produced an incident: %+v %v", list, err)
	}
	var count int
	if err = s.db.QueryRow("SELECT count(*) FROM alert_states WHERE rule_id='probe'").Scan(&count); err != nil || count != 0 {
		t.Fatal("stale incident after membership removal", err)
	}
}

func TestSearchEntitiesExtendedKinds(t *testing.T) {
	ctx := t.Context()
	s, _, _ := relayFixture(t)
	if _, err := s.db.Exec(`INSERT INTO protocol_presets(id,name,protocol,config_json,created_at) VALUES('p-edge','Edge Reality Preset','vless','{}',?)`, now()); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`INSERT INTO outbound_configs(id,name,version,config_encrypted,created_at) VALUES('ob-jp','Tokyo Egress',1,'enc',?)`, now()); err != nil {
		t.Fatal(err)
	}
	leaf := strings.Repeat("a", 64)
	content := strings.Repeat("b", 64)
	for _, c := range []struct {
		id, name, cn, san string
	}{
		{"c-granted", "Granted Edge Cert", "edge.allowed.test", `["*.allowed.test","alt-allowed.test"]`},
		{"c-hidden", "Private Root Cert", "hidden.secret.test", `["secret-san.test"]`},
	} {
		if _, err := s.db.Exec(`INSERT INTO certificates(id,name,source,latest_version,target_version,created_by,created_at,updated_at) VALUES(?,?,'manual',1,1,'admin',?,?)`, c.id, c.name, now(), now()); err != nil {
			t.Fatal(err)
		}
		if _, err := s.db.Exec(`INSERT INTO certificate_versions(certificate_id,version,leaf_sha256,content_sha256,subject_cn,san_json,not_before,not_after,fullchain_pem,privkey_encrypted,created_by,created_at) VALUES(?,1,?,?,?,?,?,?,'pem','enc','admin',?)`, c.id, leaf, content, c.cn, c.san, now(), now(), now()); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.db.Exec(`INSERT INTO engine_node_grants(user_id,node_id) VALUES('viewer','node')`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`INSERT INTO certificate_node_grants(certificate_id,node_id,granted_by,granted_at) VALUES('c-granted','node','admin',?)`, now()); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`INSERT INTO subscription_templates(id,name,format,body,replacements_json,script,version,builtin) VALUES('tpl-edge','Custom Edge Mihomo','mihomo','mixed-port: 7890','[]','',1,0)`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`INSERT INTO subscription_rules(id,name,template_id,conditions_json,position,version,enabled) VALUES('rule-edge','Custom Edge UA','tpl-edge','[{"kind":"contains","pattern":"EdgeClient"}]',50,1,1)`); err != nil {
		t.Fatal(err)
	}

	assertFound := func(user, query, kind string, want bool) {
		t.Helper()
		res, err := s.SearchEntities(ctx, user, query)
		if err != nil {
			t.Fatal(err)
		}
		got := slices.ContainsFunc(res.Items, func(item inventory.SearchItem) bool { return item.Kind == kind })
		if got != want {
			t.Fatalf("search %q kind=%s user=%s got=%v want=%v (items=%+v)", query, kind, user, got, want, res.Items)
		}
	}

	assertFound("admin", "Edge Reality", "preset", true)
	assertFound("admin", "Tokyo Egress", "outbound", true)
	assertFound("admin", "alt-allowed.test", "certificate", true)
	assertFound("viewer", "alt-allowed.test", "certificate", true)
	assertFound("viewer", "secret-san.test", "certificate", false)
	assertFound("admin", "Custom Edge Mihomo", "template", true)
	assertFound("admin", "EdgeClient", "rule", true)
}
