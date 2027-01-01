package monitoring

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	v1 "github.com/vioira/viorka/protocol/v1"
)

func TestLiveTrafficWaitsForSampleUnderAppliedSchedule(t *testing.T) {
	batch, now := ingressFixture(t)
	ingress := NewTelemetryIngress(nil)
	settings := v1.DefaultTelemetrySettings()
	fast := batch.Fast[0]
	fast.Errors = []string{"uptime_unavailable", "sockets_unavailable"}
	rx, tx := uint64(100), uint64(200)
	observe := func() {
		t.Helper()
		start, end := settings.TrafficSettings().Period(now)
		fast.Traffic = &v1.TelemetryTraffic{MonthStart: start, PeriodEnd: end, RXBytes: &rx, TXBytes: &tx, FilterRevision: fast.FilterRevision, Quality: []string{}}
		next, err := ingress.live.prepare(batch, now, settings, [3]uint64{}, 0)
		if err != nil {
			t.Fatal(err)
		}
		ingress.live.commit(batch.NodeID, next, now)
	}
	apply := func(flow v1.TelemetryTrafficSettings, wantTraffic bool) {
		t.Helper()
		settings.Revision++
		settings.Traffic = &flow
		if err := ingress.Activate(batch.NodeID, strings.Repeat("a", 64), "gen", now.Add(time.Hour), settings, now); err != nil {
			t.Fatal(err)
		}
		view, err := ingress.Live(batch.NodeID, now, Cursor{}, false, false)
		if err != nil || view.Fast == nil || view.Fast.CPUPercent == nil || (view.Fast.Traffic != nil) != wantTraffic {
			t.Fatalf("traffic visible = %v expected, got %+v, %v", wantTraffic, view.Fast, err)
		}
	}
	observe()
	flow := v1.DefaultTrafficSettings()
	flow.QuotaBytes, flow.BillingMode = "1024", "inbound"
	apply(flow, true)
	flow.Timezone, flow.ResetDay = "Asia/Shanghai", 30
	apply(flow, false)
	fast.Sequence++
	fast.SampledAt = now.Add(time.Second)
	now = fast.SampledAt
	observe()
	view, err := ingress.Live(batch.NodeID, now, Cursor{}, false, true)
	start, end := flow.Period(now)
	if err != nil || view.Fast == nil || view.Fast.Traffic == nil || !view.Fast.Traffic.MonthStart.Equal(start) || !view.Fast.Traffic.PeriodEnd.Equal(end) {
		t.Fatalf("missing new billing period: %+v, %v", view.Fast, err)
	}
}

func TestTelemetryLiveBoundsCursorsAndOwnership(t *testing.T) {
	batch, start := ingressFixture(t)
	settings := v1.DefaultTelemetrySettings()
	cache := newTelemetryLiveCache()
	for i := 0; i < 605; i++ {
		batch.Fast[0].Sequence = uint64(i + 1)
		batch.Fast[0].SampledAt = start.Add(time.Duration(i) * time.Second)
		next, err := cache.prepare(batch, batch.Fast[0].SampledAt, settings, [3]uint64{}, 0)
		if err != nil {
			t.Fatal(err)
		}
		cache.commit(batch.NodeID, next, batch.Fast[0].SampledAt)
	}
	now := start.Add(604 * time.Second)
	live, err := cache.entries[batch.NodeID].project(now, Cursor{}, false, false, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(live.Points) != 600 || live.Sequence != 606 || !live.Reset || live.Fast.Sequence != "605" {
		t.Fatalf("live bounds seq=%d points=%d", live.Sequence, len(live.Points))
	}
	generation := live.Generation
	summary, err := cache.entries[batch.NodeID].project(now, Cursor{}, false, true, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(summary.Points) != 0 || len(summary.Fast.Interfaces) != 0 || summary.Full.DiskIo != nil {
		t.Fatal("summary retained device arrays")
	}
	if live.Points[0].Sequence != 7 {
		t.Fatal("old points retained")
	}
	live.Points[0].Values["cpu_percent"] = 99
	live.Fast.Interfaces[0].Name = "mutated"
	again, err := cache.entries[batch.NodeID].project(now, Cursor{Generation: generation, Sequence: 605}, false, false, false)
	if err != nil {
		t.Fatal(err)
	}
	if again.Reset || len(again.Points) != 1 || again.Points[0].Sequence != 606 || again.Fast.Interfaces[0].Name == "mutated" {
		t.Fatal("delta cursor or snapshot alias")
	}
	replay, err := cache.entries[batch.NodeID].project(now, Cursor{Generation: generation, Sequence: 1}, false, false, false)
	if err != nil {
		t.Fatal(err)
	}
	if !replay.Reset || replay.Points[0].Values["cpu_percent"] == 99 {
		t.Fatal("evicted cursor or map alias")
	}
	// Duplicate transport receipts update only overall receipt time, never add
	// points or make a cached slow group a newly sampled observation.
	next, err := cache.prepare(batch, now.Add(time.Second), settings, [3]uint64{}, 0)
	if err != nil {
		t.Fatal(err)
	}
	cache.commit(batch.NodeID, next, now.Add(time.Second))
	duplicate, err := cache.entries[batch.NodeID].project(now.Add(time.Second), Cursor{Generation: generation, Sequence: 606}, false, false, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(duplicate.Points) != 0 || !duplicate.FastReceivedAt.Equal(now) || !duplicate.FullReceivedAt.Equal(start) || !duplicate.MetricsReceivedAt.Equal(now.Add(time.Second)) {
		t.Fatal("duplicate changed group provenance")
	}
	batch.RunID = "22222222-2222-4222-8222-222222222222"
	batch.Fast[0].Sequence = 1
	batch.Full[0].SampledAt = now
	next, err = cache.prepare(batch, now.Add(2*time.Second), settings, [3]uint64{}, 0)
	if err != nil {
		t.Fatal(err)
	}
	cache.commit(batch.NodeID, next, now.Add(2*time.Second))
	replaced, err := cache.entries[batch.NodeID].project(now.Add(2*time.Second), Cursor{Generation: generation, Sequence: 606}, false, false, false)
	if err != nil {
		t.Fatal(err)
	}
	if !replaced.Reset || replaced.Generation == generation || len(replaced.Points) != 2 {
		t.Fatal("new run did not reset live window")
	}
	cache.forget(batch.NodeID)
	if cache.bytes != 0 || len(cache.entries) != 0 {
		t.Fatal("cache budget leaked on delete")
	}
}

func TestTelemetryLiveBudgetAcrossFullWindowsAndDisconnectedNodes(t *testing.T) {
	batch, start := ingressFixture(t)
	batch.Full = nil
	settings := v1.DefaultTelemetrySettings()
	cache := newTelemetryLiveCache()
	const nodeCount = 64
	nodes := make([]string, nodeCount)
	for i := range nodes {
		nodes[i] = fmt.Sprintf("node-%d", i)
	}
	accept := func(node string, at time.Time, sequence uint64) {
		t.Helper()
		batch.NodeID = node
		batch.Fast[0].Sequence, batch.Fast[0].SampledAt = sequence, at
		next, err := cache.prepare(batch, at, settings, [3]uint64{}, 0)
		if err != nil {
			t.Fatal(err)
		}
		cache.commit(node, next, at)
		if cache.bytes > telemetryLiveBudget {
			t.Fatalf("live cache exceeded budget: %d", cache.bytes)
		}
	}
	// Drive a complete ten-minute window with one-second cadence, exceeding
	// the number of simultaneous full windows that fit in the live cache.
	steps := int(LiveWindow/time.Second) + 1
	for i := range steps {
		at := start.Add(time.Duration(i) * time.Second)
		for _, node := range nodes {
			accept(node, at, uint64(i+1))
		}
	}
	end := start.Add(LiveWindow)
	discarded := 0
	for _, node := range nodes {
		entry := cache.entries[node]
		if entry.discardedThrough != 0 {
			discarded++
		}
		live, err := cache.entries[node].project(end, Cursor{Generation: entry.generation, Sequence: 1}, true, false, false)
		if err != nil || (entry.discardedThrough > 1 && !live.Reset) || live.Fast == nil || live.Fast.Sequence != fmt.Sprint(steps) || len(live.Points) < statusSpeedPoints {
			t.Fatalf("%s lost latest snapshot or invalidated its cursor incorrectly: points=%d err=%v", node, len(live.Points), err)
		}
	}
	if discarded == 0 {
		t.Fatal("test did not put the cache under pressure")
	}
	// A later cohort need not wait for disconnected nodes to upload again.
	accept("new-node", end.Add(LiveWindow+time.Minute), 1)
	for _, node := range nodes {
		entry := cache.entries[node]
		if len(entry.points) != 0 || len(entry.snapshot) == 0 {
			t.Fatalf("%s did not reclaim expired points and retain its observation", node)
		}
	}
}

func TestTelemetryLiveCandidateCannotRestoreDiscardedPoints(t *testing.T) {
	batch, start := ingressFixture(t)
	batch.Full = nil
	settings := v1.DefaultTelemetrySettings()
	cache := newTelemetryLiveCache()
	for i := range 5 {
		at := start.Add(time.Duration(i) * time.Second)
		batch.Fast[0].Sequence, batch.Fast[0].SampledAt = uint64(i+1), at
		next, err := cache.prepare(batch, at, settings, [3]uint64{}, 0)
		if err != nil {
			t.Fatal(err)
		}
		if i == 4 {
			// Model another node reclaiming this window between preparation
			// and the acceptance of its next frame.
			cache.trimPoints("another-node", 3*telemetryPointBudget, 0)
		}
		cache.commit(batch.NodeID, next, at)
	}
	entry := cache.entries[batch.NodeID]
	view, err := cache.entries[batch.NodeID].project(start.Add(4*time.Second), Cursor{Generation: entry.generation, Sequence: 2}, false, false, false)
	if err != nil || !view.Reset || view.Sequence != 5 || len(view.Points) != 2 || view.Points[0].Sequence != 4 || cache.bytes != entry.bytes {
		t.Fatalf("discarded points reappeared or accounting drifted: %+v %v", view.Points, err)
	}
}

func TestTelemetryLiveStatusRetainsLatestFastPoints(t *testing.T) {
	batch, start := ingressFixture(t)
	settings := v1.DefaultTelemetrySettings()
	ingress := NewTelemetryIngress(nil)
	interfaces := batch.Fast[0].Interfaces
	for i := range 26 {
		at := start.Add(time.Duration(i) * time.Second)
		batch.Fast[0].Sequence, batch.Fast[0].SampledAt = uint64(i+1), at
		batch.Full[0].Sequence, batch.Full[0].SampledAt = uint64(i+1), at
		batch.Fast[0].Interfaces = interfaces
		if i == 15 {
			batch.Fast[0].Interfaces = nil
		}
		next, err := ingress.live.prepare(batch, at, settings, [3]uint64{}, 0)
		if err != nil {
			t.Fatal(err)
		}
		ingress.live.commit(batch.NodeID, next, at)
	}
	at := start.Add(25 * time.Second)
	full, err := ingress.LiveWithDaily(batch.NodeID, at, Cursor{}, true, false, nil)
	if err != nil {
		t.Fatal(err)
	}
	status, err := ingress.LiveStatusWithDaily(batch.NodeID, at, true, nil)
	if err != nil {
		t.Fatal(err)
	}
	fast := []TelemetryLivePoint{}
	for _, point := range full.Points {
		if point.Group == "fast" {
			fast = append(fast, point)
		}
	}
	if !reflect.DeepEqual(status.TelemetrySnapshot, full.TelemetrySnapshot) || !reflect.DeepEqual(status.Points, fast[len(fast)-statusSpeedPoints:]) {
		t.Fatalf("public projection changed snapshot or speed point semantics: points=%d", len(status.Points))
	}
	if _, ok := status.Points[9].Values["rx_bytes_per_second"]; ok {
		t.Fatal("fast point lost its missing-speed semantics")
	}
	status.Points[0].Values["rx_bytes_per_second"] = -1
	again, err := ingress.LiveStatusWithDaily(batch.NodeID, at, true, nil)
	if err != nil || again.Points[0].Values["rx_bytes_per_second"] == -1 {
		t.Fatalf("public speed projection aliased cache: %v", err)
	}
	stale, err := ingress.LiveStatusWithDaily(batch.NodeID, at.Add(LiveWindow), true, nil)
	if err != nil || len(stale.Points) != 0 || stale.Fast == nil || !stale.FastStale {
		t.Fatalf("expired chart points or lost latest observation: %v", err)
	}
}

func TestListTCPProbeSnapshotHasIndependentFreshness(t *testing.T) {
	batch, now := ingressFixture(t)
	cache := newTelemetryLiveCache()
	settings := v1.DefaultTelemetrySettings()
	settings.TcpProbe = &v1.TelemetryTCPProbeSettings{Targets: []string{"example.com:443"}, Names: []string{"线路 A"}}
	sampled := now.Add(-10 * time.Second)
	probe := &v1.TelemetryTCPProbeBatch{SampledAt: sampled, Targets: []*v1.TelemetryTCPProbe{{Target: "example.com:443", Ping: 42}}}
	batch.Full[0].TcpProbes = probe
	receive := func(at time.Time) {
		t.Helper()
		entry, err := cache.prepare(batch, at, settings, [3]uint64{}, 0)
		if err != nil {
			t.Fatal(err)
		}
		cache.commit(batch.NodeID, entry, at)
	}
	read := func(at time.Time) TelemetryLiveSnapshot {
		t.Helper()
		live, err := cache.entries[batch.NodeID].project(at, Cursor{}, false, true, false)
		if err != nil {
			t.Fatal(err)
		}
		return live
	}
	receive(now)
	first := read(now)
	if first.TCPProbes == nil || !first.TCPProbes.ExpiresAt.Equal(sampled.Add(3*time.Minute)) || first.TCPProbes.Targets[0].Name != "线路 A" {
		t.Fatal("unexpected initial probes", first.TCPProbes)
	}
	first.TCPProbes.Targets[0].Ping = 99
	full := batch.Full[0]
	batch.RunID = "22222222-2222-4222-8222-222222222222"
	batch.Full = nil
	restartedAt := now.Add(10 * time.Second)
	receive(restartedAt)
	restarted := read(restartedAt)
	if restarted.Full != nil || restarted.TCPProbes == nil || restarted.TCPProbes.Targets[0].Ping != 42 || !restarted.TCPProbes.SampledAt.Equal(sampled) {
		t.Fatal("new run lost recent probes or restored unrelated slow metrics", restarted)
	}
	// A later full sample can carry the same round again. Its expiry must stay
	// anchored to the original probe even though the full sample is fresh.
	full.SampledAt = now.Add(time.Minute)
	batch.Full = []*v1.TelemetryFull{full}
	batch.Fast = nil
	receive(full.SampledAt)
	expired := read(first.TCPProbes.ExpiresAt)
	if expired.FullStale || expired.TCPProbes != nil {
		t.Fatal("full observation extended the probe expiry", expired)
	}
	// Detail and list projections share the probe deadline independently of
	// full freshness. At the exact boundary no old detail survives.
	for _, summary := range []bool{true, false} {
		entry := cache.entries[batch.NodeID]
		until := first.TCPProbes.ExpiresAt
		before, err := entry.project(until.Add(-time.Millisecond), Cursor{}, false, summary, false)
		if err != nil || before.Full.TcpProbes == nil || !before.CacheExpiry(false).Equal(until) {
			t.Fatal("missing original expiry", before, err)
		}
		after, err := entry.project(until, Cursor{}, false, summary, false)
		if err != nil || after.FullStale || after.Full.TcpProbes != nil {
			t.Fatal("cached detail outlived probe", after, err)
		}
	}
	settings.TcpProbe = &v1.TelemetryTCPProbeSettings{Targets: []string{"example.com:8443"}}
	full.Sequence++
	full.TcpProbes = nil
	receive(full.SampledAt)
	if removed := read(full.SampledAt); removed.TCPProbes != nil {
		t.Fatal("retired target was projected", removed.TCPProbes)
	}
}
func TestTelemetryIngressLiveAdmissionAndNotification(t *testing.T) {
	batch, now := ingressFixture(t)
	ctx := context.Background()
	recorder, err := NewTelemetryRecorder(ctx, &telemetryMemoryRepo{}, now)
	if err != nil {
		t.Fatal(err)
	}
	ingress := NewTelemetryIngress(recorder)
	session := strings.Repeat("a", 64)
	if err = ingress.Activate(batch.NodeID, session, "generation", now.Add(time.Hour), v1.DefaultTelemetrySettings(), now); err != nil {
		t.Fatal(err)
	}
	notifications := 0
	ingress.SetNotifier(func(node string) {
		// Reentrant read proves callbacks run outside the admission lock and after
		// both stores committed, rather than notifying about a partial update.
		live, err := ingress.Live(node, now, Cursor{}, false, false)
		if err != nil || live.Fast == nil || recorder.nodes[node] == nil {
			t.Error("notification before atomic commit", err)
		}
		notifications++
	})
	raw, err := json.Marshal(batch)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = ingress.ReceiveWebSocket(ctx, batch.NodeID, session, "generation", batch.BatchID, raw, false, now); err != nil {
		t.Fatal(err)
	}
	if _, err = ingress.ReceiveWebSocket(ctx, batch.NodeID, session, "generation", batch.BatchID, raw, true, now.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	live, err := ingress.Live(batch.NodeID, now.Add(time.Second), Cursor{}, false, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(live.Points) != 2 || notifications != 2 || live.Fast.Interfaces[0].RXBytes != "9007199254740993" {
		t.Fatal("dual transport duplicated point or rounded counter")
	}
	ingress.Forget(batch.NodeID)
	missing, err := ingress.Live(batch.NodeID, now, Cursor{}, false, false)
	if err != nil || missing.Fast != nil || !missing.FastStale {
		t.Fatal("forgotten snapshot remains", err)
	}
}

func TestTelemetryIngressKeepsHistoryWhenLiveSnapshotCannotFit(t *testing.T) {
	batch, now := ingressFixture(t)
	repo := &telemetryMemoryRepo{}
	recorder, err := NewTelemetryRecorder(t.Context(), repo, now)
	if err != nil {
		t.Fatal(err)
	}
	ingress := NewTelemetryIngress(recorder)
	const session = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	if err := ingress.Activate(batch.NodeID, session, "generation", now.Add(time.Hour), v1.DefaultTelemetrySettings(), now); err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(batch)
	if err != nil {
		t.Fatal(err)
	}
	// Simulate an exhausted snapshot budget after all disposable points have
	// already been reclaimed.
	ingress.live.bytes = telemetryLiveBudget
	reply, err := ingress.ReceiveWebSocket(t.Context(), batch.NodeID, session, "generation", batch.BatchID, raw, true, now)
	if err != nil || reply.AcceptedCount != 2 || len(ingress.live.entries) != 0 || ingress.live.bytes != telemetryLiveBudget {
		t.Fatalf("history receipt or live budget changed under pressure: %+v %v", reply, err)
	}
	if err := recorder.Flush(t.Context(), now, true); err != nil {
		t.Fatal(err)
	}
	if len(repo.commits) != 1 || len(repo.commits[0]) != 1 || len(repo.commits[0][0].Checkpoints) != 2 {
		t.Fatal("history or checkpoints were lost under live pressure")
	}
	// Retrying after room is available may restore the latest snapshot without
	// adding discarded points or counting persisted history twice.
	ingress.live.bytes = 0
	reply, err = ingress.ReceiveWebSocket(t.Context(), batch.NodeID, session, "generation", batch.BatchID, raw, true, now.Add(time.Second))
	if err != nil || reply.AcceptedCount != 0 || reply.DuplicateCount != 2 {
		t.Fatalf("pressure changed durable deduplication: %+v %v", reply, err)
	}
	live, err := ingress.Live(batch.NodeID, now.Add(time.Second), Cursor{}, true, false)
	if err != nil || live.Fast == nil || len(live.Points) != 0 {
		t.Fatalf("retry did not restore the latest snapshot correctly: %+v %v", live, err)
	}
}

type liveRestoreRepo struct{ telemetryMemoryRepo }

func TestUserTrafficPagesAdvanceReceiptWithoutReplacingHost(t *testing.T) {
	batch, at := ingressFixture(t)
	batch.Fast = []*v1.TelemetryFast{}
	batch.PublicIp = []*v1.TelemetryPublicIP{}
	at = batch.Full[0].SampledAt
	repo := &liveRestoreRepo{}
	settings := v1.DefaultTelemetrySettings()
	const session = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	newIngress := func(now time.Time) (*TelemetryRecorder, *TelemetryIngress) {
		t.Helper()
		recorder, err := NewTelemetryRecorder(t.Context(), repo, now)
		if err != nil {
			t.Fatal(err)
		}
		ingress := NewTelemetryIngress(recorder)
		if err = ingress.Activate(batch.NodeID, session, "gen", now.Add(time.Hour), settings, now, TelemetryCapabilities{UserTraffic: true}); err != nil {
			t.Fatal(err)
		}
		return recorder, ingress
	}
	ingest := func(ingress *TelemetryIngress, full *v1.TelemetryFull, now time.Time) v1.TelemetryReceipt {
		t.Helper()
		batch.Full = []*v1.TelemetryFull{full}
		raw, err := json.Marshal(batch)
		if err != nil {
			t.Fatal(err)
		}
		receipt, err := ingress.ReceiveWebSocket(t.Context(), batch.NodeID, session, "gen", batch.BatchID, raw, true, now)
		if err != nil {
			t.Fatal(err)
		}
		return receipt
	}
	host := batch.Full[0]
	recorder, ingress := newIngress(at)
	ingest(ingress, host, at)
	if err := recorder.Flush(t.Context(), at, true); err != nil {
		t.Fatal(err)
	}
	next := at.Add(30 * time.Second)
	meter := &v1.TelemetryFull{Sequence: host.Sequence + 1, SampledAt: next, Errors: []string{}, UserTrafficOnly: true,
		UserTraffic: []*v1.TelemetryEngineUserTraffic{{
			EngineID: "engine", ServiceID: "service", GrantID: "grant", Version: 1, Generation: "0123456789abcdef0123456789abcdef",
		}}}
	if receipt := ingest(ingress, meter, next); receipt.AcceptedCount != 1 {
		t.Fatal("meter page did not advance the full watermark", receipt)
	}
	view, err := ingress.Live(batch.NodeID, next, Cursor{}, false, false)
	if err != nil || view.Full == nil || !view.Full.SampledAt.Equal(at) || len(view.Points) != 1 {
		t.Fatalf("meter page changed host telemetry: %+v, %v", view, err)
	}
	if err := recorder.Flush(t.Context(), next, true); err != nil {
		t.Fatal(err)
	}
	if len(repo.commits) != 2 || len(repo.commits[1][0].Buckets) != 0 {
		t.Fatal("meter page created a host history bucket")
	}
	_, restored := newIngress(next)
	if receipt := ingest(restored, host, next); receipt.DuplicateCount != 1 {
		t.Fatal("cached host sample should remain a duplicate", receipt)
	}
	view, err = restored.Live(batch.NodeID, next, Cursor{}, false, false)
	if err != nil || view.Full == nil || !view.Full.SampledAt.Equal(at) || len(view.Points) != 0 {
		t.Fatalf("cached host restoration emitted a point or lost the snapshot: %+v, %v", view, err)
	}
}

func (r *liveRestoreRepo) RestoreTelemetryHistory(context.Context, time.Time) ([]NodeHistory, error) {
	if len(r.commits) == 0 {
		return nil, nil
	}
	rows := r.commits[len(r.commits)-1]
	out := make([]NodeHistory, len(rows))
	for i, row := range rows {
		out[i] = cloneHistory(row)
	}
	return out, nil
}

func TestTelemetryLiveRestoredWatermarksDoNotReplay(t *testing.T) {
	batch, now := ingressFixture(t)
	ctx := context.Background()
	repo := &liveRestoreRepo{}
	recorder, err := NewTelemetryRecorder(ctx, repo, now)
	if err != nil {
		t.Fatal(err)
	}
	session := strings.Repeat("a", 64)
	makeIngress := func(r *TelemetryRecorder) *TelemetryIngress {
		t.Helper()
		s := NewTelemetryIngress(r)
		if err := s.Activate(batch.NodeID, session, "generation", now.Add(time.Hour), v1.DefaultTelemetrySettings(), now); err != nil {
			t.Fatal(err)
		}
		return s
	}
	ingress := makeIngress(recorder)
	receive := func(s *TelemetryIngress) {
		t.Helper()
		raw, err := json.Marshal(batch)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = s.ReceiveWebSocket(ctx, batch.NodeID, session, "generation", batch.BatchID, raw, false, now); err != nil {
			t.Fatal(err)
		}
	}
	batch.Fast[0].Sequence = 2
	receive(ingress)
	if err = recorder.Flush(ctx, now, true); err != nil {
		t.Fatal(err)
	}
	restored, err := NewTelemetryRecorder(ctx, repo, now)
	if err != nil {
		t.Fatal(err)
	}
	ingress = makeIngress(restored)
	batch.Fast[0].Sequence = 1
	receive(ingress)
	view, err := ingress.Live(batch.NodeID, now, Cursor{}, false, false)
	if err != nil {
		t.Fatal(err)
	}
	if view.Fast != nil || len(view.Points) != 0 {
		t.Fatal("below-watermark observation entered restored live cache")
	}
	batch.Fast[0].Sequence = 2
	receive(ingress)
	view, err = ingress.Live(batch.NodeID, now, Cursor{}, false, false)
	if err != nil {
		t.Fatal(err)
	}
	if view.Fast == nil || view.Fast.Sequence != "2" || len(view.Points) != 0 {
		t.Fatal("cached latest should restore snapshot without replaying a point")
	}
	batch.Fast[0].Sequence = 3
	receive(ingress)
	view, err = ingress.Live(batch.NodeID, now, Cursor{}, false, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(view.Points) != 1 || view.Points[0].SampleSequence != "3" {
		t.Fatal("new observation not appended once")
	}
}

func TestTelemetryFullLivePointsKeepCadenceAndGaps(t *testing.T) {
	batch, now := ingressFixture(t)
	cache := newTelemetryLiveCache()
	settings := v1.DefaultTelemetrySettings()
	receive := func() TelemetryLiveSnapshot {
		t.Helper()
		next, err := cache.prepare(batch, now, settings, [3]uint64{}, 0)
		if err != nil {
			t.Fatal(err)
		}
		cache.commit(batch.NodeID, next, now)
		live, err := cache.entries[batch.NodeID].project(now, Cursor{}, false, false, false)
		if err != nil {
			t.Fatal(err)
		}
		return live
	}
	load := 0.0
	processes, used, available := uint64(17), uint64(9007199254740993), uint64(9007199254740992)
	batch.Full[0].Load1 = &load
	batch.Full[0].Processes = &processes
	batch.Full[0].DiskUsed, batch.Full[0].DiskAvailable = &used, &available
	first := receive()
	if len(first.Points) != 2 || first.Points[1].Group != "full" || first.Points[1].Values["disk_percent"] != 51 || first.Points[1].Values["processes"] != 17 {
		t.Fatal("full sample missing or rounded", first.Points)
	}
	if value, ok := first.Points[1].Values["load_1"]; !ok || value != 0 {
		t.Fatal("zero load lost")
	}
	now = now.Add(time.Second)
	batch.Fast[0].Sequence++
	batch.Fast[0].SampledAt = now
	second := receive()
	if len(second.Points) != 3 || second.Points[2].Group != "fast" || !second.Points[1].At.Equal(first.Points[1].At) {
		t.Fatal("cached full repeated at fast cadence")
	}
	batch.Fast = nil
	batch.Full[0].Sequence++
	batch.Full[0].SampledAt = now.Add(time.Minute)
	batch.Full[0].Load1, batch.Full[0].Load5, batch.Full[0].Load15 = nil, nil, nil
	batch.Full[0].Processes, batch.Full[0].DiskUsed, batch.Full[0].DiskAvailable = nil, nil, nil
	now = batch.Full[0].SampledAt
	third := receive()
	if len(third.Points) != 4 || third.Points[3].Group != "full" || len(third.Points[3].Values) != 0 {
		t.Fatal("unavailable full observation lost its gap", third.Points)
	}
	delta, err := cache.entries[batch.NodeID].project(now, Cursor{Generation: second.Generation, Sequence: second.Sequence}, false, false, false)
	if err != nil || delta.Reset || len(delta.Points) != 1 || delta.Points[0].Group != "full" {
		t.Fatal("full-only delta missing", delta, err)
	}
	if replay := receive(); len(replay.Points) != 4 {
		t.Fatal("full duplicate appended")
	}
}

func TestLastProbeRecordSeparateFromPolicyAndExpiry(t *testing.T) {
	now := time.Now().UTC()
	batch := &v1.TelemetryTCPProbeBatch{SampledAt: now, Targets: []*v1.TelemetryTCPProbe{{Target: "ok.test:80", Ping: 1}, {Target: "failed.test:80", Ping: -1, Loss: 100}}}
	entry := telemetryLiveEntry{snapshot: []byte("{}"), tcpProbes: batch, tcpProbesExpireAt: now.Add(time.Minute), settings: v1.DefaultTelemetrySettings()}
	for _, elapsed := range []time.Duration{0, 2 * time.Minute} {
		v, err := entry.project(now.Add(elapsed), Cursor{}, false, false, false)
		if err != nil || v.LastProbe == nil || v.LastProbe.Failed != 1 || v.LastProbe.Count != 2 || !v.LastProbe.SampledAt.Equal(now) || v.LastProbe.Expired != (elapsed > 0) {
			t.Fatal(v.LastProbe, err)
		}
	}
	entry.tcpProbes = nil
	if v, err := entry.project(now, Cursor{}, false, false, false); err != nil || v.LastProbe != nil {
		t.Fatal(v.LastProbe, err)
	}
}
