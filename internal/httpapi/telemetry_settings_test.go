package httpapi

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	v1 "github.com/vioira/viorka/protocol/v1"
)

func TestTelemetrySettingsREST(t *testing.T) {
	f := setup(t, "admin")
	node, _ := f.enroll()
	other, _ := f.enroll()
	path := "/api/v1/nodes/" + node + "/telemetry-settings"
	combined := decodeResponse[TelemetrySettingsResponse](t, f.request("GET", path, nil, true), 200)
	if combined.Status.State != "pending" || combined.ProbeMethod != "icmp" || combined.TcpProbe != nil {
		t.Fatal(combined)
	}
	defaults := combined.TelemetrySettings
	if defaults != v1.DefaultTelemetrySettings() {
		t.Fatal(defaults)
	}
	initial := decodeResponse[TelemetrySettingsStatus](t, f.request("GET", path+"/status", nil, true), 200)
	if initial.State != "pending" || initial.Result != nil {
		t.Fatal(initial)
	}
	next := defaults
	next.LogLevel = "debug"
	next.CollectionSeconds = 60
	next.HttpReportSeconds = 30
	saved := decodeResponse[v1.TelemetrySettings](t, f.request("PUT", path, next, true), 200)
	if saved.LogLevel != "debug" || saved.Revision != 2 || saved.CollectionSeconds != 60 || saved.HttpReportSeconds != 30 {
		t.Fatal(saved)
	}
	expectStatus(t, f.request("PUT", path, next, true), 409)
	for _, change := range []func(*v1.TelemetrySettings){
		func(s *v1.TelemetrySettings) { s.LogLevel = "trace" }, func(s *v1.TelemetrySettings) { s.CollectionSeconds = 0 }, func(s *v1.TelemetrySettings) { s.CollectionSeconds = 61 }, func(s *v1.TelemetrySettings) { s.HttpReportSeconds = 29 }, func(s *v1.TelemetrySettings) { s.HttpReportSeconds = 181 }, func(s *v1.TelemetrySettings) { s.WssReportSeconds = 0 }, func(s *v1.TelemetrySettings) { s.WssReportSeconds = 6 }, func(s *v1.TelemetrySettings) { s.ConnectionMode = "wss" },
	} {
		bad := saved
		change(&bad)
		expectStatus(t, f.request("PUT", path, bad, true), 400)
	}
	expectStatus(t, f.request("PUT", path, map[string]any{"revision": 2, "collection_seconds": nil, "http_report_seconds": 30, "wss_report_seconds": 2, "connection_mode": "auto_http_wss"}, true), 400)
	expectStatus(t, f.request("PUT", path, map[string]any{"revision": 2, "collection_seconds": 1, "http_report_seconds": 30, "wss_report_seconds": 2, "connection_mode": "auto_http_wss", "extra": true}, true), 400)
	expectStatus(t, f.request("PUT", path, json.RawMessage(`{"revision":2,"collection_seconds":1,"collection_seconds":60,"http_report_seconds":30,"wss_report_seconds":2,"connection_mode":"auto_http_wss"}`), true), 400)
	expectStatus(t, f.request("PUT", path, json.RawMessage(`{"revision":2,"collection_seconds":1,"http_report_seconds":30,"connection_mode":"auto_http_wss"}`), true), 400)
	expectStatus(t, f.request("PUT", path, json.RawMessage(`{"revision":2,"collection_seconds":1.5,"http_report_seconds":30,"wss_report_seconds":2,"connection_mode":"auto_http_wss"}`), true), 400)
	if current := decodeResponse[v1.TelemetrySettings](t, f.request("GET", path, nil, true), 200); current != saved {
		t.Fatal("invalid settings changed persisted value or revision", current)
	}
	expectStatus(t, f.request("GET", path+"?x=1", nil, true), 400)
	expectStatus(t, f.request("PUT", path, saved, false), 401)
	expectStatus(t, f.request("GET", path, nil, false), 401)
	expectStatus(t, f.request("GET", "/api/v1/nodes/missing/telemetry-settings", nil, true), 404)
	expectStatus(t, f.request("GET", "/api/v1/nodes/missing/telemetry-settings/status", nil, true), 404)
	expectStatus(t, f.request("PUT", "/api/v1/nodes/missing/telemetry-settings", defaults, true), 404)
	unchanged := decodeResponse[v1.TelemetrySettings](t, f.request("GET", "/api/v1/nodes/"+other+"/telemetry-settings", nil, true), 200)
	if unchanged != defaults {
		t.Fatal("other node changed")
	}
	result := v1.TelemetrySettingsResult{Revision: 2, AppliedRevision: 2, State: "applied"}
	if err := f.store.RecordTelemetrySettingsResult(context.Background(), node, result); err != nil {
		t.Fatal(err)
	}
	status := decodeResponse[TelemetrySettingsStatus](t, f.request("GET", path+"/status", nil, true), 200)
	if status.State != "applied" || status.Result == nil || *status.Result != result {
		t.Fatal(status)
	}
	decodeResponse[v1.TelemetrySettings](t, f.request("PUT", path, saved, true), 200)
	status = decodeResponse[TelemetrySettingsStatus](t, f.request("GET", path+"/status", nil, true), 200)
	if status.State != "pending" || status.Result != nil {
		t.Fatal(status)
	}
}
func TestTelemetrySettingsViewerReadOnly(t *testing.T) {
	f := setup(t, "viewer")
	expectStatus(t, f.request("PUT", "/api/v1/nodes/any/telemetry-settings", v1.DefaultTelemetrySettings(), true), 403)
	expectStatus(t, f.request("GET", "/api/v1/nodes/missing/telemetry-settings", nil, true), 404)
}

func TestTCPProbeSettingsREST(t *testing.T) {
	f := setup(t, "admin")
	enableSettings(t, f)
	node, _ := f.enroll()
	path := "/api/v1/nodes/" + node + "/telemetry-settings"
	global := decodeResponse[SettingsResponse](t, f.request("GET", "/api/v1/settings", nil, true), 200)
	global.Settings.TCPProbeTargets = []string{"example.com:443"}
	global.Settings.TCPProbeNames = []string{"全局线路"}
	saved := decodeResponse[SettingsResponse](t, f.request("PUT", "/api/v1/settings", global.Settings, true), 200)
	nodeSettings := decodeResponse[v1.TelemetrySettings](t, f.request("GET", path, nil, true), 200)
	if nodeSettings.TcpProbe == nil || !nodeSettings.TcpProbe.UseGlobal || nodeSettings.TcpProbe.Targets[0] != "icmp:example.com" || nodeSettings.TcpProbe.Names[0] != "全局线路" {
		t.Fatal(nodeSettings)
	}
	for _, target := range []string{"127.0.0.1:80", "100.64.0.1:80", "10.0.0.1:443", "icmp:localhost"} {
		allowed := saved.Settings
		allowed.TCPProbeTargets = []string{target}
		allowed.TCPProbeNames = []string{"受限地址"}
		saved = decodeResponse[SettingsResponse](t, f.request("PUT", "/api/v1/settings", allowed, true), 200)
		nodeSettings = decodeResponse[v1.TelemetrySettings](t, f.request("GET", path, nil, true), 200)
		nodeSettings.TcpProbe = &v1.TelemetryTCPProbeSettings{Targets: []string{target}}
		nodeSettings = decodeResponse[v1.TelemetrySettings](t, f.request("PUT", path, nodeSettings, true), 200)
	}
	for _, target := range []string{"0.0.0.0:80", "[::]:80", "224.0.0.1:80", "icmp:ff02::1", "https://example.com:443"} {
		invalid := saved.Settings
		invalid.TCPProbeTargets = []string{target}
		expectStatus(t, f.request("PUT", "/api/v1/settings", invalid, true), 400)
		nodeSettings.TcpProbe = &v1.TelemetryTCPProbeSettings{Targets: []string{target}}
		expectStatus(t, f.request("PUT", path, nodeSettings, true), 400)
	}
	nodeSettings.TcpProbe = &v1.TelemetryTCPProbeSettings{Targets: []string{}}
	disabled := decodeResponse[v1.TelemetrySettings](t, f.request("PUT", path, nodeSettings, true), 200)
	if disabled.TcpProbe == nil || disabled.TcpProbe.UseGlobal || len(disabled.TcpProbe.Targets) != 0 {
		t.Fatal(disabled)
	}
	viewer := setup(t, "viewer")
	enableSettings(t, viewer)
	expectStatus(t, viewer.request("PUT", "/api/v1/settings", saved.Settings, true), 403)
	expectStatus(t, viewer.request("PUT", path, disabled, true), 403)
}

func TestTCPProbePortFeedback(t *testing.T) {
	f := setup(t, "admin")
	enableSettings(t, f)
	node, _ := f.enroll()
	global := decodeResponse[SettingsResponse](t, f.request("GET", "/api/v1/settings", nil, true), 200).Settings
	global.TCPProbeNames = append(global.TCPProbeNames, "BGP")
	global.TCPProbeTargets = append(global.TCPProbeTargets, "ip.zstaticcdn.com")
	nodePath := "/api/v1/nodes/" + node + "/settings"
	telemetry := v1.DefaultTelemetrySettings()
	for _, tc := range []struct{ target, hint string }{
		{"ip.zstaticcdn.com", "地址和端口"},
		{"ip.zstaticcdn.com:65536", "1 至 65535"},
	} {
		global.TCPProbeTargets[3] = tc.target
		telemetry.TcpProbe = &v1.TelemetryTCPProbeSettings{Targets: global.TCPProbeTargets, Names: global.TCPProbeNames}
		for _, failure := range []ErrorResponse{
			decodeResponse[ErrorResponse](t, f.request("PUT", "/api/v1/settings", global, true), 400),
			decodeResponse[ErrorResponse](t, f.request("PATCH", nodePath, map[string]any{"telemetry": telemetry}, true), 400),
		} {
			if !strings.Contains(failure.Message, "第 4 个 TCP 探测目标") || !strings.Contains(failure.Message, tc.hint) {
				t.Fatalf("unexpected validation message: %s", failure.Message)
			}
		}
	}
	global.TCPProbeTargets[3] = "ip.zstaticcdn.com:80"
	saved := decodeResponse[SettingsResponse](t, f.request("PUT", "/api/v1/settings", global, true), 200)
	if saved.Settings.TCPProbeTargets[3] != "ip.zstaticcdn.com:80" {
		t.Fatal(saved.Settings.TCPProbeTargets)
	}
}

func TestProbeMethodBelongsToNode(t *testing.T) {
	f := setup(t, "admin")
	enableSettings(t, f)
	node, _ := f.enroll()
	other, _ := f.enroll()
	get := func(id string) TelemetrySettingsResponse {
		t.Helper()
		return decodeResponse[TelemetrySettingsResponse](t, f.request("GET", "/api/v1/nodes/"+id+"/telemetry-settings", nil, true), 200)
	}
	save := func(settings v1.TelemetrySettings, method string) {
		t.Helper()
		expectStatus(t, f.request("PATCH", "/api/v1/nodes/"+node+"/settings", map[string]any{"telemetry": settings, "probe_method": method}, true), 200)
	}
	setGlobal := func(targets ...string) {
		t.Helper()
		global := decodeResponse[SettingsResponse](t, f.request("GET", "/api/v1/settings", nil, true), 200).Settings
		global.TCPProbeTargets, global.TCPProbeNames = targets, nil
		expectStatus(t, f.request("PUT", "/api/v1/settings", global, true), 200)
	}
	check := func(id, method string, global bool, targets ...string) TelemetrySettingsResponse {
		t.Helper()
		v := get(id)
		if v.ProbeMethod != method || v.TcpProbe == nil || v.TcpProbe.UseGlobal != global || !slices.Equal(v.TcpProbe.Targets, targets) {
			t.Fatalf("unexpected settings: method %s targets %+v", v.ProbeMethod, v.TcpProbe)
		}
		return v
	}
	check(node, "icmp", true, "icmp:zj-ct-v4.ip.zstaticcdn.com", "icmp:zj-cu-v4.ip.zstaticcdn.com", "icmp:zj-cm-v4.ip.zstaticcdn.com")
	setGlobal("icmp:example.com", "port.example.org:8080")
	first := check(node, "icmp", true, "icmp:example.com", "icmp:port.example.org")
	save(first.TelemetrySettings, "tcp")
	check(node, "tcp", true, "example.com:443", "port.example.org:8080")
	check(other, "icmp", true, "icmp:example.com", "icmp:port.example.org")
	setGlobal("icmp:changed.example.com")
	next := check(node, "tcp", true, "changed.example.com:443").TelemetrySettings
	next.TcpProbe = &v1.TelemetryTCPProbeSettings{Targets: []string{"port.example.com:8080", "port.example.com:443", "icmp:other.example.com"}, Names: []string{"a", "b", "c"}}
	save(next, "icmp")
	custom := check(node, "icmp", false, "icmp:port.example.com", "icmp:other.example.com")
	if !slices.Equal(custom.ProbeSource.Targets, next.TcpProbe.Targets) || !slices.Equal(custom.TcpProbe.Names, []string{"a", "c"}) {
		t.Fatal("lost custom addresses, ports or names", custom)
	}
	custom.LogLevel = "info"
	// Older clients may normalize effective ICMP hosts while editing unrelated
	// settings. The original ports must still be available for a switch to TCP.
	custom.TcpProbe.Targets[0] = "icmp:PORT.EXAMPLE.COM."
	expectStatus(t, f.request("PUT", "/api/v1/nodes/"+node+"/telemetry-settings", custom.TelemetrySettings, true), 200)
	custom = get(node)
	custom.TcpProbe = custom.ProbeSource
	save(custom.TelemetrySettings, "tcp")
	last := check(node, "tcp", false, "port.example.com:8080", "port.example.com:443", "other.example.com:443")
	last.TcpProbe = &v1.TelemetryTCPProbeSettings{Targets: []string{}}
	save(last.TelemetrySettings, "tcp")
	check(node, "tcp", false)
}
