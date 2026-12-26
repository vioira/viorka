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
	check := func(prune bool) {
		work, cancel := context.WithTimeout(ctx, backupTimeout)
		err := b.scheduled(work, time.Now().UTC(), prune)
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
func (b *Backups) scheduled(ctx context.Context, now time.Time, prune bool) error {
	p, err := b.Policy(ctx)
	if err != nil {
		return err
	}
	schedule, err := cronParser.Parse(p.Cron)
	if err != nil {
		return err
	}
	minute := now.UTC().Truncate(time.Minute)
	if !p.Enabled || !schedule.Next(minute.Add(-time.Minute)).Equal(minute) {
		// A running backup already prunes on success. Otherwise the next
		// minute retries retention without queuing behind a long export.
		if !prune || !b.mu.TryLock() {
			return nil
		}
		defer b.mu.Unlock()
		return b.prune(ctx, p)
	}
	list, scanErr := b.listRecords(ctx)
	if list == nil && scanErr != nil {
		return scanErr
	}
	for _, v := range list {
		if v.Trigger == "scheduled" && !v.CreatedAt.Before(minute) {
			return scanErr
		}
	}
	record, err := b.Create(ctx, "")
	if record.RemoteStatus == "failed" {
		err = errors.Join(err, errors.New(record.ErrorDetail))
	}
	return errors.Join(scanErr, err)
}
