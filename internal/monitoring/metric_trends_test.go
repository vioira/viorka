package monitoring

import (
	"testing"
	"time"

	v1 "github.com/vioira/viorka/protocol/v1"
)

func TestMetricTrendsServerWindowAndDeltas(t *testing.T) {
	end := time.Date(2026, 11, 13, 0, 10, 0, 0, time.UTC)
	trend, initial := NewMetricTrendWindows(History{PeriodSeconds: 30, Points: []Bucket{{Start: end.Add(-30 * time.Second).Unix(), NetInSpeed: Peak{Max: ptr(42), Count: 1}}}}, end.Add(-LiveWindow), end)
	first := initial["network"]
	if !first.Reset || len(first.Points) != 20 || *first.Points[19].Values["rx"] != 42 || first.Points[19].Values["tx"] != nil {
		t.Fatal(first)
	}
	client := map[string]MetricTrendPoint{}
	for _, p := range first.Points {
		client[p.ID] = p
	}
	for i := 1; i <= 150; i++ {
		at := end.Add(time.Duration(i) * time.Second)
		values := map[string]float64{"rx_bytes_per_second": float64(i), "tx_bytes_per_second": float64(i * 2)}
		if i == 100 {
			values = map[string]float64{}
		}
		delta := trend.Update([]TelemetryLivePoint{{Group: "fast", Sequence: uint64(i), At: at, Values: values}}, at)["network"]
		if delta.Reset || len(delta.Points) != 1 {
			t.Fatalf("resent retained points: %+v", delta)
		}
		for _, id := range delta.RemovedIDs {
			delete(client, id)
		}
		for _, p := range delta.Points {
			client[p.ID] = p
		}
		if len(client) > 120 || len(client) != len(trend.Snapshot()["network"].Points) {
			t.Fatal("unbounded or divergent client", len(client), len(trend.Snapshot()["network"].Points))
		}
	}
	if len(client) != 120 || trend.Snapshot()["network"].Points[0].ID != "l:31" || client["l:100"].Values["rx"] != nil {
		t.Fatal("window lost ordering/gaps", trend.Snapshot()["network"].Points)
	}
	unchanged := trend.Update(nil, end.Add(150*time.Second))["network"]
	if len(unchanged.Points) != 0 || len(unchanged.RemovedIDs) != 0 {
		t.Fatal("unchanged window resent", unchanged)
	}
	expired := trend.Update(nil, end.Add(20*time.Minute))["network"]
	if len(expired.Points) != 0 || len(expired.RemovedIDs) != 120 {
		t.Fatal("expiration not sent", expired)
	}
}

func TestMetricTrendsReplacesMatchingHistoryAndBoundsCatchup(t *testing.T) {
	end := time.Date(2026, 11, 13, 0, 10, 0, 0, time.UTC)
	trend, _ := NewMetricTrendWindows(History{PeriodSeconds: 30}, end.Add(-LiveWindow), end)
	delta := trend.Update([]TelemetryLivePoint{{Group: "fast", Sequence: 1, At: end.Add(-time.Second)}}, end)["network"]
	if len(delta.RemovedIDs) != 2 || len(delta.Points) != 1 {
		t.Fatal("history replacement or expiry missing", delta)
	}
	batch := []TelemetryLivePoint{}
	for i := 0; i < 300; i++ {
		batch = append(batch, TelemetryLivePoint{Group: "fast", Sequence: uint64(i + 2), At: end.Add(time.Duration(i) * time.Second)})
	}
	delta = trend.Update(batch, end.Add(300*time.Second))["network"]
	if len(delta.Points) != 120 || len(trend.Snapshot()["network"].Points) != 120 {
		t.Fatal("catchup exceeds budget", len(delta.Points))
	}
}

func TestMetricTrendsIndependentGroupsAndHistorySemantics(t *testing.T) {
	end := time.Date(2026, 11, 13, 0, 12, 0, 0, time.UTC)
	at := end.Add(-180 * time.Second)
	stamp := uint64(at.UnixMilli())
	b := Bucket{Start: at.Unix(), CPU: Mean{Sum: ptr(60), Count: 3}, RAMUsed: Mean{Sum: ptr(100), Count: 2}, RAMTotal: valuePtr(uint64(200)), MemoryAt: &stamp, Load1: ptr(2), LoadAt: &stamp, DiskUsed: valuePtr(uint64(1)), DiskAvailable: valuePtr(uint64(2)), DiskAt: &stamp, ProcessCount: Peak{Max: ptr(7), Count: 2}}
	trend, initial := NewMetricTrendWindows(History{PeriodSeconds: 30, Points: []Bucket{b}}, end.Add(-LiveWindow), end)
	for key, w := range initial {
		if !w.Reset || len(w.Points) > 120 {
			t.Fatal(key, w)
		}
	}
	for key, want := range map[string]float64{"cpu": 20, "memory": 25, "load": 2, "disk": 34, "processes": 7} {
		series := key
		if key == "load" {
			series = "load_one"
		}
		found := false
		for _, p := range initial[key].Points {
			if p.At.Equal(at) {
				found = true
				if p.Values[series] == nil || *p.Values[series] != want {
					t.Fatal(key, p)
				}
			}
		}
		if !found {
			t.Fatal("missing bucket", key)
		}
	}
	full := TelemetryLivePoint{Sequence: 1, Group: "full", At: end, Values: map[string]float64{"load_1": 0, "disk_percent": 42}}
	trend.Update([]TelemetryLivePoint{full}, end)
	for i := 2; i <= 152; i++ {
		at := end.Add(time.Duration(i) * time.Second)
		trend.Update([]TelemetryLivePoint{{Sequence: uint64(i), Group: "fast", At: at, Values: map[string]float64{"cpu_percent": 1}}}, at)
	}
	snap := trend.Snapshot()
	if len(snap["cpu"].Points) != 120 {
		t.Fatal("CPU not bounded")
	}
	found := false
	for _, p := range snap["load"].Points {
		if p.ID == "l:1" {
			found = true
			if *p.Values["load_one"] != 0 {
				t.Fatal(p)
			}
		}
	}
	if !found {
		t.Fatal("fast points evicted full sample")
	}
	delta := trend.Update([]TelemetryLivePoint{{Sequence: 153, Group: "full", At: end.Add(200 * time.Second)}}, end.Add(200*time.Second))
	if len(delta["load"].Points) != 2 || delta["load"].Points[0].Values["load_one"] != nil {
		t.Fatal("outage not marked", delta["load"])
	}
	if len(trend.Update(nil, end.Add(200*time.Second))["load"].Points) != 0 {
		t.Fatal("gap resent")
	}
}

func TestMetricTrendsReplayRemovesObsoleteGap(t *testing.T) {
	at := time.Date(2026, 11, 15, 0, 0, 0, 0, time.UTC)
	trend, _ := NewMetricTrendWindows(History{PeriodSeconds: 30}, at, at)
	point := func(seq uint64, seconds int) TelemetryLivePoint {
		return TelemetryLivePoint{Group: "fast", Sequence: seq, At: at.Add(time.Duration(seconds) * time.Second), Values: map[string]float64{"rx_bytes_per_second": float64(seq)}}
	}
	trend.Update([]TelemetryLivePoint{point(1, 0), point(2, 120)}, at.Add(120*time.Second))
	before := trend.Snapshot()["network"]
	if len(before.Points) != 3 || !before.Points[1].Gap {
		t.Fatal("missing original gap", before)
	}
	oldGap := before.Points[1].ID
	delta := trend.Update([]TelemetryLivePoint{point(3, 30), point(4, 60), point(5, 90)}, at.Add(120*time.Second))["network"]
	removed := false
	for _, id := range delta.RemovedIDs {
		if id == oldGap {
			removed = true
		}
	}
	if !removed {
		t.Fatal("obsolete gap retained", delta)
	}
	points := trend.Snapshot()["network"].Points
	if len(points) != 5 {
		t.Fatal(points)
	}
	for i, p := range points {
		if p.Gap || p.Values["rx"] == nil || !p.At.Equal(at.Add(time.Duration(i*30)*time.Second)) {
			t.Fatal("replay not merged", points)
		}
	}
	if d := trend.Update(nil, at.Add(120*time.Second))["network"]; len(d.Points) != 0 || len(d.RemovedIDs) != 0 {
		t.Fatal("unstable gap recalculation", d)
	}
}

func TestMetricTrendsPartialReplayMovesRemainingGap(t *testing.T) {
	at := time.Date(2026, 11, 15, 0, 0, 0, 0, time.UTC)
	trend, _ := NewMetricTrendWindows(History{PeriodSeconds: 30}, at, at)
	trend.Update([]TelemetryLivePoint{{Group: "fast", Sequence: 1, At: at}, {Group: "fast", Sequence: 2, At: at.Add(120 * time.Second)}}, at.Add(120*time.Second))
	delta := trend.Update([]TelemetryLivePoint{{Group: "fast", Sequence: 3, At: at.Add(30 * time.Second)}}, at.Add(120*time.Second))["network"]
	moved := false
	for _, p := range delta.Points {
		if p.ID == "g:l:2" && p.At.Equal(at.Add(time.Minute)) {
			moved = true
		}
	}
	if !moved {
		t.Fatal("remaining gap update missing", delta)
	}
}

func TestLiveFullTrendsKeepSamplesWithinMinute(t *testing.T) {
	end := time.Date(2026, 11, 13, 0, 10, 0, 0, time.UTC)
	trend, _ := NewLiveMetricTrendWindows(History{PeriodSeconds: 30}, end.Add(-LiveWindow), end, nil)
	var samples []TelemetryLivePoint
	for i, offset := range []time.Duration{7 * time.Second, 39 * time.Second} {
		samples = append(samples, TelemetryLivePoint{
			Group: "full", Sequence: uint64(i + 1), At: end.Add(offset),
			Values: map[string]float64{"disk_percent": 40, "disk_read": 120, "disk_write": 250, "processes": 87, "load_1": 0.3, "load_5": 0.2, "load_15": 0.1},
		})
	}
	delta := trend.Update(samples, samples[1].At)
	for _, key := range []string{"load", "disk", "disk_io", "processes"} {
		points := delta[key].Points
		if len(points) != len(samples) {
			t.Fatal(key, points)
		}
		for i, p := range points {
			if p.Source != "live" || !p.At.Equal(samples[i].At) {
				t.Fatal(key, p)
			}
		}
	}
}

func TestLiveFullTrendsRestoreHistoryAndReplaceBucketWithRawSamples(t *testing.T) {
	end := time.Date(2026, 11, 21, 9, 7, 0, 0, time.UTC)
	at := end.Add(-90 * time.Second)
	sampledAt := uint64(at.UnixMilli())
	b := Bucket{
		Start: at.Unix(), LoadAt: &sampledAt, Load1: ptr(0.25),
		DiskAt: &sampledAt, DiskUsed: new(uint64(20)), DiskAvailable: new(uint64(60)),
		ProcessCount: Peak{Max: ptr(117.0), Count: 1},
		DiskIO:       DiskBucket{ReadSpeed: Peak{Max: ptr(0.0), Count: 1}},
	}
	last := b
	last.Start += 60
	history := History{PeriodSeconds: 30, Points: []Bucket{b, {Start: b.Start + 30}, last}}
	raw := TelemetryLivePoint{Group: "full", Sequence: 1, At: end.Add(-10 * time.Second), Values: map[string]float64{"processes": 116}}
	for _, retained := range [][]TelemetryLivePoint{nil, {raw}} {
		windows, initial := NewLiveMetricTrendWindows(history, end.Add(-LiveWindow), end, retained)
		for chart, key := range map[string]string{"load": "load_one", "disk": "disk", "processes": "processes"} {
			p := initial[chart].Points
			if len(p) != 2 || p[0].Source != "history" || !p[0].At.Equal(at) || p[0].Values[key] == nil {
				t.Fatal("missing historical observation", chart, p)
			}
		}
		io := initial["disk_io"].Points
		if len(io) != 2 || io[0].Values["disk_read"] == nil || *io[0].Values["disk_read"] != 0 || io[0].Values["disk_write"] != nil {
			t.Fatal("lost zero or filled missing disk rate", io)
		}
		if len(retained) == 0 {
			p := initial["processes"].Points
			if len(p) != 2 || p[1].Source != "history" || *p[1].Values["processes"] != 117 {
				t.Fatal("missing cold-start history", p)
			}
			windows.Update([]TelemetryLivePoint{raw}, end)
		}
		points := windows.Snapshot()["processes"].Points
		if len(points) != 2 || points[0].Source != "history" || points[1].Source != "live" || !points[1].At.Equal(raw.At) || *points[1].Values["processes"] != 116 {
			t.Fatal("expected raw sample to replace only its bucket", points)
		}
	}
}

func TestLiveNetworkTrendKeepsOpenBucketSamples(t *testing.T) {
	end := time.Date(2026, 11, 25, 8, 54, 30, 0, time.UTC)
	history := History{PeriodSeconds: 30, Points: []Bucket{{Start: end.Unix() - 30, NetInSpeed: Peak{Max: ptr(24), Count: 1}}}}
	point := func(seq uint64, offset time.Duration) TelemetryLivePoint {
		return TelemetryLivePoint{Group: "fast", Sequence: seq, At: end.Add(offset), Values: map[string]float64{"rx_bytes_per_second": float64(seq)}}
	}
	samples := []TelemetryLivePoint{point(1, -time.Second), point(2, 0), point(3, 25*time.Second)}
	windows, reset := NewLiveMetricTrendWindows(history, end.Add(-LiveWindow), end, samples)
	points := reset["network"].Points
	if len(points) < 3 {
		t.Fatal(points)
	}
	last := points[len(points)-3:]
	if last[0].Source != "history" || last[0].Values["rx"] == nil || *last[0].Values["rx"] != 24 ||
		last[1].ID != "l:2" || !last[1].At.Equal(end) || last[2].ID != "l:3" || last[2].Values["tx"] != nil {
		t.Fatal("expected the closed bucket peak followed by both retained samples", last)
	}
	next := point(4, 35*time.Second)
	delta := windows.Update([]TelemetryLivePoint{next}, next.At)["network"]
	if len(delta.Points) != 1 || delta.Points[0].ID != "l:4" {
		t.Fatal("unexpected gap at the handoff", delta)
	}
}

func TestLiveNetworkTrendRegularCadenceAndMissingSample(t *testing.T) {
	for _, seconds := range []uint64{30, 60} {
		batch, start := ingressFixture(t)
		settings := v1.DefaultTelemetrySettings()
		settings.CollectionSeconds = seconds
		cache := newTelemetryLiveCache()
		windows, _ := NewLiveMetricTrendWindows(History{PeriodSeconds: 30}, start, start, nil)
		interval := time.Duration(seconds)*time.Second + 80*time.Millisecond
		for i, step := range []int{0, 1, 3} {
			sample := batch.Fast[0]
			sample.Interfaces = []*v1.TelemetryInterface{{RXBytesPerSecond: ptr(0), TXBytesPerSecond: ptr(5)}}
			sample.Sequence = uint64(step + 1)
			sample.SampledAt = start.Add(time.Duration(step) * interval)
			sample.ElapsedSeconds = (interval - time.Microsecond).Seconds()
			entry, err := cache.prepare(batch, sample.SampledAt, settings, [3]uint64{}, 0)
			if err != nil {
				t.Fatal(err)
			}
			cache.commit(batch.NodeID, entry, sample.SampledAt)
			delta := windows.Update(entry.points, sample.SampledAt)["network"]
			if i < 2 && (len(delta.Points) != 1 || delta.Points[0].Gap) {
				t.Fatalf("normal %ds sample marked missing: %+v", seconds, delta)
			}
			if i == 2 && (len(delta.Points) != 2 || !delta.Points[0].Gap || delta.Points[0].Values["rx"] != nil) {
				t.Fatalf("missing %ds sample was connected: %+v", seconds, delta)
			}
		}
	}
}
