package storage

import (
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/vioira/viorka/internal/monitoring"
	v1 "github.com/vioira/viorka/protocol/v1"
)

func TestTelemetryHistoryReplayDurableAndSeparateFromLive(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "replay.db")
	open := func() *Store {
		t.Helper()
		s, err := Open(ctx, path)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	s := open()
	defer func() { _ = s.Close() }()
	metricNode(t, s, "n")
	start := time.Date(2026, 11, 3, 0, 0, 0, 0, time.UTC)
	now := start.Add(2 * time.Hour)
	const run = "11111111-1111-4111-8111-111111111111"
	secret := strings.Repeat("b", 64)
	point := &v1.TelemetryHistoryBucket{
		Start: uint64(start.Unix()), FirstSampledAt: start.Add(10 * time.Second), LastSampledAt: start.Add(170 * time.Second),
		FastCount: 3, FullCount: 2, Quality: v1.TelemetryHistoryGap,
		Metrics: &v1.TelemetryHistoryMetrics{
			CPU:         &v1.TelemetryHistoryStat{Count: 3, Min: 10, Max: 40, Mean: 26},
			RamPercent:  &v1.TelemetryHistoryStat{Count: 3, Min: 25, Max: 50, Mean: 36},
			DiskPercent: &v1.TelemetryHistoryStat{Count: 2, Min: 20, Max: 50, Mean: 35},
		},
	}
	batch := v1.TelemetryBatch{NodeID: "n", RunID: run, BatchID: "replay-1", Fast: []*v1.TelemetryFast{}, Full: []*v1.TelemetryFull{}, PublicIp: []*v1.TelemetryPublicIP{}, History: []*v1.TelemetryHistoryBucket{point}}
	ingress := func() *monitoring.TelemetryIngress {
		t.Helper()
		recorder, err := monitoring.NewTelemetryRecorder(ctx, s, now)
		if err != nil {
			t.Fatal(err)
		}
		ingress := monitoring.NewTelemetryIngress(recorder)
		if err = ingress.Activate("n", secret, "generation-1", now.Add(time.Hour), v1.DefaultTelemetrySettings(), now, monitoring.TelemetryCapabilities{HistoryReplay: true}); err != nil {
			t.Fatal(err)
		}
		return ingress
	}
	transmit := func(ingress *monitoring.TelemetryIngress) (v1.TelemetryReceipt, error) {
		t.Helper()
		raw, err := json.Marshal(batch)
		if err != nil {
			t.Fatal(err)
		}
		return ingress.ReceiveWebSocket(ctx, "n", secret, "generation-1", batch.BatchID, raw, false, now)
	}

	first := ingress()
	if _, err := s.db.ExecContext(ctx, `CREATE TRIGGER reject_history_replay BEFORE INSERT ON metrics_history_replay BEGIN SELECT RAISE(ABORT,'history commit failed'); END`); err != nil {
		t.Fatal(err)
	}
	if receipt, err := transmit(first); !errors.Is(err, monitoring.ErrTelemetryOverloaded) || receipt.BatchID != batch.BatchID || receipt.State != "rejected" || receipt.ErrorCode != "overloaded" {
		t.Fatalf("archive storage error lost its correlated retry receipt: %+v, %v", receipt, err)
	}
	if _, err := s.db.ExecContext(ctx, `DROP TRIGGER reject_history_replay`); err != nil {
		t.Fatal(err)
	}
	if receipt, err := transmit(first); err != nil || receipt.AcceptedCount != 1 || receipt.DuplicateCount != 0 {
		t.Fatalf("archive not durably admitted: %+v %v", receipt, err)
	}
	if live, err := first.Live("n", now, monitoring.Cursor{}, false, true); err != nil || live.Fast != nil || live.Full != nil {
		t.Fatalf("history became a live observation: %+v %v", live, err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s = open()
	second := ingress()
	batch.BatchID = "replay-after-restart"
	if receipt, err := transmit(second); err != nil || receipt.AcceptedCount != 0 || receipt.DuplicateCount != 1 {
		t.Fatalf("receipt loss duplicated history: %+v %v", receipt, err)
	}
	point.Metrics.CPU.Mean = 31
	if _, err := transmit(second); !errors.Is(err, v1.ErrTelemetryPayload) {
		t.Fatalf("immutable bucket changed: %v", err)
	}
	history, err := s.MetricHistory(ctx, "n", start, now, 60)
	if err != nil || len(history.Points) != 1 {
		t.Fatalf("recovered observation missing from history: %+v, %v", history, err)
	}
	b := history.Points[0]
	if b.LastSample != point.LastSampledAt.UnixMilli() || len(b.Recovered) != 1 ||
		*b.Recovered[0].Metrics.CPU != (v1.TelemetryHistoryStat{Count: 3, Min: 10, Max: 40, Mean: 26}) ||
		b.Quality&monitoring.QualityHistoryReplay == 0 || b.Quality&monitoring.QualityPartial == 0 {
		t.Fatalf("historical statistics or original time were lost: %+v", b)
	}
	_, charts := monitoring.NewMetricTrendWindows(history, start, now)
	for chart, pair := range map[string]struct {
		key   string
		value float64
	}{
		"cpu": {"cpu", 26}, "memory": {"memory", 36}, "disk": {"disk", 35},
	} {
		found := false
		for _, p := range charts[chart].Points {
			if v := p.Values[pair.key]; v != nil && *v == pair.value && p.Partial {
				found = true
			}
		}
		if !found {
			t.Fatalf("%s chart missed qualified replay history", chart)
		}
	}
}

func TestTelemetryHistoryReplayStorageDriver(t *testing.T) {
	s := testStore(t)
	ctx := t.Context()
	metricNode(t, s, "n")
	start := time.Date(2026, 11, 3, 0, 0, 0, 0, time.UTC)
	now := start.Add(time.Hour)
	point := &v1.TelemetryHistoryBucket{
		Start: uint64(start.Unix()), FirstSampledAt: start, LastSampledAt: start.Add(20 * time.Second), FastCount: 1,
		Metrics: &v1.TelemetryHistoryMetrics{CPU: &v1.TelemetryHistoryStat{Count: 1, Min: 15, Max: 15, Mean: 15}},
	}
	for i := 0; i < 2; i++ {
		accepted, duplicate, err := s.SaveTelemetryHistoryReplay(ctx, "n", "11111111-1111-4111-8111-111111111111", []*v1.TelemetryHistoryBucket{point}, now)
		if err != nil || accepted != uint64(1-i) || duplicate != uint64(i) {
			t.Fatal(accepted, duplicate, err)
		}
	}
	h, err := s.MetricHistory(ctx, "n", start, now, 30)
	if err != nil || len(h.Points) != 1 || len(h.Points[0].Recovered) != 1 {
		t.Fatal(h, err)
	}
	if err := s.RotateTelemetryHistory(ctx, now.Add(8*24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	var rows int
	if err := s.db.QueryRowContext(ctx, "SELECT count(*) FROM metrics_history_replay").Scan(&rows); err != nil || rows != 0 {
		t.Fatal("expired archival history", rows, err)
	}
}
