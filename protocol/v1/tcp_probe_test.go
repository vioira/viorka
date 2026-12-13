package v1

import (
	"encoding/json"
	"fmt"
	"os"
	"testing"
	"time"
)

func TestTCPProbeConcurrencyContract(t *testing.T) {
	settings := DefaultTelemetrySettings()
	settings.TcpProbe = &TelemetryTCPProbeSettings{Targets: []string{"example.com:443"}}
	for _, tc := range []struct {
		normal, low uint64
		valid       bool
	}{
		{0, 0, true}, {1, 0, true}, {0, 30, true}, {30, 1, true},
		{31, 0, false}, {0, 31, false},
	} {
		settings.TcpProbe.Concurrency = tc.normal
		settings.TcpProbe.LowResourceConcurrency = tc.low
		raw, err := json.Marshal(settings)
		if err != nil {
			t.Fatal(err)
		}
		if (settings.Validate() == nil) != tc.valid || (ValidateTelemetryJSON(raw, "TelemetrySettings", false) == nil) != tc.valid {
			t.Errorf("unexpected concurrency validation: %s", raw)
		}
	}
	for _, field := range []string{"concurrency", "low_resource_concurrency"} {
		for _, value := range []string{"0", "-1", "1.5", "31", "null", `"8"`} {
			raw := fmt.Sprintf(`{"targets":[],"use_global":true,"%s":%s}`, field, value)
			if ValidateTelemetryJSON([]byte(raw), "TelemetryTCPProbeSettings", false) == nil {
				t.Errorf("invalid wire value accepted: %s", raw)
			}
		}
	}
}

func TestTCPOnlyPreservesConcurrency(t *testing.T) {
	probe := TelemetryTCPProbeSettings{
		Targets: []string{"icmp:a.example", "b.example:80"}, Names: []string{"A", "B"},
		UseGlobal: true, Concurrency: 17, LowResourceConcurrency: 3,
	}
	got := probe.TCPOnly()
	if !got.UseGlobal || got.Concurrency != 17 || got.LowResourceConcurrency != 3 ||
		len(got.Targets) != 1 || got.Targets[0] != "b.example:80" || len(got.Names) != 1 || got.Names[0] != "B" {
		t.Fatalf("unexpected TCP projection: %+v", got)
	}
}

func TestTCPProbeContract(t *testing.T) {
	raw, err := os.ReadFile("../../api/agent/v1/examples/node.metrics.v3.tcp_probe.json")
	if err != nil {
		t.Fatal(err)
	}
	var e Envelope
	if err = json.Unmarshal(raw, &e); err != nil {
		t.Fatal(err)
	}
	var b TelemetryBatch
	if err = json.Unmarshal(e.Payload, &b); err != nil {
		t.Fatal(err)
	}
	now := b.Full[0].SampledAt
	if _, err = DecodeTelemetryBatch(e.Payload, b.NodeID, now, 60, true); err != nil {
		t.Fatal(err)
	}
	for _, change := range []func(*TelemetryTCPProbeBatch){
		func(p *TelemetryTCPProbeBatch) { p.Targets[0].Loss = 101 },
		func(p *TelemetryTCPProbeBatch) { p.Targets[0].Ping = -0.5 },
		func(p *TelemetryTCPProbeBatch) { p.Targets[0].Ping = -1 },
		func(p *TelemetryTCPProbeBatch) { p.Targets[0].Loss = 100 },
		func(p *TelemetryTCPProbeBatch) { p.SampledAt = now.Add(time.Second) },
		func(p *TelemetryTCPProbeBatch) { p.SampledAt = now.Add(-120 * time.Second) },
		func(p *TelemetryTCPProbeBatch) { p.Targets[0].Target = "https://example.com" },
		func(p *TelemetryTCPProbeBatch) { p.Targets = append(p.Targets, p.Targets[0]) },
	} {
		probe := *b.Full[0].TcpProbes.Targets[0]
		batch := *b.Full[0].TcpProbes
		batch.Targets = []*TelemetryTCPProbe{&probe}
		change(&batch)
		full := *b.Full[0]
		full.TcpProbes = &batch
		bad := b
		bad.Full = []*TelemetryFull{&full}
		raw, _ := json.Marshal(bad)
		if _, err := DecodeTelemetryBatch(raw, b.NodeID, now, 60, true); err == nil {
			t.Error("invalid probe accepted")
		}
	}

	b.Full[0].TcpProbes = nil
	old, _ := json.Marshal(b)
	if _, err = DecodeTelemetryBatch(old, b.NodeID, now, 60, true); err != nil {
		t.Fatal("unextended v3 rejected", err)
	}
}

func TestTCPProbeNames(t *testing.T) {
	for _, names := range [][]string{{"香港", "多余名称"}, {" 前导空格"}} {
		settings := DefaultTelemetrySettings()
		settings.TcpProbe = &TelemetryTCPProbeSettings{Targets: []string{"example.com:443"}, Names: names}
		if settings.Validate() == nil {
			t.Fatal("invalid names accepted", names)
		}
	}
	settings := DefaultTelemetrySettings()
	settings.TcpProbe = &TelemetryTCPProbeSettings{Targets: []string{"example.com:443"}, Names: []string{"香港"}}
	raw, err := json.Marshal(settings)
	if err != nil {
		t.Fatal(err)
	}
	if err = ValidateTelemetryJSON(raw, "TelemetrySettings", true); err != nil {
		t.Fatal(err)
	}
	if err = settings.Validate(); err != nil {
		t.Fatal(err)
	}
}

func TestTCPProbeTargetsAndUpdateProxyBoundary(t *testing.T) {
	allowed := []string{
		"example.com:443",
		"localhost:80",
		"icmp:localhost",
		"127.0.0.1:443",
		"icmp:127.0.0.1",
		"10.0.0.1:443",
		"192.168.1.1:80",
		"100.64.0.1:443",
		"198.18.0.1:443",
		"169.254.169.254:80",
		"[::1]:443",
		"icmp:::1",
		"[fc00::1]:443",
		"[fe80::1]:443",
	}
	if err := ValidateTCPProbeTargets(allowed); err != nil {
		t.Fatalf("allowed probe targets rejected: %v", err)
	}
	for _, target := range []string{
		"0.0.0.0:443",
		"icmp:0.0.0.0",
		"[::]:443",
		"icmp:::",
		"[::ffff:0.0.0.0]:443",
		"224.0.0.1:443",
		"icmp:224.0.0.1",
		"[ff02::1]:443",
		"icmp:ff02::1",
		"[::ffff:224.0.0.1]:443",
		"https://example.com:443",
		"bad..example:443",
		".:443",
		"icmp:.",
	} {
		if err := ValidateTCPProbeTargets([]string{target}); err == nil {
			t.Errorf("invalid probe target accepted: %s", target)
		}
	}
	// Update/download proxy validation must stay strictly public-only.
	for _, proxy := range []string{
		"https://127.0.0.1",
		"https://10.0.0.1:8443",
		"https://100.64.0.1",
		"https://[::1]",
		"https://localhost",
		"https://0.0.0.0",
		"https://224.0.0.1",
	} {
		if ValidUpdateProxy(proxy) {
			t.Errorf("non-public update proxy accepted: %s", proxy)
		}
	}
	for _, proxy := range []string{
		"",
		"https://mirror.example.com",
		"https://1.1.1.1:8443/prefix",
	} {
		if !ValidUpdateProxy(proxy) {
			t.Errorf("public update proxy rejected: %s", proxy)
		}
	}
}
