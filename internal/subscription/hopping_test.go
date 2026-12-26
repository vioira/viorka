package subscription

import (
	"encoding/base64"
	"encoding/json"
	"gopkg.in/yaml.v3"
	"strings"
	"testing"
)

func TestHoppingClientFormats(t *testing.T) {
	n := sampleNode()
	n.Protocol, n.Host, n.Port, n.Password, n.HoppingPorts, n.HopInterval = "hysteria2", "2001:db8::1", 443, "a@b,c", "20000-20010,30000", 17
	for _, format := range Formats() {
		t.Run(format, func(t *testing.T) {
			client := n
			if format == Surge {
				client.Password = "sample"
			}
			body, _, err := Render(format, 7890, []ClientNode{client})
			if format == QuantumultX {
				if err == nil {
					t.Fatal("unsupported format")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			switch format {
			case Generic, Shadowrocket:
				decoded, err := base64.StdEncoding.DecodeString(string(body))
				if err != nil {
					t.Fatal(err)
				}
				parsed, err := ParseClientLink(string(decoded))
				if err != nil || parsed.Host != n.Host || parsed.Password != n.Password || parsed.ServerName != n.ServerName {
					t.Fatal("link mismatch", err)
				}
				if format == Generic && (parsed.HoppingPorts != n.HoppingPorts || parsed.HopInterval != 30) || format == Shadowrocket && (parsed.Port != 443 || parsed.HoppingPorts != "") {
					t.Fatal("wrong link ports")
				}
			case Mihomo, Stash:
				var cfg struct{ Proxies []map[string]any }
				if err = yaml.Unmarshal(body, &cfg); err != nil {
					t.Fatal(err)
				}
				p := cfg.Proxies[0]
				if p["ports"] != n.HoppingPorts || p["hop-interval"] != 17 || p["port"] != 443 {
					t.Fatal("wrong clash fields")
				}
			case SingBox:
				var cfg struct{ Outbounds []map[string]any }
				if err = json.Unmarshal(body, &cfg); err != nil {
					t.Fatal(err)
				}
				p := cfg.Outbounds[2]
				if p["server_port"] != nil || p["hop_interval"] != "17s" || !strings.Contains(string(body), "20000:20010") || !strings.Contains(string(body), "30000:30000") {
					t.Fatal("wrong sing-box fields")
				}
			case Surge:
				if !strings.Contains(string(body), "port-hopping=20000-20010;30000, port-hopping-interval=17") {
					t.Fatal("wrong Surge hopping fields")
				}
			case Loon:
				if !strings.Contains(string(body), `server-ports="20000:20010,30000:30000",hop-interval=17`) {
					t.Fatal("wrong Loon hopping fields")
				}
			}
		})
	}
	n.Relay = true
	if n.ValidConnection() {
		t.Fatal("landing ports exported for relay")
	}
	for _, ports := range []string{"1-0", "1,1", "0-1", "1-65536", "1,2:3-4", "1,,2"} {
		if _, err := ParseClientLink("hysteria2://pass@edge.example:" + ports + "?sni=edge.example"); err == nil {
			t.Fatal("accepted", ports)
		}
	}
}
