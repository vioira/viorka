package storage

import (
	"crypto/sha256"
	"database/sql"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/vioira/viorka/internal/monitoring"
)

func archiveTestInt(t *testing.T, db *sql.DB, query string) int64 {
	t.Helper()
	var n int64
	if err := db.QueryRowContext(t.Context(), query).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func archiveMemberID(n int) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(fmt.Sprintf("member-%d", n))))
}

// One recursive statement per member keeps both fixtures practical without a
// SQLite extension or PostgreSQL generate_series. Always include a zero-valued
// undirected component. Make each direction vary by member, hour and quota.
func seedArchiveHours(t *testing.T, s *Store, members int, edges bool) int64 {
	t.Helper()
	ctx := t.Context()
	start := memberTrafficCutoff(time.Now())
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, `UPDATE member_traffic_coverage SET enabled_at_ms=? WHERE id=1`, (start-7200)*1000+123); err != nil {
		t.Fatal(err)
	}
	for n := 1; n <= members; n++ {
		id := archiveMemberID(n)
		if _, err = tx.ExecContext(ctx, `INSERT INTO users(id,username,role,created_at,allocation_version)
			VALUES(?,?,'member','2024-01-01T00:00:00.000Z',1)`, id, fmt.Sprintf("archive-%d", n)); err != nil {
			t.Fatal(err)
		}
		if _, err = tx.ExecContext(ctx, `WITH RECURSIVE hours(i) AS (
			SELECT 0 UNION ALL SELECT i+1 FROM hours WHERE i+1<2160
		), kinds(kind) AS (VALUES ('subscription'),('relay'))
		INSERT INTO member_traffic_hourly
		SELECT ?,kind,CAST(? AS BIGINT)+i*3600,
		       1048576+((CAST(? AS BIGINT)*101+i*47+length(kind))%1048576),
		       8388608+((CAST(? AS BIGINT)*997+i*59+length(kind))%8388608),
		       0,0,0,1,0,0,CAST(? AS BIGINT)+i*3600+3599,0
		FROM hours CROSS JOIN kinds`, id, start, n, n, start); err != nil {
			t.Fatal(err)
		}
	}
	count := int64(members) * 4320
	if edges {
		// Preserve the distinction between an absent key, observed zero,
		// estimate rounded to zero, gap-only, and exact late settlement.
		id := archiveMemberID(1)
		if _, err = tx.ExecContext(ctx, `DELETE FROM member_traffic_hourly
			WHERE user_id=? AND kind='relay' AND hour_start<?`, id, start+8*3600); err != nil {
			t.Fatal(err)
		}
		count -= 8
		for _, r := range [][11]int64{
			// Offset, up, down, undirected, estimate, delayed, observed,
			// hasEstimate, hasGap, lastRecordedOffset, precedingGapHours.
			{-1, 3, 2, 1, 0, 0, 1, 0, 0, 3600, 0}, // cleanup backlog
			{0, 0, 0, 0, 0, 0, 1, 0, 0, 1, 0},
			{1, 0, 0, 0, 0, 0, 1, 1, 0, 3600, 0},
			{4, 0, 0, 0, 0, 0, 0, 0, 1, 20, 2},
			{5, math.MaxInt64, 0, 0, math.MaxInt64, 0, 1, 1, 0, 3699, 0},
			{6, 0, math.MaxInt64, 0, 0, math.MaxInt64, 1, 0, 1, 7, 0},
			{7, 1, 2, 9, 3, 8, 1, 1, 1, 7201, 0},
		} {
			h := start + r[0]*3600
			if _, err = tx.ExecContext(ctx, `INSERT INTO member_traffic_hourly
				VALUES(?,'relay',?,?,?,?,?,?,?,?,?,?,?)`,
				id, h, r[1], r[2], r[3], r[4], r[5], r[6], r[7], r[8], h+r[9], r[10]); err != nil {
				t.Fatal(err)
			}
			count++
		}
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	return count
}

// Compare all 13 columns without summing int64 counters, relying on a locale's
// string ordering or buffering the entire load fixture in the test process.
func archiveCompareMember(t *testing.T, src, dst *sql.DB, id, kind string) int64 {
	t.Helper()
	const query = `SELECT user_id,kind,hour_start,upload_bytes,download_bytes,undirected_bytes,
		estimated_bytes,delayed_bytes,has_observation,has_estimate,has_gap,last_recorded_at,preceding_gap_hours
		FROM member_traffic_hourly WHERE user_id=? AND kind=? ORDER BY hour_start`
	rows := func(db *sql.DB) *sql.Rows {
		r, err := db.QueryContext(t.Context(), query, id, kind)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	a := rows(src)
	defer a.Close()
	b := rows(dst)
	defer b.Close()
	read := func(r *sql.Rows) [11]int64 {
		var u, k string
		var v [11]int64
		if err := r.Scan(&u, &k, &v[0], &v[1], &v[2], &v[3], &v[4], &v[5], &v[6], &v[7], &v[8], &v[9], &v[10]); err != nil {
			t.Fatal(err)
		}
		if u != id || k != kind {
			t.Fatal("wrong traffic key")
		}
		return v
	}
	var count int64
	for a.Next() {
		if !b.Next() {
			t.Fatal("missing traffic hour", b.Err())
		}
		if want, got := read(a), read(b); want != got {
			t.Fatalf("traffic mismatch %s %s: want %v, got %v", id, kind, want, got)
		}
		count++
	}
	if b.Next() || a.Err() != nil || b.Err() != nil {
		t.Fatal("extra traffic hour or read error", a.Err(), b.Err())
	}
	return count
}

func archiveCheckExpanded(t *testing.T, s *Store, path string, members int, want, metrics int64) {
	t.Helper()
	if err := ExpandPackedSnapshot(t.Context(), path); err != nil {
		t.Fatal(err)
	}
	if err := ValidateBackupSnapshot(t.Context(), path); err != nil {
		t.Fatal(err)
	}
	db, err := snapshotDB(path, true)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if archiveTestInt(t, db, `SELECT count(*) FROM sqlite_schema WHERE name IN ('v3_meta','v3_hours')`) != 0 {
		t.Fatal("archive tables leaked into restored schema")
	}
	const coverage = `SELECT enabled_at_ms FROM member_traffic_coverage WHERE id=1`
	if archiveTestInt(t, db, coverage) != archiveTestInt(t, s.db, coverage) {
		t.Fatal("coverage timestamp changed")
	}
	if got := archiveTestInt(t, db, `SELECT count(*) FROM metrics_history`); got != metrics {
		t.Fatalf("got %d monitoring rows, want %d", got, metrics)
	}
	const count = `SELECT count(*) FROM member_traffic_hourly`
	if archiveTestInt(t, db, count) != want || archiveTestInt(t, s.db, count) != want {
		t.Fatalf("expected %d hours in source and restored snapshot", want)
	}
	var seen int64
	for i := 1; i <= members; i++ {
		for _, kind := range []string{"subscription", "relay"} {
			seen += archiveCompareMember(t, s.db, db, archiveMemberID(i), kind)
		}
	}
	if seen != want {
		t.Fatalf("compared %d of %d hours", seen, want)
	}
}

func archiveRejectDamage(t *testing.T, path, mutation string) {
	t.Helper()
	// Only the small fixture is copied. Corrupt the end so an incremental
	// decoder has an opportunity to write valid groups before it fails.
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	bad := filepath.Join(t.TempDir(), "damaged.db")
	if err = os.WriteFile(bad, data, 0600); err != nil {
		t.Fatal(err)
	}
	db, err := snapshotDB(bad, false)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	result, err := db.ExecContext(t.Context(), mutation)
	if err != nil {
		t.Fatal(err)
	}
	if affected, err := result.RowsAffected(); err != nil || affected != 1 {
		t.Fatal("mutation did not affect one group", affected, err)
	}
	before := archiveTestInt(t, db, `SELECT count(*) FROM v3_hours`)
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	if err = ExpandPackedSnapshot(t.Context(), bad); err == nil {
		t.Fatal("damaged archive accepted")
	}
	db, err = snapshotDB(bad, true)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if archiveTestInt(t, db, `SELECT count(*) FROM member_traffic_hourly`) != 0 ||
		archiveTestInt(t, db, `SELECT count(*) FROM sqlite_schema WHERE type='index' AND name='member_traffic_expiry'`) != 1 ||
		archiveTestInt(t, db, `SELECT count(*) FROM v3_hours`) != before ||
		archiveTestInt(t, db, `SELECT count(*) FROM v3_meta`) != 1 {
		t.Fatal("damaged archive left a partial restore")
	}
}

func TestTrafficDigestV3Compatibility(t *testing.T) {
	// Pre-optimization V3 digest for two rows with unequal UTF-8 string
	// lengths, distinct flags and the largest supported counter.
	d := trafficDigest{Hash: sha256.New()}
	d.add("会员", "subscription", packedHour{3600, math.MaxInt64, 12, 0, 10, 5, 1, 1, 0, 3701, 7})
	d.add("x", "relay", packedHour{7200, 11, 44, 22, 32, 5, 1, 0, 1, 7200, 100})
	if got := fmt.Sprintf("%x", d.Sum(nil)); got != "494caa1564ce58145603812e73f7fb8df77e65bdad8ae640f44fa95f047176cb" {
		t.Fatalf("incompatible V3 digest %s", got)
	}
}

func TestMemberTrafficArchive(t *testing.T) {
	ctx, s := t.Context(), testStore(t)
	metricNode(t, s, "n")
	now := time.Now().UTC().Truncate(30 * time.Second)
	if err := s.SaveTelemetryHistory(ctx, []monitoring.NodeHistory{historyFixture("n", now, 1)}, now); err != nil {
		t.Fatal(err)
	}
	// Exercise a zero-group archive, then cross both the source paging
	// boundary (4096 hours) and the decoder page boundary (128 groups).
	empty := filepath.Join(t.TempDir(), "empty.db")
	if err := s.BackupPacked(ctx, empty, true); err != nil {
		t.Fatal(err)
	}
	// Refuse unexpected index definitions instead of silently replacing them.
	db, err := snapshotDB(empty, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.ExecContext(ctx, `DROP INDEX member_traffic_expiry; CREATE INDEX member_traffic_expiry ON member_traffic_hourly(user_id)`); err != nil {
		t.Fatal(err)
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	if err = ExpandPackedSnapshot(ctx, empty); err == nil {
		t.Fatal("unexpected expiry index accepted")
	}
	empty = filepath.Join(t.TempDir(), "empty.db")
	if err = s.BackupPacked(ctx, empty, true); err != nil {
		t.Fatal(err)
	}
	archiveCheckExpanded(t, s, empty, 0, 0, 0)
	const members = 4
	want := seedArchiveHours(t, s, members, true)
	for _, exclude := range []bool{true, false} {
		t.Run(fmt.Sprintf("excludeMonitoring=%t", exclude), func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "packed.db")
			if err := s.BackupPacked(t.Context(), path, exclude); err != nil {
				t.Fatal(err)
			}
			if err := ValidateSnapshot(t.Context(), path); err == nil {
				t.Fatal("packed archive accepted as a normal SQLite snapshot")
			}
			db, err := snapshotDB(path, true)
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			if archiveTestInt(t, db, `SELECT count(*) FROM member_traffic_hourly`) != 0 ||
				archiveTestInt(t, db, `SELECT sum(n) FROM v3_hours`) != want ||
				archiveTestInt(t, db, `SELECT count(*) FROM v3_hours`) <= 128 ||
				archiveTestInt(t, db, `SELECT count(*) FROM v3_hours WHERE n NOT BETWEEN 1 AND 128 OR length(payload) NOT BETWEEN 1 AND 1888`) != 0 {
				t.Fatal("invalid packed group size or count")
			}
			if err = db.Close(); err != nil {
				t.Fatal(err)
			}
			var metrics int64 = 1
			if exclude {
				metrics = 0
				archiveRejectDamage(t, path, `UPDATE v3_hours SET payload=zeroblob(length(payload)) WHERE seq=(SELECT max(seq) FROM v3_hours)`)
				archiveRejectDamage(t, path, `DELETE FROM v3_hours WHERE seq=(SELECT max(seq) FROM v3_hours)`)
				archiveRejectDamage(t, path, `UPDATE v3_meta SET digest=zeroblob(32)`)
				archiveRejectDamage(t, path, `UPDATE member_traffic_coverage SET enabled_at_ms=enabled_at_ms+1 WHERE id=1`)
			}
			archiveCheckExpanded(t, s, path, members, want, metrics)
		})
	}
}

func TestMemberTrafficArchiveLoad(t *testing.T) {
	raw := os.Getenv("VIORKA_ARCHIVE_LOAD_MEMBERS")
	if raw == "" {
		t.Skip("set VIORKA_ARCHIVE_LOAD_MEMBERS to opt in to the large fixture")
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 1 || n > packedMaxRows/4320 {
		t.Fatalf("invalid VIORKA_ARCHIVE_LOAD_MEMBERS %q", raw)
	}
	s := testStore(t)
	if os.Getenv("VIORKA_STORAGE_TEST_DRIVER") == "postgres" && !s.postgres {
		t.Fatal("PostgreSQL fixture not active")
	}
	want := seedArchiveHours(t, s, n, false)
	path := filepath.Join(t.TempDir(), "load.db")
	start := time.Now()
	if err = s.BackupPacked(t.Context(), path, true); err != nil {
		t.Fatal(err)
	}
	stat, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("postgres=%t members=%d hours=%d packed_bytes=%d export=%v", s.postgres, n, want, stat.Size(), time.Since(start))
	start = time.Now()
	archiveCheckExpanded(t, s, path, n, want, 0)
	stat, err = os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("expanded_file_bytes=%d expand_validate_compare=%v", stat.Size(), time.Since(start))
}
