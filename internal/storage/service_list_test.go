package storage

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/vioira/viorka/internal/proxy"
)

func TestProxyServices(t *testing.T) {
	ctx := t.Context()
	s, route, _ := relayFixture(t)
	second := route.Draft.RelayEdit
	second.Name = "备用入口"
	second.Public.Port++
	second.Listen.Port++
	second.Version = 0
	if _, err := s.SaveRelay(ctx, "admin", "", second); err != nil {
		t.Fatal(err)
	}
	task, err := s.PublishRelay(ctx, "admin", route.ID, reviewRelay(route, "test-list"))
	if err != nil {
		t.Fatal(err)
	}
	replyRelay(t, s, task.ID, 1, "running")
	preset, err := s.CreateProtocolPreset(ctx, "admin", proxy.PresetConfig{Name: "备用预设", Protocol: "vless", Port: 7443, Transport: "tcp", Security: "reality", Site: "external", Target: "example.com:443", ServerName: "example.com", Fingerprint: "chrome"})
	if err != nil {
		t.Fatal(err)
	}
	svc := sampleService("one", 7443)
	svc.PresetID = preset.ID
	saveEngine(t, s, "xray", proxy.Draft{Services: []proxy.Service{svc}})
	e, err := s.Engine(ctx, "admin", "realm")
	if err != nil {
		t.Fatal(err)
	}
	manual := route.Draft
	manual.Name = "独立转发"
	manual.Listen.Port += 2
	manual.Public.Port += 2
	e.Draft.Services = append(e.Draft.Services, relayPath{RelayPath: manual}.rule("manual"))
	saveEngine(t, s, "realm", e.Draft)
	list := func(actor string, q proxy.ServiceListQuery) proxy.ServiceList {
		t.Helper()
		page, err := s.ProxyServices(ctx, actor, q)
		if err != nil {
			t.Fatal(err)
		}
		return page
	}
	first := list("admin", proxy.ServiceListQuery{Limit: 1, Selected: "sing/one"})
	if len(first.Items) != 1 || first.Items[0].ID != "realm/manual" || first.Total < 2 || first.Selected == nil || first.Selected.ID != "sing/one" || first.Selected.RelaySummary.Total != 2 || first.ManagedRelayCount != 1 || first.Counts.All != 4 || first.Counts.Running != 2 {
		t.Fatalf("unexpected first page: %+v", first)
	}
	next := list("admin", proxy.ServiceListQuery{Limit: 1, Offset: 0, Search: "备用入口", Access: "relayed"})
	if len(next.Items) != 1 || next.Items[0].ID != "sing/one" || next.Items[0].RelaySummary.Total != 2 || next.Total != 1 || next.Counts != first.Counts {
		t.Fatal(next)
	}
	direct := list("admin", proxy.ServiceListQuery{Limit: 50, Access: "direct", Engine: "xray", Status: "pending", Search: "备用预设"})
	if len(direct.Items) != 1 || direct.Items[0].ID != "xray/one" || direct.Items[0].RelaySummary.Total != 0 || !direct.Items[0].DraftChanged || direct.Items[0].PresetName != preset.Config.Name || direct.Items[0].Service.ListenPort != 7443 {
		t.Fatal(direct)
	}
	blocked := list("viewer", proxy.ServiceListQuery{Limit: 1, Selected: "sing/one"})
	if len(blocked.Items) != 0 || len(blocked.Nodes) != 0 || !blocked.Restricted || blocked.Selected != nil || blocked.Counts.All != 0 {
		t.Fatal(blocked)
	}
	// Entry-only access exposes a manual forward, never the managed rule
	// alongside it. Selecting the hidden ID must not bypass list filtering.
	if err := s.SetEngineGrant(ctx, "admin", "other", proxy.Grant{UserID: "viewer"}); err != nil {
		t.Fatal(err)
	}
	entry := list("viewer", proxy.ServiceListQuery{Limit: 50, Selected: "realm/" + route.ID})
	if len(entry.Items) != 1 || entry.Items[0].ID != "realm/manual" || entry.Total != 1 || entry.Selected != nil ||
		entry.ManagedRelayCount != 0 || entry.Counts.All != 1 || entry.Counts.Running != 0 {
		t.Fatal("managed route exposed as a manual Realm service")
	}
	hidden := list("viewer", proxy.ServiceListQuery{Limit: 1, Search: route.Draft.Name, Selected: "realm/" + route.ID})
	if hidden.Total != 0 || len(hidden.Items) != 0 || hidden.Selected != nil {
		t.Fatal("hidden route exposed by search or selection")
	}
	for _, node := range []string{"node", "other"} {
		if err := s.SetEngineGrant(ctx, "admin", node, proxy.Grant{UserID: "operator", CanManage: node == "other"}); err != nil {
			t.Fatal(err)
		}
	}
	limited := list("operator", proxy.ServiceListQuery{Limit: 50, Access: "relayed", Selected: "sing/one"})
	if len(limited.Items) != 0 || limited.Selected == nil || limited.Selected.RelaySummary.Total != 0 || limited.Selected.RelayEligible || limited.ManagedRelayCount != 1 {
		t.Fatal(limited)
	}
	raw, err := json.Marshal(first)
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"vless://", `"private_key"`, `"uuid"`, `"credentials"`} {
		if strings.Contains(string(raw), secret) {
			t.Fatal("ordinary list contains connection credentials")
		}
	}
}

func TestProxyServiceCountsAcrossPages(t *testing.T) {
	ctx := t.Context()
	s, edit := publishedSubscriptionFixture(t)
	if _, _, err := createTestSub(ctx, s, "admin", edit); err != nil {
		t.Fatal(err)
	}
	edit.Services[0].ServiceID = "two"
	if _, _, err := createTestSub(ctx, s, "admin", edit); err != nil {
		t.Fatal(err)
	}
	list := func(want proxy.ServiceCounts) {
		t.Helper()
		page, err := s.ProxyServices(ctx, "admin", proxy.ServiceListQuery{Limit: 1, Offset: 1, Selected: "sing/one"})
		if err != nil {
			t.Fatal(err)
		}
		if page.Total != 2 || page.Counts != want || len(page.Items) != 1 || page.Items[0].ID != "sing/two" || page.Selected == nil ||
			page.Items[0].AuthorizedUserCount != 1 || page.Selected.AuthorizedUserCount != 1 {
			t.Fatalf("counts or membership diverged: %+v", page)
		}
		for state, expected := range map[string]int{"running": want.Running, "pending": want.Pending, "attention": want.Attention} {
			filtered, err := s.ProxyServices(ctx, "admin", proxy.ServiceListQuery{Limit: 50, Status: state})
			if err != nil || filtered.Total != expected || len(filtered.Items) != expected || filtered.Counts != want {
				t.Fatalf("%s: %+v, %v", state, filtered, err)
			}
		}
	}
	list(proxy.ServiceCounts{All: 2, Running: 2})
	// A legacy JSON representation can differ while describing the same
	// service. An actual draft edit on its sibling must still count.
	var raw string
	if err := s.db.QueryRow("SELECT services_json FROM engine_drafts WHERE engine_id='sing'").Scan(&raw); err != nil {
		t.Fatal(err)
	}
	var draft []map[string]any
	if err := json.Unmarshal([]byte(raw), &draft); err != nil {
		t.Fatal(err)
	}
	draft[0]["shared_users"] = false
	draft[1]["name"] = "改名"
	updated, err := json.Marshal(draft)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.Exec("UPDATE engine_drafts SET services_json=? WHERE engine_id='sing'", string(updated)); err != nil {
		t.Fatal(err)
	}
	list(proxy.ServiceCounts{All: 2, Running: 2, Pending: 1})
	if _, err = s.db.Exec("UPDATE engine_targets SET sync_error='engine_invalid_config' WHERE engine_id='sing'"); err != nil {
		t.Fatal(err)
	}
	list(proxy.ServiceCounts{All: 2, Running: 2, Pending: 1, Attention: 2})
	if _, err = s.db.Exec("UPDATE nodes SET state='offline' WHERE id='node'"); err != nil {
		t.Fatal(err)
	}
	list(proxy.ServiceCounts{All: 2, Pending: 1, Attention: 2})
}

func TestProxyServiceCountsFollowPresetContent(t *testing.T) {
	ctx := t.Context()
	s := engineFixture(t)
	preset, err := s.CreateProtocolPreset(ctx, "admin", proxy.PresetConfig{Name: "list preset", Protocol: "vless", Port: 7443, Transport: "tcp", Security: "reality", Site: "external", Target: "example.com:443", ServerName: "example.com", Fingerprint: "chrome"})
	if err != nil {
		t.Fatal(err)
	}
	svc := sampleService("one", 7443)
	svc.PresetID = preset.ID
	draft := saveEngine(t, s, "xray", proxy.Draft{Services: []proxy.Service{svc}})
	task := actionEngine(t, s, "xray", "list-preset-test", "engine.apply", draft.Version)
	replyEngine(t, s, task, "running")
	readPending := func(expected int) {
		t.Helper()
		page, err := s.ProxyServices(ctx, "admin", proxy.ServiceListQuery{Limit: 10, Status: "pending"})
		if err != nil || page.Counts.Pending != expected || len(page.Items) != expected {
			t.Fatalf("counts %v, rows %d, want %d: %v", page.Counts, len(page.Items), expected, err)
		}
	}
	readPending(0)
	preset.Config.Port = 8443
	raw, err := json.Marshal(preset.Config)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.ExecContext(ctx, "UPDATE protocol_presets SET config_json=? WHERE id=?", string(raw), preset.ID); err != nil {
		t.Fatal(err)
	}
	readPending(1)
}
