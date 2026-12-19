package v1

import (
	"encoding/json"
	"strings"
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

func TestServiceMeterContract(t *testing.T) {
	target := &TelemetryServiceMeterTarget{EngineID: "engine", ServiceID: "svc", Revision: 2}
	q := TelemetryServiceMeterRequest{Targets: []*TelemetryServiceMeterTarget{target}}
	if !q.Valid() {
		t.Fatal("valid request rejected")
	}
	for _, targets := range [][]*TelemetryServiceMeterTarget{nil, {nil}, {target, target}, {{EngineID: "../etc", ServiceID: "svc", Revision: 1}}, {{EngineID: "engine", ServiceID: "svc"}}} {
		if (TelemetryServiceMeterRequest{Targets: targets}).Valid() {
			t.Fatal("invalid meter request accepted")
		}
	}
	const sample = `{"engine_id":"engine","service_id":"svc","revision":2,"counter_epoch":"0123456789abcdef0123456789abcdef","bytes":0}`
	const pre = `{"status":"ready","sampled_at":"2026-12-19T00:00:00Z","samples":[`
	const post = `]}`
	accept := func(raw string) bool {
		var r TelemetryServiceMeterResult
		return ValidateTelemetryJSON([]byte(raw), "TelemetryServiceMeterResult", false) == nil && Decode([]byte(raw), &r) == nil && r.Matches(q)
	}
	if !accept(pre+sample+post) || !accept(`{"status":"permission_denied","sampled_at":"2026-12-19T00:00:00Z"}`) {
		t.Fatal("valid result rejected")
	}
	for _, raw := range []string{
		pre + post, pre + sample + "," + sample + post,
		pre + strings.Replace(sample, `,"bytes":0`, "", 1) + post,
		pre + strings.Replace(sample, `"bytes":0`, `"bytes":0,"bytes":1`, 1) + post,
		pre + strings.Replace(sample, `"bytes":0`, `"bytes":9223372036854775808`, 1) + post,
		pre + strings.Replace(sample, `"revision":2`, `"revision":3`, 1) + post,
		pre + strings.Replace(sample, `"svc"`, `"other"`, 1) + post,
		pre + strings.Replace(sample, "0123456789abcdef", "", 1) + post,
		strings.Replace(pre, "ready", "unsupported", 1) + sample + post,
		`{"status":"ready","sampled_at":"2026-12-19T00:00:00Z"}`,
		`{"status":"ready","sampled_at":"2026-12-19T00:00:00Z","secret":"no"}`,
	} {
		if accept(raw) {
			t.Fatal("accepted incomplete or mismatched result", raw)
		}
	}
}
