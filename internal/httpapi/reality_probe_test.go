package httpapi

import (
	v1 "github.com/vioira/viorka/protocol/v1"
	"testing"
)

func TestRealityProbeAuthorization(t *testing.T) {
	f := setup(t, "operator")
	options := decodeResponse[RealityProbeOptions](t, f.request("GET", "/api/v1/reality-probe/options", nil, true), 200)
	if len(options.Catalog) != len(v1.RealityCatalog) || options.Nodes == nil {
		t.Fatal("invalid catalog")
	}
	call := RealityCheck{NodeID: "node", Probe: v1.RealityProbeRequest{Target: "test.example:443"}}
	expectStatus(t, f.request("POST", "/api/v1/reality-probe", call, true), 403)
	call.NodeID = ""
	call.Probe.Target = "127.0.0.1:443"
	expectStatus(t, f.request("POST", "/api/v1/reality-probe", call, true), 400)
	call.Probe.Target = "test.localhost:443"
	result := decodeResponse[v1.RealityProbeResult](t, f.request("POST", "/api/v1/reality-probe", call, true), 200)
	if result.Failure != "address" || !result.Valid(call.Probe) {
		t.Fatal(result)
	}
}
