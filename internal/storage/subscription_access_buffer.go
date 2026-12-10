package storage

import (
	"context"
	"database/sql"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/vioira/viorka/internal/realtime"
)

type subscriptionAccessRecord struct {
	id, userAgent, rule, format, result string
	at                                  time.Time
}

type subscriptionAccessBuffer struct {
	mu      sync.Mutex
	writer  sync.Mutex
	timers  sync.WaitGroup
	pending []subscriptionAccessRecord
	timer   *time.Timer
	closed  bool
}

const subscriptionAccessCapacity = 256

func (s *Store) enqueueSubscriptionAccess(ctx context.Context, access subscriptionAccessRecord) error {
	q := &s.subscriptionLogs
	for {
		q.mu.Lock()
		if q.closed {
			q.mu.Unlock()
			return sql.ErrConnDone
		}
		if len(q.pending) < subscriptionAccessCapacity {
			q.pending = append(q.pending, access)
			if q.timer == nil {
				s.scheduleSubscriptionAccessLocked(100 * time.Millisecond)
			}
			q.mu.Unlock()
			return nil
		}
		q.mu.Unlock()
		// Backpressure preserves accepted records when writes stall.
		if err := s.flushSubscriptionAccess(ctx); err != nil {
			return err
		}
	}
}

func (s *Store) scheduleSubscriptionAccessLocked(delay time.Duration) {
	q := &s.subscriptionLogs
	q.timers.Add(1)
	q.timer = time.AfterFunc(delay, func() {
		defer q.timers.Done()
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		err := s.flushSubscriptionAccess(ctx)
		q.mu.Lock()
		defer q.mu.Unlock()
		q.timer = nil
		if err != nil {
			slog.Error("subscription access batch write failed")
			delay = time.Second
		}
		if !q.closed && len(q.pending) != 0 {
			s.scheduleSubscriptionAccessLocked(delay)
		}
	})
}

func (s *Store) flushSubscriptionAccess(ctx context.Context) error {
	q := &s.subscriptionLogs
	q.writer.Lock()
	defer q.writer.Unlock()
	q.mu.Lock()
	// Appends during the flush only write beyond this prefix. One writer
	// removes committed records, and a failed batch stays queued for retry.
	batch := q.pending
	q.mu.Unlock()
	if len(batch) == 0 {
		return nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	type bucket struct {
		second int64
		format string
	}
	counts := make(map[bucket]int)
	seen := make(map[string]bool)
	var subs []any
	args := make([]any, 0, 7*len(batch))
	for i, a := range batch {
		args = append(args, i, a.id, at(a.at), a.userAgent, a.rule, a.format, a.result)
		if !seen[a.id] {
			seen[a.id] = true
			subs = append(subs, a.id)
		}
		if a.result == "ok" && a.format != linkAccessFormat {
			counts[bucket{a.at.Unix(), a.format}]++
		}
	}
	// Keep insertion order explicit for the recent-access cursor. A deleted
	// subscription loses its detail history but retains its aggregate downloads.
	values := strings.TrimSuffix(strings.Repeat("(?,?,?,?,?,?,?),", len(batch)), ",")
	if _, err = tx.ExecContext(ctx, `WITH batch(pos,sub_id,at,ua,rule,format,result) AS (VALUES `+values+`)
		INSERT INTO subscription_accesses(subscription_id,at,user_agent,rule_id,format,result)
		SELECT s.id,b.at,b.ua,b.rule,b.format,b.result FROM batch b JOIN subscriptions s ON s.id=b.sub_id ORDER BY CAST(b.pos AS INTEGER)`, args...); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM subscription_accesses WHERE id IN (
		SELECT id FROM (SELECT id,row_number() OVER (PARTITION BY subscription_id ORDER BY id DESC) AS n FROM subscription_accesses WHERE subscription_id IN (`+placeholders(len(subs))+`)) ranked WHERE n>20)`, subs...); err != nil {
		return err
	}
	var changes []realtime.Change
	if len(counts) > 0 {
		buckets := strings.TrimSuffix(strings.Repeat("(?,?,?),", len(counts)), ",")
		args = args[:0]
		for k, n := range counts {
			args = append(args, k.second, k.format, n)
		}
		if _, err = tx.ExecContext(ctx, `INSERT INTO subscription_fetch_counts(accessed_at,format,successes) VALUES `+buckets+`
			ON CONFLICT(accessed_at,format) DO UPDATE SET successes=subscription_fetch_counts.successes+excluded.successes`, args...); err != nil {
			return err
		}

		if _, err = tx.ExecContext(ctx, `DELETE FROM subscription_fetch_counts WHERE accessed_at<=?`, time.Now().Add(-subscriptionFetchWindow).Unix()); err != nil {
			return err
		}
		changes = append(changes, realtime.Change{Kind: "subscription.access"})
	}
	if err = s.commitChanges(tx, changes...); err != nil {
		return err
	}
	q.mu.Lock()
	q.pending = append(q.pending[:0], q.pending[len(batch):]...)
	clear(q.pending[len(q.pending):cap(q.pending)])
	q.mu.Unlock()
	return nil
}

func (s *Store) closeSubscriptionAccess() error {
	q := &s.subscriptionLogs
	q.mu.Lock()
	q.closed = true
	if q.timer != nil && q.timer.Stop() {
		q.timers.Done()
	}
	q.mu.Unlock()
	q.timers.Wait()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	err := s.flushSubscriptionAccess(ctx)
	if err != nil {
		slog.Error("final subscription access batch write failed")
	}
	return err
}
