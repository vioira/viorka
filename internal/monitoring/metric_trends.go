package monitoring

import (
	v1 "github.com/vioira/viorka/protocol/v1"
	"math/big"
	"sort"
	"strconv"
	"time"
)

const MetricTrendLimit = 120

type MetricTrendPoint struct {
	ID              string              `json:"id"`
	At              time.Time           `json:"at"`
	Source          string              `json:"source" enum:"history,live"`
	Values          map[string]*float64 `json:"values"`
	Partial         bool                `json:"partial,omitempty"`
	Gap             bool                `json:"-"`
	regularInterval time.Duration
}

type MetricTrendDelta struct {
	Reset         bool               `json:"reset"`
	PeriodSeconds int                `json:"period_seconds"`
	Statistic     string             `json:"statistic" enum:"mean,peak,latest"`
	Points        []MetricTrendPoint `json:"points" maxItems:"120"`
	RemovedIDs    []string           `json:"removed_ids" maxItems:"120"`
}

type MetricTrends map[string]MetricTrendDelta

type trendSpec struct {
	key, group, statistic string
	keys, rawKeys         []string
}

var trendSpecs = []trendSpec{
	{"cpu", "fast", "mean", []string{"cpu"}, []string{"cpu_percent"}},
	{"memory", "fast", "mean", []string{"memory", "swap"}, []string{"memory_percent", "swap_percent"}},
	{"network", "fast", "peak", []string{"rx", "tx"}, []string{"rx_bytes_per_second", "tx_bytes_per_second"}},
	{"connections", "fast", "peak", []string{"tcp_sockets", "udp_sockets"}, []string{"tcp_inuse", "udp_inuse"}},
	{"load", "full", "latest", []string{"load_one", "load_five", "load_fifteen"}, []string{"load_1", "load_5", "load_15"}},
	{"disk", "full", "latest", []string{"disk"}, []string{"disk_percent"}},
	{"disk_io", "full", "peak", []string{"disk_read", "disk_write"}, []string{"disk_read", "disk_write"}},
	{"processes", "full", "peak", []string{"processes"}, []string{"processes"}},
}

type metricTrendWindow struct {
	spec   trendSpec
	period int
	points []MetricTrendPoint
}

// Each chart has an independent window: fast observations never evict slow samples.
type MetricTrendWindows struct {
	windows       []metricTrendWindow
	InitialCursor Cursor
}

func bucketTrendValues(b Bucket) map[string]*float64 {
	var disk *float64
	if b.DiskUsed != nil && b.DiskAvailable != nil {
		used := new(big.Int).SetUint64(*b.DiskUsed)
		total := new(big.Int).Add(used, new(big.Int).SetUint64(*b.DiskAvailable))
		if total.Sign() > 0 {
			q, r := new(big.Int).QuoRem(new(big.Int).Mul(used, big.NewInt(100)), total, new(big.Int))
			if r.Sign() > 0 {
				q.Add(q, big.NewInt(1))
			}
			disk = ptr(float64(q.Uint64()))
		}
	}
	memory, swap := b.RAMPercent.Average(), b.SwapPercent.Average()
	if len(b.Recovered) > 0 {
		var memReplay, swapReplay, diskReplay Mean
		add := func(target *Mean, stat *v1.TelemetryHistoryStat) {
			if stat != nil {
				*target = target.Merge(Mean{Sum: valuePtr(stat.Mean * float64(stat.Count)), Count: stat.Count})
			}
		}
		for _, recovered := range b.Recovered {
			add(&memReplay, recovered.Metrics.RamPercent)
			add(&swapReplay, recovered.Metrics.SwapPercent)
			add(&diskReplay, recovered.Metrics.DiskPercent)
		}
		if memory == nil {
			memory = memReplay.Average()
		}
		if swap == nil {
			swap = swapReplay.Average()
		}
		if disk == nil {
			disk = diskReplay.Average()
		}
	}
	return map[string]*float64{
		"cpu": b.CPU.Average(), "memory": memory, "swap": swap,
		"rx": b.NetInSpeed.Max, "tx": b.NetOutSpeed.Max, "tcp_sockets": b.TCPCount.Max, "udp_sockets": b.UDPCount.Max,
		"load_one": b.Load1, "load_five": b.Load5, "load_fifteen": b.Load15, "disk": disk,
		"disk_read": b.DiskIO.ReadSpeed.Max, "disk_write": b.DiskIO.WriteSpeed.Max, "processes": b.ProcessCount.Max,
	}
}

func NewMetricTrendWindows(history History, start, end time.Time) (*MetricTrendWindows, MetricTrends) {
	return newMetricTrendWindows(history, start, end, false, nil)
}

func NewLiveMetricTrendWindows(history History, start, end time.Time, samples []TelemetryLivePoint) (*MetricTrendWindows, MetricTrends) {
	return newMetricTrendWindows(history, start, end, true, samples)
}

// A projection is local to one response. Series with the same resolution
// share closed bucket aggregates, while each live window owns its own points.
type trendBucket struct {
	bucket Bucket
	id     string
	at     time.Time
	values map[string]*float64
}

func projectTrends(history History, start, end time.Time, period int) []trendBucket {
	step := int64(period)
	stop := end.Unix() / step
	first := max(start.Unix()/step, stop-MetricTrendLimit)
	if first >= stop {
		return nil
	}
	slots := make([]trendBucket, stop-first)
	for _, b := range history.Points {
		index := b.Start/step - first
		if index >= 0 && index < int64(len(slots)) {
			slots[index].bucket.Merge(b)
		}
	}
	for i := range slots {
		slot := &slots[i]
		at := (first + int64(i)) * step
		slot.id = "h:" + strconv.FormatInt(at, 10)
		slot.at = time.Unix(at, 0).UTC()
		slot.values = bucketTrendValues(slot.bucket)
	}
	return slots
}

func newMetricTrendWindows(history History, start, end time.Time, live bool, samples []TelemetryLivePoint) (*MetricTrendWindows, MetricTrends) {
	// Closed fast buckets already contain their aggregate. Only the raw tail
	// at or after the exclusive history end is missing from that baseline.
	var openFast []TelemetryLivePoint
	for _, p := range samples {
		if p.Group == "fast" && !p.At.Before(end) {
			openFast = append(openFast, p)
		}
	}
	windows := &MetricTrendWindows{windows: make([]metricTrendWindow, 0, len(trendSpecs))}
	projections := make(map[int][]trendBucket, 2)
	for _, spec := range trendSpecs {
		period := history.PeriodSeconds
		fullLive := live && spec.group == "full"
		if !live && spec.group == "full" {
			period = max(period, 180)
		}
		slots, ok := projections[period]
		if !ok {
			slots = projectTrends(history, start, end, period)
			projections[period] = slots
		}
		w := metricTrendWindow{spec: spec, period: period, points: make([]MetricTrendPoint, 0, len(slots))}
		for i := range slots {
			slot := &slots[i]
			b := &slot.bucket
			// Fast-only buckets between scheduled full observations are not samples.
			if fullLive && b.FullCount == 0 && b.DiskUsed == nil && b.Load1 == nil &&
				b.Load5 == nil && b.Load15 == nil && b.ProcessCount.Max == nil &&
				b.DiskIO.ReadSpeed.Max == nil && b.DiskIO.WriteSpeed.Max == nil {
				continue
			}
			p := MetricTrendPoint{ID: slot.id, At: slot.at, Source: "history", Values: make(map[string]*float64, len(spec.keys))}
			for _, key := range spec.keys {
				p.Values[key] = slot.values[key]
			}
			p.Partial = spec.key == "memory" && b.MemoryEstimated || spec.key == "disk_io" && b.DiskIO.Quality != 0 || b.Quality&QualityHistoryReplay != 0 && b.Quality&QualityPartial != 0
			w.points = append(w.points, p)
		}
		if fullLive {
			w.update(samples, end)
		} else if live && len(openFast) > 0 {
			w.update(openFast, end)
		}
		windows.windows = append(windows.windows, w)
	}
	return windows, windows.Snapshot()
}

func (w *metricTrendWindow) delta(reset bool) MetricTrendDelta {
	return MetricTrendDelta{Reset: reset, PeriodSeconds: w.period, Statistic: w.spec.statistic, Points: []MetricTrendPoint{}, RemovedIDs: []string{}}
}
func (n *MetricTrendWindows) Snapshot() MetricTrends {
	out := MetricTrends{}
	for _, w := range n.windows {
		d := w.delta(true)
		d.Points = append(d.Points, w.points...)
		out[w.spec.key] = d
	}
	return out
}
func (n *MetricTrendWindows) Update(points []TelemetryLivePoint, now time.Time) MetricTrends {
	out := MetricTrends{}
	for i := range n.windows {
		w := &n.windows[i]
		out[w.spec.key] = w.update(points, now)
	}
	return out
}
func (w *metricTrendWindow) update(points []TelemetryLivePoint, now time.Time) MetricTrendDelta {
	old := map[string]bool{}
	oldGaps := map[string]time.Time{}
	for _, p := range w.points {
		old[p.ID] = true
		if p.Gap {
			oldGaps[p.ID] = p.At
		}
	}
	replaced := map[int64]bool{}
	for _, p := range points {
		if p.Group == w.spec.group {
			replaced[p.At.Unix()/int64(w.period)] = true
		}
	}
	next := make([]MetricTrendPoint, 0, len(w.points)+len(points))
	for _, p := range w.points {
		if !p.Gap && p.At.After(now.Add(-LiveWindow)) && !(p.Source == "history" && replaced[p.At.Unix()/int64(w.period)]) {
			next = append(next, p)
		}
	}
	for _, p := range points {
		if p.Group != w.spec.group || !p.At.After(now.Add(-LiveWindow)) {
			continue
		}
		id := "l:" + strconv.FormatUint(p.Sequence, 10)
		if old[id] {
			continue
		}
		sample := MetricTrendPoint{
			ID: id, At: p.At, Source: "live", Values: map[string]*float64{}, regularInterval: p.regularInterval,
			Partial: w.spec.key == "disk_io" && p.Values["disk_io_partial"] == 1,
		}
		for i, key := range w.spec.keys {
			sample.Values[key] = nil
			if v, ok := p.Values[w.spec.rawKeys[i]]; ok {
				sample.Values[key] = ptr(v)
			}
		}
		next = append(next, sample)
	}
	sort.SliceStable(next, func(i, j int) bool { return next[i].At.Before(next[j].At) })
	// Mark interruptions explicitly so the renderer never connects across an outage.
	continuous := make([]MetricTrendPoint, 0, len(next))
	gap := 30 * time.Second
	if w.spec.group == "full" {
		gap = 180 * time.Second
	}
	for _, p := range next {
		if len(continuous) > 0 {
			previous := continuous[len(continuous)-1]
			allowance := max(gap, p.regularInterval)
			if previous.Source == "history" {
				allowance += time.Duration(w.period) * time.Second
			}
			if !previous.Gap && p.At.Sub(previous.At) > allowance {
				at := previous.At.Add(gap)
				values := map[string]*float64{}
				for _, key := range w.spec.keys {
					values[key] = nil
				}
				continuous = append(continuous, MetricTrendPoint{ID: "g:" + p.ID, At: at, Source: "live", Values: values, Gap: true})
			}
		}
		continuous = append(continuous, p)
	}
	if len(continuous) > MetricTrendLimit {
		continuous = continuous[len(continuous)-MetricTrendLimit:]
	}
	delta := w.delta(false)
	retained := map[string]bool{}
	for _, p := range continuous {
		retained[p.ID] = true
		if !old[p.ID] || (p.Gap && !oldGaps[p.ID].Equal(p.At)) {
			delta.Points = append(delta.Points, p)
		}
	}
	for _, p := range w.points {
		if !retained[p.ID] {
			delta.RemovedIDs = append(delta.RemovedIDs, p.ID)
		}
	}
	w.points = continuous
	return delta
}
