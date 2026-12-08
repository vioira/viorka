package settings

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/vioira/viorka/internal/auth"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"

	"sync"
	"time"
)

const maxSnapshot = 256 << 20

var backupID = regexp.MustCompile(`^[0-9]{8}T[0-9]{6}Z-[a-f0-9]{64}$`)

type SnapshotStore interface {
	Backup(context.Context, string) error
	AuditSystem(context.Context, string, string, string) error
}
type Backup struct {
	ID           string     `json:"id"`
	CreatedAt    time.Time  `json:"created_at"`
	Size         int64      `json:"size"`
	Status       string     `json:"status"`
	Filename     string     `json:"filename"`
	RemoteStatus string     `json:"remote_status,omitempty"`
	ErrorDetail  string     `json:"error_detail,omitempty"`
	Trigger      string     `json:"trigger"`
	ExpiresAt    *time.Time `json:"expires_at"`
	Remote       *S3Config  `json:"-"`
}
type Backups struct {
	mu       sync.Mutex
	dir      string
	store    SnapshotStore
	validate func(context.Context, string) error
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
	b := &Backups{dir: dir, store: store, validate: validate}
	records, err := b.listRecords()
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
			record.ErrorDetail = "上传期间服务重启，请检查 S3 副本"
		case record.Status == "running":
			record.Status = "failed"
		case record.Remote != nil && record.Status == "failed" && record.RemoteStatus == "" && record.Size > 0:
			// Older records treated an upload failure as a local failure.
			info, statErr := os.Lstat(filepath.Join(dir, record.ID+".backup"))
			if statErr != nil || !info.Mode().IsRegular() || info.Size() != record.Size {
				continue
			}
			record.Status = "succeeded"
			record.RemoteStatus = "failed"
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
func (b *Backups) snapshot(ctx context.Context, actor, id string, excludeHistory bool) (Backup, error) {
	var e error
	raw := filepath.Join(b.dir, id+".sqlite")
	defer os.Remove(raw)
	if excludeHistory {
		store, ok := b.store.(interface {
			BackupWithoutHistory(context.Context, string) error
		})
		if !ok {
			return Backup{}, fmt.Errorf("snapshot history exclusion unavailable")
		}
		e = store.BackupWithoutHistory(ctx, raw)
	} else {
		e = b.store.Backup(ctx, raw)
	}
	if e != nil {
		return Backup{}, e
	}
	info, e := os.Stat(raw)
	if e != nil {
		return Backup{}, e
	}
	if info.Size() > maxSnapshot {
		return Backup{}, fmt.Errorf("snapshot exceeds size limit")
	}
	if e = b.validate(ctx, raw); e != nil {
		return Backup{}, e
	}
	in, e := os.Open(raw)
	if e != nil {
		return Backup{}, e
	}
	defer in.Close()
	aead, e := b.key()
	if e != nil {
		return Backup{}, e
	}
	path := filepath.Join(b.dir, id+".backup")
	if e = writePrivateFile(path, func(w io.Writer) error { return encryptBackup(ctx, w, in, aead, id) }); e != nil {
		return Backup{}, e
	}
	info, e = os.Stat(path)
	if e != nil {
		return Backup{}, e
	}
	if e = b.store.AuditSystem(ctx, actor, "backup.create", id); e != nil {
		os.Remove(path)
		return Backup{}, e
	}
	t, _ := time.Parse("20060102T150405Z", id[:16])
	return Backup{ID: id, CreatedAt: t, Size: info.Size()}, nil
}
func writePrivate(path string, data []byte) error {
	return writePrivateFile(path, func(w io.Writer) error { _, err := w.Write(data); return err })
}
func writePrivateFile(path string, write func(io.Writer) error) error {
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
	path := filepath.Join(b.dir, id+".backup")
	info, e := os.Lstat(path)
	if errors.Is(e, os.ErrNotExist) {
		return auth.ErrNotFound
	}
	if e != nil {
		return e
	}
	if !info.Mode().IsRegular() || info.Size() > maxArchive {
		return auth.ErrInvalid
	}
	in, e := os.Open(path)
	if e != nil {
		return e
	}
	defer in.Close()
	aead, e := b.readKey()
	if e != nil {
		return e
	}
	if e = writePrivateFile(target, func(w io.Writer) error { return decryptBackup(ctx, w, in, aead, id) }); e != nil {
		return e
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
	test := filepath.Join(b.dir, "validate-"+auth.Random()+".sqlite")
	defer os.Remove(test)
	if e := b.decrypt(ctx, id, test); e != nil {
		return e
	}
	if e := b.store.AuditSystem(ctx, actor, "backup.restore.schedule", id); e != nil {
		return e
	}
	data, _ := json.Marshal(id)
	return writePrivate(filepath.Join(b.dir, "restore.json"), data)
}
func (b *Backups) CancelRestore(ctx context.Context, actor string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if e := b.store.AuditSystem(ctx, actor, "backup.restore.cancel", ""); e != nil {
		return e
	}
	e := os.Remove(filepath.Join(b.dir, "restore.json"))
	if errors.Is(e, os.ErrNotExist) {
		return nil
	}
	return e
}

// ApplyPending is only called before opening the live database or accepting connections.
func (b *Backups) ApplyPending(ctx context.Context, path string, prepare func(context.Context, string) error, checkpoint func(context.Context, string) error) error {
	id, e := b.Pending()
	if e != nil || id == "" {
		return e
	}
	target := path + ".restoring-" + auth.Random()
	defer os.Remove(target)
	if e = b.decrypt(ctx, id, target); e != nil {
		return e
	}
	if e = prepare(ctx, target); e != nil {
		return e
	}
	if e = checkpoint(ctx, path); e != nil {
		return e
	}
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
		if e = os.Remove(path + ext); e != nil && !errors.Is(e, os.ErrNotExist) {
			return e
		}
	}
	if e = os.Rename(target, path); e != nil {
		return e
	}
	return os.Remove(filepath.Join(b.dir, "restore.json"))
}

// ApplyPendingDatabase restores a logical snapshot through a database transaction.
func (b *Backups) ApplyPendingDatabase(ctx context.Context, path string, prepare, restore func(context.Context, string) error) error {
	id, err := b.Pending()
	if err != nil || id == "" {
		return err
	}
	target := path + ".restoring-" + auth.Random()
	defer os.Remove(target)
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
