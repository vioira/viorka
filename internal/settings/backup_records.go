package settings

import (
	"context"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"

	"github.com/vioira/viorka/internal/auth"
)

const backupPruneTimeout = 30 * time.Second

type backupRecord struct {
	Backup
	RemoteConfig string `json:"remote_encrypted,omitempty"`
}

func (b *Backups) record(v Backup) error {
	sealed := ""
	if v.Remote != nil {
		aead, err := b.key()
		if err != nil {
			return err
		}
		raw, err := json.Marshal(v.Remote)
		if err != nil {
			return err
		}
		nonce := make([]byte, aead.NonceSize())
		if _, err = rand.Read(nonce); err != nil {
			return err
		}
		sealed = base64.RawStdEncoding.EncodeToString(aead.Seal(nonce, nonce, raw, []byte(v.ID+":s3")))
	}
	data, err := json.Marshal(backupRecord{v, sealed})
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(b.dir, ".record-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(data); err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	if err = os.Rename(f.Name(), filepath.Join(b.dir, v.ID+".record")); err != nil {
		return err
	}
	dir, err := os.Open(b.dir)
	if err != nil {
		return err
	}
	defer dir.Close()
	return dir.Sync()
}
func (b *Backups) List() ([]Backup, error) {
	return b.ListContext(context.Background())
}

func (b *Backups) ListContext(ctx context.Context) ([]Backup, error) {
	items, err := b.listRecords(ctx)
	if err != nil && items == nil {
		return nil, err
	}
	return items, nil
}
func (b *Backups) listRecords(ctx context.Context) ([]Backup, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	var failures []error
	entries, err := os.ReadDir(b.dir)
	if err != nil {
		return nil, err
	}
	// Many records use the same key. Load it only when an encrypted record
	// needs it, and never keep it beyond this directory scan.
	readKey := sync.OnceValues(b.readKey)
	out := []Backup{}
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if filepath.Ext(entry.Name()) != ".record" {
			continue
		}
		id := entry.Name()[:len(entry.Name())-7]
		if !backupID.MatchString(id) {
			continue
		}
		v, err := b.readRecordWithKey(id, readKey)
		if errors.Is(err, auth.ErrNotFound) {
			continue
		}
		if err != nil {
			failures = append(failures, fmt.Errorf("backup record %s is unreadable", id))
			timestamp, _ := time.Parse("20060102T150405Z", id[:16])
			v = Backup{ID: id, CreatedAt: timestamp, Filename: id + ".backup", Status: "unreadable", ErrorDetail: "备份记录无法读取，请核对记录文件与备份加密密钥"}
		}
		out = append(out, v)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].CreatedAt.Equal(out[j].CreatedAt) {
			return out[i].ID > out[j].ID
		}
		return out[i].CreatedAt.After(out[j].CreatedAt)
	})
	return out, errors.Join(failures...)
}
func (b *Backups) readRecordFile(id string) (backupRecord, error) {
	var record backupRecord
	if !backupID.MatchString(id) {
		return record, auth.ErrInvalid
	}
	path := filepath.Join(b.dir, id+".record")
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return record, auth.ErrNotFound
	}
	if err != nil {
		return record, err
	}
	const maxRecord = 64 << 10
	if !info.Mode().IsRegular() || info.Size() > maxRecord {
		return record, auth.ErrInvalid
	}
	f, err := os.Open(path)
	if err != nil {
		return record, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxRecord+1))
	if err != nil {
		return record, err
	}
	if len(data) > maxRecord {
		return record, auth.ErrInvalid
	}
	if err = json.Unmarshal(data, &record); err != nil {
		return record, err
	}
	if record.ID != id || record.Filename != id+".backup" || record.CreatedAt.IsZero() || (record.Status != "running" && record.Status != "failed" && record.Status != "succeeded") {
		return record, auth.ErrInvalid
	}
	return record, nil
}
func (b *Backups) readRecord(id string) (Backup, error) {
	return b.readRecordWithKey(id, b.readKey)
}

func (b *Backups) readRecordWithKey(id string, readKey func() (cipher.AEAD, error)) (Backup, error) {
	r, err := b.readRecordFile(id)
	if err != nil {
		return Backup{}, err
	}
	if r.RemoteConfig != "" {
		aead, err := readKey()
		if err != nil {
			return Backup{}, err
		}
		sealed, err := base64.RawStdEncoding.DecodeString(r.RemoteConfig)
		if err != nil || len(sealed) < aead.NonceSize() {
			return Backup{}, auth.ErrInvalid
		}
		raw, err := aead.Open(nil, sealed[:aead.NonceSize()], sealed[aead.NonceSize():], []byte(id+":s3"))
		if err != nil {
			return Backup{}, err
		}
		if err = json.Unmarshal(raw, &r.Backup.Remote); err != nil {
			return Backup{}, err
		}
		// Before the separate upload status, a backup with S3 enabled only
		// succeeded after the object store confirmed the upload.
		if r.Remote != nil && r.Status == "succeeded" && r.RemoteStatus == "" {
			r.RemoteStatus = "succeeded"
		}
	}
	return r.Backup, nil
}
func (b *Backups) Create(ctx context.Context, actor string) (Backup, error) {
	if !b.mu.TryLock() {
		return Backup{}, auth.ErrConflict
	}
	defer b.mu.Unlock()
	p, err := b.Policy(ctx)
	if err != nil {
		return Backup{}, err
	}
	if _, err = b.key(); err != nil {
		return Backup{}, err
	}
	now := time.Now().UTC()
	v := Backup{ID: now.Format("20060102T150405Z") + "-" + auth.Random(), CreatedAt: now, Status: "running", Trigger: "manual"}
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
	if err = b.record(v); err != nil {
		return v, err
	}
	snapshot, err := b.snapshot(ctx, actor, v.ID, p.ExcludeHistory)
	v.Size = snapshot.Size
	if err != nil {
		v.Status = "failed"
		v.ErrorDetail = "本地快照创建失败"
		return v, errors.Join(err, b.record(v), b.reportManualFailure(ctx, actor, v.ID))
	}
	v.Status = "succeeded"
	if v.Remote != nil {
		v.RemoteStatus = "uploading"
		if err = b.record(v); err != nil {
			return v, err
		}
		if err = b.upload(ctx, v, p.S3); err != nil {
			v.RemoteStatus = "failed"
			v.ErrorDetail = "S3 上传未确认，请检查存储配置与网络"
			if reportErr := b.reportManualFailure(ctx, actor, v.ID); reportErr != nil {
				return v, errors.Join(err, b.record(v), reportErr)
			}
			slog.Warn("backup upload failed", "backup", v.ID, "error", err)
		} else {
			v.RemoteStatus = "succeeded"
		}
	}
	if recordErr := b.record(v); recordErr != nil {
		return v, errors.Join(err, recordErr)
	}
	if err = b.prune(ctx, p); err != nil {
		if actor == "" || ctx.Err() != nil {
			return v, err
		}
		// The archive and its record are durable. Report the cleanup failure
		// separately without marking this backup's S3 copy as failed.
		slog.Warn("retention after manual backup failed", "backup", v.ID, "error", err)
		if v.ErrorDetail != "" {
			v.ErrorDetail += "。"
		}
		v.ErrorDetail += "旧备份清理未完成，请检查存储状态和服务日志。"
	}
	return v, nil
}
func (b *Backups) reportManualFailure(ctx context.Context, actor, id string) error {
	if actor == "" {
		return nil
	}
	report, stop := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer stop()
	return b.store.AuditSystem(report, actor, "backup.manual.failed", id)
}
func (b *Backups) Delete(ctx context.Context, actor, id string) error {
	if !b.mu.TryLock() {
		return auth.ErrConflict
	}
	defer b.mu.Unlock()
	p, err := b.Policy(ctx)
	if err != nil {
		return err
	}
	return b.remove(ctx, actor, id, p)
}
func (b *Backups) remove(ctx context.Context, actor, id string, p BackupPolicy) error {
	v, err := b.readRecord(id)
	if err != nil {
		return err
	}
	pending, err := b.Pending()
	if err != nil {
		return err
	}
	if id == pending || v.Status == "running" {
		return auth.ErrConflict
	}
	if v.Remote != nil {
		if err = b.deleteRemote(ctx, v, p.S3); err != nil {
			return err
		}
	}
	if err = b.store.AuditSystem(ctx, actor, "backup.delete", id); err != nil {
		return err
	}
	if err = os.Remove(filepath.Join(b.dir, id+".backup")); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return os.Remove(filepath.Join(b.dir, id+".record"))
}
func (b *Backups) Download(id string) (*os.File, error) {
	v, err := b.readRecord(id)
	if err != nil {
		return nil, err
	}
	if v.Status != "succeeded" {
		return nil, auth.ErrConflict
	}
	path := filepath.Join(b.dir, id+".backup")
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, auth.ErrInvalid
	}
	return os.Open(path)
}
func (b *Backups) prune(ctx context.Context, p BackupPolicy) error {
	ctx, cancel := context.WithTimeout(ctx, backupPruneTimeout)
	defer cancel()
	list, scanErr := b.listRecords(ctx)
	if scanErr != nil && list == nil {
		return scanErr
	}
	pending, err := b.Pending()
	if err != nil {
		return err
	}
	var failures []error
	if _, err := b.readKey(); errors.Is(err, os.ErrNotExist) {
		encrypted, checkErr := b.hasEncryptedBackups()
		if checkErr != nil {
			return checkErr
		}
		if encrypted {
			return errMissingBackupKey
		}
	} else if err != nil {
		return err
	}
	localCopies, remoteCopies := 0, 0
	deadline, _ := ctx.Deadline()
	for _, v := range list {
		now := time.Now()
		// An S3 delete can time out at the same instant as this pass,
		// before the prune context's cancellation has been delivered.
		stopErr := ctx.Err()
		if stopErr == nil && !now.Before(deadline) {
			stopErr = context.DeadlineExceeded
		}
		if stopErr != nil {
			return errors.Join(scanErr, errors.Join(failures...), stopErr)
		}
		if v.ID == pending || v.Status == "running" || v.Status == "unreadable" {
			continue
		}
		if v.Status == "succeeded" {
			localCopies++
		}
		uploaded := v.Remote != nil && v.RemoteStatus == "succeeded"
		if uploaded {
			remoteCopies++
		}
		expired := p.RetentionDays > 0 && !now.Before(v.CreatedAt.Add(time.Duration(p.RetentionDays)*24*time.Hour))
		overLimit := p.MaxCopies > 0 && localCopies > p.MaxCopies && (!uploaded || remoteCopies > p.MaxCopies)
		if expired || overLimit {
			if err = b.remove(ctx, "", v.ID, p); err != nil {
				failures = append(failures, err)
			}
		}
	}
	return errors.Join(failures...)
}
func (b *Backups) Prune() error {
	if !b.mu.TryLock() {
		return auth.ErrConflict
	}
	defer b.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), backupPruneTimeout)
	defer cancel()
	p, err := b.Policy(ctx)
	if err != nil {
		return err
	}
	return b.prune(ctx, p)
}
