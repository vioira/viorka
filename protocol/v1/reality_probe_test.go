package v1

import "testing"

func TestRealityProbeBounds(t *testing.T) {
	for _, target := range []string{"127.0.0.1:443", "169.254.169.254:443", "[::1]:443", "[::ffff:127.0.0.1]:443", "[64:ff9b::1]:443", "[test.example]:443", "0x7f.0xff:443", "test.example:0", "test.example:65536", "test.example"} {
		if (RealityProbeRequest{Target: target}).Valid() {
			t.Errorf("accepted %s", target)
		}
	}
	for _, entry := range RealityCatalog {
		if !(RealityProbeRequest{Target: entry.Domain + ":443", Catalog: true}).Valid() {
			t.Fatal(entry)
		}
	}
	for _, q := range []RealityProbeRequest{{Target: "custom.example:443", Catalog: true}, {Target: "addons.mozilla.org:8443", Catalog: true}, {Target: "addons.mozilla.org:443", ServerName: "*.mozilla.org"}} {
		if q.Valid() {
			t.Fatal(q)
		}
	}
}
