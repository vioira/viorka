package subscription

import (
	"errors"
	"strings"
	"testing"
)

func TestNativeVLESSProxyLists(t *testing.T) {
	node := sampleNode()
	for _, tc := range []struct{ format, want string }{
		{Surge, "东京 / 服务 = vless, 2001:db8::2, 443, username=" + node.UUID + ", flow=xtls-rprx-vision, sni=example.com, reality-public-key=public-key, reality-short-id=0123456789abcdef"},
		{QuantumultX, "vless=[2001:db8::2]:443, method=none, password=" + node.UUID + ", obfs=over-tls, obfs-host=example.com, reality-base64-pubkey=public-key, reality-hex-shortid=0123456789abcdef, vless-flow=xtls-rprx-vision, udp-relay=false, tag=东京 / 服务"},
	} {
		t.Run(tc.format, func(t *testing.T) {
			output, typ, err := Render(tc.format, 7890, []ClientNode{node})
			if err != nil || typ != "text/plain; charset=utf-8" || strings.TrimSpace(string(output)) != tc.want {
				t.Fatalf("unexpected proxy list: %s %q %v", output, typ, err)
			}
			for _, invalid := range []string{
				"# empty list",
				"not a proxy",
				tc.want + "\n[Proxy]\n",
				strings.Replace(tc.want, "443", "65536", 1),
				strings.Replace(tc.want, "xtls-rprx-vision", "", 1),
				strings.Replace(tc.want, "example.com", "bad host", 1),
			} {
				if err := validateProxyList(tc.format, []byte(invalid)); !errors.Is(err, ErrInvalid) {
					t.Error("accepted malformed list")
				}
			}
		})
	}
}

func TestSurgeCommentDelimitersInPolicyName(t *testing.T) {
	first, second := sampleNode(), sampleNode()
	first.Name, second.Name = ";Tokyo // 1", "_Tokyo __ 1"
	second.ServiceID = "other"
	body, _, err := Render(Surge, 7890, []ClientNode{first, second})
	lines := strings.Split(strings.TrimSpace(string(body)), "\n")
	if err != nil || len(lines) != 2 || lines[0] == lines[1] || strings.ContainsAny(string(body), ";/") {
		t.Fatal("comment characters must be removed before resolving name collisions")
	}
}
