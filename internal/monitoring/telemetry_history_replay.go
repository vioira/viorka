package monitoring

import (
	"context"
	"errors"
	"time"

	v1 "github.com/vioira/viorka/protocol/v1"
)

// HistoryReplayRepository commits immutable offline summaries before a receipt.
// These summaries never enter the live cache, alerts, or traffic accounting.
type HistoryReplayRepository interface {
	SaveTelemetryHistoryReplay(context.Context, string, string, []*v1.TelemetryHistoryBucket, time.Time) (uint64, uint64, error)
}

func (s *TelemetryIngress) HistoryReplayEnabled() bool {
	if s.recorder == nil {
		return false
	}
	_, ok := s.recorder.repo.(HistoryReplayRepository)
	return ok
}

func (s *TelemetryIngress) receiveHistoryReplay(ctx context.Context, b *telemetryBinding, batch v1.TelemetryBatch, now time.Time) (v1.TelemetryReceipt, error) {
	repo, ok := s.recorder.repo.(HistoryReplayRepository)
	if !ok {
		return v1.TelemetryReceipt{}, v1.ErrTelemetryPayload
	}
	if b.run == "" {
		if err := s.recorder.BindRun(batch.NodeID, batch.RunID, now); err != nil {
			return v1.TelemetryReceipt{}, err
		}
		s.live.mu.Lock()
		b.run = batch.RunID
		s.live.mu.Unlock()
	}
	work, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	accepted, duplicates, err := repo.SaveTelemetryHistoryReplay(work, batch.NodeID, batch.RunID, batch.History, now)
	if err != nil {
		if errors.Is(err, v1.ErrTelemetryPayload) || errors.Is(err, ErrTelemetryRun) {
			return v1.TelemetryReceipt{}, err
		}
		return v1.TelemetryReceipt{}, errors.Join(ErrTelemetryOverloaded, err)
	}
	return v1.TelemetryReceipt{BatchID: batch.BatchID, State: "accepted", AcceptedCount: accepted, DuplicateCount: duplicates}, nil
}

// ProjectHistoryReplay attaches the original five-minute interval and its
// statistics to a chart point at the final observed time. It is historical
// coverage only and does not construct a fast or full observation.
func ProjectHistoryReplay(node string, p *v1.TelemetryHistoryBucket) Bucket {
	mean := func(s *v1.TelemetryHistoryStat) Mean {
		if s == nil {
			return Mean{}
		}
		return Mean{Sum: valuePtr(s.Mean * float64(s.Count)), Count: s.Count}
	}
	peak := func(s *v1.TelemetryHistoryStat) Peak {
		if s == nil {
			return Peak{}
		}
		return Peak{Max: &s.Max, Count: s.Count}
	}
	m := p.Metrics
	b := NewBucket(node, p.LastSampledAt)
	b.Semantics = "telemetry_v3_history_replay"
	b.Quality |= QualityHistoryReplay
	if p.Quality&(v1.TelemetryHistoryPartial|v1.TelemetryHistoryGap) != 0 {
		b.Quality |= QualityPartial
	}
	if p.Quality&v1.TelemetryHistoryMixedFilter != 0 {
		b.Quality |= QualityMixedFilter
	}
	b.LastSample = p.LastSampledAt.UnixMilli()
	b.FastCount, b.FullCount = p.FastCount, p.FullCount
	b.CPU, b.RAMUsed, b.SwapUsed = mean(m.CPU), mean(m.RamUsed), mean(m.SwapUsed)
	b.NetInSpeed, b.NetOutSpeed = peak(m.NetInSpeed), peak(m.NetOutSpeed)
	b.TCPCount, b.UDPCount, b.ProcessCount = peak(m.TcpCount), peak(m.UdpCount), peak(m.ProcessCount)
	d := &b.DiskIO
	d.ReadSpeed, d.WriteSpeed = peak(m.DiskReadSpeed), peak(m.DiskWriteSpeed)
	d.ReadIOPS, d.WriteIOPS = peak(m.DiskReadIops), peak(m.DiskWriteIops)
	d.Await, d.Util = peak(m.DiskAwait), peak(m.DiskUtil)
	if d.ReadSpeed.Count+d.WriteSpeed.Count+d.ReadIOPS.Count+d.WriteIOPS.Count+d.Await.Count+d.Util.Count != 0 {
		d.LastSample = b.LastSample
		d.Quality = b.Quality
	}
	if m.Load1 != nil && m.Load5 != nil && m.Load15 != nil {
		b.Load1, b.Load5, b.Load15 = &m.Load1.Mean, &m.Load5.Mean, &m.Load15.Mean
		b.LoadAt = valuePtr(uint64(b.LastSample))
	}
	b.Recovered = []*v1.TelemetryHistoryBucket{p}
	return b
}
