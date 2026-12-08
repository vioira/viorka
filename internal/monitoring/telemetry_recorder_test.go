package monitoring

import (
	"context"
	"errors"
	"fmt"
	v1 "github.com/vioira/viorka/protocol/v1"
	"strings"
	"testing"
	"time"
)

type telemetryMemoryRepo struct{ commits [][]NodeHistory }

func (r *telemetryMemoryRepo) RotateTelemetryHistory(context.Context, time.Time) error { return nil }
func (r *telemetryMemoryRepo) RestoreTelemetryHistory(context.Context, time.Time) ([]NodeHistory, error) {
	return nil, nil
}
func (r *telemetryMemoryRepo) SaveTelemetryHistory(_ context.Context, rows []NodeHistory, _ time.Time) error {
	r.commits = append(r.commits, rows)
	return nil
}
func TestTelemetryForcedFlushWholeNodesAndCancellation(t *testing.T) {
	repo := &telemetryMemoryRepo{}
	ctx := context.Background()
	at := time.Now().UTC().Truncate(30 * time.Second)
	r, err := NewTelemetryRecorder(ctx, repo, at)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 600; i++ {
		if err = recordTestObservation(r, fmt.Sprint(i), at); err != nil {
			t.Fatal(err)
		}
	}
	if err = r.Flush(ctx, at, true); err != nil {
		t.Fatal(err)
	}
	total := 0
	for _, commit := range repo.commits {
		count := 0
		for _, n := range commit {
			count += len(n.Buckets)
			if len(n.Checkpoints) != 1 || n.Checkpoints[0].Sequence != 1 {
				t.Fatal("checkpoint split")
			}
		}
		if count > 512 {
			t.Fatal("oversized transaction")
		}
		total += count
	}
	if total != 600 || len(repo.commits) != 2 {
		t.Fatal("incomplete forced flush", total, len(repo.commits))
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if !errors.Is(r.Flush(cancelled, at, true), context.Canceled) {
		t.Fatal("cancel ignored")
	}
}
func TestTelemetryFlushOnlyChangedBuckets(t *testing.T) {
	ctx := context.Background()
	repo := &telemetryMemoryRepo{}
	at := time.Now().UTC().Truncate(30 * time.Second)
	r, err := NewTelemetryRecorder(ctx, repo, at)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 20; i++ {
		ts := at.Add(time.Duration(i) * 30 * time.Second)
		const run = "11111111-1111-4111-8111-111111111111"
		if err := r.BindRun("n", run, ts); err != nil {
			t.Fatal(err)
		}
		batch := v1.TelemetryBatch{NodeID: "n", RunID: run, BatchID: "batch", Fast: []*v1.TelemetryFast{}, PublicIp: []*v1.TelemetryPublicIP{}, Full: []*v1.TelemetryFull{{Sequence: uint64(i + 1), SampledAt: ts}}}
		if _, err := r.Accept(batch, ts, 60); err != nil {
			t.Fatal(err)
		}
		if err := r.Flush(ctx, ts, false); err != nil {
			t.Fatal(err)
		}
		if len(repo.commits) != i+1 {
			t.Fatalf("missing flush %d", i+1)
		}
		buckets := repo.commits[i][0].Buckets
		if len(buckets) != 1 || buckets[0].Start != ts.Unix() {
			t.Fatalf("flush %d wrote unexpected buckets: %v", i+1, buckets)
		}
	}
}

func TestTelemetryAdmissionBudgetRejectsWholeBatch(t *testing.T) {
	ctx := context.Background()
	repo := &telemetryMemoryRepo{}
	at := time.Now().UTC().Truncate(30 * time.Second)
	r, err := NewTelemetryRecorder(ctx, repo, at)
	if err != nil {
		t.Fatal(err)
	}
	run := "11111111-1111-4111-8111-111111111111"
	if err = r.BindRun("n", run, at); err != nil {
		t.Fatal(err)
	}
	rejected := false
	for seq := uint64(1); seq < 2200; seq++ {
		ts := at.Add(time.Duration(seq) * 30 * time.Second)
		batch := v1.TelemetryBatch{NodeID: "n", RunID: run, BatchID: "b", Fast: []*v1.TelemetryFast{}, Full: []*v1.TelemetryFull{{Sequence: seq, SampledAt: ts}}, PublicIp: []*v1.TelemetryPublicIP{}}
		receipt, e := r.Accept(batch, ts, 60)
		if e != nil {
			if !errors.Is(e, ErrTelemetryOverloaded) || receipt.AcceptedCount != 0 || receipt.State != "rejected" {
				t.Fatal(receipt, e)
			}
			if n := r.nodes["n"]; n.data.Checkpoints[0].Sequence != seq-1 || n.bytes > 4<<20 {
				t.Fatal("rejected batch mutated state")
			}
			rejected = true
			break
		}
	}
	if !rejected {
		t.Fatal("node budget not enforced")
	}
	if r.bytes > telemetryPendingBudget {
		t.Fatal("global budget exceeded")
	}
}
func TestTelemetryNodeLimit(t *testing.T) {
	r, err := NewTelemetryRecorder(context.Background(), &telemetryMemoryRepo{}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < MaxNodes; i++ {
		if err = r.BindRun(fmt.Sprint(i), "run", time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	if !errors.Is(r.BindRun("overflow", "run", time.Now()), ErrTelemetryOverloaded) {
		t.Fatal("node cap ignored")
	}
}

type telemetryCommitHookRepo struct {
	telemetryMemoryRepo
	hook func() error
}

func (r *telemetryCommitHookRepo) SaveTelemetryHistory(ctx context.Context, rows []NodeHistory, now time.Time) error {
	if r.hook != nil {
		hook := r.hook
		r.hook = nil
		if err := hook(); err != nil {
			return err
		}
	}
	return r.telemetryMemoryRepo.SaveTelemetryHistory(ctx, rows, now)
}

func TestTelemetryExpiryTracksBucketCommitVersions(t *testing.T) {
	for _, scenario := range []string{"saved", "failed", "concurrent-same", "concurrent-other"} {
		t.Run(scenario, func(t *testing.T) {
			ctx := context.Background()
			at := time.Now().UTC().Truncate(30 * time.Second)
			repo := &telemetryCommitHookRepo{}
			r, err := NewTelemetryRecorder(ctx, repo, at)
			if err != nil {
				t.Fatal(err)
			}
			run := "11111111-1111-4111-8111-111111111111"
			if err = r.BindRun("n", run, at); err != nil {
				t.Fatal(err)
			}
			var seq uint64
			accept := func(ts time.Time) {
				t.Helper()
				seq++
				_, err = r.Accept(v1.TelemetryBatch{NodeID: "n", RunID: run, BatchID: "batch", Fast: []*v1.TelemetryFast{{Sequence: seq, SampledAt: ts, FilterRevision: strings.Repeat("a", 64)}}, Full: []*v1.TelemetryFull{}, PublicIp: []*v1.TelemetryPublicIP{}}, ts, 60)
				if err != nil {
					t.Fatal(err)
				}
			}
			accept(at)
			switch scenario {
			case "failed":
				repo.hook = func() error { return errors.New("write failed") }
			case "concurrent-same":
				repo.hook = func() error { accept(at.Add(time.Second)); return nil }
			case "concurrent-other":
				repo.hook = func() error { accept(at.Add(30 * time.Second)); return nil }
			}
			err = r.Flush(ctx, at, false)
			if (err != nil) != (scenario == "failed") {
				t.Fatal(err)
			}
			later := at.Add(10*time.Minute + 15*time.Second)
			accept(later)
			if err = r.Flush(ctx, later, true); err != nil {
				t.Fatal(err)
			}
			want := uint64(0)
			if scenario == "failed" || scenario == "concurrent-same" {
				want = 1
			}
			if r.expiredDirty != want {
				t.Fatalf("expired unpersisted=%d want %d", r.expiredDirty, want)
			}
			if _, retained := r.nodes["n"].bucketVersions[at.Unix()]; retained {
				t.Fatal("expired version retained")
			}
			if r.nodes["n"].dirty {
				t.Fatal("successful final flush left dirty node")
			}
		})
	}
}

func recordTestObservation(r *TelemetryRecorder, node string, at time.Time) error {
	const run = "11111111-1111-4111-8111-111111111111"
	if err := r.BindRun(node, run, at); err != nil {
		return err
	}
	_, err := r.Accept(v1.TelemetryBatch{NodeID: node, RunID: run, BatchID: "batch", Fast: []*v1.TelemetryFast{{Sequence: 1, SampledAt: at, FilterRevision: strings.Repeat("a", 64)}}, Full: []*v1.TelemetryFull{}, PublicIp: []*v1.TelemetryPublicIP{}}, at, 60)
	return err
}

func TestPeriodicFlushCountsDirtyBuckets(t *testing.T) {
	at := time.Now().UTC().Truncate(30 * time.Second)
	const run = "11111111-1111-4111-8111-111111111111"
	repo := &telemetryMemoryRepo{}
	r, err := NewTelemetryRecorder(t.Context(), repo, at)
	if err != nil {
		t.Fatal(err)
	}
	admit := func(id string, index int) {
		t.Helper()
		ts := at.Add(time.Duration(index) * 30 * time.Second)
		b := v1.TelemetryBatch{NodeID: id, RunID: run, BatchID: "b", Fast: []*v1.TelemetryFast{}, PublicIp: []*v1.TelemetryPublicIP{}, Full: []*v1.TelemetryFull{{Sequence: uint64(index + 1), SampledAt: ts}}}
		if _, err := r.Accept(b, ts, 60); err != nil {
			t.Fatal(err)
		}
	}
	for id := range 65 {
		node := fmt.Sprint(id)
		if err := r.BindRun(node, run, at); err != nil {
			t.Fatal(err)
		}
		for i := range 20 {
			admit(node, i)
		}
	}
	if err := r.Flush(t.Context(), at.Add(10*time.Minute), false); err != nil || len(repo.commits) < 2 {
		t.Fatal("periodic flush failed to drain backlog", err, len(repo.commits))
	}
	repo.commits = nil
	for id := range 65 {
		admit(fmt.Sprint(id), 20)
	}
	if err := r.Flush(t.Context(), at.Add(10*time.Minute), false); err != nil || len(repo.commits) != 1 || len(repo.commits[0]) != 65 {
		t.Fatal("clean buckets consumed transaction budget", err, len(repo.commits))
	}
	for _, n := range repo.commits[0] {
		if len(n.Buckets) != 1 {
			t.Fatal("saved a clean bucket")
		}
	}
}

func TestFlushPublishesCommitDuringBlockedAdmission(t *testing.T) {
	at := time.Now().UTC().Truncate(time.Minute)
	const run = "11111111-1111-4111-8111-111111111111"
	repo := &telemetryCommitHookRepo{}
	r, err := NewTelemetryRecorder(t.Context(), repo, at)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.BindRun("n", run, at); err != nil {
		t.Fatal(err)
	}
	admit := func(seq uint64, ts time.Time, hook func() error) error {
		probe := &v1.TelemetryTCPProbeBatch{SampledAt: ts, Targets: []*v1.TelemetryTCPProbe{{Target: "example.com:443", Ping: float64(seq)}}}
		batch := v1.TelemetryBatch{NodeID: "n", RunID: run, BatchID: "tcp", Fast: []*v1.TelemetryFast{}, PublicIp: []*v1.TelemetryPublicIP{}, Full: []*v1.TelemetryFull{{Sequence: seq, SampledAt: ts, TcpProbes: probe}}}
		_, err := r.accept(batch, ts, 60, hook)
		return err
	}
	if err := admit(1, at, nil); err != nil {
		t.Fatal(err)
	}
	if err := admit(2, at.Add(time.Minute), nil); err != nil {
		t.Fatal(err)
	}
	work, stop := context.WithCancel(t.Context())
	defer stop()
	saving := make(chan struct{})
	commit := make(chan struct{})
	repo.hook = func() error {
		close(saving)
		select {
		case <-commit:
			return nil
		case <-work.Done():
			return work.Err()
		}
	}
	now := at.Add(61 * time.Second)
	flush := func(ctx context.Context) <-chan error {
		done := make(chan error, 1)
		go func() { done <- r.Flush(ctx, now, false) }()
		return done
	}
	await := func(done <-chan error) error {
		t.Helper()
		select {
		case err := <-done:
			return err
		case <-time.After(2 * time.Second):
			t.Fatal("operation blocked behind another node writer or flush")
			return nil
		}
	}
	first := flush(work)
	<-saving
	deadline, cancel := context.WithTimeout(work, 20*time.Millisecond)
	defer cancel()
	if err := await(flush(deadline)); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("waiting flush returned %v", err)
	}
	admitting := make(chan struct{})
	resume := make(chan struct{})
	accepted := make(chan error, 1)
	go func() {
		accepted <- admit(3, now, func() error {
			close(admitting)
			select {
			case <-resume:
				return nil
			case <-work.Done():
				return work.Err()
			}
		})
	}()
	<-admitting
	close(commit)
	if err := await(first); err != nil {
		t.Fatal(err)
	}
	r.mu.Lock()
	watermark := r.nodes["n"].persistedVersion
	r.mu.Unlock()
	if watermark != 2 {
		t.Fatalf("committed watermark = %d, want 2 during blocked admission", watermark)
	}
	close(resume)
	if err := await(accepted); err != nil {
		t.Fatal(err)
	}
	if err := r.Flush(work, now, true); err != nil {
		t.Fatal(err)
	}
	if len(repo.commits) != 2 || len(repo.commits[1]) != 1 {
		t.Fatal("missing second commit")
	}
	written := repo.commits[1][0]
	if len(written.Buckets) != 1 || written.Buckets[0].Start != at.Add(time.Minute).Unix() || len(written.TCPProbes) != 1 || !written.TCPProbes[0].SampledAt.Equal(now) || len(written.Checkpoints) != 1 || written.Checkpoints[0].Sequence != 3 {
		t.Fatal("committed history repeated or newer observation lost", written)
	}
}
