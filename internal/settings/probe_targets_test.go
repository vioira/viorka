package settings

import "testing"

func TestProbeDisplaySelectionUsesSourceIdentity(t *testing.T) {
	v := Config{TCPProbeTargets: []string{"EX.Test.:0443", "icmp:2001:db8::1", "192.0.2.1:443"}}
	v.TCPProbeDisplayTargets = []string{"icmp:2001:0DB8:0::1", "ex.test:443", "[::ffff:192.0.2.1]:443"}
	if !v.ValidTCPProbes() {
		t.Fatal("equivalent display addresses rejected")
	}
	for _, selected := range [][]string{
		{"ex.test:8443"}, {"icmp:ex.test"}, {"[2001:db8::1]:443"},
		{"ex.test:443", "Ex.test.:0443"}, {"icmp:2001:db8::2"},
	} {
		v.TCPProbeDisplayTargets = selected
		if v.ValidTCPProbes() {
			t.Fatalf("unmatched or duplicate selection accepted: %q", selected)
		}
	}
}
