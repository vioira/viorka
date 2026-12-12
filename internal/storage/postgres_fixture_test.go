package storage

import (
	"context"
	"database/sql"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/vioira/viorka/internal/auth"
)

// Like VIORKA_STORAGE_TEST_DRIVER, this is scoped to a non-parallel parent
// test. All its subtests and their cleanups finish before the template drops.
var postgresFixtureTemplate string

func postgresTemplateEnabled(t *testing.T) bool {
	t.Helper()
	switch os.Getenv("VIORKA_TEST_POSTGRES_TEMPLATE") {
	case "", "0":
		return false
	case "1":
		return true
	default:
		t.Fatal("VIORKA_TEST_POSTGRES_TEMPLATE must be 0 or 1")
		return false
	}
}

func postgresFixtureURL(t *testing.T, raw, database, schema string) string {
	t.Helper()
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal("invalid PostgreSQL test URL")
	}
	q := u.Query()
	if database != "" {
		// pgx gives query parameters precedence over the database in the path.
		q.Del("database")
		q.Del("dbname")
		u.Path = "/" + database
		u.RawPath = ""
	}
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	return u.String()
}

func TestPostgresFixtureURL(t *testing.T) {
	raw := "postgresql://localhost/admin?database=other&dbname=other&sslmode=require"
	got := postgresFixtureURL(t, raw, "clone", "public")
	if got != "postgresql://localhost/clone?search_path=public&sslmode=require" {
		t.Fatal("clone URL did not isolate the database or preserve connection options")
	}
}

func fixtureAdmin(t *testing.T) (*sql.DB, string) {
	t.Helper()
	raw := os.Getenv("VIORKA_TEST_POSTGRES")
	if raw == "" {
		t.Skip("VIORKA_TEST_POSTGRES is not set")
	}
	admin, err := sql.Open("pgx", raw)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := admin.Close(); err != nil {
			t.Error(err)
		}
	})
	return admin, raw
}

func logPostgresFixture(t *testing.T, mode, phase string, start time.Time) {
	t.Helper()
	elapsed := time.Since(start)
	t.Attr("fixture.postgres."+mode+"."+phase+"_ns", strconv.FormatInt(elapsed.Nanoseconds(), 10))
	t.Logf("postgres fixture %s %s %s", mode, phase, elapsed)
}

// Register DROP immediately after CREATE. The store cleanup registered by
// the caller runs first, even if a later assertion fails.
func postgresFixtureDDL(t *testing.T, admin *sql.DB, mode, create, drop string) {
	t.Helper()
	run := func(query string) error {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		_, err := admin.ExecContext(ctx, query)
		return err
	}
	start := time.Now()
	if err := run(create); err != nil {
		t.Fatal(err)
	}
	logPostgresFixture(t, mode, "create", start)
	t.Cleanup(func() {
		start := time.Now()
		if err := run(drop); err != nil {
			t.Error(err)
		}
		logPostgresFixture(t, mode, "drop", start)
	})
}

func startPostgresFixtureTemplate(t *testing.T) {
	t.Helper()
	admin, raw := fixtureAdmin(t)
	name := "viorka_template_" + auth.Random()[:24]
	quoted := quoteIdentifier(name)
	postgresFixtureDDL(t, admin, "template", "CREATE DATABASE "+quoted+" TEMPLATE template0", "DROP DATABASE "+quoted)
	start := time.Now()
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	s, err := OpenPostgres(ctx, postgresFixtureURL(t, raw, name, "public"), filepath.Join(t.TempDir(), "template"))
	if err != nil {
		t.Fatal(err)
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	logPostgresFixture(t, "template", "init", start)
	postgresFixtureTemplate = name
	t.Cleanup(func() { postgresFixtureTemplate = "" })
}

func newPostgresTestStoreWithReplica(t *testing.T, path, replicaURL string) *Store {
	t.Helper()
	admin, raw := fixtureAdmin(t)
	name := "viorka_test_" + auth.Random()[:24]
	quoted := quoteIdentifier(name)
	mode, database, schema := "schema", "", name
	if postgresFixtureTemplate != "" {
		mode, database, schema = "clone", name, "public"
		postgresFixtureDDL(t, admin, mode, "CREATE DATABASE "+quoted+" TEMPLATE "+quoteIdentifier(postgresFixtureTemplate), "DROP DATABASE "+quoted)
	} else {
		postgresFixtureDDL(t, admin, mode, "CREATE SCHEMA "+quoted, "DROP SCHEMA "+quoted+" CASCADE")
	}
	if replicaURL != "" {
		replicaURL = postgresFixtureURL(t, replicaURL, database, schema)
	}
	start := time.Now()
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	s, err := OpenPostgresWithReader(ctx, postgresFixtureURL(t, raw, database, schema), replicaURL, path)
	if err != nil {
		t.Fatal(err)
	}
	logPostgresFixture(t, mode, "init", start)
	t.Cleanup(func() {
		if err := s.Close(); err != nil {
			t.Error(err)
		}
	})
	return s
}

func TestPostgresTemplateIsolation(t *testing.T) {
	if !postgresTemplateEnabled(t) {
		t.Skip("requires VIORKA_TEST_POSTGRES_TEMPLATE=1")
	}
	startPostgresFixtureTemplate(t)
	newClone := func() *Store { return newPostgresTestStore(t, filepath.Join(t.TempDir(), "panel")) }
	a := newClone()
	cipher, err := a.sealEngine("engine", []byte("test"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = a.db.Exec("INSERT INTO users(id,username,role,created_at) VALUES('isolated','isolated','member','now'); UPDATE schema_migrations SET sha256='tampered'"); err != nil {
		t.Fatal(err)
	}
	if err = a.migratePostgres(t.Context()); err == nil {
		t.Fatal("accepted corrupted clone migration receipts")
	}
	b := newClone()
	var aDB, bDB string
	if err := a.db.QueryRow("SELECT current_database()").Scan(&aDB); err != nil {
		t.Fatal(err)
	}
	var changed bool
	if err := b.db.QueryRow("SELECT current_database(), EXISTS(SELECT 1 FROM users WHERE id='isolated') OR EXISTS(SELECT 1 FROM schema_migrations WHERE sha256='tampered')").Scan(&bDB, &changed); err != nil {
		t.Fatal(err)
	}
	if changed || aDB == bDB || bDB == postgresFixtureTemplate || aDB == postgresFixtureTemplate {
		t.Fatal("clones share database or rows")
	}
	if _, err := b.openEngine("engine", cipher); err == nil {
		t.Fatal("clones share encryption key")
	}
}
