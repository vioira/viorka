package storage

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/vioira/viorka/migrations"
)

// PostgreSQL backups use the existing validated SQLite snapshot format. A
// repeatable-read transaction supplies one consistent view across all tables;
// SQLite constraints and schema checks remain part of every backup and restore.
func (s *Store) BackupWithoutHistory(ctx context.Context, path string) error {
	if err := s.flushSubscriptionAccess(ctx); err != nil {
		return err
	}
	return s.backupLogical(ctx, path, true)
}

func (s *Store) backupLogical(ctx context.Context, path string, excludeHistory bool) error {
	return s.exportLogical(ctx, path, excludeHistory, false)
}

// BackupPacked writes an intermediate file for the V3 writer only. Publication
// requires decryption, expansion and validation of the complete staging DB.
func (s *Store) BackupPacked(ctx context.Context, path string, excludeHistory bool) error {
	if err := s.flushSubscriptionAccess(ctx); err != nil {
		return err
	}
	return s.exportLogical(ctx, path, excludeHistory, true)
}

func (s *Store) exportLogical(ctx context.Context, path string, excludeHistory, packed bool) (err error) {
	if err = createSnapshotFile(path); err != nil {
		return err
	}
	defer func() {
		if err != nil {
			os.Remove(path)
		}
	}()
	snapshot, err := snapshotDB(path, false)
	if err != nil {
		return err
	}
	defer snapshot.Close()
	dest, err := snapshot.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer dest.Rollback()
	if packed {
		if err = limitArchivePages(ctx, dest, 1<<30); err != nil {
			return err
		}
	}
	if _, err = dest.ExecContext(ctx, `CREATE TABLE schema_migrations(version TEXT NOT NULL PRIMARY KEY,sha256 TEXT NOT NULL)`); err != nil {
		return err
	}
	files, err := migrations.Files.ReadDir(".")
	if err != nil {
		return err
	}
	for _, file := range files {
		data, e := migrations.Files.ReadFile(file.Name())
		if e != nil {
			return e
		}
		if _, err = dest.ExecContext(ctx, string(data)); err != nil {
			return err
		}
		hash := sha256.Sum256(data)
		if _, err = dest.ExecContext(ctx, `INSERT INTO schema_migrations VALUES(?,?)`, file.Name(), hex.EncodeToString(hash[:])); err != nil {
			return err
		}
	}
	tables, err := snapshotTables(ctx, dest)
	if err != nil {
		return err
	}
	// The only rows here are schema defaults; defer references until commit.
	if _, err = dest.ExecContext(ctx, `PRAGMA defer_foreign_keys=ON`); err != nil {
		return err
	}
	for _, table := range tables {
		if _, err = dest.ExecContext(ctx, `DELETE FROM `+quoteIdentifier(table)); err != nil {
			return err
		}
	}
	var rebuild func() error
	if !packed {
		rebuild, err = deferTrafficExpiry(ctx, dest)
		if err != nil {
			return err
		}
	}
	// The primary reader never uses the optional telemetry replica. A separate
	// mode=ro WAL connection keeps a logical export off SQLite's sole writer.
	pool := s.reader()
	if !s.postgres && s.archiveDB != "" {
		ro, e := snapshotDB(s.archiveDB, true)
		if e != nil {
			return e
		}
		defer ro.Close()
		if _, e = ro.ExecContext(ctx, "PRAGMA busy_timeout=5000"); e != nil {
			return e
		}
		pool = ro
	}
	source, err := pool.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return err
	}
	defer source.Rollback()
	if s.postgres {
		// Bound the cold count scan and larger non-hourly tables on this
		// export transaction only. Keep the normal lock and idle deadlines.
		if _, err = source.ExecContext(ctx, "SET LOCAL statement_timeout = '120s'"); err != nil {
			return fmt.Errorf("set export statement timeout: %w", err)
		}
	}
	for _, table := range tables {
		if excludeHistory {
			switch table {
			case "metrics_history", "metrics_history_old", "metrics_history_replay", "tcp_probe_history", "tcp_probe_history_old", "metric_ingest_checkpoints":
				continue
			}
		}
		started := time.Now()
		var rows int64
		if table == "member_traffic_hourly" {
			if packed {
				err = packTraffic(ctx, source, dest, &rows)
			} else {
				err = copyStandardHours(ctx, source, dest, &rows)
			}
		} else {
			err = copySnapshotTable(ctx, source, dest, table, &rows)
		}
		// Names come from the built-in snapshot schema. Never log query text,
		// row contents, connection strings or underlying driver errors.
		elapsed := time.Since(started)
		level := slog.LevelDebug
		if err != nil {
			level = slog.LevelWarn
		} else if elapsed >= time.Second {
			level = slog.LevelInfo
		}
		slog.Log(ctx, level, "backup table export", "table", table, "rows_read", rows, "elapsed_ms", elapsed.Milliseconds(), "failed", err != nil)
		if err != nil {
			return fmt.Errorf("snapshot table %s: %w", table, err)
		}
	}
	if err = source.Commit(); err != nil {
		return err
	}
	// Release the WAL reader / PostgreSQL transaction before sorting the index.
	if rebuild != nil {
		if err = rebuild(); err != nil {
			return err
		}
	}
	if err = dest.Commit(); err != nil {
		return err
	}
	if packed {
		return nil
	}
	return ValidateSnapshot(ctx, path)
}

func quoteIdentifier(value string) string { return `"` + strings.ReplaceAll(value, `"`, `""`) + `"` }

func snapshotTables(ctx context.Context, tx *sql.Tx) ([]string, error) {
	rows, err := tx.QueryContext(ctx, `SELECT name FROM sqlite_master WHERE type='table' AND name NOT LIKE 'sqlite_%' AND name!='schema_migrations' ORDER BY rowid`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var tables []string
	for rows.Next() {
		var table string
		if err = rows.Scan(&table); err != nil {
			return nil, err
		}
		tables = append(tables, table)
	}
	return tables, rows.Err()
}

func copySnapshotTable(ctx context.Context, source, dest *sql.Tx, table string, read *int64) error {
	rows, err := source.QueryContext(ctx, `SELECT * FROM `+quoteIdentifier(table))
	if err != nil {
		return err
	}
	defer rows.Close()
	columns, err := rows.Columns()
	if err != nil {
		return err
	}
	quoted := make([]string, len(columns))
	marks := make([]string, len(columns))
	values := make([]any, len(columns))
	pointers := make([]any, len(columns))
	for i, column := range columns {
		quoted[i] = quoteIdentifier(column)
		marks[i] = "?"
		pointers[i] = &values[i]
	}
	prefix := `INSERT INTO ` + quoteIdentifier(table) + ` (` + strings.Join(quoted, ",") + `) VALUES `
	tuple := "(" + strings.Join(marks, ",") + ")"
	var batch []any
	batchBytes := 0
	flush := func() error {
		if len(batch) == 0 {
			return nil
		}
		count := len(batch) / len(columns)
		_, err := dest.ExecContext(ctx, prefix+strings.TrimSuffix(strings.Repeat(tuple+",", count), ","), batch...)
		batch = batch[:0]
		batchBytes = 0
		return err
	}
	for rows.Next() {
		if err = rows.Scan(pointers...); err != nil {
			return err
		}
		*read++
		for _, value := range values {
			if b, ok := value.([]byte); ok {
				value = string(b)
			}
			if s, ok := value.(string); ok {
				batchBytes += len(s)
			}
			batch = append(batch, value)
		}
		if len(batch) >= len(columns)*100 || batchBytes >= 1<<20 {
			if err = flush(); err != nil {
				return err
			}
		}
	}
	if err = rows.Err(); err != nil {
		return err
	}
	return flush()
}

// RestorePostgresSnapshot runs only during startup after an administrator has
// scheduled a restore. All application tables change atomically; a consistent
// pre-restore snapshot is retained before any destructive statement is run.
func (s *Store) RestorePostgresSnapshot(ctx context.Context, path string) error {
	if !s.postgres {
		return fmt.Errorf("PostgreSQL restore requires a PostgreSQL store")
	}
	if err := ValidateSnapshot(ctx, path); err != nil {
		return err
	}
	before := s.localPath + ".before-restore-" + time.Now().UTC().Format("20060102T150405.000000000") + ".bak"
	if err := s.Backup(ctx, before); err != nil {
		return err
	}
	if err := PreserveRestoreRevocations(ctx, path, before); err != nil {
		return fmt.Errorf("preserve local revocations: %w", err)
	}
	snapshot, err := snapshotDB(path, false)
	if err != nil {
		return err
	}
	defer snapshot.Close()
	// Legacy SQLite archives can contain newly migrated columns without proofs.
	// Complete the private archive before replacing the PostgreSQL transaction.
	if err = (&Store{db: snapshot, engineKey: s.engineKey}).backfillExportMetadata(ctx); err != nil {
		return fmt.Errorf("initialize snapshot export metadata: %w", err)
	}
	source, err := snapshot.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer source.Rollback()
	tables, err := snapshotTables(ctx, source)
	if err != nil {
		return err
	}
	// Keep TRUNCATE, every COPY and identity repair on the one primary
	// writer. Never open a second connection or mix native and sql.Tx work.
	writer, err := s.db.Conn(ctx)
	if err != nil {
		return err
	}
	defer writer.Close()
	err = writer.Raw(func(raw any) error {
		conn, ok := raw.(*postgresConn)
		if !ok {
			return fmt.Errorf("PostgreSQL writer does not support COPY")
		}
		return pgx.BeginFunc(ctx, conn.Conn.Conn(), func(tx pgx.Tx) error {
			quoted := make([]string, len(tables))
			for i, table := range tables {
				quoted[i] = quoteIdentifier(table)
			}
			if _, err := tx.Exec(ctx, `TRUNCATE TABLE `+strings.Join(quoted, ",")+` RESTART IDENTITY`); err != nil {
				return err
			}
			for _, table := range tables {
				if err := restoreSnapshotTable(ctx, source, tx, table); err != nil {
					return fmt.Errorf("restore table %s: %w", table, err)
				}
			}
			_, err := tx.Exec(ctx, `SELECT setval(pg_get_serial_sequence('subscription_accesses','id'),coalesce((SELECT max(id) FROM subscription_accesses),0)+1,false)`)
			return err
		})
	})
	if err != nil {
		return err
	}
	for i := range s.webSessionGenerations {
		s.webSessionGenerations[i].Add(1)
	}
	for i := range s.agentSessionGenerations {
		s.agentSessionGenerations[i].Add(1)
	}
	s.agentUserAgent.policy.Store(nil)
	s.monitoringCache.alerts.Store(nil)
	s.monitoringCache.publication.Store(nil)
	s.monitoringCache.realtime.Store(nil)
	s.monitoringCache.probes.forget("")
	return nil
}

const (
	restoreBatchRows      = 16384
	restoreBatchTextBytes = 8 << 20
)

// Bound each COPY statement independently of the overall transaction. pgx
// encodes the current row before requesting the next one, so even a full
// history restore needs only one row of scan destinations plus its buffers.
func restoreSnapshotTable(ctx context.Context, source *sql.Tx, dest pgx.Tx, table string) error {
	rows, err := source.QueryContext(ctx, `SELECT * FROM `+quoteIdentifier(table))
	if err != nil {
		return err
	}
	defer rows.Close()
	columns, err := rows.Columns()
	if err != nil {
		return err
	}
	values, pointers := make([]any, len(columns)), make([]any, len(columns))
	for i := range values {
		pointers[i] = &values[i]
	}
	for rows.Next() {
		var count int64
		var textBytes int
		stream := pgx.CopyFromFunc(func() ([]any, error) {
			if count >= restoreBatchRows || textBytes >= restoreBatchTextBytes {
				return nil, nil
			}
			// The outer loop positioned the cursor on the first row.
			if count != 0 && !rows.Next() {
				return nil, rows.Err()
			}
			if err := rows.Scan(pointers...); err != nil {
				return nil, err
			}
			for _, v := range values {
				if text, ok := v.(string); ok {
					textBytes += len(text)
				}
			}
			count++
			return values, nil
		})
		copied, err := dest.CopyFrom(ctx, pgx.Identifier{table}, columns, stream)
		if err != nil {
			return err
		}
		if copied != count {
			return fmt.Errorf("COPY wrote %d of %d rows", copied, count)
		}
	}
	return rows.Err()
}
