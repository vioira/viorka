package v1

import (
	"strings"
	"testing"
)

func TestProbeTargetKeyMatchesValidation(t *testing.T) {
	for _, pair := range [][2]string{
		{"ExAmPlE.Com.:00443", "example.com:443"},
		{"[2001:0DB8:0:0::1]:080", "[2001:db8::1]:80"},
		{"[::ffff:192.0.2.1]:443", "192.0.2.1:443"},
		{"192.0.2.1.:443", "192.0.2.1:443"},
		{"icmp:Foo.TEST.", "icmp:foo.test"},
		{"icmp:0:0:0:0:0:ffff:c000:201", "icmp:192.0.2.1"},
		{"icmp:2001:0db8:0000::1", "icmp:2001:db8::1"},
	} {
		a, err := ProbeTargetKey(pair[0])
		if err != nil {
			t.Fatalf("key for %q: %v", pair[0], err)
		}
		b, err := ProbeTargetKey(pair[1])
		if err != nil || a == "" || a != b || !SameProbeTarget(pair[0], pair[1]) {
			t.Errorf("keys for %q: %q, %q, %v", pair, a, b, err)
		}
		if ValidateTCPProbeTargets(pair[:]) == nil || ValidateTCPProbeResults([]*TelemetryTCPProbe{{Target: pair[0]}, {Target: pair[1]}}) == nil {
			t.Errorf("duplicate addresses passed validation: %q", pair)
		}
	}
	for _, target := range []string{
		"host", "host:0", "host:65536", "host:bad", "[fe80::1%eth0]:80", "icmp:host:80",
		"icmp:0.0.0.0", "224.0.0.1:443", "icmp:::ffff:0.0.0.0", "icmp:[::1]",
		"https://example.test:80", "foo..:80", "user@host:80", strings.Repeat("x", 64) + ":80",
	} {
		if key, err := ProbeTargetKey(target); err == nil || key != "" || ValidateTCPProbeTargets([]string{target}) == nil {
			t.Errorf("invalid target %q returned %q, %v", target, key, err)
		}
	}
	if err := ValidateTCPProbeTargets([]string{
		"host.test.:443", "HOST.test:8443", "icmp:host.test", "ICMP:443", "icmp:443",
		"192.0.2.1:1", "icmp:::ffff:c000:201", "[::1]:65535",
	}); err != nil {
		t.Fatalf("distinct methods, ports or addresses conflated: %v", err)
	}
}
