package httpapi

import (
	"net/url"
	"slices"
	"testing"
	"time"

	"github.com/vioira/viorka/internal/monitoring"
	"github.com/vioira/viorka/internal/realtime"
	v1 "github.com/vioira/viorka/protocol/v1"
)

func TestProbeTargetProjectionAcrossViews(t *testing.T) {
	cfg := &v1.TelemetryTCPProbeSettings{
		Targets: []string{"z.test:443", "[2001:0DB8::1]:443", "192.0.2.1:80", "z.test:8443"},
		Names:   []string{"New name", "V6", "V4", "Other port"},
	}
	selected := []string{"[::ffff:192.0.2.1]:080", "Z.test.:0443"}
	if got := listProbeTargets(cfg.Targets, selected); !slices.Equal(got, []string{cfg.Targets[0], cfg.Targets[2]}) {
		t.Fatal("unexpected display selection", got)
	}
	if got := listProbeTargets([]string{"icmp:z.test", "icmp:192.0.2.1"}, []string{"Z.test.:8443", "z.test:443"}); !slices.Equal(got, []string{"icmp:z.test"}) {
		t.Fatal("method projection duplicated the ICMP line", got)
	}
	batch := &v1.TelemetryTCPProbeBatch{SampledAt: time.Now(), Targets: []*v1.TelemetryTCPProbe{
		{Target: "[::ffff:c000:201]:80", Ping: 31},
		{Target: "icmp:z.test", Ping: 99},
		{Target: "[2001:db8:0:0::1]:0443", Ping: 15},
		{Target: "Z.TEST.:0443", Ping: 7},
		{Target: "z.test:80", Ping: 100},
	}}
	got := currentTCPProbes(batch, cfg.Targets)
	if got == nil || len(got.Targets) != 3 || got.Targets[0].Target != cfg.Targets[0] || got.Targets[0].Ping != 7 || got.Targets[1].Target != cfg.Targets[1] || got.Targets[2].Target != cfg.Targets[2] {
		t.Fatalf("unexpected detail projection: %+v", got)
	}
	summary := &monitoring.TCPProbeSummary{}
	for _, p := range batch.Targets {
		summary.Targets = append(summary.Targets, monitoring.TCPProbeTargetView{TelemetryTCPProbe: *p, Name: "old"})
	}
	shown := currentTCPProbeSummary(summary, cfg, selected)
	if shown == nil || len(shown.Targets) != 2 || shown.Targets[0].Target != cfg.Targets[0] || shown.Targets[0].Name != "New name" || shown.Targets[1].Name != "V4" {
		t.Fatalf("unexpected list projection: %+v", shown)
	}
	lines := statusLines(cfg, monitoring.TCPHistory{}, batch)
	if len(lines) != 4 || lines[0].Latest == nil || lines[0].Latest.Ping != 7 || lines[1].Latest == nil || lines[1].Latest.Ping != 15 || lines[3].Latest != nil {
		t.Fatalf("unexpected public projection: %+v", lines)
	}
	if batch.Targets[3].Target != "Z.TEST.:0443" || summary.Targets[3].Name != "old" {
		t.Fatal("shared observation or summary mutated")
	}
}

func TestProbeTargetHistoryUsesCurrentSpelling(t *testing.T) {
	f := setup(t, "admin")
	node, _ := f.enroll()
	setTCPHistoryTargets(t, f, node, "z.test:443", "[::ffff:192.0.2.1]:80")
	now := time.Now().UTC()
	start := now.Truncate(5 * time.Minute).Add(-5 * time.Minute)
	minute := func(offset time.Duration, target string, ping float64) monitoring.TCPHistoryPoint {
		at := start.Add(offset)
		return monitoring.TCPHistoryPoint{BucketStart: at.Unix(), TelemetryTCPProbeBatch: v1.TelemetryTCPProbeBatch{
			SampledAt: at, Targets: []*v1.TelemetryTCPProbe{
				{Target: "[::ffff:c000:201]:080", Ping: 10},
				{Target: target, Ping: ping},
				{Target: "icmp:z.test", Ping: 99},
				{Target: "z.test:8443", Ping: 500},
			},
		}}
	}
	past := []monitoring.TCPHistoryPoint{minute(time.Minute, "z.test:443", 7), minute(2*time.Minute, "Z.test.:0443", 12)}
	if err := f.store.SaveTelemetryHistory(t.Context(), []monitoring.NodeHistory{{Node: node, TCPProbes: past}}, now); err != nil {
		t.Fatal(err)
	}
	config := []string{"Z.TEST.:443", "192.0.2.1:80"}
	setTCPHistoryTargets(t, f, node, config...)
	path := "/api/v1/nodes/" + node + "/tcp-probes/history?range=6h"
	h := decodeResponse[monitoring.TCPHistory](t, f.request("GET", path, nil, true), 200)
	if len(h.Points) != 1 || len(h.Points[0].Targets) != 2 || len(h.Points[0].Extrema) != 2 {
		t.Fatalf("stale methods or ports included: %+v", h)
	}
	p := h.Points[0]
	ext := p.Extrema[config[0]]
	if p.Targets[0].Target != config[0] || p.Targets[0].Ping != 12 || p.Targets[1].Target != config[1] || ext.MinPing == nil || *ext.MinPing != 7 || ext.MaxPing == nil || *ext.MaxPing != 12 {
		t.Fatalf("spelling change split the history: %+v", p)
	}
	for _, tc := range []struct{ target, want string }{
		{"z.test:00443", config[0]}, {"[::ffff:192.0.2.1]:80", config[1]}, {"icmp:z.test", ""}, {"z.test:8443", ""},
	} {
		result := decodeResponse[monitoring.TCPHistory](t, f.request("GET", path+"&target="+url.QueryEscape(tc.target), nil, true), 200)
		if tc.want == "" {
			if len(result.Points) > 0 {
				t.Fatalf("unconfigured target %q returned data", tc.target)
			}
		} else if len(result.Points) != 1 || len(result.Points[0].Targets) != 1 || result.Points[0].Targets[0].Target != tc.want {
			t.Fatalf("unexpected history for %q: %+v", tc.target, result)
		}
	}

	stream := browserTCPHistory{a: &api{Dependencies: Dependencies{Nodes: f.store, TCPHistory: f.store}}}
	if !stream.set(&browserTCPHistorySubscription{Node: node, Range: "6h", Generation: 1}) {
		t.Fatal("subscription")
	}
	readFrame := func(at time.Time) browserTCPHistoryFrame {
		t.Helper()
		var frame browserTCPHistoryFrame
		stream.send(t.Context(), func(f browserFrame) bool {
			frame = f.Data.(browserTCPHistoryFrame)
			return true
		}, at)
		if !slices.Equal(frame.Targets, config) || len(frame.Points) != 1 {
			t.Fatalf("unexpected history frame: %+v", frame)
		}
		return frame
	}
	if !readFrame(now).Reset {
		t.Fatal("missing baseline")
	}
	next := minute(3*time.Minute, "z.test.:00443", 4)
	stream.change(realtime.Change{NodeID: node, TCPProbe: &next.TelemetryTCPProbeBatch})
	delta := readFrame(now.Add(time.Second))
	ext = delta.Points[0].Extrema[config[0]]
	if delta.Reset || ext.MinPing == nil || *ext.MinPing != 4 || ext.MaxPing == nil || *ext.MaxPing != 12 {
		t.Fatalf("incremental spelling change split the history: %+v", delta)
	}
}
