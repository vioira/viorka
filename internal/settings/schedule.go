package settings

import (
	"context"
	"errors"
	"log/slog"
	"time"
)

// RunSchedule belongs to the application's lifecycle. Missed minutes are not replayed.
func (b *Backups) RunSchedule(ctx context.Context, settings *Service) {
	tick := time.NewTicker(time.Minute)
	defer tick.Stop()
	var lastAlert time.Time
	for {
		work, cancel := context.WithTimeout(ctx, 30*time.Minute)
		err := b.scheduled(work, settings, time.Now().UTC())
		cancel()
		if err != nil && ctx.Err() == nil {
			slog.Error("scheduled backup or retention failed", "error", err)
			if notifier, ok := b.store.(interface{ NotifyBackupFailure(context.Context) error }); ok && time.Since(lastAlert) >= time.Hour {
				report, stop := context.WithTimeout(ctx, 5*time.Second)
				if notifyErr := notifier.NotifyBackupFailure(report); notifyErr != nil {
					slog.Error("record backup failure alert", "error", notifyErr)
				} else {
					lastAlert = time.Now()
				}
				stop()
			}
		} else if err == nil {
			lastAlert = time.Time{}
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}
func (b *Backups) scheduled(ctx context.Context, _ *Service, now time.Time) error {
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
		if !b.mu.TryLock() {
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
