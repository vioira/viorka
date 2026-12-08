package monitoring

import (
	"encoding/json"
	"maps"
	"math"
	"math/big"
	"sync"
	"time"

	v1 "github.com/vioira/viorka/protocol/v1"
)

const telemetryLiveBudget = 32 << 20
const telemetryPointBudget = 1024 // conservative map/point overhead, in addition to encoded snapshot
const tcpProbeTargetBudget = 512  // result, pointer and bounded host:port
const overviewFastBudget = 512    // fixed fields, rates and bounded traffic quality strings

type TelemetryLivePoint struct {
	Group           string             `json:"group" enum:"fast,full"`
	Sequence        uint64             `json:"sequence"`
	SampleSequence  string             `json:"sample_sequence"`
	At              time.Time          `json:"at"`
	ReceivedAt      time.Time          `json:"received_at"`
	Values          map[string]float64 `json:"values"`
	regularInterval time.Duration
}
type TelemetryLiveSnapshot struct {
	DailyTraffic *v1.TelemetryDailyTraffic `json:"daily_traffic"`
	Settings     *v1.TelemetrySettings     `json:"settings,omitempty"`
	TCPProbes    *TCPProbeSummary          `json:"tcp_probes,omitempty"`
	TelemetrySnapshot
	Generation uint64               `json:"-"`
	Sequence   uint64               `json:"sequence"`
	Reset      bool                 `json:"reset"`
	Points     []TelemetryLivePoint `json:"points"`
}
type telemetryLiveEntry struct {
	reservedBytes        int
	reservedNode         bool
	run                  string
	groupSequence        [3]uint64
	snapshot             json.RawMessage // immutable, bounded by the validated source batch
	points               []TelemetryLivePoint
	generation, sequence uint64
	bytes                int
	settings             v1.TelemetrySettings
	tcpProbes            *v1.TelemetryTCPProbeBatch
	tcpProbesExpireAt    time.Time
	overviewFast         overviewFastSample
	activity             json.RawMessage // Private snapshot excluded from public and viewer metrics.
	activityAt           time.Time
}

// mu protects the ingress bindings, committed entries and budget reservations.
// Each node serializes preparation with activation, forgetting and admission.
// Entries are immutable after commit, so expensive encoding can run unlocked.
type telemetryLiveCache struct {
	mu            sync.Mutex
	reservedNodes int
	entries       map[string]telemetryLiveEntry
	bytes         int
	generation    uint64
}

func newTelemetryLiveCache() *telemetryLiveCache {
	return &telemetryLiveCache{entries: map[string]telemetryLiveEntry{}}
}
func (c *telemetryLiveCache) prepare(batch v1.TelemetryBatch, now time.Time, settings v1.TelemetrySettings, floor [3]uint64, persistedHostAt int64) (telemetryLiveEntry, error) {
	c.mu.Lock()
	old, exists := c.entries[batch.NodeID]
	c.mu.Unlock()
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
	// Copy the retained slice. Published maps are immutable and safe to share
	// internally; external readers receive independent map copies below.
	next.points = make([]TelemetryLivePoint, 0, min(MaxLiveSamples, len(old.points)+len(batch.Fast)+len(batch.Full)))
	if old.run == batch.RunID {
		for _, point := range old.points {
			if point.At.After(now.Add(-LiveWindow)) {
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
	c.mu.Lock()
	defer c.mu.Unlock()
	if !exists && len(c.entries)+c.reservedNodes >= MaxNodes || c.bytes-old.bytes+next.bytes > telemetryLiveBudget {
		return telemetryLiveEntry{}, ErrTelemetryOverloaded
	}
	if next.run != old.run {
		if c.generation == math.MaxInt64 {
			return telemetryLiveEntry{}, ErrTelemetryOverloaded
		}
		c.generation++
		next.generation = c.generation
	}
	next.reservedBytes = max(0, next.bytes-old.bytes)
	next.reservedNode = !exists
	c.bytes += next.reservedBytes
	if next.reservedNode {
		c.reservedNodes++
	}
	return next, nil
}
func (c *telemetryLiveCache) release(next telemetryLiveEntry) {
	c.bytes -= next.reservedBytes
	if next.reservedNode {
		c.reservedNodes--
	}
}
func (c *telemetryLiveCache) commit(node string, next telemetryLiveEntry) {
	c.release(next)
	next.reservedNode = false
	next.reservedBytes = 0
	c.bytes += next.bytes - c.entries[node].bytes
	c.entries[node] = next

}
func (c *telemetryLiveCache) forget(node string) {
	c.bytes -= c.entries[node].bytes
	delete(c.entries, node)
}
func (c *telemetryLiveCache) get(node string, now time.Time, cursor Cursor, realtime, summary bool) (TelemetryLiveSnapshot, error) {
	out := TelemetryLiveSnapshot{Reset: true, Points: []TelemetryLivePoint{}}
	entry, ok := c.entries[node]
	if !ok {
		out.TelemetrySnapshot = out.TelemetrySnapshot.freshness(now, v1.DefaultTelemetrySettings(), realtime)
		return out, nil
	}
	if err := json.Unmarshal(entry.snapshot, &out.TelemetrySnapshot); err != nil {
		return out, err
	}
	out.TelemetrySnapshot = out.TelemetrySnapshot.freshness(now, entry.settings, realtime)
	applied := entry.settings
	out.Settings = &applied
	out.Generation = entry.generation
	out.Sequence = entry.sequence
	out.Reset = summary || cursor.Generation != entry.generation || cursor.Sequence == 0 || cursor.Sequence > entry.sequence || (len(entry.points) > 0 && cursor.Sequence < entry.points[0].Sequence-1)
	if summary {
		if entry.tcpProbes != nil && now.Before(entry.tcpProbesExpireAt) {
			out.TCPProbes = summarizeTCPProbes(entry.tcpProbes, entry.tcpProbesExpireAt, applied.TcpProbe)
		}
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
	if !summary {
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
	Mode                  string `json:"mode" enum:"http,pending,realtime,degraded"`
	References            int    `json:"references"`
	LeaseRemainingSeconds uint64 `json:"lease_remaining_seconds"`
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
