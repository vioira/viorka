package inventory

import (
	"slices"
	"testing"

	v1 "github.com/vioira/viorka/protocol/v1"
)

func TestEffectiveProbesPreservesSourceAndFirstNames(t *testing.T) {
	source := &v1.TelemetryTCPProbeSettings{
		UseGlobal: true,
		Targets:   []string{"Ex.Test.:8443", "ex.test:0443", "icmp:EX.TEST", "[::ffff:192.0.2.1]:80", "192.0.2.1:443", "icmp:2001:0DB8::2"},
		Names:     []string{"first", "second", "third", "mapped", "v4", "ipv6"},
	}
	beforeTargets, beforeNames := slices.Clone(source.Targets), slices.Clone(source.Names)
	for _, tc := range []struct {
		method         string
		targets, names []string
	}{
		{"icmp", []string{"icmp:Ex.Test.", "icmp:::ffff:192.0.2.1", "icmp:2001:0DB8::2"}, []string{"first", "mapped", "ipv6"}},
		{"tcp", []string{"Ex.Test.:8443", "ex.test:0443", "[::ffff:192.0.2.1]:80", "192.0.2.1:443", "[2001:0DB8::2]:443"}, []string{"first", "second", "mapped", "v4", "ipv6"}},
	} {
		got := EffectiveProbes(source, tc.method)
		if !got.UseGlobal || !slices.Equal(got.Targets, tc.targets) || !slices.Equal(got.Names, tc.names) {
			t.Fatalf("%s projection: %+v", tc.method, got)
		}
		got.Targets[0], got.Names[0] = "", ""
		if !slices.Equal(source.Targets, beforeTargets) || !slices.Equal(source.Names, beforeNames) {
			t.Fatal("projection mutated the editable addresses or names")
		}
	}
}
