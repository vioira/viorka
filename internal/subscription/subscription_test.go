package subscription

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func TestRulesAndExplicitFormat(t *testing.T) {
	rules := []Rule{
		{ID: "first", Format: Mihomo, Enabled: true, Conditions: []Condition{{Kind: "contains", Pattern: "Clash-Verge"}}},
		{ID: "second", Format: SingBox, Enabled: true, Conditions: []Condition{{Kind: "regex", Pattern: `sing-box/[0-9]+`}}},
		{ID: "disabled", Format: Loon, Conditions: []Condition{{Kind: "contains", Pattern: "loon"}}},
	}
	format, rule, err := SelectFormat(rules, "CLASH-VERGE/1 sing-box/2", "")
	if err != nil || format != Mihomo || rule != "first" {
		t.Fatalf("priority and case-insensitivity: %q %q %v", format, rule, err)
	}
	format, rule, err = SelectFormat(rules, "unknown", SingBox)
	if err != nil || format != SingBox || rule != "second" {
		t.Fatalf("explicit override: %q %q %v", format, rule, err)
	}
	if _, _, err = SelectFormat(rules, "loon/1", ""); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("disabled rule matched: %v", err)
	}
	if _, _, err = SelectFormat(rules, "anything", Loon); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("disabled format override allowed: %v", err)
	}
	if err = ValidateRule(RuleEdit{Name: "规则", TemplateID: Mihomo, Enabled: true, Conditions: []Condition{{Kind: "regex", Pattern: "["}}}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("invalid regex accepted: %v", err)
	}
}

func sampleNode() ClientNode {
	return ClientNode{Protocol: "vless", ServiceRef: ServiceRef{NodeID: "node", EngineID: "engine", ServiceID: "service"}, Name: "东京 / 服务", Engine: "sing-box", EngineVersion: "1.14.5", Host: "2001:db8::2", Port: 443, UUID: "bf000d23-0752-40b4-affe-68f7707a9661", ServerName: "example.com", PublicKey: "public-key", ShortID: "0123456789abcdef"}
}

func TestRenderSingBoxRoutingAndSecrets(t *testing.T) {
	n := sampleNode()
	b, contentType, err := Render(SingBox, 7890, []ClientNode{n})
	if err != nil || contentType != "application/json; charset=utf-8" {
		t.Fatalf("render: %q %v", contentType, err)
	}
	var config struct {
		Outbounds []struct {
			Type       string   `json:"type"`
			Tag        string   `json:"tag"`
			Outbounds  []string `json:"outbounds"`
			Server     string   `json:"server"`
			ServerPort int      `json:"server_port"`
			UUID       string   `json:"uuid"`
			Network    string   `json:"network"`
		} `json:"outbounds"`
		Route struct {
			Final string `json:"final"`
			Rules []struct {
				Private  bool   `json:"ip_is_private"`
				Outbound string `json:"outbound"`
			} `json:"rules"`
		} `json:"route"`
	}
	if err := json.Unmarshal(b, &config); err != nil {
		t.Fatal(err)
	}
	if len(config.Outbounds) != 3 || config.Outbounds[0].Type != "selector" || config.Outbounds[0].Outbounds[0] != n.Name || config.Outbounds[2].Server != n.Host || config.Outbounds[2].UUID != n.UUID || config.Outbounds[2].Network != "tcp" || config.Route.Final != selectorName || len(config.Route.Rules) != 1 || !config.Route.Rules[0].Private || config.Route.Rules[0].Outbound != "direct" {
		t.Fatalf("incorrect configuration: %s", b)
	}
	if strings.Contains(string(b), "private_key") {
		t.Fatal("private key field appeared in client output")
	}
	masked, err := json.Marshal(n)
	if err != nil || strings.Contains(string(masked), n.UUID) {
		t.Fatal("internal node accidentally serializes its UUID")
	}
}

func TestRenderEscapesNamesAndUsesStableCollisionSuffix(t *testing.T) {
	a, b := sampleNode(), sampleNode()
	a.Name = "节点,一 = [规则]"
	b.Name = a.Name
	b.ServiceID = "another"
	names := clientNames([]ClientNode{a, b}, Loon)
	if names[0] == names[1] || strings.ContainsAny(names[0], ",=[]") || names[0] != clientNames([]ClientNode{a, b}, Loon)[0] {
		t.Fatalf("unsafe or unstable names: %q", names)
	}
	loon, _, err := Render(Loon, 7890, []ClientNode{a, b})
	if err != nil || strings.Count(string(loon), "[Rule]") != 1 || !strings.Contains(string(loon), "FINAL,"+selectorName) || !strings.Contains(string(loon), "udp=false") || !strings.Contains(string(loon), "udp-fallback-mode = REJECT") {
		t.Fatalf("Loon output: %s %v", loon, err)
	}
	mihomo, _, err := Render(Mihomo, 7890, []ClientNode{a, b})
	if err != nil || !strings.Contains(string(mihomo), "allow-lan: false") || !strings.Contains(string(mihomo), "\"MATCH,"+selectorName+"\"") {
		t.Fatalf("Mihomo output: %s %v", mihomo, err)
	}
}

func TestXrayClientCompatibilityBoundary(t *testing.T) {
	n := sampleNode()
	n.Engine = "xray"
	for _, tc := range []struct {
		version      string
		mihomo       bool
		hybrid       bool
		singBoxFloor string
	}{
		{"26.7.10", true, false, ""},
		{"26.7.11", false, false, ""},
		{"26.9.7", false, false, ""},
		{"26.9.8", true, true, "1.14.5"},
		{"26.10.31", true, true, "1.14.5"},
		{"unknown", false, false, ""},
	} {
		t.Run(tc.version, func(t *testing.T) {
			n.EngineVersion = tc.version
			body, _, err := Render(Mihomo, 7890, []ClientNode{n})
			if got := err == nil; got != tc.mihomo {
				t.Fatalf("Mihomo eligibility = %v, want %v: %v", got, tc.mihomo, err)
			}
			if got := strings.Contains(string(body), "support-x25519mlkem768: true"); got != tc.hybrid {
				t.Fatalf("Mihomo hybrid key share = %v, want %v", got, tc.hybrid)
			}
			if got := n.SingBoxMinVersion(); got != tc.singBoxFloor {
				t.Fatalf("sing-box minimum = %q, want %q", got, tc.singBoxFloor)
			}
		})
	}
}

func TestSingBoxRealityClientVersion(t *testing.T) {
	n := sampleNode()
	n.Engine, n.EngineVersion = "xray", "26.10.31"
	for _, tc := range []struct {
		userAgent   string
		versionHint string
		allowed     bool
	}{
		{"sing-box/1.14.4", "", false},
		{"sing-box/1.14.5", "", true},
		{"SFA (sing-box 1.14.5; language en_US)", "", true},
		{"SFM/1.14.5 (100; sing-box 1.14.4)", "1.14.5", false},
		{"SFM/1.14.4 (100; sing-box v1.14.10+build)", "", true},
		{"sing-box/1.14.5-rc.1", "", false},
		{"sing-box/1.14.5.1", "", false},
		{"SFA/1.14.5 (sing-box)", "", false},
		{"browser", "1.14.5", true},
		{"browser", "1.14.4", false},
	} {
		t.Run(tc.userAgent+"/"+tc.versionHint, func(t *testing.T) {
			request := TemplateRequest{UserAgent: tc.userAgent, Params: map[string]string{"client_version": tc.versionHint}}
			if got := NewExportClient(SingBox, request).Compatible(n); got != tc.allowed {
				t.Fatalf("allowed = %v, want %v", got, tc.allowed)
			}
		})
	}
	if _, _, err := Render(SingBox, 7890, []ClientNode{n}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("modern Xray node rendered without a client version: %v", err)
	}
}
