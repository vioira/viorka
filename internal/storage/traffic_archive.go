package storage

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/binary"
	"errors"
	"fmt"
	"hash"
	"math"
	"strings"

	"github.com/vioira/viorka/internal/settings"
)

// V3 is a private interchange format. Never install the packed DB as a live
// database. The online schema and its migration receipts stay unchanged.
const (
	packedPageRows = 4096
	groupMaxRows   = 128
	groupMaxBytes  = 1888
	packedMaxRows  = 24_000_000
	packedMaxID    = 1024
	expandedLimit  = int64(8) << 30
	archiveColumns = `user_id,kind,hour_start,upload_bytes,download_bytes,undirected_bytes,
		estimated_bytes,delayed_bytes,has_observation,has_estimate,has_gap,last_recorded_at,preceding_gap_hours`
)

var errPacked = errors.New("invalid packed member traffic")

// Numeric order is exactly archiveColumns after user_id and kind.
type packedHour [11]int64

func (h packedHour) encode(dst []byte) ([]byte, error) {
	for _, v := range h {
		if v < 0 {
			return nil, errPacked
		}
	}
	if h[0]%3600 != 0 || h[6] > 1 || h[7] > 1 || h[8] > 1 || h[9] < h[0] {
		return nil, errPacked
	}
	flags := h[6] | h[7]<<1 | h[8]<<2
	for _, v := range [...]int64{h[0] / 3600, h[1], h[2], h[3], h[4], h[5], flags, h[9] - h[0], h[10]} {
		dst = binary.AppendUvarint(dst, uint64(v))
	}
	return dst, nil
}

func decodePackedHour(src []byte) (packedHour, []byte, error) {
	var x [9]int64
	for i := range x {
		v, n := binary.Uvarint(src)
		if n <= 0 || v > math.MaxInt64 || (n > 1 && src[n-1] == 0) {
			return packedHour{}, nil, errPacked
		}
		x[i], src = int64(v), src[n:]
	}
	if x[0] > math.MaxInt64/3600 || x[6] > 7 || x[7] > math.MaxInt64-x[0]*3600 {
		return packedHour{}, nil, errPacked
	}
	t := x[0] * 3600
	return packedHour{t, x[1], x[2], x[3], x[4], x[5], x[6] & 1, (x[6] >> 1) & 1, x[6] >> 2, t + x[7], x[8]}, src, nil
}

// Keep a single row buffer for the lifetime of a snapshot. V3 hashes both
// string lengths, both strings and all eleven big-endian integers in that
// order, independently of the group boundaries and varint representation.
type trafficDigest struct {
	hash.Hash
	row []byte
}

func (d *trafficDigest) add(uid, kind string, h packedHour) {
	b := binary.BigEndian.AppendUint64(d.row[:0], uint64(len(uid)))
	b = binary.BigEndian.AppendUint64(b, uint64(len(kind)))
	b = append(b, uid...)
	b = append(b, kind...)
	for _, v := range h {
		b = binary.BigEndian.AppendUint64(b, uint64(v))
	}
	d.Write(b)
	d.row = b
}

type trafficGroup struct {
	uid, kind string
	n         int
	data      []byte
}

func checkArchiveColumns(ctx context.Context, src *sql.Tx) error {
	// Fail closed if a future migration adds a column the codec cannot preserve.
	schema, err := src.QueryContext(ctx, "SELECT * FROM member_traffic_hourly LIMIT 0")
	if err != nil {
		return err
	}
	names, err := schema.Columns()
	closeErr := schema.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	if strings.Join(names, ",") != strings.Join(strings.Fields(archiveColumns), "") {
		return errors.New("member traffic schema requires a new archive codec")
	}
	return nil
}

func packTraffic(ctx context.Context, src, dst *sql.Tx, read *int64) error {
	if err := checkArchiveColumns(ctx, src); err != nil {
		return err
	}
	// snapshotTables must run BEFORE creating these two tables.
	if _, err := dst.ExecContext(ctx, `CREATE TABLE v3_hours(
		seq INTEGER PRIMARY KEY, uid TEXT NOT NULL, kind TEXT NOT NULL,
		n INTEGER NOT NULL, payload BLOB NOT NULL) STRICT;
		CREATE TABLE v3_meta(id INTEGER PRIMARY KEY CHECK(id=1), version INTEGER NOT NULL,
		enabled_ms INTEGER NOT NULL, total INTEGER NOT NULL, groups_n INTEGER NOT NULL, digest BLOB NOT NULL) STRICT`); err != nil {
		return err
	}
	var expected, enabled int64
	if err := src.QueryRowContext(ctx, `SELECT enabled_at_ms,(SELECT count(*) FROM member_traffic_hourly)
		FROM member_traffic_coverage WHERE id=1`).Scan(&enabled, &expected); err != nil {
		return err
	}
	if expected < 0 || expected > packedMaxRows {
		return fmt.Errorf("%w: traffic archive exceeds %d rows", settings.ErrSnapshotTooLarge, packedMaxRows)
	}
	var g trafficGroup
	var total, seq int64
	defer func() { *read = total }()
	d := trafficDigest{Hash: sha256.New()}
	flush := func() error {
		if g.n == 0 {
			return nil
		}
		seq++
		if _, err := dst.ExecContext(ctx, `INSERT INTO v3_hours VALUES(?,?,?,?,?)`, seq, g.uid, g.kind, g.n, g.data); err != nil {
			return err
		}
		g.n, g.data = 0, g.data[:0]
		return nil
	}
	var buf [90]byte
	err := walkSnapshotHours(ctx, src, func(uid, kind string, h packedHour) error {
		if len(uid) > packedMaxID || (kind != "subscription" && kind != "relay") || total >= expected {
			return errPacked
		}
		data, err := h.encode(buf[:0])
		if err != nil {
			return err
		}
		if g.uid != uid || g.kind != kind || g.n == groupMaxRows || len(g.data)+len(data) > groupMaxBytes {
			if err = flush(); err != nil {
				return err
			}
		}
		g.uid, g.kind, g.n = uid, kind, g.n+1
		g.data = append(g.data, data...)
		d.add(uid, kind, h)
		total++
		return nil
	})
	if err != nil {
		return err
	}
	if total != expected {
		return errPacked
	}
	if err := flush(); err != nil {
		return err
	}
	_, err = dst.ExecContext(ctx, `INSERT INTO v3_meta VALUES(1,3,?,?,?,?)`, enabled, total, seq, d.Sum(nil))
	return err
}

// Use the connection owning the transaction. PRAGMA max_page_count is a
// connection setting, not a permanent limit on the restored live database.
func limitArchivePages(ctx context.Context, tx *sql.Tx, budget int64) error {
	var size, pages int64
	if err := tx.QueryRowContext(ctx, "PRAGMA page_size").Scan(&size); err != nil {
		return err
	}
	if size < 512 || size > 65536 || size&(size-1) != 0 {
		return errPacked
	}
	if err := tx.QueryRowContext(ctx, fmt.Sprintf("PRAGMA max_page_count=%d", budget/size)).Scan(&pages); err != nil {
		return err
	}
	if pages < 1 || pages > budget/size {
		return fmt.Errorf("%w: archive page limit exceeded", settings.ErrSnapshotTooLarge)
	}
	return nil
}

// Only for the empty hourly table of a private SQLite staging transaction.
// Input is ordered by member, not by expiry. Build the secondary index once
// after the load without relaxing primary keys, foreign keys or CHECKs.
// Fail closed on schema drift and never execute DDL from an archive.
func deferTrafficExpiry(ctx context.Context, tx *sql.Tx) (func() error, error) {
	const ddl = "CREATE INDEX member_traffic_expiry ON member_traffic_hourly(hour_start)"
	var definition string
	if err := tx.QueryRowContext(ctx, `SELECT sql FROM sqlite_schema
		WHERE type='index' AND name='member_traffic_expiry' AND tbl_name='member_traffic_hourly'`).Scan(&definition); err != nil {
		return nil, fmt.Errorf("read traffic expiry index: %w", err)
	}
	if definition != ddl {
		return nil, errors.New("unexpected member traffic expiry index")
	}
	if _, err := tx.ExecContext(ctx, "DROP INDEX member_traffic_expiry"); err != nil {
		return nil, err
	}
	return func() error {
		if _, err := tx.ExecContext(ctx, ddl); err != nil {
			return fmt.Errorf("rebuild traffic expiry index: %w", err)
		}
		return nil
	}, nil
}

// ExpandPackedSnapshot accepts only authenticated private V3 staging files.
// The caller MUST run ValidateBackupSnapshot before publication or restore.
func ExpandPackedSnapshot(ctx context.Context, path string) error {
	db, err := snapshotDB(path, false)
	if err != nil {
		return err
	}
	defer db.Close()
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = limitArchivePages(ctx, tx, expandedLimit); err != nil {
		return err
	}
	var check string
	if err = tx.QueryRowContext(ctx, "PRAGMA quick_check").Scan(&check); err != nil {
		return err
	}
	if check != "ok" {
		return errPacked
	}
	var expected, groups int64
	var digest []byte
	if err = tx.QueryRowContext(ctx, `SELECT total,groups_n,digest FROM v3_meta
		WHERE id=1 AND version=3 AND length(digest)=32 AND (SELECT count(*) FROM v3_meta)=1
		AND enabled_ms=(SELECT enabled_at_ms FROM member_traffic_coverage WHERE id=1)
		AND NOT EXISTS(SELECT 1 FROM member_traffic_hourly)
		AND groups_n=(SELECT count(*) FROM v3_hours)`).Scan(&expected, &groups, &digest); err != nil {
		return fmt.Errorf("read traffic manifest: %w", err)
	}
	if expected < 0 || expected > packedMaxRows || groups < 0 || groups > expected || expected > groups*groupMaxRows {
		return errPacked
	}
	d := trafficDigest{Hash: sha256.New()}
	var total, seq int64
	rebuild, err := deferTrafficExpiry(ctx, tx)
	if err != nil {
		return err
	}
	add, flush := standardHourWriter(ctx, tx)
	// Close the cursor before writing through the same SQLite connection.
	for seq < groups {
		page, err := readTrafficGroups(ctx, tx, seq)
		if err != nil {
			return err
		}
		if len(page) == 0 {
			return errPacked
		}
		for _, g := range page {
			seq++
			last := int64(-1)
			for i := 0; i < g.n; i++ {
				h, rest, err := decodePackedHour(g.data)
				if err != nil || h[0] <= last || total >= expected {
					return errPacked
				}
				last, g.data = h[0], rest
				d.add(g.uid, g.kind, h)
				if err = add(g.uid, g.kind, h); err != nil {
					return err
				}
				total++
			}
			if len(g.data) != 0 {
				return errPacked
			}
		}
	}
	if err = flush(); err != nil {
		return err
	}
	if total != expected || seq != groups || !bytes.Equal(d.Sum(nil), digest) {
		return errPacked
	}
	var actual int64
	if err = tx.QueryRowContext(ctx, "SELECT count(*) FROM member_traffic_hourly").Scan(&actual); err != nil {
		return err
	}
	if actual != expected {
		return errPacked
	}
	if _, err = tx.ExecContext(ctx, "DROP TABLE v3_hours; DROP TABLE v3_meta"); err != nil {
		return err
	}
	if err = rebuild(); err != nil {
		return err
	}
	return tx.Commit()
}

func readTrafficGroups(ctx context.Context, tx *sql.Tx, seq int64) ([]trafficGroup, error) {
	rows, err := tx.QueryContext(ctx, `SELECT seq,uid,kind,n,payload FROM v3_hours
		WHERE seq>? AND length(payload) BETWEEN 1 AND ? AND length(CAST(uid AS BLOB))<=?
		AND kind IN ('relay','subscription') AND n BETWEEN 1 AND ? ORDER BY seq LIMIT 128`,
		seq, groupMaxBytes, packedMaxID, groupMaxRows)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]trafficGroup, 0, 128)
	for rows.Next() {
		var g trafficGroup
		var id int64
		if err = rows.Scan(&id, &g.uid, &g.kind, &g.n, &g.data); err != nil {
			return nil, err
		}
		seq++
		if id != seq {
			return nil, errPacked
		}
		out = append(out, g)
	}
	return out, rows.Err()
}

// One source transaction and one database collation for all keyset pages.
// Only the private SQLite destination is modified as the page is consumed.
func walkSnapshotHours(ctx context.Context, src *sql.Tx, visit func(string, string, packedHour) error) error {
	first := true
	var prevUID, prevKind string
	var prevHour int64
	for {
		q := `SELECT ` + archiveColumns + ` FROM member_traffic_hourly`
		var args []any
		if !first {
			q += ` WHERE (user_id,kind,hour_start) > (?,?,?)`
			args = []any{prevUID, prevKind, prevHour}
		}
		rows, err := src.QueryContext(ctx, q+` ORDER BY user_id,kind,hour_start LIMIT ?`, append(args, packedPageRows)...)
		if err != nil {
			return err
		}
		read := 0
		err = func() error {
			defer rows.Close()
			// Scan into one set of destinations per page. The visitor receives
			// values, so advancing the cursor cannot mutate earlier groups.
			var uid, kind string
			var h packedHour
			fields := []any{&uid, &kind, &h[0], &h[1], &h[2], &h[3], &h[4], &h[5], &h[6], &h[7], &h[8], &h[9], &h[10]}
			for rows.Next() {
				if err := rows.Scan(fields...); err != nil {
					return err
				}
				if err := visit(uid, kind, h); err != nil {
					return err
				}
				prevUID, prevKind, prevHour = uid, kind, h[0]
				read++
				first = false
			}
			return rows.Err()
		}()
		if err != nil {
			return err
		}
		if read < packedPageRows {
			break
		}
	}
	return nil
}

// Ordinary logical backups and PostgreSQL recovery copies remain self-contained SQLite.
func copyStandardHours(ctx context.Context, src, dst *sql.Tx, read *int64) error {
	if err := checkArchiveColumns(ctx, src); err != nil {
		return err
	}
	add, flush := standardHourWriter(ctx, dst)
	if err := walkSnapshotHours(ctx, src, func(uid, kind string, h packedHour) error {
		*read++
		return add(uid, kind, h)
	}); err != nil {
		return err
	}
	return flush()
}

func standardHourWriter(ctx context.Context, tx *sql.Tx) (func(string, string, packedHour) error, func() error) {
	const tuple = "(?,?,?,?,?,?,?,?,?,?,?,?,?)"
	const rowsPerBatch = 64
	const prefix = `INSERT INTO member_traffic_hourly (` + archiveColumns + `) VALUES `
	fullBatch := prefix + strings.Repeat(tuple+",", rowsPerBatch-1) + tuple
	args := make([]any, 0, rowsPerBatch*13)
	flush := func() error {
		if len(args) == 0 {
			return nil
		}
		stmt := fullBatch
		if len(args) != cap(args) {
			stmt = prefix + strings.Repeat(tuple+",", len(args)/13-1) + tuple
		}
		if _, err := tx.ExecContext(ctx, stmt, args...); err != nil {
			return fmt.Errorf("restore packed traffic: %w", err)
		}
		args = args[:0]
		return nil
	}
	// Hours arrive grouped by member and quota. Reuse the two string
	// arguments instead of allocating new interface values for every hour.
	var uidArg, kindArg any
	add := func(uid, kind string, h packedHour) error {
		if uidArg != uid {
			uidArg = uid
		}
		if kindArg != kind {
			kindArg = kind
		}
		args = append(args, uidArg, kindArg)
		for _, v := range h {
			args = append(args, v)
		}
		if len(args) == cap(args) {
			return flush()
		}
		return nil
	}
	return add, flush
}
