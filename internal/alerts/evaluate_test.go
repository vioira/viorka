package alerts

import (
	"testing"
	"time"

	v1 "github.com/vioira/viorka/protocol/v1"
)

func TestWindowBoundariesAndRecovery(t *testing.T) {
	start := time.Unix(1800000000, 0)
	r := Rule{ID: "r", Metric: "cpu", Mode: "all", WindowMinutes: 1, Threshold: 85, Enabled: true}
	w := Windows{}
	cfg := v1.DefaultTelemetrySettings()
	sample := func(step int, value *float64) ([]Decision, string) {
		t.Helper()
		at := start.Add(time.Duration(step) * time.Second)
		ds := w.Evaluate([]Rule{r}, v1.TelemetryBatch{NodeID: "n", RunID: "one", Fast: []*v1.TelemetryFast{{Sequence: uint64(step + 1), SampledAt: at, CPUPercent: value}}}, cfg, true, [3]uint64{}, at)
		return ds, w.Readings()["r"].State
	}
	for _, tc := range []struct {
		sec  int
		v    float64
		want string
	}{{0, 100, "insufficient"}, {30, 91, "insufficient"}, {60, 90, "high"}, {90, 85, "mixed"}, {120, 84, "mixed"}, {150, 80, "mixed"}, {180, 80, "mixed"}, {210, 80, "normal"}, {310, 99, "insufficient"}} {
		ds, status := sample(tc.sec, &tc.v)
		if status != tc.want {
			t.Fatalf("at %d: %s, want %s", tc.sec, status, tc.want)
		}
		if tc.want == "high" && (len(ds) != 1 || ds[0].Value != 90) {
			t.Fatal(ds)
		}
	}
	if ds, _ := sample(340, nil); len(ds) != 0 {
		t.Fatal(ds)
	}
	v := 96.
	if ds, _ := sample(370, &v); len(ds) != 0 {
		t.Fatal("missing sample formed a window")
	}
	r.Mode = "average"
	r.ID = "mean"
	w = Windows{}
	a, b, c := 82., 88., 91.
	sample(0, &a)
	sample(30, &b)
	ds, _ := sample(60, &c)
	if len(ds) != 1 || ds[0].Value != 87 || !ds[0].High {
		t.Fatal(ds)
	}
}

func TestDiskWindowIgnoresUserTrafficPagesButResetsOnCollectionFailure(t *testing.T) {
	cfg := v1.DefaultTelemetrySettings()
	rule := Rule{ID: "disk", Metric: "disk", Mode: "all", WindowMinutes: 1, Threshold: 85, Enabled: true}
	var w Windows
	sample := func(sec int64, full v1.TelemetryFull) []Decision {
		full.Sequence = uint64(sec + 1)
		full.SampledAt = time.Unix(1800000000+sec, 0)
		batch := v1.TelemetryBatch{NodeID: "n", RunID: "run", Full: []*v1.TelemetryFull{&full}}
		return w.Evaluate([]Rule{rule}, batch, cfg, true, [3]uint64{}, full.SampledAt)
	}
	used, available := uint64(90), uint64(10)
	high := v1.TelemetryFull{DiskUsed: &used, DiskAvailable: &available}
	sample(0, high)
	sample(1, v1.TelemetryFull{UserTrafficOnly: true, UserTraffic: []*v1.TelemetryEngineUserTraffic{{
		EngineID: "engine", ServiceID: "service", GrantID: "grant", Version: 1, Generation: "0123456789abcdef0123456789abcdef",
	}}})
	if len(w.Readings()) != 0 {
		t.Fatal("meter page generated a disk reading")
	}
	if ds := sample(60, high); len(ds) != 1 || !ds[0].High || ds[0].Value != 90 {
		t.Fatalf("meter page interrupted the disk window: %+v", ds)
	}
	sample(61, v1.TelemetryFull{Errors: []string{"disk_unavailable"}})
	if ds := sample(120, high); len(ds) != 0 || w.Readings()["disk"].State != "insufficient" {
		t.Fatal("disk collection failure did not reset the window")
	}
}

func TestMonthlyUsesAppliedDirectionAndExactBytes(t *testing.T) {
	now := time.Now()
	rx, tx := uint64(9007199254740992), uint64(3)
	f := v1.TelemetryFast{SampledAt: now, Traffic: &v1.TelemetryTraffic{MonthStart: now.Add(-time.Hour), RXBytes: &rx, TXBytes: &tx}}
	r := Rule{Metric: "monthly", Mode: "percent", Threshold: 100}
	c := v1.TelemetryTrafficSettings{BillingMode: "inbound", QuotaBytes: "9007199254740993"}
	if d, ok := monthly(r, &f, &c, now); !ok || d.High {
		t.Fatalf("rounded bytes crossed quota: %+v", d)
	}
	c.BillingMode = "both"
	if d, _ := monthly(r, &f, &c, now); !d.High {
		t.Fatal(d)
	}
	c.QuotaBytes = "0"
	if _, ok := monthly(r, &f, &c, now); ok {
		t.Fatal("infinite quota")
	}
	r.Mode = "gb"
	r.Threshold = 1
	c.BillingMode = "outbound"
	if d, ok := monthly(r, &f, &c, now); !ok || d.High {
		t.Fatal(d)
	}
}

func TestIndependentMetricsAndNodeScope(t *testing.T) {
	cfg := v1.DefaultTelemetrySettings()
	var rules []Rule
	for _, metric := range []string{"cpu", "memory", "disk", "upload", "download", "monthly"} {
		r := Rule{ID: metric, Metric: metric, Enabled: true, Nodes: []string{"target"}, WindowMinutes: 1, Threshold: 0.5, Mode: "average"}
		if metric == "monthly" {
			r.Mode = "gb"
		}
		rules = append(rules, r)
	}
	var w Windows
	start := time.Now()
	var ds []Decision
	for i := 0; i <= 2; i++ {
		now := start.Add(time.Duration(i) * 30 * time.Second)
		n := uint64(42)
		total := uint64(100)
		speed := 2e6
		usage := 76.
		bytes := uint64(250000000)
		b := v1.TelemetryBatch{NodeID: "target", RunID: "r", Fast: []*v1.TelemetryFast{{Sequence: uint64(i + 1), SampledAt: now, CPUPercent: &usage, RamUsed: &n, RamTotal: &total, Interfaces: []*v1.TelemetryInterface{{RXBytesPerSecond: &speed, TXBytesPerSecond: &speed}}, Traffic: &v1.TelemetryTraffic{MonthStart: start, RXBytes: &bytes, TXBytes: &bytes}}}, Full: []*v1.TelemetryFull{{Sequence: uint64(i + 1), SampledAt: now, DiskUsed: &n, DiskAvailable: &n}}}
		ds = w.Evaluate(rules, b, cfg, true, [3]uint64{}, now)
		b.NodeID = "other"
		tmp := Windows{}
		if got := tmp.Evaluate(rules, b, cfg, true, [3]uint64{}, now); len(got) != 0 {
			t.Fatal(got)
		}
	}
	want := map[string]float64{"cpu": 76, "memory": 42, "upload": 2, "download": 2, "disk": 50, "monthly": 0.5}
	for _, d := range ds {
		if !d.High || d.Value != want[d.Rule.Metric] {
			t.Fatal(d)
		}
		delete(want, d.Rule.Metric)
	}
	if len(want) > 0 {
		t.Fatal("missing", want)
	}
}

func TestBinaryTrafficThresholdsAndLegacyBoundaries(t *testing.T) {
	start := time.Unix(1800000000, 0)
	cfg := v1.DefaultTelemetrySettings()
	for _, tc := range []struct {
		name     string
		base     int
		rate     float64
		volume   uint64
		rateHigh bool
		flowHigh bool
	}{
		{"legacy", 0, 1_000_001, 1_000_000_000, true, true},
		{"below binary", 1024, bytesPerMB - 1, bytesPerGB - 1, false, false},
		{"at binary", 1024, bytesPerMB, bytesPerGB, false, true},
		{"above binary", 1024, bytesPerMB + 1, bytesPerGB + 1, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rules := []Rule{
				{ID: "rate", Metric: "upload", Mode: "average", WindowMinutes: 1, Threshold: 1, ThresholdBase: tc.base, Enabled: true},
				{ID: "volume", Metric: "monthly", Mode: "gb", Threshold: 1, ThresholdBase: tc.base, Enabled: true},
			}
			var w Windows
			for i := range 3 {
				at := start.Add(time.Duration(i) * 30 * time.Second)
				zero := uint64(0)
				f := &v1.TelemetryFast{
					Sequence: uint64(i + 1), SampledAt: at,
					Interfaces: []*v1.TelemetryInterface{{TXBytesPerSecond: &tc.rate}},
					Traffic:    &v1.TelemetryTraffic{MonthStart: start, RXBytes: &zero, TXBytes: &tc.volume},
				}
				ds := w.Evaluate(rules, v1.TelemetryBatch{NodeID: "n", RunID: "one", Fast: []*v1.TelemetryFast{f}}, cfg, true, [3]uint64{}, at)
				if i == 2 && (len(ds) == 0 || ds[len(ds)-1].Rule.ID != "volume" || ds[len(ds)-1].High != tc.flowHigh || (len(ds) == 2 && ds[0].High) != tc.rateHigh) {
					t.Fatalf("traffic decisions = %+v", ds)
				}
			}
		})
	}
	if got := (Rule{Metric: "monthly", Mode: "gb", ThresholdBase: 1024}).formatTraffic(2000); got != "2 TB" {
		t.Fatalf("formatted 2000 GB as %q", got)
	}
}

func TestProbeRulesRespectMembershipLossAndFreshness(t *testing.T) {
	cfg := v1.DefaultTelemetrySettings()
	cfg.HttpReportSeconds = 15
	cfg.TcpProbe = &v1.TelemetryTCPProbeSettings{Targets: []string{"probe.test:443"}}
	rule := Rule{ID: "loss", Enabled: true, Metric: "probe_loss", Threshold: 50, Mode: "all", WindowMinutes: 1, Categories: []string{"edge"}}
	lat := rule
	lat.Metric = "probe_latency"
	lat.ID = "delay"
	start := time.Now()
	var w Windows
	for i := 0; i <= 2; i++ {
		at := start.Add(time.Duration(i) * time.Minute)
		target := "probe.test:443"
		if i == 2 {
			target = "PROBE.TEST.:0443"
		}
		sample := v1.TelemetryBatch{RunID: "run", NodeID: "n", Full: []*v1.TelemetryFull{{Sequence: uint64(i + 1), SampledAt: at, TcpProbes: &v1.TelemetryTCPProbeBatch{SampledAt: at, Targets: []*v1.TelemetryTCPProbe{{Target: target, Loss: 100, Ping: -1}, {Target: "probe.test:8443", Ping: 20}}}}}}
		scope := "other"
		if i > 0 {
			scope = "edge"
		}
		decisions := w.Evaluate([]Rule{rule, lat}, sample, cfg, true, [3]uint64{}, at.Add(30*time.Second), scope)
		if i < 2 && len(decisions) != 0 {
			t.Fatal("premature alert or wrong scope")
		}
		if i == 2 && (len(decisions) != 1 || decisions[0].Rule.ID != "loss" || !decisions[0].High || decisions[0].Value != 100) {
			t.Fatalf("all lost probes must not create a latency reading: %+v", decisions)
		}
	}
}
