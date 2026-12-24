package subscription

import (
	"context"
	"encoding/base64"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestTemplateVariablesAndTransforms(t *testing.T) {
	body := "[General]\ndns-server = 1.1.1.1\n[Proxy]\n{{proxies}}\n[Proxy Group]\n自定义 = select, {{proxy_choices}}\n[Rule]\nDOMAIN,example.org,DIRECT\nFINAL,自定义\n"
	template := Template{Format: Loon, Body: body, Replacements: []Replacement{{Pattern: `(tls-profile=|fp=)chrome([,\r\n]|$)`, Replacement: `${1}chrome147${2}`, Parameter: "support-x25519mlkem768", Value: "true"}}, Script: `if (context.userAgent === "Loon/test") { config += "# script\n"; } return config;`}
	for _, enabled := range []bool{false, true} {
		params := map[string]string{}
		if enabled {
			params["support-x25519mlkem768"] = "true"
		}
		result, err := RenderTemplate(context.Background(), template, 7890, previewNodes(), TemplateRequest{UserAgent: "Loon/test", Params: params})
		if err != nil {
			t.Fatal(err)
		}
		output := string(result.Body)
		if strings.Contains(output, "chrome147") != enabled || !strings.Contains(output, "dns-server = 1.1.1.1") || !strings.Contains(output, "自定义 = select, 示例节点, DIRECT") || !strings.Contains(output, "DOMAIN,example.org,DIRECT") || !strings.HasSuffix(output, "# script\n") {
			t.Fatalf("unexpected config: %s", output)
		}
	}
	// User-provided names are data, never a second template evaluation.
	nodes := previewNodes()
	nodes[0].Name = "{{port}}"
	result, err := RenderTemplate(context.Background(), Template{Format: Loon, Body: body}, 7890, nodes, TemplateRequest{})
	if err != nil || !strings.Contains(string(result.Body), "{{port}} = VLESS") {
		t.Fatalf("node name was interpreted: %s %v", result.Body, err)
	}
}
func TestTemplateInvalidOutputAndScripts(t *testing.T) {
	for _, tc := range []struct{ name, body, script string }{
		{"unknown variable", `{"outbounds": [{{unknown}}]}`, ""},
		{"invalid JSON", `{"outbounds": [{{proxies}}]`, ""},
		{"invalid script", `{"outbounds": [{{proxies}}]}`, "return ("},
		{"missing return", `{"outbounds": [{{proxies}}]}`, "config += 'x';"},
		{"invalid final JSON", `{"outbounds": [{{proxies}}]}`, "return 'invalid';"},
		{"no host access", `{"outbounds": [{{proxies}}]}`, "return require('fs').readFileSync('/etc/passwd');"},
		{"infinite loop", `{"outbounds": [{{proxies}}]}`, "while(true) {}"},
		{"oversized output", `{"outbounds": [{{proxies}}]}`, "return ' '.repeat(2100000);"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			started := time.Now()
			_, err := PreviewTemplate(context.Background(), TemplateEdit{Name: "test", Format: SingBox, Body: tc.body, Script: tc.script}, TemplateRequest{})
			if !errors.Is(err, ErrInvalid) {
				t.Fatalf("expected invalid template, got %v", err)
			}
			if time.Since(started) > 2*time.Second {
				t.Fatal("script exceeded execution bound")
			}
		})
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := RenderTemplate(ctx, Template{Format: SingBox, Body: `{}`}, 7890, previewNodes(), TemplateRequest{})
	if !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}
func TestTemplateRequestAndRegexValidation(t *testing.T) {
	for _, r := range []TemplateRequest{{UserAgent: strings.Repeat("x", 1025)}, {Params: map[string]string{"bad key": "x"}}, {Params: map[string]string{"ok": strings.Repeat("x", 257)}}} {
		if !errors.Is(ValidateTemplateRequest(r), ErrInvalid) {
			t.Fatal("invalid request accepted")
		}
	}
	err := ValidateTemplate(TemplateEdit{Name: "test", Format: SingBox, Body: `{}`, Replacements: []Replacement{{Pattern: "["}}})
	if !errors.Is(err, ErrInvalid) {
		t.Fatal("invalid regex accepted")
	}
}

func TestClientTemplatePipeline(t *testing.T) {
	for _, format := range []string{Shadowrocket, QuantumultX, Surge, Stash, Generic} {
		t.Run(format, func(t *testing.T) {
			body := "{{proxies}}"
			wantContentType := "text/plain; charset=utf-8"
			if format == Stash {
				body = "proxies: {{proxies}}\n"
				wantContentType = "application/yaml; charset=utf-8"
			}
			edit := TemplateEdit{
				Name: "test", Format: format, Body: body,
				Replacements: []Replacement{{Pattern: `example\.com`, Replacement: "before-script.example"}},
				Script:       `return config.replace(/before-script\.example/g, "after-script.example");`,
			}
			result, err := PreviewTemplate(context.Background(), edit, TemplateRequest{})
			if err != nil {
				t.Fatal(err)
			}
			if result.ContentType != wantContentType {
				t.Fatalf("content type %q", result.ContentType)
			}
			config := result.Body
			if format == Shadowrocket || format == Generic {
				config, err = base64.StdEncoding.DecodeString(string(result.Body))
				if err != nil {
					t.Fatal(err)
				}
			}
			if !strings.Contains(string(config), "after-script.example") || strings.Contains(string(config), "before-script.example") {
				t.Fatalf("expected transformed address in preview: %s", config)
			}
			edit.Script = `return "invalid";`
			if _, err := PreviewTemplate(context.Background(), edit, TemplateRequest{}); !errors.Is(err, ErrInvalid) {
				t.Fatalf("accepted malformed script output: %v", err)
			}
		})
	}
}

func TestTemplateNodeMetadataAndGroups(t *testing.T) {
	nodes := previewNodes()
	second := nodes[0]
	second.Country = "US"
	second.Relay = true
	second.Name = "自定义 / 入口"
	nodes = append(nodes, second)
	template := Template{Format: SingBox, NodeName: "{name} {country} {protocol} {route}", Body: `{"outbounds":[{{proxies}}],"selected":{{proxy_names|country=US|relay=true}},"empty":{{proxy_names|group=absent}}}`,
		Script: `if(!context.nodes.every(n=>Object.keys(n).sort().join(",")==="country,group,name,protocol,region,relay")) throw Error();
 if(context.nodes[0].name !== "示例节点 JP vless 直连" || context.nodes[1].name !== "自定义 / 入口 US vless 中转") throw Error();
 if(context.nodes[1].group!=="示例分组" || context.nodes[1].region!=="Tokyo" || !context.nodes[1].relay) throw Error();
 const data=JSON.parse(config);if(data.selected.length!==1 || data.selected[0]!==context.nodes[1].name || data.outbounds[1].tag!==data.selected[0] || data.empty.length) throw Error(); return config;`}
	if _, err := RenderTemplate(t.Context(), template, 7890, nodes, TemplateRequest{}); err != nil {
		t.Fatal(err)
	}
	if nodes[0].Name != "示例节点" {
		t.Fatal("renamed caller-owned node")
	}
	for _, expr := range []string{"proxy_names|password=x", "proxy_names|relay=1", "proxy_names|group=A|group=B"} {
		if _, err := RenderTemplate(t.Context(), Template{Format: SingBox, Body: `{"items":{{` + expr + `}}}`}, 7890, nodes, TemplateRequest{}); !errors.Is(err, ErrInvalid) {
			t.Fatalf("invalid filter accepted: %s", expr)
		}
	}
	if err := validateNodeName("{host}"); !errors.Is(err, ErrInvalid) {
		t.Fatal("private field accepted")
	}
}
