package storage

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/vioira/viorka/internal/realtime"
	v1 "github.com/vioira/viorka/protocol/v1"
)

func TestIdleClaimsUseOnlyReads(t *testing.T) {
	s := testStore(t)
	if s.postgres {
		t.Skip("uses SQLite query_only to detect writes")
	}
	ctx := t.Context()
	metricNode(t, s, "n")
	if _, err := s.db.ExecContext(ctx, "PRAGMA query_only=ON"); err != nil {
		t.Fatal(err)
	}
	defer s.db.ExecContext(ctx, "PRAGMA query_only=OFF")
	caps := []string{v1.EngineCapability, v1.EngineUserCapability, v1.EngineSingboxUserCapability}
	for _, claim := range []func() (*v1.TaskDispatch, error){
		func() (*v1.TaskDispatch, error) { return s.ClaimNodeOperations(ctx, "n", true, true, true, true) },
		func() (*v1.TaskDispatch, error) { return s.ClaimEngineCapabilities(ctx, "n", caps, true) },
		func() (*v1.TaskDispatch, error) { return s.ClaimCertificate(ctx, "n") },
	} {
		if dispatch, err := claim(); err != nil || dispatch != nil {
			t.Fatalf("idle claim: dispatch %v, error %v", dispatch, err)
		}
	}
}

func TestAlertDeadlineRespectsChannelOrder(t *testing.T) {
	s := testStore(t)
	ctx := t.Context()
	if _, err := s.db.ExecContext(ctx, `INSERT INTO alert_channels(id,secret_encrypted) VALUES('ch','unused')`); err != nil {
		t.Fatal(err)
	}
	head := time.Now().Add(time.Hour).UnixMilli()
	if _, err := s.db.ExecContext(ctx, `INSERT INTO alert_deliveries(id,channel_id,title,body,due_ms,created_ms,position) VALUES('one','ch','','',?,0,1),('two','ch','','',0,0,2)`, head); err != nil {
		t.Fatal(err)
	}
	if due, err := s.nextAlertJob(ctx); err != nil || due.UnixMilli() != head {
		t.Fatal(due, err)
	}
}

func TestDueWorkerWakesOnEarlierDeadline(t *testing.T) {
	s := &Store{events: realtime.New()}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	var deadline atomic.Int64
	queried := make(chan struct{}, 1)
	ran := make(chan time.Time, 1)
	next := func(ctx context.Context) (time.Time, error) {
		value := deadline.Load()
		select {
		case queried <- struct{}{}:
		default:
		}
		if value == 0 {
			return time.Time{}, nil
		}
		return time.Unix(0, value), nil
	}
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		s.runDueJobs(ctx, "test", func(c realtime.Change) bool { return c.Kind == "changed" }, next, func(context.Context) error {
			deadline.Store(0)
			ran <- time.Now()
			return nil
		})
	}()
	defer func() { cancel(); <-stopped }()
	waitRead := func() {
		t.Helper()
		select {
		case <-queried:
		case <-ctx.Done():
			t.Fatal("no deadline query")
		}
	}
	waitRead()
	deadline.Store(time.Now().Add(time.Hour).UnixNano())
	s.events.Publish(realtime.Change{Kind: "changed"})
	waitRead()
	due := time.Now().Add(20 * time.Millisecond)
	deadline.Store(due.UnixNano())
	s.events.Publish(realtime.Change{Kind: "changed"})
	select {
	case stamp := <-ran:
		if stamp.Before(due) {
			t.Fatal("ran before deadline", stamp, due)
		}
	case <-ctx.Done():
		t.Fatal("new deadline missed")
	}
}
