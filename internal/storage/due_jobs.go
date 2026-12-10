package storage

import (
	"context"
	"log/slog"
	"time"

	"github.com/vioira/viorka/internal/realtime"
)

// Subscribe before looking up the deadline so a commit between the query
// and the wait cannot be lost. An empty queue sleeps until its next change.
func (s *Store) runDueJobs(ctx context.Context, name string, relevant func(realtime.Change) bool, next func(context.Context) (time.Time, error), run func(context.Context) error) {
	sub := s.events.Subscribe(relevant)
	defer sub.Close()
	timer := time.NewTimer(time.Hour)
	defer timer.Stop()
	for ctx.Err() == nil {
		read, cancel := context.WithTimeout(ctx, 5*time.Second)
		due, err := next(read)
		cancel()
		if err == nil && !due.IsZero() && !time.Now().Before(due) {
			err = run(ctx)
			if err == nil {
				continue
			}
		}
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			slog.Error("scheduled work storage unavailable", "worker", name)
			timer.Reset(5 * time.Second)
			select {
			case <-ctx.Done():
				return
			case <-timer.C:
				continue
			}
		}
		var deadline <-chan time.Time
		if !due.IsZero() {
			timer.Reset(time.Until(due))
			deadline = timer.C
		}
		select {
		case <-ctx.Done():
			return
		case <-sub.Wake:
			sub.Drain()
		case <-deadline:
		}
	}
}
