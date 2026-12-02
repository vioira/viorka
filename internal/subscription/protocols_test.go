package subscription

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func TestPublishedProtocolsAcrossFormats(t *testing.T) {
	for _, tc := range []struct {
		protocol, link, loon, surge, qx string
	}{
		{"shadowsocks", "ss://2022-blake3-aes-128-gcm:AAECAwQFBgcICQoLDA0ODw%3D%3D@[2001:db8::2]:443", "Shadowsocks,", "ss,", "shadowsocks="},
		{"socks5", "socks5://alice:proxy-password@[2001:db8::2]:443", "socks5,", "socks5,", "socks5="},
		{"http", "http://alice:proxy-password@[2001:db8::2]:443", "http,", "http,", "http="},
		{"hysteria2", "hysteria2://proxy-password@[2001:db8::2]:443?sni=example.com", "Hysteria2,", "hysteria2,", ""},
		{"tuic", "tuic://00000000-0000-4000-8000-000000000000:proxy-password@[2001:db8::2]:443?sni=example.com&alpn=h3", "", "tuic-v5,", ""},
	} {
		t.Run(tc.protocol, func(t *testing.T) {
			n, err := ParseClientLink(tc.link)
			if err != nil || n.Protocol != tc.protocol {
				t.Fatal("invalid published link")
			}
			n.Name, n.ServiceRef = "测试", sampleNode().ServiceRef
			n.Engine, n.EngineVersion = "xray", "26.10.31"
			for _, format := range Formats() {
				t.Run(format, func(t *testing.T) {
					allowed := !(format == Loon && tc.loon == "" || format == QuantumultX && tc.qx == "")
					if Compatible(format, n) != allowed {
						t.Fatal("wrong compatibility")
					}
					body, _, err := Render(format, 7890, []ClientNode{n})
					if !allowed {
						if !errors.Is(err, ErrInvalid) {
							t.Fatal("rendered incompatible node")
						}
						return
					}
					if err != nil {
						t.Fatal(err)
					}
					switch format {
					case Generic, Shadowrocket:
						plain, err := base64.StdEncoding.DecodeString(string(body))
						if err != nil {
							t.Fatal("invalid Base64")
						}
						roundtrip, err := ParseClientLink(string(plain))
						if err != nil || roundtrip.Protocol != n.Protocol || roundtrip.Password != n.Password || roundtrip.Username != n.Username || roundtrip.Method != n.Method || roundtrip.UUID != n.UUID || roundtrip.ServerName != n.ServerName || roundtrip.Host != n.Host || roundtrip.Port != n.Port {
							t.Fatal("credential or endpoint changed")
						}
					case Mihomo, Stash:
						var config struct{ Proxies []map[string]any }
						if yaml.Unmarshal(body, &config) != nil || len(config.Proxies) != 1 {
							t.Fatal("missing YAML proxy")
						}
						entry := config.Proxies[0]
						key := "password"
						if format == Stash && n.Protocol == "hysteria2" {
							key = "auth"
						}
						wantType := n.Protocol
						if wantType == "shadowsocks" {
							wantType = "ss"
						}
						if entry["type"] != wantType || entry[key] != n.Password || entry["server"] != n.Host || n.ServerName != "" && entry["sni"] != n.ServerName || n.Method != "" && entry["cipher"] != n.Method || n.Username != "" && entry["username"] != n.Username || n.UUID != "" && entry["uuid"] != n.UUID {
							t.Fatal("wrong YAML proxy")
						}
					case SingBox:
						var config struct{ Outbounds []map[string]any }
						if json.Unmarshal(body, &config) != nil || len(config.Outbounds) != 3 {
							t.Fatal("missing sing-box outbound")
						}
						entry := config.Outbounds[2]
						wantType := n.Protocol
						if wantType == "socks5" {
							wantType = "socks"
						}
						if entry["type"] != wantType || entry["server"] != n.Host || entry["password"] != n.Password {
							t.Fatal("wrong sing-box outbound")
						}
					case Surge, QuantumultX, Loon:
						prefix := map[string]string{Surge: "测试 = " + tc.surge, QuantumultX: tc.qx, Loon: "测试 = " + tc.loon}[format]
						if !strings.Contains(string(body), prefix) || !strings.Contains(string(body), n.Password) {
							t.Fatal("wrong native policy")
						}
					}
					out, _, err := Render(format, 7890, MaskTemplateNodes([]ClientNode{n}))
					if err != nil || strings.Contains(string(out), n.Password) {
						t.Fatal("invalid masked template preview")
					}
				})
			}
		})
	}
}
