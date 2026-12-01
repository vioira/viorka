package v1

import (
	"encoding/json"
	"testing"
)

func TestServiceActivityContract(t *testing.T) {
	one := uint64(1)
	sample := TelemetryEngineServiceActivity{EngineID: "eng", ServiceID: "relay", Revision: 3, Peers: []string{"192.0.2.1"}, PeerCount: &one, Bytes: &one, CounterEpoch: "1234567890abcdef1234567890abcdef"}
	accept := func(samples ...*TelemetryEngineServiceActivity) bool {
		for _, v := range samples {
			raw, err := json.Marshal(v)
			if err != nil || ValidateTelemetryJSON(raw, "TelemetryEngineServiceActivity", true) != nil {
				return false
			}
		}
		return validServiceActivity(samples)
	}
	if !accept(&sample) || accept(&sample, &sample) {
		t.Fatal("invalid identity admission")
	}
	for _, mutate := range []func(*TelemetryEngineServiceActivity){
		func(a *TelemetryEngineServiceActivity) { a.PeerCount = nil },
		func(a *TelemetryEngineServiceActivity) { a.CounterEpoch = "" },
		func(a *TelemetryEngineServiceActivity) { a.Bytes = nil },
		func(a *TelemetryEngineServiceActivity) { a.Peers = []string{"example.org"} },
		func(a *TelemetryEngineServiceActivity) { a.Peers = []string{"fe80::1%eth0"} },
		func(a *TelemetryEngineServiceActivity) { a.Peers = []string{"::ffff:192.0.2.1"} },
		func(a *TelemetryEngineServiceActivity) { a.Peers = []string{"192.0.2.1", "192.0.2.2"} },
	} {
		v := sample
		mutate(&v)
		if accept(&v) {
			t.Error("invalid service activity accepted", v)
		}
	}
}
