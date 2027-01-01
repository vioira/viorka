package settings

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/vioira/viorka/internal/audit"
)

// Start owns one execution slot for manual and scheduled work. The caller
// cancels ctx and waits on the returned channel before closing the store.
func (b *Backups) Start(ctx context.Context) <-chan struct{} {
	b.admit.Lock()
	defer b.admit.Unlock()
	if b.done == nil {
		b.done = make(chan struct{})
		b.stopping = ctx.Done()
		b.jobs = make(chan backupJob, 1)
		go b.run(ctx, b.jobs)
	}
	return b.done
}

func (b *Backups) run(ctx context.Context, jobs <-chan backupJob) {
	defer close(b.done)
	manual := func(job backupJob) {
		work, cancel := context.WithTimeout(audit.WithSourceIP(ctx, job.sourceIP), backupTimeout)
		defer cancel()
		if v, err := b.execute(work, job); err != nil && v.Status != "failed" && ctx.Err() == nil {
			slog.Error("could not finalize manual backup", "backup", v.ID, "phase", v.Phase, "elapsed_ms", time.Since(v.CreatedAt).Milliseconds())
		}
	}
	defer func() {
		// Fence admission first. A submission racing shutdown still needs its
		// durable running record finalized with the canceled lifecycle context.
		b.admit.Lock()
		close(b.jobs)
		b.jobs = nil
		b.admit.Unlock()
		for job := range jobs {
			manual(job)
		}
	}()
	tick := time.NewTicker(time.Minute)
	defer tick.Stop()
	var lastAlert time.Time
	var cursor backupScheduleCursor
	check := func(prune bool) {
		work, cancel := context.WithTimeout(ctx, backupTimeout)
		err := b.scheduled(work, time.Now().UTC(), prune, &cursor)
		cancel()
		if err != nil && ctx.Err() == nil {
			slog.Error("scheduled backup or retention failed")
			if notifier, ok := b.store.(interface{ NotifyBackupFailure(context.Context) error }); ok && time.Since(lastAlert) >= time.Hour {
				report, stop := context.WithTimeout(ctx, 5*time.Second)
				if notifyErr := notifier.NotifyBackupFailure(report); notifyErr != nil {
					slog.Error("could not record backup failure alert")
				} else {
					lastAlert = time.Now()
				}
				stop()
			}
		} else if err == nil {
			lastAlert = time.Time{}
		}
	}
	// Honor a due cron immediately. Start routine retention on the first
	// minute tick so an idle startup doesn't race the first manual request.
	check(false)
	for {
		select {
		case <-ctx.Done():
			return
		case job := <-jobs:
			manual(job)
		case <-tick.C:
			check(true)
		}
	}
}

// A cursor belongs to one worker lifetime. Never backfill downtime or
// reinterpret minutes checked under a previous policy.
type backupScheduleCursor struct {
	through  time.Time
	revision int
	cron     string
}

func (b *Backups) scheduled(ctx context.Context, now time.Time, prune bool, cursor *backupScheduleCursor) error {
	// Take the same slot as policy changes and manual submissions. Even if a
	// manual job is waiting for this worker, remember the first pending minute.
	locked := b.mu.TryLock()
	defer func() {
		if locked {
			b.mu.Unlock()
		}
	}()
	p, err := b.Policy(ctx)
	if err != nil {
		return err
	}
	minute := now.UTC().Truncate(time.Minute)
	if !p.Enabled {
		*cursor = backupScheduleCursor{}
	} else {
		schedule, err := cronParser.Parse(p.Cron)
		if err != nil {
			return err
		}
		if cursor.through.IsZero() || cursor.revision != p.Revision || cursor.cron != p.Cron || minute.Before(cursor.through) {
			*cursor = backupScheduleCursor{through: minute.Add(-time.Minute), revision: p.Revision, cron: p.Cron}
		}
		due := schedule.Next(cursor.through)
		if !due.IsZero() && !due.After(minute) {
			if !locked {
				return nil
			}
			list, scanErr := b.listRecords(ctx)
			if list == nil && scanErr != nil {
				return scanErr
			}
			for _, v := range list {
				if v.Trigger == "scheduled" && !v.CreatedAt.Before(due) {
					cursor.through = minute
					return scanErr
				}
			}
			job, err := b.prepare(ctx, "", "")
			if err != nil {
				return errors.Join(scanErr, err)
			}
			// One durable execution covers all missed slots up to this check.
			cursor.through = minute
			locked = false // execute takes ownership of mu, including on failure.
			record, err := b.execute(ctx, job)
			if record.RemoteStatus == "failed" {
				err = errors.Join(err, errors.New(record.ErrorDetail))
			}
			return errors.Join(scanErr, err)
		}
		cursor.through = minute
	}
	if prune && locked {
		return b.prune(ctx, p)
	}
	return nil
}
