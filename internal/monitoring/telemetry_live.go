package monitoring

import (
	"encoding/json"
	"maps"
	"math"
	"math/big"
	"slices"
	"sync"
	"time"

	v1 "github.com/vioira/viorka/protocol/v1"
)

const telemetryLiveBudget = 32 << 20
const telemetryPointBudget = 1024 // conservative map/point overhead, in addition to encoded snapshot
const tcpProbeTargetBudget = 512  // result, pointer and bounded host:port
const overviewFastBudget = 512    // fixed fields, rates and bounded traffic quality strings
const statusSpeedPoints = 20

type TelemetryLivePoint struct {
	Group           string             `json:"group" enum:"fast,full"`
	Sequence        uint64             `json:"sequence"`
	SampleSequence  string             `json:"sample_sequence"`
	At              time.Time          `json:"at"`
	ReceivedAt      time.Time          `json:"received_at"`
	Values          map[string]float64 `json:"values"`
	regularInterval time.Duration
}

// LastProbeRecord describes the last round received, independent of the
// current policy and the TTL of the detailed per-target measurements.
type LastProbeRecord struct {
	SampledAt time.Time `json:"sampled_at"`
	Count     int       `json:"count"`
	Failed    int       `json:"failed"`
	Expired   bool      `json:"expired"`
}

type TelemetryLiveSnapshot struct {
	LastProbe      *LastProbeRecord `json:"last_probe,omitempty"`
	probeExpiresAt time.Time
	DailyTraffic   *v1.TelemetryDailyTraffic `json:"daily_traffic"`
	Settings       *v1.TelemetrySettings     `json:"settings,omitempty"`
	TCPProbes      *TCPProbeSummary          `json:"tcp_probes,omitempty"`
	TelemetrySnapshot
	Generation uint64               `json:"-"`
	Sequence   uint64               `json:"sequence"`
	Reset      bool                 `json:"reset"`
	Points     []TelemetryLivePoint `json:"points"`
}

// CacheExpiry is the first boundary at which a shared projection may change
// even without a new observation. Do not extend a probe's original lifetime.
func (s TelemetryLiveSnapshot) CacheExpiry(realtime bool) time.Time {
	until := s.probeExpiresAt
	include := func(at time.Time) {
		if !at.IsZero() && (until.IsZero() || at.Before(until)) {
			until = at
		}
	}
	if s.Fast != nil && !s.FastStale && s.Settings != nil {
		include(sampleExpiry(s.Fast.SampledAt, s.FastReceivedAt, fastTTL(*s.Settings, realtime)))
	}
	if !s.FullStale {
		include(s.FullExpiresAt)
	}
	if s.PublicIP != nil && !s.PublicIPStale {
		include(sampleExpiry(s.PublicIP.SampledAt, s.PublicIPReceivedAt, publicIPTTL))
	}
	if s.DailyTraffic != nil {
		include(s.DailyTraffic.DayEnd)
	}
	for _, p := range s.Points {
		include(p.At.Add(LiveWindow))
	}
	return until
}

type telemetryLiveEntry struct {
	run                  string
	groupSequence        [3]uint64
	snapshot             json.RawMessage // immutable, bounded by the validated source batch
	points               []TelemetryLivePoint
	generation, sequence uint64
	discardedThrough     uint64
	bytes                int
	settings             v1.TelemetrySettings
	tcpProbes            *v1.TelemetryTCPProbeBatch
	tcpProbesExpireAt    time.Time
	overviewFast         overviewFastSample
	activity             json.RawMessage // Private snapshot excluded from public and viewer metrics.
	activityAt           time.Time
}

// mu protects the ingress bindings and committed entries. Each node serializes
// preparation with activation, forgetting and admission.
// Entries are immutable after commit, so expensive encoding can run unlocked.
type telemetryLiveCache struct {
	mu         sync.RWMutex
	entries    map[string]telemetryLiveEntry
	bytes      int
	generation uint64
	lastSweep  time.Time
}

func newTelemetryLiveCache() *telemetryLiveCache {
	return &telemetryLiveCache{entries: map[string]telemetryLiveEntry{}}
}
func (c *telemetryLiveCache) prepare(batch v1.TelemetryBatch, now time.Time, settings v1.TelemetrySettings, floor [3]uint64, persistedHostAt int64) (telemetryLiveEntry, error) {
	c.mu.RLock()
	old := c.entries[batch.NodeID]
	c.mu.RUnlock()
	next := old
	var snapshot TelemetrySnapshot
	if old.run != batch.RunID {
		next = telemetryLiveEntry{run: batch.RunID, tcpProbes: old.tcpProbes, tcpProbesExpireAt: old.tcpProbesExpireAt}
	} else if err := json.Unmarshal(old.snapshot, &snapshot); err != nil {
		return telemetryLiveEntry{}, err
	}
	snapshot.RunID = batch.RunID
	snapshot.MetricsReceivedAt = now
	next.settings = settings
	cutoff := now.Add(-LiveWindow)
	// Copy the retained slice. Published maps are immutable and safe to share
	// internally; external readers receive independent map copies below.
	next.points = make([]TelemetryLivePoint, 0, min(MaxLiveSamples, len(old.points)+len(batch.Fast)+len(batch.Full)))
	if old.run == batch.RunID {
		for _, point := range old.points {
			if point.At.After(cutoff) {
				next.points = append(next.points, point)
			}
		}
	}
	for _, sample := range batch.Fast {
		if sample.Sequence < floor[0] || sample.Sequence <= next.groupSequence[0] {
			continue
		}
		if next.sequence == math.MaxUint64 {
			return telemetryLiveEntry{}, ErrTelemetryOverloaded
		}
		next.groupSequence[0] = sample.Sequence
		snapshot.Fast = telemetryFastView(sample)
		snapshot.FastReceivedAt = now
		next.overviewFast = makeOverviewFastSample(sample, settings, now)
		if sample.Sequence <= floor[0] {
			continue
		}
		next.sequence++
		if !sample.SampledAt.After(cutoff) {
			continue
		}
		// A batch can contain regular-cadence samples even after switching to
		// realtime. Use the measured interval only when it matches the applied
		// collection cadence (within one second of scheduler jitter).
		var regularInterval time.Duration
		if sample.ElapsedSeconds > 0 && math.Abs(sample.ElapsedSeconds-float64(settings.CollectionSeconds)) <= 1 {
			// Elapsed time uses the Agent's monotonic clock, while At uses wall time.
			regularInterval = time.Duration(sample.ElapsedSeconds*float64(time.Second)) + time.Millisecond
		}
		next.points = append(next.points, TelemetryLivePoint{
			Group: "fast", Sequence: next.sequence, SampleSequence: snapshot.Fast.Sequence,
			At: sample.SampledAt, ReceivedAt: now, Values: telemetryFastValues(sample), regularInterval: regularInterval,
		})
		if len(next.points) > MaxLiveSamples {
			next.points[0] = TelemetryLivePoint{}
			next.points = next.points[1:]
		}
	}
	for _, sample := range batch.Full {
		if sample.UserTrafficOnly {
			continue
		}
		// After restart the durable full watermark can belong to a meter page.
		// Restore the actual last host observation without adding a chart point.
		restoreHost := snapshot.Full == nil && persistedHostAt != 0 && sample.SampledAt.UnixMilli() == persistedHostAt
		if (sample.Sequence >= floor[1] || restoreHost) && sample.Sequence > next.groupSequence[1] {
			next.groupSequence[1] = sample.Sequence
			snapshot.Full = telemetryFullView(sample)
			snapshot.FullReceivedAt = now
			if err := next.replaceServiceActivity(sample, now); err != nil {
				return telemetryLiveEntry{}, err
			}
			// Probe rounds have their own observation time. The first full sample of
			// a new Agent run can arrive before the probe worker has a result.
			if probes := snapshot.Full.TcpProbes; probes != nil && (next.tcpProbes == nil || probes.SampledAt.After(next.tcpProbes.SampledAt)) {
				next.tcpProbes = probes
				observed := probes.SampledAt
				if now.Before(observed) {
					observed = now
				}
				next.tcpProbesExpireAt = observed.Add(fullTTL(settings))
			}
			if sample.Sequence <= floor[1] {
				continue
			}
			if next.sequence == math.MaxUint64 {
				return telemetryLiveEntry{}, ErrTelemetryOverloaded
			}
			next.sequence++
			if !sample.SampledAt.After(cutoff) {
				continue
			}
			next.points = append(next.points, TelemetryLivePoint{Group: "full", Sequence: next.sequence, SampleSequence: snapshot.Full.Sequence, At: sample.SampledAt, ReceivedAt: now, Values: telemetryFullValues(sample)})
			if len(next.points) > MaxLiveSamples {
				next.points[0] = TelemetryLivePoint{}
				next.points = next.points[1:]
			}
		}
	}
	for _, sample := range batch.PublicIp {
		if sample.Sequence >= floor[2] && sample.Sequence > next.groupSequence[2] {
			next.groupSequence[2] = sample.Sequence
			snapshot.PublicIP = telemetryPublicIPView(sample)
			snapshot.PublicIPReceivedAt = now
		}
	}
	raw, err := json.Marshal(snapshot)
	if err != nil {
		return telemetryLiveEntry{}, err
	}
	next.snapshot = raw
	next.bytes = len(raw) + len(next.activity) + len(next.points)*telemetryPointBudget
	if snapshot.Fast != nil {
		next.bytes += overviewFastBudget + len(next.overviewFast.trafficSettings.Interfaces)
	}
	if next.tcpProbes != nil {
		next.bytes += 128 + len(next.tcpProbes.Targets)*tcpProbeTargetBudget
	}
	return next, nil
}

func (e *telemetryLiveEntry) expirePoints(cutoff time.Time) {
	count := 0
	for _, point := range e.points {
		if !point.At.After(cutoff) {
			count++
		}
	}
	if count == 0 {
		return
	}
	points := make([]TelemetryLivePoint, 0, len(e.points)-count)
	for _, point := range e.points {
		if point.At.After(cutoff) {
			points = append(points, point)
		}
	}
	e.points = points
	e.bytes -= count * telemetryPointBudget
}

func (e *telemetryLiveEntry) discardPoints(count int) {
	if count > 0 {
		e.discardedThrough = max(e.discardedThrough, e.points[count-1].Sequence)
		e.points = append([]TelemetryLivePoint(nil), e.points[count:]...)
		e.bytes -= count * telemetryPointBudget
	}
}

func (c *telemetryLiveCache) sweep(now time.Time) {
	if now.Sub(c.lastSweep) < 30*time.Second {
		return
	}
	c.lastSweep = now
	cutoff := now.Add(-LiveWindow)
	for node, entry := range c.entries {
		before := entry.bytes
		entry.expirePoints(cutoff)
		if entry.bytes != before {
			c.bytes -= before - entry.bytes
			c.entries[node] = entry
		}
	}
}

func (c *telemetryLiveCache) trimPoints(except string, bytesNeeded, keepLatest int) {
	if bytesNeeded <= 0 {
		return
	}
	available := 0
	for node, entry := range c.entries {
		if node != except {
			available += max(0, len(entry.points)-keepLatest)
		}
	}
	needed := min(available, (bytesNeeded+telemetryPointBudget-1)/telemetryPointBudget)
	for node, entry := range c.entries {
		if needed == 0 {
			return
		}
		if node == except || len(entry.points) <= keepLatest {
			continue
		}
		// Reclaim proportionally to the amount each window can spare.
		disposable := len(entry.points) - keepLatest
		count := (needed*disposable + available - 1) / available
		entry.discardPoints(count)
		c.bytes -= count * telemetryPointBudget
		needed -= count
		available -= disposable
		c.entries[node] = entry
	}
}

// commit publishes only accepted telemetry. Real-time chart points may be shed
// to keep recent snapshots within budget without rejecting recorded history.
func (c *telemetryLiveCache) commit(node string, next telemetryLiveEntry, now time.Time) {
	c.sweep(now)
	old, exists := c.entries[node]
	if !exists && len(c.entries) >= MaxNodes {
		return
	}
	if next.run != old.run {
		if c.generation == math.MaxInt64 {
			return
		}
	} else if old.discardedThrough > next.discardedThrough {
		// Another node may have trimmed the published entry while this candidate
		// awaited recorder acceptance. Do not restore those discarded points.
		count := 0
		for _, point := range next.points {
			if point.Sequence > old.discardedThrough {
				break
			}
			count++
		}
		next.discardPoints(count)
		next.discardedThrough = old.discardedThrough
	}
	if now.Before(c.lastSweep) {
		next.expirePoints(c.lastSweep.Add(-LiveWindow))
	}
	remaining := telemetryLiveBudget - c.bytes + old.bytes
	if next.bytes > remaining {
		// Reclaim a little headroom so full windows need not be trimmed on
		// every sample. Leave a short tail for recent charts when possible.
		const headroom = 512 << 10
		c.trimPoints(node, next.bytes-remaining+headroom, statusSpeedPoints)
		remaining = telemetryLiveBudget - c.bytes + old.bytes
		snapshotBytes := next.bytes - len(next.points)*telemetryPointBudget
		if snapshotBytes > remaining {
			c.trimPoints(node, snapshotBytes-remaining, 0)
			remaining = telemetryLiveBudget - c.bytes + old.bytes
			if snapshotBytes > remaining {
				return
			}
		}
		next.discardPoints(max(0, len(next.points)-(remaining-snapshotBytes)/telemetryPointBudget))
	}
	if next.run != old.run {
		c.generation++
		next.generation = c.generation
	}
	c.bytes += next.bytes - old.bytes
	c.entries[node] = next
}
func (c *telemetryLiveCache) forget(node string) {
	c.bytes -= c.entries[node].bytes
	delete(c.entries, node)
}
func (entry telemetryLiveEntry) project(now time.Time, cursor Cursor, realtime, summary, speedsOnly bool) (TelemetryLiveSnapshot, error) {
	out := TelemetryLiveSnapshot{Reset: true, Points: []TelemetryLivePoint{}}
	if len(entry.snapshot) == 0 {
		out.TelemetrySnapshot = out.TelemetrySnapshot.freshness(now, v1.DefaultTelemetrySettings(), realtime)
		return out, nil
	}
	if err := json.Unmarshal(entry.snapshot, &out.TelemetrySnapshot); err != nil {
		return out, err
	}
	out.TelemetrySnapshot = out.TelemetrySnapshot.freshness(now, entry.settings, realtime)
	applied := entry.settings
	out.Settings = &applied
	// A settings acknowledgement can arrive before the next fast sample.
	// Never label cached counters with a different cycle or interface set.
	if out.Fast != nil && out.Fast.Traffic != nil && !sameTrafficBasis(entry.overviewFast.trafficSettings, applied.TrafficSettings()) {
		out.Fast.Traffic = nil
	}
	out.Generation = entry.generation
	out.Sequence = entry.sequence
	out.Reset = summary || cursor.Generation != entry.generation || cursor.Sequence == 0 || cursor.Sequence > entry.sequence || cursor.Sequence < entry.discardedThrough || (len(entry.points) > 0 && cursor.Sequence < entry.points[0].Sequence-1)
	if p := entry.tcpProbes; p != nil && !summary && !speedsOnly {
		out.LastProbe = &LastProbeRecord{SampledAt: p.SampledAt, Count: len(p.Targets), Expired: !now.Before(entry.tcpProbesExpireAt)}
		for _, observation := range p.Targets {
			if observation.Ping == -1 {
				out.LastProbe.Failed++
			}
		}
	}
	if entry.tcpProbes != nil && now.Before(entry.tcpProbesExpireAt) {
		out.probeExpiresAt = entry.tcpProbesExpireAt
		if summary {
			out.TCPProbes = summarizeTCPProbes(entry.tcpProbes, entry.tcpProbesExpireAt, applied.TcpProbe)
		}
	}
	// A later full group may repeat an old round or omit probes entirely.
	// Keep the full group's provenance separate from the retained list sample.
	if out.Full != nil && out.Full.TcpProbes != nil && (out.probeExpiresAt.IsZero() || !out.Full.TcpProbes.SampledAt.Equal(entry.tcpProbes.SampledAt)) {
		out.Full.TcpProbes = nil
	}
	if summary {
		if out.Fast != nil {
			out.Fast.Interfaces = []*TelemetryInterfaceView{}
		}
		if out.Full != nil {
			out.Full.DiskIo = nil
			if out.TCPProbes == nil {
				out.Full.TcpProbes = nil
			}
		}
	}
	if speedsOnly {
		cutoff := now.Add(-LiveWindow)
		for i := len(entry.points) - 1; i >= 0 && len(out.Points) < statusSpeedPoints; i-- {
			point := entry.points[i]
			if point.Group == "fast" && point.At.After(cutoff) {
				point.Values = maps.Clone(point.Values)
				out.Points = append(out.Points, point)
			}
		}
		slices.Reverse(out.Points)
	} else if !summary {
		for _, point := range entry.points {
			if point.At.After(now.Add(-LiveWindow)) && (out.Reset || point.Sequence > cursor.Sequence) {
				point.Values = maps.Clone(point.Values)
				out.Points = append(out.Points, point)
			}
		}
	}
	return out, nil
}
func telemetryFastValues(f *v1.TelemetryFast) map[string]float64 {
	values := map[string]float64{}
	if f.CPUPercent != nil {
		values["cpu_percent"] = *f.CPUPercent
	}
	if f.RamTotal != nil && *f.RamTotal > 0 && f.RamUsed != nil {
		values["memory_percent"] = float64(*f.RamUsed) / float64(*f.RamTotal) * 100
	}
	if f.SwapTotal != nil && *f.SwapTotal > 0 && f.SwapUsed != nil {
		values["swap_percent"] = float64(*f.SwapUsed) / float64(*f.SwapTotal) * 100
	}
	if f.UptimeSeconds != nil {
		values["uptime_seconds"] = *f.UptimeSeconds
	}
	if f.TcpInuse != nil {
		values["tcp_inuse"] = float64(*f.TcpInuse)
	}
	if f.UdpInuse != nil {
		values["udp_inuse"] = float64(*f.UdpInuse)
	}
	rx, tx := 0.0, 0.0
	valid := len(f.Interfaces) > 0
	for _, nic := range f.Interfaces {
		if nic.RXBytesPerSecond == nil || nic.TXBytesPerSecond == nil {
			valid = false
			break
		}
		rx += *nic.RXBytesPerSecond
		tx += *nic.TXBytesPerSecond
	}
	if valid {
		values["rx_bytes_per_second"] = rx
		values["tx_bytes_per_second"] = tx
	}
	return values
}

// Durable history watermarks also fence the ephemeral live cache after restart.
func (r *TelemetryRecorder) watermarks(node, run string) ([3]uint64, int64) {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out [3]uint64
	var hostAt int64
	if n := r.nodes[node]; n != nil {
		if n.data.System != nil {
			hostAt = n.data.System.SampledAt
		}
		for _, c := range n.data.Checkpoints {
			if c.RunID != run {
				continue
			}
			switch c.Group {
			case "fast":
				out[0] = c.Sequence
			case "full":
				out[1] = c.Sequence
			case "public_ip":
				out[2] = c.Sequence
			}
		}
	}
	return out, hostAt
}

// Control status reports acknowledgment separately from viewer demand and data
// freshness. A viewer reference is never evidence that realtime is applied.
type TelemetryControlStatus struct {
	ClockSkewSeconds      int64                    `json:"clock_skew_seconds,omitempty" doc:"Estimated node clock offset from the panel in seconds. Positive means ahead. Only reported for significant deviations."`
	ProbeStatus           *v1.TelemetryProbeStatus `json:"probe_status,omitempty"`
	ReportingPaused       bool                     `json:"reporting_paused,omitempty"`
	PendingRevision       uint64                   `json:"pending_revision,omitempty"`
	Mode                  string                   `json:"mode" enum:"http,pending,realtime,degraded"`
	References            int                      `json:"references"`
	LeaseRemainingSeconds uint64                   `json:"lease_remaining_seconds"`
}

// Full observations keep their own cadence and timestamps; never repeat them
// at each fast tick or turn missing values into zero.
func telemetryFullValues(f *v1.TelemetryFull) map[string]float64 {
	values := map[string]float64{}
	for key, value := range map[string]*float64{"load_1": f.Load1, "load_5": f.Load5, "load_15": f.Load15} {
		if value != nil {
			values[key] = *value
		}
	}
	if f.Processes != nil {
		values["processes"] = float64(*f.Processes)
	}
	if f.DiskUsed != nil && f.DiskAvailable != nil {
		used := new(big.Int).SetUint64(*f.DiskUsed)
		denominator := new(big.Int).Add(used, new(big.Int).SetUint64(*f.DiskAvailable))
		if denominator.Sign() > 0 {
			numerator := new(big.Int).Mul(used, big.NewInt(100))
			quotient, remainder := new(big.Int).QuoRem(numerator, denominator, new(big.Int))
			if remainder.Sign() > 0 {
				quotient.Add(quotient, big.NewInt(1))
			}
			values["disk_percent"] = float64(quotient.Uint64())
		}
	}
	if d := f.DiskIo; d != nil {
		for key, value := range map[string]*float64{
			"disk_read": d.ReadBytesPerSecond, "disk_write": d.WriteBytesPerSecond,
			"disk_read_iops": d.ReadIops, "disk_write_iops": d.WriteIops,
			"disk_await_ms": d.AwaitMs, "disk_util_percent": d.UtilPercent,
		} {
			if value != nil {
				values[key] = *value
			}
		}
		if len(d.Quality) > 0 {
			values["disk_io_partial"] = 1
		}
	}

	return values
}
