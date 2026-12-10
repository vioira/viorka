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
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/vioira/viorka/internal/realtime"
	"github.com/vioira/viorka/migrations"
)

// OpenPostgres uses path only for private local keys and recovery artifacts.
// The connection URL is never used as a filename or included in errors.
func OpenPostgres(ctx context.Context, connectionURL, path string) (*Store, error) {
	return OpenPostgresWithReader(ctx, connectionURL, "", path)
}

// A dedicated pool on the primary handles current, permission-sensitive reads.
// Only historical monitoring queries may use a lagging replica.
func OpenPostgresWithReader(ctx context.Context, connectionURL, replicaURL, path string) (*Store, error) {
	db, err := postgresPool(connectionURL, false)
	if err != nil {
		return nil, err
	}
	success := false
	defer func() {
		if !success {
			db.Close()
		}
	}()
	if err = db.PingContext(ctx); err != nil {
		return nil, fmt.Errorf("connect PostgreSQL: %w", err)
	}
	var version int
	if err = db.QueryRowContext(ctx, `SHOW server_version_num`).Scan(&version); err != nil {
		return nil, err
	}
	if version < 160000 {
		return nil, fmt.Errorf("PostgreSQL 16 or newer is required")
	}
	absolute, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	if err = os.MkdirAll(filepath.Dir(absolute), 0700); err != nil {
		return nil, err
	}
	keyPath := absolute + ".engine-key"
	if _, err = os.Lstat(keyPath); os.IsNotExist(err) {
		if e := checkAllEncryptedTables(ctx, db, "SELECT to_regclass(?) IS NOT NULL"); e != nil {
			return nil, e
		}
	}
	key, err := loadEngineKey(keyPath)
	if err != nil {
		return nil, err
	}
	s := &Store{db: db, events: realtime.New(), engineKey: key, postgres: true, localPath: absolute}
	if err = s.migratePostgres(ctx); err != nil {
		return nil, err
	}
	if err = s.backfillExportMetadata(ctx); err != nil {
		return nil, fmt.Errorf("initialize export metadata: %w", err)
	}
	s.readPool, err = postgresPool(connectionURL, true)
	if err != nil {
		return nil, err
	}
	if replicaURL != "" {
		s.historyPool, err = postgresPool(replicaURL, true)
		if err == nil {
			err = s.historyPool.PingContext(ctx)
		}
		if err != nil {
			s.closeDatabases()
			return nil, fmt.Errorf("connect PostgreSQL history reader: %w", err)
		}
	}
	success = true
	return s, nil
}

func postgresPool(connectionURL string, readOnly bool) (*sql.DB, error) {
	u, err := url.Parse(connectionURL)
	if err != nil || (u.Scheme != "postgres" && u.Scheme != "postgresql") {
		return nil, fmt.Errorf("invalid PostgreSQL connection configuration")
	}
	query := u.Query()
	if query.Get("sslmode") == "" {
		query.Set("sslmode", "verify-full")
		u.RawQuery = query.Encode()
	}
	cfg, err := pgx.ParseConfig(u.String())
	if err != nil {
		return nil, fmt.Errorf("invalid PostgreSQL connection configuration")
	}
	cfg.ConnectTimeout = 5 * time.Second
	// The writer runs multi-statement migrations and queries with untyped parameters.
	cfg.DefaultQueryExecMode = pgx.QueryExecModeSimpleProtocol
	if readOnly {
		cfg.DefaultQueryExecMode = pgx.QueryExecModeCacheStatement
		cfg.StatementCacheCapacity = 128
		cfg.RuntimeParams["default_transaction_read_only"] = "on"
	}
	cfg.RuntimeParams["timezone"] = "UTC"
	cfg.RuntimeParams["statement_timeout"] = "30000"
	cfg.RuntimeParams["lock_timeout"] = "5000"
	cfg.RuntimeParams["idle_in_transaction_session_timeout"] = "30000"
	db := sql.OpenDB(postgresConnector{stdlib.GetConnector(*cfg)})
	connections := 1
	if readOnly {
		connections = 4
	}
	db.SetMaxOpenConns(connections)
	db.SetMaxIdleConns(connections)
	return db, nil
}

func (s *Store) reader() *sql.DB {
	if s.readPool != nil {
		return s.readPool
	}
	return s.db
}

func (s *Store) historyReader() *sql.DB {
	if s.historyPool != nil {
		return s.historyPool
	}
	return s.reader()
}

func (s *Store) closeDatabases() error {
	var err error
	if s.historyPool != nil {
		err = s.historyPool.Close()
	}
	if s.readPool != nil {
		err = errors.Join(err, s.readPool.Close())
	}
	return errors.Join(err, s.db.Close())
}

func (s *Store) migratePostgres(ctx context.Context) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// Concurrent initialization must never apply the same schema twice.
	if _, err = tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(763491120)`); err != nil {
		return err
	}
	var hasSchema bool
	if err = tx.QueryRowContext(ctx, `SELECT EXISTS(
		SELECT 1 FROM pg_catalog.pg_class
		WHERE relnamespace=current_schema()::regnamespace AND relname!='schema_migrations' AND relkind IN ('r','p','v','m','f','S')
	)`).Scan(&hasSchema); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS schema_migrations(version TEXT NOT NULL PRIMARY KEY,sha256 TEXT NOT NULL)`); err != nil {
		return err
	}
	files, err := migrations.PostgresFiles.ReadDir("postgres")
	if err != nil {
		return err
	}
	known := map[string]string{}
	for _, file := range files {
		data, err := migrations.PostgresFiles.ReadFile("postgres/" + file.Name())
		if err != nil {
			return err
		}
		hash := sha256.Sum256(data)
		known[file.Name()] = hex.EncodeToString(hash[:])
	}
	rows, err := tx.QueryContext(ctx, `SELECT version,sha256 FROM schema_migrations`)
	if err != nil {
		return err
	}
	applied := map[string]bool{}
	for rows.Next() {
		var version, hash string
		if err = rows.Scan(&version, &hash); err != nil {
			rows.Close()
			return err
		}
		if want, ok := known[version]; !ok || want != hash {
			rows.Close()
			return fmt.Errorf("unknown or modified PostgreSQL migration %s", version)
		}
		applied[version] = true
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	if hasSchema && len(applied) == 0 {
		return fmt.Errorf("PostgreSQL schema has no migration receipts; use a fresh schema or a snapshot from this schema")
	}
	for _, file := range files[:len(applied)] {
		if !applied[file.Name()] {
			return fmt.Errorf("PostgreSQL migration receipts are out of order: missing %s", file.Name())
		}
	}
	for _, file := range files[len(applied):] {
		data, err := migrations.PostgresFiles.ReadFile("postgres/" + file.Name())
		if err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, string(data)); err != nil {
			return fmt.Errorf("PostgreSQL migration %s: %w", file.Name(), err)
		}
		if _, err = tx.ExecContext(ctx, `INSERT INTO schema_migrations(version,sha256) VALUES(?,?)`, file.Name(), known[file.Name()]); err != nil {
			return err
		}
	}
	return tx.Commit()
}
