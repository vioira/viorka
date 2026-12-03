package subscription

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/url"
	"strings"
	"testing"

	"github.com/vioira/viorka/internal/proxy"
	"gopkg.in/yaml.v3"
)

func TestSharedShadowsocksClientFormats(t *testing.T) {
	for _, tc := range []struct {
		method string
		length int
	}{
		{"2022-blake3-aes-128-gcm", 16},
		{"2022-blake3-aes-256-gcm", 32},
	} {
		t.Run(tc.method, func(t *testing.T) {
			server := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{0xfb}, tc.length))
			user := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{0xff}, tc.length))
			node := ClientNode{
				SharedUsers: true, Protocol: "shadowsocks", Method: tc.method, Name: "测试",
				ServiceRef: sampleNode().ServiceRef, Host: "2001:db8::2", Port: 443,
			}
			for _, format := range Formats() {
				allowed := format == SingBox || format == Mihomo || format == Generic
				if Compatible(format, node) != allowed {
					t.Fatalf("format availability changed before credentials were attached for %s", format)
				}
			}
			node.Password = server + ":" + user
			for _, format := range Formats() {
				t.Run(format, func(t *testing.T) {
					body, _, err := Render(format, 7890, []ClientNode{node})
					if format != SingBox && format != Mihomo && format != Generic {
						if !errors.Is(err, ErrInvalid) {
							t.Fatal("rendered unsupported shared Shadowsocks variant")
						}
						return
					}
					if err != nil {
						t.Fatal(err)
					}
					switch format {
					case SingBox:
						var config struct{ Outbounds []map[string]any }
						if json.Unmarshal(body, &config) != nil || len(config.Outbounds) != 3 {
							t.Fatal("missing sing-box outbound")
						}
						outbound := config.Outbounds[2]
						if outbound["method"] != tc.method || outbound["password"] != node.Password || outbound["network"] != "tcp" {
							t.Fatal("sing-box outbound lost its method or identity PSKs")
						}
					case Mihomo:
						var config struct{ Proxies []map[string]any }
						if yaml.Unmarshal(body, &config) != nil || len(config.Proxies) != 1 {
							t.Fatal("missing Mihomo proxy")
						}
						entry := config.Proxies[0]
						if entry["cipher"] != tc.method || entry["password"] != node.Password || entry["udp"] != false {
							t.Fatal("Mihomo proxy lost its method or identity PSKs")
						}
					case Generic:
						link, err := base64.StdEncoding.DecodeString(string(body))
						userinfo := tc.method + ":" + url.QueryEscape(node.Password) + "@"
						if err != nil || !strings.HasPrefix(string(link), "ss://"+userinfo) {
							t.Fatal("Generic link did not use plain percent-encoded SIP002 userinfo")
						}
						parsed, err := ParseClientLink(string(link))
						if err != nil || parsed.Password != node.Password || parsed.Method != tc.method || parsed.Host != node.Host || parsed.Port != node.Port {
							t.Fatal("SIP002 round trip changed the credential or endpoint")
						}
						if _, err = proxy.ParseOutboundLink(string(link)); !errors.Is(err, proxy.ErrOutboundKey) {
							t.Fatal("outbound import accepted shared client credentials")
						}
						if err := validateConfig(Shadowrocket, link); !errors.Is(err, ErrInvalid) {
							t.Fatal("unsupported template format accepted an injected dual-key link")
						}
					}
				})
			}
			masked := MaskTemplateNodes([]ClientNode{node})[0]
			if !masked.validConnection() || strings.Contains(masked.Password, server) || strings.Contains(masked.Password, user) {
				t.Fatal("preview exposed or discarded dual keys")
			}
		})
	}
}

func TestSharedShadowsocksRejectsInvalidCredentialShape(t *testing.T) {
	const aes = "2022-blake3-aes-128-gcm"
	shortKey := base64.StdEncoding.EncodeToString(make([]byte, 16))
	longKey := base64.StdEncoding.EncodeToString(make([]byte, 32))
	for _, tc := range []struct {
		name, method, password string
		shared                 bool
	}{
		{"missing-user", aes, shortKey, true},
		{"empty-key", aes, ":" + shortKey, true},
		{"reused-server-key", aes, shortKey + ":" + shortKey, true},
		{"wrong-size", aes, shortKey + ":" + longKey, true},
		{"third-key", aes, shortKey + ":" + shortKey + ":" + shortKey, true},
		{"un-padded", aes, shortKey + ":" + strings.TrimRight(shortKey, "="), true},
		{"chacha-pair", "2022-blake3-chacha20-poly1305", longKey + ":" + longKey, false},
		{"chacha-shared-single", "2022-blake3-chacha20-poly1305", longKey, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			node := ClientNode{SharedUsers: tc.shared, Protocol: "shadowsocks", Method: tc.method, Password: tc.password,
				Name: "测试", ServiceRef: sampleNode().ServiceRef, Host: "example.com", Port: 443}
			if _, _, err := Render(SingBox, 7890, []ClientNode{node}); !errors.Is(err, ErrInvalid) {
				t.Fatal("rendered an invalid shared credential")
			}
			if strings.Contains(tc.password, ":") {
				link := "ss://" + tc.method + ":" + url.QueryEscape(tc.password) + "@example.com:443"
				if _, err := ParseClientLink(link); !errors.Is(err, ErrInvalid) {
					t.Fatal("parsed an invalid shared credential")
				}
			}
		})
	}

	encodedUserinfo := base64.RawURLEncoding.EncodeToString([]byte(aes + ":" + shortKey + ":" + shortKey))
	if _, err := ParseClientLink("ss://" + encodedUserinfo + "@example.com:443"); !errors.Is(err, ErrInvalid) {
		t.Fatal("accepted Base64URL-encoded AEAD-2022 userinfo")
	}
	legacy := ClientNode{Protocol: "shadowsocks", Method: "aes-128-gcm", Password: "pass:phrase"}
	if !Compatible(Shadowrocket, legacy) {
		t.Fatal("classic Shadowsocks passphrase incorrectly classified as an identity pair")
	}
}
