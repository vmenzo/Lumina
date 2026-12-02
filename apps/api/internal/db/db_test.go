package db_test

import (
	"context"
	"strings"
	"sync"
	"testing"
	"testing/fstest"

	"github.com/jackc/pgx/v5/pgxpool"

	"lumina-imagehost/internal/db"
	"lumina-imagehost/internal/testutil"
	"lumina-imagehost/migrations"
)

func TestEmbeddedMigrationsAreSequential(t *testing.T) {
	files, err := db.LoadMigrations(migrations.FS)
	if err != nil {
		t.Fatal(err)
	}
	if len(files) == 0 {
		t.Fatal("no embedded migrations")
	}
	for i, f := range files {
		if f.Version != int64(i+1) {
			t.Fatalf("migration %d has version %d; versions must be 1..n without gaps", i, f.Version)
		}
		if len(f.Checksum) != 64 {
			t.Fatalf("bad checksum for %s: %q", f.Name, f.Checksum)
		}
	}
}

func TestLoadMigrationsRejectsBadFiles(t *testing.T) {
	cases := map[string]fstest.MapFS{
		"bad name":  {"1_init.sql": {Data: []byte("SELECT 1")}},
		"duplicate": {"0001_a.sql": {Data: []byte("SELECT 1")}, "0001_b.sql": {Data: []byte("SELECT 1")}},
		"zero":      {"0000_init.sql": {Data: []byte("SELECT 1")}},
	}
	for name, fsys := range cases {
		if _, err := db.LoadMigrations(fsys); err == nil {
			t.Errorf("%s: expected an error", name)
		}
	}
	files, err := db.LoadMigrations(fstest.MapFS{
		"0002_b.sql": {Data: []byte("SELECT 2")},
		"0001_a.sql": {Data: []byte("SELECT 1")},
		"README.md":  {Data: []byte("ignored")},
	})
	if err != nil || len(files) != 2 || files[0].Name != "a" || files[1].Version != 2 {
		t.Fatalf("unexpected load result %+v, %v", files, err)
	}
}

func versions(t *testing.T, pool *pgxpool.Pool) string {
	t.Helper()
	var out string
	if err := pool.QueryRow(context.Background(), `SELECT COALESCE(string_agg(version::text, ',' ORDER BY version), '') FROM schema_migrations`).Scan(&out); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestMigrateConcurrentAndIdempotent(t *testing.T) {
	pool := testutil.Database(t, false)
	ctx := context.Background()
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := db.Migrate(ctx, pool); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if err := db.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	files, _ := db.LoadMigrations(migrations.FS)
	var count int
	var checksum string
	// The checksum of the latest applied version, not MAX(checksum):
	// checksums are SHA-256 hex, so the lexicographic max is unrelated
	// to the newest file and the old comparison only passed by luck
	// with two files.
	if err := pool.QueryRow(ctx, `SELECT COUNT(*), (SELECT checksum FROM schema_migrations ORDER BY version DESC LIMIT 1) FROM schema_migrations`).Scan(&count, &checksum); err != nil {
		t.Fatal(err)
	}
	if count != len(files) || checksum != files[len(files)-1].Checksum {
		t.Fatalf("schema_migrations has %d rows (checksum %s), want %d", count, checksum, len(files))
	}
	var roles int
	if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM role_policies`).Scan(&roles); err != nil || roles != 4 {
		t.Fatalf("seed role policies: %d, %v", roles, err)
	}
}

func TestMigrateRollsBackFailedFile(t *testing.T) {
	pool := testutil.Database(t, false)
	ctx := context.Background()
	fsys := fstest.MapFS{
		"0001_first.sql":  {Data: []byte("CREATE TABLE mig_first (id INT);")},
		"0002_second.sql": {Data: []byte("CREATE TABLE mig_second (id INT); SELECT * FROM missing_table;")},
	}
	if err := db.MigrateFS(ctx, pool, fsys); err == nil {
		t.Fatal("migration with a failing file succeeded")
	}
	var firstExists, secondExists bool
	if err := pool.QueryRow(ctx, `SELECT to_regclass('mig_first') IS NOT NULL, to_regclass('mig_second') IS NOT NULL`).Scan(&firstExists, &secondExists); err != nil {
		t.Fatal(err)
	}
	if !firstExists || secondExists {
		t.Fatalf("first applied=%v, partial second survived=%v", firstExists, secondExists)
	}
	if got := versions(t, pool); got != "1" {
		t.Fatalf("recorded versions %q, want 1", got)
	}
	fsys["0002_second.sql"] = &fstest.MapFile{Data: []byte("CREATE TABLE mig_second (id INT);")}
	if err := db.MigrateFS(ctx, pool, fsys); err != nil {
		t.Fatalf("retry after fixing the file: %v", err)
	}
	if got := versions(t, pool); got != "1,2" {
		t.Fatalf("recorded versions %q, want 1,2", got)
	}
}

func TestMigrateRefusesModifiedUnknownOrOutOfOrderFiles(t *testing.T) {
	pool := testutil.Database(t, false)
	ctx := context.Background()
	base := fstest.MapFS{
		"0001_first.sql": {Data: []byte("CREATE TABLE mig_a (id INT);")},
		"0003_third.sql": {Data: []byte("CREATE TABLE mig_c (id INT);")},
	}
	if err := db.MigrateFS(ctx, pool, base); err != nil {
		t.Fatal(err)
	}

	modified := fstest.MapFS{
		"0001_first.sql": {Data: []byte("CREATE TABLE mig_a (id BIGINT);")},
		"0003_third.sql": base["0003_third.sql"],
	}
	if err := db.MigrateFS(ctx, pool, modified); err == nil || !strings.Contains(err.Error(), "modified") {
		t.Fatalf("modified applied file: got %v", err)
	}

	renamed := fstest.MapFS{
		"0001_renamed.sql": base["0001_first.sql"],
		"0003_third.sql":   base["0003_third.sql"],
	}
	if err := db.MigrateFS(ctx, pool, renamed); err == nil {
		t.Fatal("renamed applied file was accepted")
	}

	older := fstest.MapFS{"0001_first.sql": base["0001_first.sql"]}
	if err := db.MigrateFS(ctx, pool, older); err == nil || !strings.Contains(err.Error(), "newer release") {
		t.Fatalf("unknown applied version: got %v", err)
	}

	gap := fstest.MapFS{
		"0001_first.sql":  base["0001_first.sql"],
		"0002_second.sql": {Data: []byte("CREATE TABLE mig_b (id INT);")},
		"0003_third.sql":  base["0003_third.sql"],
	}
	if err := db.MigrateFS(ctx, pool, gap); err == nil || !strings.Contains(err.Error(), "in order") {
		t.Fatalf("out-of-order migration: got %v", err)
	}
	if got := versions(t, pool); got != "1,3" {
		t.Fatalf("recorded versions changed to %q", got)
	}
}
