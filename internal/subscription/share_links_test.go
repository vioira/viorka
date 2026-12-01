package subscription

import (
	"bytes"
	"encoding/base64"
	"errors"
	"net/url"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func TestRenderShareLinks(t *testing.T) {
	first := sampleNode()
	first.Name = "东京 / 100% & 香港 #1, [备用]"
	second := first
	second.ServiceID = "relay"
	second.Name = "入口"
	second.Relay, second.Host, second.Port = true, "relay.example.com", 8443
	second.Engine, second.EngineVersion = "xray", "26.10.31"
	for _, format := range []string{Shadowrocket, Generic} {
		t.Run(format, func(t *testing.T) {
			nodes := []ClientNode{first, second}
			out, typ, err := Render(format, 7890, nodes)
			if err != nil || typ != "text/plain; charset=utf-8" {
				t.Fatalf("render: %s, %v", typ, err)
			}
			decoded, err := base64.StdEncoding.DecodeString(string(out))
			if err != nil {
				t.Fatal(err)
			}
			lines := strings.Split(string(decoded), "\n")
			if len(lines) != len(nodes) {
				t.Fatalf("got %d links", len(lines))
			}
			for i, n := range nodes {
				link, err := url.Parse(lines[i])
				if err != nil {
					t.Fatal("invalid link")
				}
				if link.Scheme != "vless" || link.User.Username() != n.UUID || link.Hostname() != n.Host || link.Fragment != n.Name || link.Host != []string{"[2001:db8::2]:443", "relay.example.com:8443"}[i] {
					t.Fatal("wrong link identity or endpoint")
				}
				q := link.Query()
				if q.Get("encryption") != "none" || q.Get("security") != "reality" || q.Get("type") != "tcp" || q.Get("flow") != "xtls-rprx-vision" || q.Get("fp") != "chrome" || q.Get("sni") != n.ServerName || q.Get("pbk") != n.PublicKey || q.Get("sid") != n.ShortID || (q.Get("support-x25519mlkem768") == "true") != (i == 1) {
					t.Fatal("wrong REALITY parameters")
				}
			}
		})
	}
}

func TestShareLinkTemplateRejectsInvalidOutput(t *testing.T) {
	for _, script := range []string{
		"return 'garbage';",
		"return config.replace('vless://', 'https://');",
		"return config.replace(':443?', ':65536?');",
		"return config.replace('security=reality', 'security=none');",
	} {
		v := Template{Format: Shadowrocket, Body: "{{proxies}}", Script: script}
		if _, err := RenderTemplate(t.Context(), v, 7890, previewNodes(), TemplateRequest{}); !errors.Is(err, ErrInvalid) {
			t.Fatal("accepted invalid link")
		}
	}
	v := Template{Format: Generic, Body: "{{proxies}}", Script: "return config.replace('fp=chrome', 'fp=firefox');"}
	out, err := RenderTemplate(t.Context(), v, 7890, previewNodes(), TemplateRequest{})
	if err != nil {
		t.Fatal(err)
	}
	plain, err := base64.StdEncoding.DecodeString(string(out.Body))
	if err != nil || !bytes.Contains(plain, []byte("fp=firefox")) {
		t.Fatal("transform did not run before encoding")
	}
	if _, err = encodeShareLinks(make([]byte, MaxConfigSize*3/4+1)); !errors.Is(err, ErrInvalid) {
		t.Fatal("Base64 exceeded the wire response limit")
	}
}

func TestStashYAML(t *testing.T) {
	n := sampleNode()
	n.Engine, n.EngineVersion = "xray", "26.10.31"
	out, typ, err := Render(Stash, 7890, []ClientNode{n})
	if err != nil || typ != "application/yaml; charset=utf-8" {
		t.Fatalf("render: %s, %v", typ, err)
	}
	var config struct {
		Proxies []struct {
			UUID    string
			SNI     string
			Flow    string
			Server  string
			Port    int
			TLS     bool
			Reality struct {
				PublicKey      string `yaml:"public-key"`
				ShortID        string `yaml:"short-id"`
				HybridKeyShare bool   `yaml:"support-x25519mlkem768"`
			} `yaml:"reality-opts"`
		}
		Groups []struct {
			Name    string
			Proxies []string
		} `yaml:"proxy-groups"`
		Rules []string
	}
	if err := yaml.Unmarshal(out, &config); err != nil || len(config.Proxies) != 1 || len(config.Groups) != 1 || len(config.Rules) == 0 {
		t.Fatalf("incomplete configuration: %v", err)
	}
	p := config.Proxies[0]
	if p.UUID != n.UUID || p.Server != n.Host || p.Port != n.Port || p.SNI != n.ServerName || !p.TLS || p.Flow != "xtls-rprx-vision" || p.Reality.PublicKey != n.PublicKey || p.Reality.ShortID != n.ShortID || !p.Reality.HybridKeyShare {
		t.Fatal("missing Stash VLESS parameters")
	}
	g := config.Groups[0]
	if strings.Join(g.Proxies, ",") != n.Name+",DIRECT" || config.Rules[len(config.Rules)-1] != "MATCH,"+g.Name {
		t.Fatal("wrong selector")
	}
}
