package storage

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"github.com/vioira/viorka/internal/agentupdate"
	"github.com/vioira/viorka/internal/monitoring"
	"github.com/vioira/viorka/internal/realtime"
	"github.com/vioira/viorka/migrations"
	_ "modernc.org/sqlite"
)

type Store struct {
	agentUserAgent           agentUserAgentCache
	serviceMeters            monitoring.ServiceMeterReader
	overviewDrafts           draftProjectionCache[overviewDraftStats]
	serviceCounts            serviceCountsCache
	subscriptionRenders      subscriptionRenderCache
	subscriptionLogs         subscriptionAccessBuffer
	webSessionGenerations    [256]atomic.Uint64
	agentSessionGenerations  [256]atomic.Uint64
	sessionTouches           sessionTouchCache
	monitoringCache          monitoringCache
	engineReleaseResolver    atomic.Pointer[engineReleaseResolver]
	rolloutObserver          agentupdate.Observe
	certificateDir           string
	certificateScanTokenHash string
	certificateScanMu        sync.Mutex
	relayProbeCursor         atomic.Pointer[string]
	alertConfigMu            sync.Mutex
	alertReadings            alertReadingCache
	alertSending             sync.Map // Delivery ID -> attempt for each active worker (at most four).

	readPool, historyPool *sql.DB
	db                    *sql.DB
	events                *realtime.Hub
	engineKey             []byte
	postgres              bool
	localPath, archiveDB  string
}

func Open(ctx context.Context, path string) (*Store, error) {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	if err = os.MkdirAll(filepath.Dir(absolute), 0700); err != nil {
		return nil, err
	}
	if info, e := os.Lstat(absolute); e == nil && (!info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0) {
		return nil, fmt.Errorf("database must be a private regular file (0600)")
	}
	f, err := os.OpenFile(absolute, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err = f.Close(); err != nil {
		return nil, err
	}
	u := url.URL{Scheme: "file", Path: absolute}
	q := u.Query()
	q.Add("_pragma", "foreign_keys(1)")
	q.Add("_pragma", "busy_timeout(5000)")
	q.Add("_pragma", "journal_mode(WAL)")
	q.Add("_pragma", "synchronous(NORMAL)")
	q.Add("_pragma", "temp_store(MEMORY)")
	q.Add("_pragma", "cache_size(-16384)") // 16 MiB per connection
	u.RawQuery = q.Encode()
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if _, keyErr := os.Lstat(absolute + ".engine-key"); os.IsNotExist(keyErr) {
		if e := checkAllEncryptedTables(ctx, db, "SELECT EXISTS(SELECT 1 FROM sqlite_master WHERE type='table' AND name=?)"); e != nil {
			db.Close()
			return nil, e
		}
	}
	key, err := loadEngineKey(absolute + ".engine-key")
	if err != nil {
		db.Close()
		return nil, err
	}
	s := &Store{db: db, events: realtime.New(), engineKey: key, archiveDB: absolute}
	if err = s.migrate(ctx, absolute, true); err != nil {
		db.Close()
		return nil, err
	}
	if err = s.backfillExportMetadata(ctx); err != nil {
		db.Close()
		return nil, fmt.Errorf("initialize export metadata: %w", err)
	}
	return s, nil
}
func (s *Store) Close() error { return errors.Join(s.closeSubscriptionAccess(), s.closeDatabases()) }
func (s *Store) DriverName() string {
	if s.postgres {
		return "postgres"
	}
	return "sqlite"
}
func (s *Store) Ping(ctx context.Context) error { return s.db.PingContext(ctx) }
func stamp(t time.Time) string                  { return t.UTC().Format(time.RFC3339Nano) }

// Fixed-width UTC is used in comparisons, avoiding fractional-second ordering ambiguity.
func now() string           { return at(time.Now()) }
func at(t time.Time) string { return t.UTC().Format("2006-01-02T15:04:05.000000000Z") }
func (s *Store) migrate(ctx context.Context, path string, backupBeforeMigration bool) error {
	var hasReceipts, hasSchema bool
	if err := s.db.QueryRowContext(ctx, `SELECT
		EXISTS(SELECT 1 FROM sqlite_master WHERE type='table' AND name='schema_migrations'),
		EXISTS(SELECT 1 FROM sqlite_master WHERE name!='schema_migrations' AND name NOT GLOB 'sqlite_*')`).Scan(&hasReceipts, &hasSchema); err != nil {
		return err
	}
	if hasSchema && !hasReceipts {
		return fmt.Errorf("database schema has no migration receipts; use a fresh database or a snapshot from this schema")
	}

	if _, err := s.db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS schema_migrations(version TEXT NOT NULL PRIMARY KEY, sha256 TEXT NOT NULL)`); err != nil {
		return fmt.Errorf("migration metadata: %w", err)
	}
	files, err := migrations.Files.ReadDir(".")
	if err != nil {
		return err
	}
	known := map[string]string{}
	for _, f := range files {
		b, e := migrations.Files.ReadFile(f.Name())
		if e != nil {
			return e
		}
		h := sha256.Sum256(b)
		known[f.Name()] = hex.EncodeToString(h[:])
	}
	rows, err := s.db.QueryContext(ctx, `SELECT version,sha256 FROM schema_migrations`)
	if err != nil {
		return err
	}
	applied := map[string]bool{}
	for rows.Next() {
		var name, hash string
		if err = rows.Scan(&name, &hash); err != nil {
			rows.Close()
			return err
		}
		if want, ok := known[name]; !ok || want != hash {
			rows.Close()
			return fmt.Errorf("unknown or modified migration %s", name)
		}
		applied[name] = true
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	if hasSchema && len(applied) == 0 {
		return fmt.Errorf("database schema has no migration receipts; use a fresh database or a snapshot from this schema")
	}
	for _, file := range files[:len(applied)] {
		if !applied[file.Name()] {
			return fmt.Errorf("database migration receipts are out of order: missing %s", file.Name())
		}
	}
	if backupBeforeMigration && hasSchema && len(applied) < len(files) {
		if err = s.Backup(ctx, path+".before-"+time.Now().UTC().Format("20060102T150405.000000000")+".bak"); err != nil {
			return err
		}
	}
	for _, f := range files[len(applied):] {
		b, err := migrations.Files.ReadFile(f.Name())
		if err != nil {
			return err
		}
		tx, e := s.db.BeginTx(ctx, nil)
		if e != nil {
			return e
		}
		if _, e = tx.ExecContext(ctx, string(b)); e == nil {
			_, e = tx.ExecContext(ctx, `INSERT INTO schema_migrations VALUES(?,?)`, f.Name(), known[f.Name()])
		}
		if e != nil {
			tx.Rollback()
			return fmt.Errorf("migration %s: %w", f.Name(), e)
		}
		if e = tx.Commit(); e != nil {
			return e
		}
	}
	return nil
}

// Backup uses SQLite's consistent online snapshot; the target must not already exist.
func (s *Store) Backup(ctx context.Context, path string) error {
	if err := s.flushSubscriptionAccess(ctx); err != nil {
		return err
	}
	if s.postgres {
		return s.backupLogical(ctx, path, false)
	}
	if err := createSnapshotFile(path); err != nil {
		return err
	}
	if _, err := s.db.ExecContext(ctx, `VACUUM INTO ?`, path); err != nil {
		os.Remove(path)
		return fmt.Errorf("backup: %w", err)
	}
	return nil
}

// VACUUM INTO accepts an empty file. Reserve it exclusively with private
// permissions before SQLite writes any plaintext, even on interrupted exports.
func createSnapshotFile(path string) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
	if err != nil {
		return fmt.Errorf("create private snapshot: %w", err)
	}
	if err = f.Close(); err != nil {
		os.Remove(path)
		return err
	}
	return nil
}
