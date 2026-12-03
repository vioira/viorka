package monitoring

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	v1 "github.com/vioira/viorka/protocol/v1"
)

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
		cache.commit(batch.NodeID, next)
	}
	now := start.Add(604 * time.Second)
	live, err := cache.get(batch.NodeID, now, Cursor{}, false, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(live.Points) != 600 || live.Sequence != 606 || !live.Reset || live.Fast.Sequence != "605" {
		t.Fatalf("live bounds seq=%d points=%d", live.Sequence, len(live.Points))
	}
	generation := live.Generation
	summary, err := cache.get(batch.NodeID, now, Cursor{}, false, true)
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
	again, err := cache.get(batch.NodeID, now, Cursor{Generation: generation, Sequence: 605}, false, false)
	if err != nil {
		t.Fatal(err)
	}
	if again.Reset || len(again.Points) != 1 || again.Points[0].Sequence != 606 || again.Fast.Interfaces[0].Name == "mutated" {
		t.Fatal("delta cursor or snapshot alias")
	}
	replay, err := cache.get(batch.NodeID, now, Cursor{Generation: generation, Sequence: 1}, false, false)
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
	cache.commit(batch.NodeID, next)
	duplicate, err := cache.get(batch.NodeID, now.Add(time.Second), Cursor{Generation: generation, Sequence: 606}, false, false)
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
	cache.commit(batch.NodeID, next)
	replaced, err := cache.get(batch.NodeID, now.Add(2*time.Second), Cursor{Generation: generation, Sequence: 606}, false, false)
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
		cache.commit(batch.NodeID, entry)
	}
	read := func(at time.Time) TelemetryLiveSnapshot {
		t.Helper()
		live, err := cache.get(batch.NodeID, at, Cursor{}, false, true)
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
	ingress.live.bytes = telemetryLiveBudget
	if _, err = ingress.ReceiveWebSocket(ctx, batch.NodeID, session, "generation", raw, true, now); !errors.Is(err, ErrTelemetryOverloaded) {
		t.Fatalf("unbounded cache: %v", err)
	}
	if recorder.nodes[batch.NodeID] != nil || ingress.bindings[batch.NodeID].run != "" || notifications != 0 {
		t.Fatal("cache rejection mutated history")
	}
	ingress.live.bytes = 0
	if _, err = ingress.ReceiveWebSocket(ctx, batch.NodeID, session, "generation", raw, false, now); err != nil {
		t.Fatal(err)
	}
	if _, err = ingress.ReceiveWebSocket(ctx, batch.NodeID, session, "generation", raw, true, now.Add(time.Second)); err != nil {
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
		receipt, err := ingress.ReceiveWebSocket(t.Context(), batch.NodeID, session, "gen", raw, true, now)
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
		if _, err = s.ReceiveWebSocket(ctx, batch.NodeID, session, "generation", raw, false, now); err != nil {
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
		cache.commit(batch.NodeID, next)
		live, err := cache.get(batch.NodeID, now, Cursor{}, false, false)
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
	delta, err := cache.get(batch.NodeID, now, Cursor{Generation: second.Generation, Sequence: second.Sequence}, false, false)
	if err != nil || delta.Reset || len(delta.Points) != 1 || delta.Points[0].Group != "full" {
		t.Fatal("full-only delta missing", delta, err)
	}
	if replay := receive(); len(replay.Points) != 4 {
		t.Fatal("full duplicate appended")
	}
}
