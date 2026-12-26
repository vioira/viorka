package settings

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"sync"
	"sync/atomic"
	"time"

	"github.com/vioira/viorka/internal/auth"
)

const maxSnapshot = 256 << 20

var backupID = regexp.MustCompile(`^[0-9]{8}T[0-9]{6}Z-[a-f0-9]{64}$`)

type SnapshotStore interface {
	Backup(context.Context, string) error
	AuditSystem(context.Context, string, string, string) error
}
type Backup struct {
	ID             string     `json:"id"`
	CreatedAt      time.Time  `json:"created_at"`
	Size           int64      `json:"size"`
	Status         string     `json:"status"`
	Phase          string     `json:"phase,omitempty"`
	Filename       string     `json:"filename"`
	RemoteStatus   string     `json:"remote_status,omitempty"`
	ErrorCode      string     `json:"error_code,omitempty"`
	ErrorDetail    string     `json:"error_detail,omitempty"`
	CleanupWarning string     `json:"cleanup_warning,omitempty"`
	Trigger        string     `json:"trigger"`
	ExpiresAt      *time.Time `json:"expires_at"`
	Remote         *S3Config  `json:"-"`
}
type Backups struct {
	mu       sync.Mutex
	admit    sync.Mutex
	jobs     chan backupJob
	stopping <-chan struct{}
	done     chan struct{}
	active   atomic.Pointer[string]
	dir      string
	store    SnapshotStore
	validate func(context.Context, string) error
	expandV3 func(context.Context, string) error
	writeV3  bool
}

// The startup reader has no Store. Wire the same expansion function before
// startup and during normal operation. The format switch gates writes only.
func NewVersionedBackups(path string, store SnapshotStore, validate, expand func(context.Context, string) error, writeV3 bool) (*Backups, error) {
	if validate == nil || expand == nil {
		return nil, errors.New("backup validation and expansion are required")
	}
	b, err := NewBackups(path, store, validate)
	if err != nil {
		return nil, err
	}
	b.expandV3, b.writeV3 = expand, writeV3
	return b, nil
}

func NewBackups(path string, store SnapshotStore, validate func(context.Context, string) error) (*Backups, error) {
	dir := path + ".backups"
	if e := os.MkdirAll(dir, 0700); e != nil {
		return nil, e
	}
	info, e := os.Lstat(dir)
	if e != nil {
		return nil, e
	}
	if !info.IsDir() || info.Mode().Perm()&0077 != 0 {
		return nil, fmt.Errorf("backup directory must be private")
	}
	// Only the startup reader runs before the scheduler and HTTP handlers.
	if store == nil {
		if err := cleanBackupStaging(path); err != nil {
			slog.Warn("could not clean all abandoned backup files", "error", err)
		}
	}
	b := &Backups{dir: dir, store: store, validate: validate}
	records, err := b.listRecords(context.Background())
	if records == nil && err != nil {
		return nil, err
	}
	if err != nil {
		slog.Warn("some backup records could not be read", "error", err)
	}
	for _, record := range records {
		switch {
		case record.RemoteStatus == "uploading":
			record.RemoteStatus = "unknown"
			record.Phase = "completed"
			record.ErrorCode = "service_interrupted"
			record.ErrorDetail = "上传期间服务重启，请检查 S3 副本"
		case record.Status == "running":
			record.Status, record.Phase = "failed", "failed"
			record.ErrorCode, record.ErrorDetail = backupFailure(context.Canceled, record.Phase)
		case record.Remote != nil && record.Status == "failed" && record.RemoteStatus == "" && record.Size > 0:
			// Older records treated an upload failure as a local failure.
			info, statErr := os.Lstat(filepath.Join(dir, record.ID+".backup"))
			if statErr != nil || !info.Mode().IsRegular() || info.Size() != record.Size {
				continue
			}
			record.Status = "succeeded"
			record.Phase = "completed"
			record.RemoteStatus = "failed"
			record.ErrorCode = "upload_failed"
			record.ErrorDetail = "S3 上传未确认"
		default:
			continue
		}
		if err = b.record(record); err != nil {
			return nil, err
		}
	}
	return b, nil
}
func (b *Backups) key() (cipher.AEAD, error) {
	aead, err := b.readKey()
	if !errors.Is(err, os.ErrNotExist) {
		return aead, err
	}
	encrypted, err := b.hasEncryptedBackups()
	if err != nil {
		return nil, err
	}
	if encrypted {
		return nil, errMissingBackupKey
	}
	key := make([]byte, 32)
	if _, err = rand.Read(key); err != nil {
		return nil, err
	}
	if err = writePrivate(filepath.Join(b.dir, "encryption.key"), key); err != nil && !errors.Is(err, os.ErrExist) {
		return nil, err
	}
	return b.readKey()
}

var errMissingBackupKey = errors.New("backup encryption key missing; restore the matching encryption.key")

// Inspection and decryption never generate a key. A key can be initialized on
// the write path only when no backup archive or encrypted remote record exists.
func (b *Backups) hasEncryptedBackups() (bool, error) {
	entries, err := os.ReadDir(b.dir)
	if err != nil {
		return false, err
	}
	for _, entry := range entries {
		ext := filepath.Ext(entry.Name())
		switch ext {
		case ".backup":
			return true, nil
		case ".record":
			id := entry.Name()[:len(entry.Name())-len(ext)]
			if !backupID.MatchString(id) {
				continue
			}
			record, err := b.readRecordFile(id)
			if errors.Is(err, auth.ErrNotFound) {
				continue
			}
			if err != nil {
				return false, fmt.Errorf("cannot verify encrypted backup metadata for %s: %w", id, err)
			}
			if record.RemoteConfig != "" {
				return true, nil
			}
		}
	}
	return false, nil
}
func (b *Backups) readKey() (cipher.AEAD, error) {
	path := filepath.Join(b.dir, "encryption.key")
	info, e := os.Lstat(path)
	if e != nil {
		return nil, e
	}
	if !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 || info.Size() != 32 {
		return nil, fmt.Errorf("invalid backup key permissions")
	}
	key, e := os.ReadFile(path)
	if e != nil {
		return nil, e
	}
	if len(key) != 32 {
		return nil, fmt.Errorf("invalid backup key")
	}
	block, e := aes.NewCipher(key)
	if e != nil {
		return nil, e
	}
	return cipher.NewGCM(block)
}
func (b *Backups) snapshot(ctx context.Context, actor string, v *Backup, excludeHistory bool) (int64, error) {
	id := v.ID
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	started := time.Now()
	dir, e := os.MkdirTemp(b.dir, ".capture-")
	if e != nil {
		return 0, e
	}
	defer os.RemoveAll(dir)
	raw := filepath.Join(dir, id+".sqlite")
	if b.writeV3 {
		store, ok := b.store.(interface {
			BackupPacked(context.Context, string, bool) error
		})
		if !ok || b.expandV3 == nil {
			return 0, errors.New("packed snapshot unavailable")
		}
		e = store.BackupPacked(ctx, raw, excludeHistory)
	} else if excludeHistory {
		store, ok := b.store.(interface {
			BackupWithoutHistory(context.Context, string) error
		})
		if !ok {
			return 0, fmt.Errorf("snapshot history exclusion unavailable")
		}
		e = store.BackupWithoutHistory(ctx, raw)
	} else {
		e = b.store.Backup(ctx, raw)
	}
	if e != nil {
		return 0, e
	}
	info, e := os.Stat(raw)
	if e != nil {
		return 0, e
	}
	limit := int64(maxSnapshot)
	if b.writeV3 {
		limit = maxSnapshotV3
	}
	plainBytes := info.Size()
	if plainBytes > limit {
		return 0, fmt.Errorf("%w: %d > %d", ErrSnapshotTooLarge, plainBytes, limit)
	}
	if plainBytes*10 >= limit*8 {
		slog.Warn("backup nearing plaintext limit", "backup", id, "v3", b.writeV3, "bytes", plainBytes, "limit", limit)
	}
	if !b.writeV3 {
		if e = b.progress(v, "verifying"); e != nil {
			return 0, e
		}
		if e = b.validate(ctx, raw); e != nil {
			return 0, e
		}
	}
	if e = b.progress(v, "encrypting"); e != nil {
		return 0, e
	}
	aead, e := b.key()
	if e != nil {
		return 0, e
	}
	path := filepath.Join(b.dir, id+".backup")
	var verify func(string) error
	if b.writeV3 {
		// Exercise the real restore reader before the first visible link, record
		// success or upload. Reuse the private directory, not the live Store.
		verify = func(tmp string) error {
			if err := b.progress(v, "verifying"); err != nil {
				return err
			}
			if err := os.Remove(raw); err != nil {
				return err
			}
			check := filepath.Join(dir, "verify.sqlite")
			if err := b.decryptFile(ctx, id, tmp, check); err != nil {
				return err
			}
			expanded, err := os.Stat(check)
			if err != nil {
				return err
			}
			slog.Info("verified V3 snapshot", "backup", id, "packed_bytes", plainBytes, "expanded_bytes", expanded.Size(),
				"exclude_monitoring", excludeHistory, "elapsed_ms", time.Since(started).Milliseconds())
			return ctx.Err()
		}
	}
	write := func(w io.Writer) error {
		in, err := os.Open(raw)
		if err != nil {
			return err
		}
		defer in.Close()
		if b.writeV3 {
			return encryptBackupV3(ctx, w, in, aead, id, plainBytes)
		}
		return encryptBackup(ctx, w, in, aead, id)
	}
	if e = writePrivateChecked(path, write, verify); e != nil {
		return 0, e
	}
	info, e = os.Stat(path)
	if e != nil {
		return 0, e
	}
	if e = b.store.AuditSystem(ctx, actor, "backup.create", id); e != nil {
		os.Remove(path)
		return 0, e
	}
	return info.Size(), nil
}
func writePrivate(path string, data []byte) error {
	return writePrivateFile(path, func(w io.Writer) error { _, err := w.Write(data); return err })
}
func writePrivateFile(path string, write func(io.Writer) error) error {
	return writePrivateChecked(path, write, nil)
}

func writePrivateChecked(path string, write func(io.Writer) error, verify func(string) error) error {
	f, e := os.CreateTemp(filepath.Dir(path), ".pending-")
	if e != nil {
		return e
	}
	defer os.Remove(f.Name())
	if e = write(f); e == nil {
		e = f.Sync()
	}
	closeErr := f.Close()
	if e != nil {
		return e
	}
	if closeErr != nil {
		return closeErr
	}
	if verify != nil {
		if e = verify(f.Name()); e != nil {
			return fmt.Errorf("verify staged archive: %w", e)
		}
	}
	// Link atomically publishes the complete file without overwriting an existing target.
	if e = os.Link(f.Name(), path); e != nil {
		return e
	}
	dir, e := os.Open(filepath.Dir(path))
	if e != nil {
		return e
	}
	defer dir.Close()
	return dir.Sync()
}

func (b *Backups) decrypt(ctx context.Context, id, target string) error {
	if !backupID.MatchString(id) {
		return auth.ErrInvalid
	}
	return b.decryptFile(ctx, id, filepath.Join(b.dir, id+".backup"), target)
}

func (b *Backups) decryptFile(ctx context.Context, id, path, target string) error {
	info, e := os.Lstat(path)
	if errors.Is(e, os.ErrNotExist) {
		return auth.ErrNotFound
	}
	if e != nil {
		return e
	}
	if !info.Mode().IsRegular() || info.Size() > maxArchiveV3 {
		return auth.ErrInvalid
	}
	in, e := os.Open(path)
	if e != nil {
		return e
	}
	defer in.Close()
	var header [len(backupMagicV3)]byte
	if _, e = in.ReadAt(header[:], 0); e != nil {
		return auth.ErrInvalid
	}
	v3 := string(header[:]) == backupMagicV3
	if v3 {
		if b.expandV3 == nil {
			return auth.ErrInvalid
		}
	} else if info.Size() > maxArchive || (bytes.HasPrefix(header[:], []byte("VIORKA-BACKUP")) && string(header[:]) != backupMagic) {
		return auth.ErrInvalid
	}
	aead, e := b.readKey()
	if e != nil {
		return e
	}
	decode := decryptBackup
	if v3 {
		decode = decryptBackupV3
	}
	if e = writePrivateFile(target, func(w io.Writer) error { return decode(ctx, w, in, aead, id) }); e != nil {
		return e
	}
	if v3 {
		if e = b.expandV3(ctx, target); e != nil {
			os.Remove(target)
			return fmt.Errorf("expand packed backup: %w", e)
		}
	}
	if e = b.validate(ctx, target); e != nil {
		os.Remove(target)
		return e
	}
	return nil
}
func (b *Backups) Pending() (string, error) {
	data, e := os.ReadFile(filepath.Join(b.dir, "restore.json"))
	if errors.Is(e, os.ErrNotExist) {
		return "", nil
	}
	if e != nil {
		return "", e
	}
	var id string
	if e = json.Unmarshal(data, &id); e != nil {
		return "", e
	}
	if !backupID.MatchString(id) {
		return "", auth.ErrInvalid
	}
	return id, nil
}
func (b *Backups) PrepareRestore(ctx context.Context, actor, id string) error {
	if !b.mu.TryLock() {
		return auth.ErrConflict
	}
	defer b.mu.Unlock()
	if pending, e := b.Pending(); e != nil {
		return e
	} else if pending != "" {
		return auth.ErrConflict
	}
	dir, err := os.MkdirTemp(b.dir, ".capture-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	test := filepath.Join(dir, "verify.sqlite")
	if e := b.decrypt(ctx, id, test); e != nil {
		return e
	}
	if e := b.store.AuditSystem(ctx, actor, "backup.restore.schedule", id); e != nil {
		return e
	}
	data, _ := json.Marshal(id)
	if err := writePrivate(filepath.Join(b.dir, "restore.json"), data); err != nil {
		return err
	}
	b.notify()
	return nil
}
func (b *Backups) CancelRestore(ctx context.Context, actor string) error {
	if !b.mu.TryLock() {
		return auth.ErrConflict
	}
	defer b.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	if e := b.store.AuditSystem(ctx, actor, "backup.restore.cancel", ""); e != nil {
		return e
	}
	e := os.Remove(filepath.Join(b.dir, "restore.json"))
	if errors.Is(e, os.ErrNotExist) {
		return nil
	}
	if e == nil {
		b.notify()
	}
	return e
}

// ApplyPending is only called before opening the live database or accepting connections.
func (b *Backups) ApplyPending(ctx context.Context, path string, prepare func(context.Context, string) error, checkpoint func(context.Context, string) error) error {
	return b.ApplyPendingDatabase(ctx, path, prepare, func(ctx context.Context, target string) error {
		if err := checkpoint(ctx, path); err != nil {
			return err
		}
		return installSQLiteSnapshot(path, target)
	})
}

func installSQLiteSnapshot(path, target string) error {
	// Recovery copies include the WAL; no running process may own this database.
	suffix := ".before-restore-" + time.Now().UTC().Format("20060102T150405.000000000")
	for _, ext := range []string{"", "-wal", "-shm"} {
		source := path + ext
		info, e := os.Lstat(source)
		if errors.Is(e, os.ErrNotExist) {
			continue
		}
		if e != nil {
			return e
		}
		if !info.Mode().IsRegular() {
			return auth.ErrInvalid
		}
		if e = copyPrivate(source, path+suffix+ext); e != nil {
			return e
		}
	}
	for _, ext := range []string{"-wal", "-shm"} {
		if e := os.Remove(path + ext); e != nil && !errors.Is(e, os.ErrNotExist) {
			return e
		}
	}
	return os.Rename(target, path)
}

// ApplyPendingDatabase stages a private snapshot beside the live database.
// Clear the plan only after the SQLite rename or PostgreSQL commit succeeds.
func (b *Backups) ApplyPendingDatabase(ctx context.Context, path string, prepare, restore func(context.Context, string) error) error {
	id, err := b.Pending()
	if err != nil || id == "" {
		return err
	}
	dir, err := os.MkdirTemp(filepath.Dir(path), filepath.Base(path)+".restoring-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	target := filepath.Join(dir, "verify.sqlite")
	if err = b.decrypt(ctx, id, target); err != nil {
		return err
	}
	if err = prepare(ctx, target); err != nil {
		return err
	}
	if err = restore(ctx, target); err != nil {
		return err
	}
	return os.Remove(filepath.Join(b.dir, "restore.json"))
}

func copyPrivate(source, target string) error {
	in, e := os.Open(source)
	if e != nil {
		return e
	}
	defer in.Close()
	out, e := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if e != nil {
		return e
	}
	if _, e = io.Copy(out, in); e == nil {
		e = out.Sync()
	}
	closeErr := out.Close()
	if e != nil {
		os.Remove(target)
		return e
	}
	return closeErr
}
