package settings

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"regexp"
	"strings"
	"syscall"
	"time"

	"github.com/vioira/viorka/internal/audit"
	"github.com/vioira/viorka/internal/auth"
	"github.com/vioira/viorka/internal/realtime"
)

const backupTimeout = 30 * time.Minute

var (
	ErrSnapshotTooLarge = errors.New("snapshot exceeds size limit")
	ErrBackupsStopped   = errors.New("backup worker unavailable")
	requestKey          = regexp.MustCompile(`^[A-Za-z0-9._-]{1,128}$`)
)

type backupJob struct {
	record          Backup
	policy          BackupPolicy
	actor, sourceIP string
}

func (b *Backups) ActiveID() string {
	if id := b.active.Load(); id != nil {
		return *id
	}
	return ""
}

func (b *Backups) notify() {
	if source, ok := b.store.(realtime.Source); ok {
		source.Events().Publish(realtime.Change{Kind: "backup.updated"})
	}
}

// Submit serializes admission only. The single reserved slot (mu) moves to the
// application worker with the durable record. No request context crosses over.
func (b *Backups) Submit(ctx context.Context, actor, key string) (Backup, error) {
	if actor == "" || (key != "" && !requestKey.MatchString(key)) {
		return Backup{}, auth.ErrInvalid
	}
	b.admit.Lock()
	defer b.admit.Unlock()
	if b.jobs == nil {
		return Backup{}, ErrBackupsStopped
	}
	select {
	case <-b.stopping:
		return Backup{}, ErrBackupsStopped
	case <-ctx.Done():
		return Backup{}, ctx.Err()
	default:
	}
	var suffix string
	if key != "" {
		// The actor-scoped digest fits the existing ID format. Its lifetime is
		// exactly that of the record, including across process restarts.
		suffix = fmt.Sprintf("%x", sha256.Sum256([]byte(actor+"\x00"+key)))
		if v, err := b.replay(ctx, suffix); err != nil || v.ID != "" {
			return v, err
		}
	}
	if !b.mu.TryLock() {
		return Backup{}, auth.ErrConflict
	}
	job, err := b.prepare(ctx, actor, suffix)
	if err != nil {
		b.mu.Unlock()
		return Backup{}, err
	}
	b.jobs <- job
	return job.record, nil
}

// Retention can be unlimited. Scan names in bounded batches without sorting
// or decrypting the entire backup history on the submission path.
func (b *Backups) replay(ctx context.Context, suffix string) (Backup, error) {
	if id := b.ActiveID(); strings.HasSuffix(id, "-"+suffix) {
		return b.currentRecord(id)
	}
	dir, err := os.Open(b.dir)
	if err != nil {
		return Backup{}, err
	}
	defer dir.Close()
	ending := "-" + suffix + ".record"
	for {
		if err := ctx.Err(); err != nil {
			return Backup{}, err
		}
		names, err := dir.Readdirnames(256)
		for _, name := range names {
			if strings.HasSuffix(name, ending) {
				id := strings.TrimSuffix(name, ".record")
				if backupID.MatchString(id) {
					return b.currentRecord(id)
				}
			}
		}
		if errors.Is(err, io.EOF) {
			return Backup{}, nil
		}
		if err != nil {
			return Backup{}, err
		}
	}
}

// Create is the synchronous path for scheduled work and offline callers.
func (b *Backups) Create(ctx context.Context, actor string) (Backup, error) {
	if !b.mu.TryLock() {
		return Backup{}, auth.ErrConflict
	}
	job, err := b.prepare(ctx, actor, "")
	if err != nil {
		b.mu.Unlock()
		return Backup{}, err
	}
	return b.execute(ctx, job)
}

func (b *Backups) prepare(ctx context.Context, actor, suffix string) (backupJob, error) {
	p, err := b.Policy(ctx)
	if err != nil {
		return backupJob{}, err
	}
	if _, err = b.key(); err != nil {
		return backupJob{}, err
	}
	if err = ctx.Err(); err != nil {
		return backupJob{}, err
	}
	if suffix == "" {
		suffix = auth.Random()
	}
	now := time.Now().UTC()
	v := Backup{ID: now.Format("20060102T150405Z") + "-" + suffix, CreatedAt: now, Status: "running", Phase: "exporting", Trigger: "manual"}
	v.Filename = v.ID + ".backup"
	if actor == "" {
		v.Trigger = "scheduled"
	}
	if p.RetentionDays > 0 {
		expiry := now.Add(time.Duration(p.RetentionDays) * 24 * time.Hour)
		v.ExpiresAt = &expiry
	}
	if p.S3.Enabled {
		remote := p.S3
		v.Remote = &remote
	}
	id := v.ID
	b.active.Store(&id)
	if err = b.record(v); err != nil {
		b.active.Store(nil)
		return backupJob{}, err
	}
	b.notify()
	return backupJob{record: v, policy: p, actor: actor, sourceIP: audit.SourceIP(ctx)}, nil
}

func (b *Backups) progress(v *Backup, phase string) error {
	v.Phase = phase
	if err := b.record(*v); err != nil {
		return err
	}
	b.notify()
	return nil
}

func (b *Backups) execute(ctx context.Context, job backupJob) (Backup, error) {
	defer func() {
		b.active.Store(nil)
		b.mu.Unlock()
		b.notify()
	}()
	v, p, actor := job.record, job.policy, job.actor
	size, err := b.snapshot(ctx, actor, &v, p.ExcludeHistory)
	if err != nil {
		phase := v.Phase
		v.ErrorCode, v.ErrorDetail = backupFailure(errors.Join(ctx.Err(), err), phase)
		v.Status, v.Phase = "failed", "failed"
		recordErr := b.record(v)
		reportErr := b.reportManualFailure(ctx, actor, v.ID)
		slog.Error("backup failed", "backup", v.ID, "phase", phase, "code", v.ErrorCode,
			"elapsed_ms", time.Since(v.CreatedAt).Milliseconds(), "recorded", recordErr == nil, "report_failed", reportErr != nil)
		return v, errors.Join(err, recordErr, reportErr)
	}
	v.Size, v.Status = size, "succeeded"
	if v.Remote != nil {
		v.RemoteStatus = "uploading"
		if err = b.progress(&v, "uploading"); err != nil {
			return v, err
		}
		if err = b.upload(ctx, v, p.S3); err != nil {
			v.RemoteStatus, v.ErrorCode = "failed", "upload_failed"
			v.ErrorDetail = "S3 上传未确认，请检查存储配置与网络"
			if errors.Is(ctx.Err(), context.Canceled) {
				v.RemoteStatus, v.ErrorCode = "unknown", "service_interrupted"
				v.ErrorDetail = "上传期间服务停止，请检查 S3 副本"
			}
			slog.Warn("backup upload failed", "backup", v.ID, "phase", v.Phase, "code", v.ErrorCode, "elapsed_ms", time.Since(v.CreatedAt).Milliseconds())
			if reportErr := b.reportManualFailure(ctx, actor, v.ID); reportErr != nil {
				v.Phase = "completed"
				return v, errors.Join(err, b.record(v), reportErr)
			}
		} else {
			v.RemoteStatus = "succeeded"
		}
	}
	v.Phase = "completed"
	if recordErr := b.record(v); recordErr != nil {
		return v, errors.Join(err, recordErr)
	}
	if err = b.prune(ctx, p); err != nil {
		if actor == "" || ctx.Err() != nil {
			return v, err
		}
		// A retention warning is independent of both local and remote success.
		slog.Warn("retention after manual backup failed", "backup", v.ID)
		v.CleanupWarning = "旧备份清理未完成，请检查存储状态和服务日志。"
		return v, b.record(v)
	}
	return v, nil
}

func backupFailure(err error, phase string) (string, string) {
	var pg interface{ SQLState() string }
	var sqlite interface{ Code() int }
	switch {
	case errors.Is(err, context.Canceled):
		return "service_interrupted", "服务停止，备份中断，请重新创建备份"
	case errors.Is(err, syscall.ENOSPC), errors.Is(err, syscall.EDQUOT):
		return "insufficient_space", "备份目录空间不足，请检查磁盘空间和配额"
	case errors.Is(err, ErrSnapshotTooLarge):
		return "snapshot_too_large", "快照超过容量上限，请检查数据量或排除监控历史"
	case errors.As(err, &sqlite) && sqlite.Code() == 13: // SQLITE_FULL also covers max_page_count.
		return "snapshot_full", "快照达到容量上限或磁盘已满，请检查磁盘空间和数据量"
	case errors.Is(err, context.DeadlineExceeded), errors.As(err, &pg) && pg.SQLState() == "57014":
		if phase == "exporting" {
			return "export_timeout", "数据库导出超时或被取消，请检查数据库负载和历史数据量"
		}
		return "backup_timeout", "备份超时，请检查存储性能后重试"
	case phase == "verifying":
		return "verification_failed", "快照校验失败，请检查数据完整性和存储状态"
	case phase == "encrypting":
		return "encryption_failed", "快照加密或写入失败，请检查密钥和存储状态"
	default:
		return "export_failed", "数据库导出失败，请检查数据库和存储状态"
	}
}
