package proxy

import (
	"bytes"
	"encoding/base64"
	v1 "github.com/vioira/viorka/protocol/v1"
	"net/url"
	"strings"
	"testing"
)

func TestParseOutboundLink(t *testing.T) {
	link := "vless://12345678-1234-4234-8234-123456789012@[2001:db8::1]:443?type=tcp&security=reality&pbk=AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA&sid=aabb&sni=example.com&fp=chrome&flow=xtls-rprx-vision#Hong%20Kong"
	c, err := ParseOutboundLink(link)
	if err != nil || c.Name != "Hong Kong" || c.Server != "2001:db8::1" || c.ShortID != "aabb" || c.ID != "" {
		t.Fatal("valid import failed", err)
	}
	for _, raw := range []string{strings.Replace(link, "type=tcp", "type=ws", 1), link + "%00", strings.Replace(link, "security=reality", "security=tls", 1), strings.Replace(link, "&sid=aabb", "&sid=aabb&sid=cc", 1), strings.Replace(link, "&sid=aabb", "&unknown=true", 1), strings.Replace(link, "12345678-1234-4234-8234-123456789012", "bad", 1), strings.Replace(link, ":443?", ":99999?", 1), "vless://1d4137aa-5....."} {
		if _, err := ParseOutboundLink(raw); err == nil {
			t.Fatal("invalid link accepted")
		}
	}
}

func TestParsePlainVLESSOutbound(t *testing.T) {
	base := "vless://12345678-1234-4234-8234-123456789012@example.com:443"
	for _, query := range []string{"", "?security=none&type=tcp&encryption=none", "?type=raw"} {
		c, err := ParseOutboundLink(base + query)
		if err != nil || c.Tls || c.Fingerprint != "" || c.Flow != "" || c.Uuid == "" {
			t.Fatalf("plain TCP import: %+v %v", c, err)
		}
	}
	for _, query := range []string{"?security=none&flow=xtls-rprx-vision", "?security=none&fp=chrome", "?security=none&sni=example.com", "?pbk=AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA", "?sid=aabb", "?security=tls", "?type=ws", "?security=none&security=reality"} {
		if _, err := ParseOutboundLink(base + query); err == nil {
			t.Fatalf("accepted incompatible parameters: %s", query)
		}
	}
}

func TestParseProxyURL(t *testing.T) {
	for _, tc := range []struct {
		raw  string
		want OutboundConfig
	}{
		{"socks5://a%40b:p%3Ass%2B%25@[2001:db8::1]:2345/#Office%20proxy", OutboundConfig{Name: "Office proxy", Type: "socks", Server: "2001:db8::1", ServerPort: 2345, Username: "a@b", Password: "p:ss+%"}},
		{"socks5://proxy.example", OutboundConfig{Name: "proxy.example", Type: "socks", Server: "proxy.example", ServerPort: 1080}},
		{"http://proxy.example/", OutboundConfig{Name: "proxy.example", Type: "http", Server: "proxy.example", ServerPort: 80}},
		{"https://user:key@proxy.example", OutboundConfig{Name: "proxy.example", Type: "http", Server: "proxy.example", ServerPort: 443, Tls: true, Username: "user", Password: "key"}},
	} {
		got, err := ParseOutboundLink(tc.raw)
		if err != nil || got != tc.want {
			t.Errorf("incorrect import for %s on port %d", tc.want.Type, tc.want.ServerPort)
		}
	}
	for _, raw := range []string{
		"http://@proxy.example", "http://:@proxy.example", "socks5://user@proxy.example", "https://:pw@proxy.example",
		"http://user:%0A@proxy.example", "http://user:%FF@proxy.example", "socks5://proxy.example:0",
		"http://proxy.example:65536", "https://proxy.example:", "http://proxy.example/%2F",
		"http://proxy.example/admin", "https://proxy.example?", "socks5://proxy.example?udp=1",
		"http://127.1", "https://[proxy.example]", "http://2001:db8::2:443", "https://proxy.example#%FF",
	} {
		if _, err := ParseOutboundLink(raw); err != ErrInvalid {
			t.Error("expected invalid proxy URL")
		}
	}
}

func TestRealityShareOptions(t *testing.T) {
	base := "vless://12345678-1234-4234-8234-123456789012@example.com:443?"
	reality := "security=reality&sni=example.org&pbk=AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA&"
	for _, opt := range []string{"spx=%2F", "support-x25519mlkem768=false"} {
		if _, err := ParseOutboundLink(base + reality + opt); err != nil {
			t.Fatalf("rejected %s", opt)
		}
		if _, err := ParseOutboundLink(base + opt); err == nil {
			t.Fatalf("accepted %s without REALITY", opt)
		}
	}
	for _, opt := range []string{"spx=relative", "spx=%2F%00", "support-x25519mlkem768=yes", "spx=/&spx=/", "support-x25519mlkem768=true&support-x25519mlkem768=false", "spx=/&unknown=true"} {
		if _, err := ParseOutboundLink(base + reality + opt); err == nil {
			t.Fatalf("accepted %s", opt)
		}
	}
}

func TestOutboundServerAndTLSName(t *testing.T) {
	for _, tc := range []struct {
		host string
		want bool
	}{
		{"188.239.1", false}, {"256.2.3.4", false}, {"127.000.0.1", false},
		{"2130706433", false}, {"0x7f.1", false}, {"1.2.3.4.5", false},
		{"example.org:443", false}, {"bad_host", false}, {"::", false}, {"ff02::1", false},
		{"188.239.1.1", true}, {"2001:db8::123", true}, {"localhost", true},
		{"123.example.org", true}, {"node-1.example", true},
	} {
		t.Run(tc.host, func(t *testing.T) {
			o := OutboundConfig{ID: "test", Name: "test", Type: "http", Server: tc.host, ServerPort: 443, Tls: true}
			if (o.Validate() == nil) != tc.want {
				t.Fatal("unexpected server validation")
			}
			o.Server, o.ServerName = "example.org", tc.host
			if (o.Validate() == nil) != tc.want {
				t.Fatal("unexpected TLS name validation")
			}
		})
	}
	_, err := ParseOutboundLink("vless://12345678-1234-4234-8234-123456789012@188.239.1:443")
	if err == nil {
		t.Fatal("import accepted an abbreviated IPv4 address")
	}
}

func TestOutboundRejectsMalformedCredentials(t *testing.T) {
	o := OutboundConfig{ID: "test", Name: "test", Type: "vless", Server: "example.org", ServerPort: 443, Uuid: "12345678-1234-4234-8234-1234567890--"}
	if o.Validate() == nil {
		t.Fatal("accepted additional hyphens in UUID")
	}
	o.Uuid = "12345678-1234-4234-8234-123456789012"
	o.Tls, o.ServerName, o.Fingerprint, o.PublicKey = true, "example.org", "chrome", strings.Repeat("A", 43)+"\n"
	if o.Validate() == nil {
		t.Fatal("accepted newline in REALITY public key")
	}
}

func TestShadowsocksLinks(t *testing.T) {
	const endpoint = "@[2001:db8::1]:8388/#My%20SS"
	for _, method := range []string{"aes-128-gcm", "aes-256-gcm", "chacha20-ietf-poly1305", "2022-blake3-aes-128-gcm", "2022-blake3-aes-256-gcm", "2022-blake3-chacha20-poly1305"} {
		password := "a:p@ss+%"
		size := v1.ShadowsocksKeySize(method)
		if size > 0 {
			password = base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{251}, size))
		}
		plain := url.UserPassword(method, password).String()
		inputs := []string{plain}
		encoded := base64.RawURLEncoding.EncodeToString([]byte(method + ":" + password))
		if size == 0 {
			inputs = append(inputs, encoded)
		} else if _, err := ParseOutboundLink("ss://" + encoded + endpoint); err == nil {
			t.Fatal("wrapped SS2022 accepted")
		}
		for _, input := range inputs {
			c, err := ParseOutboundLink("ss://" + input + endpoint)
			if err != nil || c.Password != password || c.Method != method || c.Server != "2001:db8::1" || c.Name != "My SS" {
				t.Fatalf("parse %s: %v", method, err)
			}
		}
	}
	for _, raw := range []string{"ss://aes-256-gcm:p@example.org:8388?plugin=x", "ss://rc4-md5:p@example.org:8388", "ss://2022-blake3-aes-256-gcm:AA%3D%3D@example.org:8388", "ss://aes-128-gcm:@example.org:8388", "ss://aes-128-gcm:p@127.1:8388", "ss://aes-128-gcm:p@example.org:8388?x=1", "ss://bad@example.org:8388"} {
		if _, err := ParseOutboundLink(raw); err == nil {
			t.Fatal("invalid link accepted")
		}
	}
}
