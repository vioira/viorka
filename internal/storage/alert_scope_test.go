package storage

import (
	"slices"
	"testing"
	"time"

	"github.com/vioira/viorka/internal/alerts"
	"github.com/vioira/viorka/internal/inventory"
	v1 "github.com/vioira/viorka/protocol/v1"
)

func TestOfflineAlertExclusions(t *testing.T) {
	s, ctx := testStore(t), t.Context()
	if err := s.InitSettings(ctx, "https://panel.test"); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"skip", "first", "tagged"} {
		metricNode(t, s, id)
	}
	catalog, err := s.CategoryCatalog(ctx)
	if err != nil {
		t.Fatal(err)
	}
	catalog.Items = []inventory.NodeCategory{{ID: "lab", Kind: "tag", Name: "测试"}}
	if err = s.SaveCategories(ctx, "admin", catalog); err != nil {
		t.Fatal(err)
	}
	assign := func(id string) {
		t.Helper()
		catalog.Revision++
		if err := s.AssignCategories(ctx, "admin", inventory.CategoryAssignment{Revision: catalog.Revision, Nodes: []string{id}, Category: "lab", Action: "add"}); err != nil {
			t.Fatal(err)
		}
	}
	assign("tagged")
	settings := func() alerts.Config {
		t.Helper()
		view, err := s.AlertSettings(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return view.Config
	}
	cfg := settings()
	cfg.Rules[0].ExcludeNodes = []string{"skip"}
	cfg.Rules[0].ExcludeCategories = []string{"lab"}
	if err := s.SaveAlertSettings(ctx, "admin", alerts.Edit{Config: cfg}); err != nil {
		t.Fatal(err)
	}
	metricNode(t, s, "future")
	checkScope := func(want ...string) {
		t.Helper()
		for i, id := range want {
			page, err := s.AlertRuleStatus(ctx, alerts.Builtin, i, 1)
			if err != nil || page.Total != len(want) || len(page.Items) != 1 || page.Items[0].ID != id {
				t.Fatalf("scope page %d = %+v, want %v: %v", i, page, want, err)
			}
		}
	}
	checkScope("first", "future")
	now := time.Now()
	since := at(now.Add(-6 * time.Minute))
	if _, err := s.db.Exec("UPDATE nodes SET state='offline',outage_since=?,offline_alert_since=?", since, since); err != nil {
		t.Fatal(err)
	}
	if err := s.ExpireOffline(ctx, now); err != nil {
		t.Fatal(err)
	}
	items, err := s.Notifications(ctx, "admin")
	if err != nil || len(items) != 2 || items[0].NodeID == items[1].NodeID {
		t.Fatalf("offline alerts = %+v: %v", items, err)
	}
	for _, item := range items {
		if item.NodeID != "first" && item.NodeID != "future" {
			t.Fatalf("offline alert for excluded node %s", item.NodeID)
		}
	}
	// Exclude another node in an open incident. Keep the other node's reminder clock.
	cfg = settings()
	cfg.Rules[0].ExcludeNodes = []string{"skip", "first"}
	if err := s.SaveAlertSettings(ctx, "admin", alerts.Edit{Config: cfg}); err != nil {
		t.Fatal(err)
	}
	checkScope("future")
	if err := s.ExpireOffline(ctx, now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"skip", "tagged", "first", "future"} {
		if err := s.Online(ctx, id, v1.Hello{}); err != nil {
			t.Fatal(err)
		}
	}
	items, err = s.Notifications(ctx, "admin")
	if err != nil || len(items) != 3 || items[0].EventKind != "recovery" || items[0].NodeID != "future" {
		t.Fatalf("unexpected repeat, catch-up or recovery = %+v: %v", items, err)
	}
	var count int
	if err = s.db.QueryRow("SELECT count(*) FROM alert_states").Scan(&count); err != nil || count != 0 {
		t.Fatal("excluded incident not pruned", count, err)
	}
	for i, id := range []string{"skip", "first"} {
		if err := s.Offline(ctx, id); err != nil {
			t.Fatal(err)
		}
		if err := s.DeleteNode(ctx, "admin", id); err != nil {
			t.Fatal(err)
		}
		after := settings()
		if after.Revision != cfg.Revision+2+i || !after.Rules[0].Enabled || !slices.Equal(after.Rules[0].ExcludeNodes, cfg.Rules[0].ExcludeNodes[i+1:]) {
			t.Fatalf("deleting excluded %s must only remove its exception: %+v", id, after.Rules[0])
		}
	}
	checkScope("future")
	// A negative-only category rule must also prune incidents on membership edits.
	if err = s.Offline(ctx, "future"); err != nil {
		t.Fatal(err)
	}
	if err = s.ExpireOffline(ctx, time.Now().Add(6*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if err = s.db.QueryRow("SELECT count(*) FROM alert_states").Scan(&count); err != nil || count != 1 {
		t.Fatal("missing offline incident", count, err)
	}
	assign("future")
	if err = s.db.QueryRow("SELECT count(*) FROM alert_states").Scan(&count); err != nil || count != 0 {
		t.Fatal("stale incident after category exclusion", count, err)
	}
}

func TestMetricAlertExclusions(t *testing.T) {
	s, ctx := testStore(t), t.Context()
	if err := s.InitSettings(ctx, "https://panel.test"); err != nil {
		t.Fatal(err)
	}
	group := inventory.NodeCategory{ID: "edge", Kind: "group", Name: "边缘"}
	tag := inventory.NodeCategory{ID: "maintenance", Kind: "tag", Name: "维护中"}
	catalog, err := s.CategoryCatalog(ctx)
	if err != nil {
		t.Fatal(err)
	}
	catalog.Items = []inventory.NodeCategory{group, tag}
	if err = s.SaveCategories(ctx, "admin", catalog); err != nil {
		t.Fatal(err)
	}
	assign := func(action, category string, ids ...string) {
		t.Helper()
		catalog.Revision++
		if err := s.AssignCategories(ctx, "admin", inventory.CategoryAssignment{Revision: catalog.Revision, Nodes: ids, Category: category, Action: action}); err != nil {
			t.Fatal(err)
		}
	}
	windows := map[string]*alerts.Windows{"a": {}, "b": {}, "c": {}, "d": {}, "outside": {}}
	for id := range windows {
		metricNode(t, s, id)
	}
	assign("group", group.ID, "a", "b", "c", "d")
	assign("add", tag.ID, "b")
	view, err := s.AlertSettings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	r := alerts.Rule{ID: "cpu", Name: "CPU", Enabled: true, Metric: "cpu", Mode: "average", Threshold: 80, WindowMinutes: 1,
		Nodes: []string{}, Categories: []string{group.ID}, ExcludeNodes: []string{"a"}, ExcludeCategories: []string{tag.ID}, Channels: []string{}, Template: "default"}
	view.Config.Rules = append(view.Config.Rules, r)
	if err := s.SaveAlertSettings(ctx, "admin", alerts.Edit{Config: view.Config}); err != nil {
		t.Fatal(err)
	}
	start := time.Now().Add(time.Second)
	sample := func(step int) {
		t.Helper()
		timestamp := start.Add(time.Duration(step) * 30 * time.Second)
		for id, w := range windows {
			cpu := 95.0
			batch := v1.TelemetryBatch{NodeID: id, RunID: "run", Fast: []*v1.TelemetryFast{{SampledAt: timestamp, Sequence: uint64(step + 1), CPUPercent: &cpu}}}
			if err := s.EvaluateAlerts(ctx, batch, v1.DefaultTelemetrySettings(), true, [3]uint64{}, timestamp, w); err != nil {
				t.Fatal(err)
			}
		}
	}
	for step := 0; step <= 2; step++ {
		sample(step)
	}
	page, err := s.AlertRuleStatus(ctx, r.ID, 0, 50)
	if err != nil || page.Total != 2 || len(page.Items) != 2 || page.Items[0].ID != "c" || page.Items[1].ID != "d" || !page.Items[0].Active || !page.Items[1].Active {
		t.Fatalf("wrong active scope %+v: %v", page, err)
	}
	view, err = s.AlertSettings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	cpu := &view.Config.Rules[1]
	cpu.ExcludeNodes = append(cpu.ExcludeNodes, "d")
	// Ensure a reset of effective_ms would be visible even on a fast SQLite run.
	time.Sleep(time.Until(time.UnixMilli(cpu.Since + 1)))
	if err := s.SaveAlertSettings(ctx, "admin", alerts.Edit{Config: view.Config}); err != nil {
		t.Fatal(err)
	}
	page, err = s.AlertRuleStatus(ctx, r.ID, 0, 50)
	if err != nil || page.Total != 1 || len(page.Items) != 1 || page.Items[0].ID != "c" || !page.Items[0].Active || page.Items[0].State != "high" {
		t.Fatalf("narrowing the scope reset a retained node's reading: %+v %v", page, err)
	}
	assign("add", tag.ID, "c")
	assign("remove", tag.ID, "b")
	for step := 3; step <= 5; step++ {
		sample(step)
	}
	items, err := s.Notifications(ctx, "admin")
	if err != nil || len(items) != 3 || items[0].NodeID != "b" {
		t.Fatalf("metric scope did not follow membership changes: %+v %v", items, err)
	}
	var count int
	if err := s.db.QueryRow("SELECT count(*) FROM alert_states WHERE rule_id=?", r.ID).Scan(&count); err != nil || count != 1 {
		t.Fatalf("active incidents %d: %v", count, err)
	}
	page, err = s.AlertRuleStatus(ctx, r.ID, 0, 50)
	if err != nil || page.Total != 1 || len(page.Items) != 1 || page.Items[0].ID != "b" || !page.Items[0].Active {
		t.Fatalf("wrong scope after membership change %+v: %v", page, err)
	}
	view, err = s.AlertSettings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	view.Config.Rules[1].ExcludeNodes = nil
	if err := s.SaveAlertSettings(ctx, "admin", alerts.Edit{Config: view.Config}); err != nil {
		t.Fatal(err)
	}
	page, err = s.AlertRuleStatus(ctx, r.ID, 0, 50)
	if err != nil || page.Total != 3 || len(page.Items) != 3 || page.Items[2].ID != "d" || page.Items[2].State != "insufficient" || page.Items[2].Active {
		t.Fatalf("a re-included node reused its previous incident or reading: %+v %v", page, err)
	}
}
