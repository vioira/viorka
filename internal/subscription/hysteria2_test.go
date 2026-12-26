package subscription

import (
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func TestHysteria2ObfsClientFormats(t *testing.T) {
	n := sampleNode()
	n.Protocol, n.Password, n.ObfsPassword = "hysteria2", "service-pass", strings.Repeat("a", 64)
	n.HoppingPorts, n.HopInterval = "20000-20010,30000", 17
	for _, format := range Formats() {
		t.Run(format, func(t *testing.T) {
			body, _, err := Render(format, 7890, []ClientNode{n})
			if format == QuantumultX {
				if err == nil {
					t.Fatal("unsupported protocol exported")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			switch format {
			case Generic, Shadowrocket:
				raw, err := base64.StdEncoding.DecodeString(string(body))
				if err != nil {
					t.Fatal(err)
				}
				p, err := ParseClientLink(string(raw))
				if err != nil || p.Password != n.Password || p.ObfsPassword != n.ObfsPassword ||
					(format == Generic && p.HoppingPorts != n.HoppingPorts) || (format == Shadowrocket && p.HoppingPorts != "") {
					t.Fatal("incomplete HY2 URI", err)
				}
			case Mihomo, Stash:
				var cfg struct{ Proxies []map[string]any }
				if err = yaml.Unmarshal(body, &cfg); err != nil {
					t.Fatal(err)
				}
				p := cfg.Proxies[0]
				if p["obfs"] != "salamander" || p["obfs-password"] != n.ObfsPassword || p["ports"] != n.HoppingPorts {
					t.Fatal("incomplete HY2 YAML")
				}
			case SingBox:
				var cfg struct {
					Outbounds []struct {
						Obfs struct{ Type, Password string }
					}
				}
				if err = json.Unmarshal(body, &cfg); err != nil {
					t.Fatal(err)
				}
				if p := cfg.Outbounds[2].Obfs; p.Type != "salamander" || p.Password != n.ObfsPassword {
					t.Fatal("incomplete HY2 outbound")
				}
			case Loon, Surge:
				if !strings.Contains(string(body), "salamander-password="+n.ObfsPassword) {
					t.Fatal("missing Salamander option")
				}
			default:
				t.Fatal("missing format check")
			}
			preview := MaskTemplateNodes([]ClientNode{n})
			body, _, err = Render(format, 7890, preview)
			if err != nil {
				t.Fatal(err)
			}
			if format == Generic || format == Shadowrocket {
				body, err = base64.StdEncoding.DecodeString(string(body))
				if err != nil {
					t.Fatal(err)
				}
			}
			if strings.Contains(string(body), n.ObfsPassword) || strings.Contains(string(body), n.Password) ||
				!strings.Contains(string(body), preview[0].ObfsPassword) || preview[0].ObfsPassword == "" {
				t.Fatal("unsafe template preview")
			}
		})
	}
	n.ObfsPassword = ""
	link, err := n.ConnectionLink()
	if err != nil || strings.Contains(link, "obfs") {
		t.Fatal("obfuscation enabled by default", err)
	}
}

func TestParseHysteria2ObfsRejectsInconsistentParameters(t *testing.T) {
	key := strings.Repeat("b", 64)
	for _, suffix := range []string{"obfs=salamander", "obfs-password=" + key, "obfs=other&obfs-password=" + key,
		"obfs=salamander&obfs-password=", "obfs=salamander&obfs-password=short",
		"obfs=salamander&obfs=salamander&obfs-password=" + key,
		"obfs=salamander&obfs-password=" + key + "&obfs-password=" + key} {
		if _, err := ParseClientLink("hysteria2://user@node.example:443?sni=sni.example&" + suffix); err == nil {
			t.Fatal("invalid obfs accepted")
		}
	}
	for _, raw := range []string{"tuic://user:pass@node.example:443", "hysteria2://" + key + "@node.example:443"} {
		if _, err := ParseClientLink(raw + "?sni=sni.example&obfs=salamander&obfs-password=" + key); err == nil {
			t.Fatal("mismatched credential accepted")
		}
	}
}
