package db

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"lumina-imagehost/migrations"
)

// migrationLockKey is the pg_advisory_lock key that serializes Migrate
// across the API and worker processes, which both migrate on startup.
const migrationLockKey int64 = 734176321

var migrationFileRe = regexp.MustCompile(`^(\d{4})_([a-z0-9_]+)\.sql$`)

// Migration is one embedded schema migration file.
type Migration struct {
	Version  int64
	Name     string
	Checksum string
	SQL      string
}

// LoadMigrations reads NNNN_name.sql files from fsys in version order.
// Any other file name, or two files with the same version, is an error.
func LoadMigrations(fsys fs.FS) ([]Migration, error) {
	entries, err := fs.ReadDir(fsys, ".")
	if err != nil {
		return nil, fmt.Errorf("read migrations: %w", err)
	}
	var out []Migration
	seen := map[int64]string{}
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		m := migrationFileRe.FindStringSubmatch(e.Name())
		if m == nil {
			if strings.HasSuffix(e.Name(), ".sql") {
				return nil, fmt.Errorf("migration file %q does not match NNNN_name.sql", e.Name())
			}
			continue
		}
		version, _ := strconv.ParseInt(m[1], 10, 64)
		if version <= 0 {
			return nil, fmt.Errorf("migration file %q: version must start at 0001", e.Name())
		}
		if prev, dup := seen[version]; dup {
			return nil, fmt.Errorf("migration files %q and %q share version %d", prev, e.Name(), version)
		}
		seen[version] = e.Name()
		raw, err := fs.ReadFile(fsys, e.Name())
		if err != nil {
			return nil, fmt.Errorf("read migration %s: %w", e.Name(), err)
		}
		sum := sha256.Sum256(raw)
		out = append(out, Migration{Version: version, Name: m[2], Checksum: hex.EncodeToString(sum[:]), SQL: string(raw)})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Version < out[j].Version })
	return out, nil
}

// Migrate applies the embedded migrations that the database has not seen
// yet. See MigrateFS.
func Migrate(ctx context.Context, pool *pgxpool.Pool) error {
	return MigrateFS(ctx, pool, migrations.FS)
}

// MigrateFS brings the schema up to date with the migrations in fsys.
//
//   - API and worker startup are serialized with a session advisory lock.
//   - Every applied file is recorded in schema_migrations with the SHA-256
//     of its contents. An applied file whose checksum or name changed, an
//     applied version this binary does not know (the database was migrated
//     by a newer release), or a pending version older than the newest
//     applied one is a hard error: the process must not start against a
//     schema it cannot vouch for.
//   - Each pending file runs in its own transaction together with its
//     schema_migrations row, so a failed file leaves no partial schema and
//     is retried on the next start.
//
// Applied migration files are immutable; schema changes go in a new file.
func MigrateFS(ctx context.Context, pool *pgxpool.Pool, fsys fs.FS) error {
	files, err := LoadMigrations(fsys)
	if err != nil {
		return err
	}
	if len(files) == 0 {
		return errors.New("no migrations found")
	}

	ctx, cancel := context.WithTimeout(ctx, 120*time.Second)
	defer cancel()

	conn, err := pool.Acquire(ctx)
	if err != nil {
		return fmt.Errorf("acquire migration connection: %w", err)
	}
	defer conn.Release()
	if _, err := conn.Exec(ctx, `SELECT pg_advisory_lock($1)`, migrationLockKey); err != nil {
		return fmt.Errorf("lock migrations: %w", err)
	}
	defer func() {
		_, _ = conn.Exec(context.Background(), `SELECT pg_advisory_unlock($1)`, migrationLockKey)
	}()

	if _, err := conn.Exec(ctx, `
		CREATE TABLE IF NOT EXISTS schema_migrations (
			version    BIGINT PRIMARY KEY,
			name       TEXT NOT NULL,
			checksum   CHAR(64) NOT NULL,
			applied_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
		)`); err != nil {
		return fmt.Errorf("create schema_migrations: %w", err)
	}

	type appliedRow struct{ name, checksum string }
	applied := map[int64]appliedRow{}
	var maxApplied int64
	rows, err := conn.Query(ctx, `SELECT version, name, checksum FROM schema_migrations ORDER BY version`)
	if err != nil {
		return fmt.Errorf("read schema_migrations: %w", err)
	}
	for rows.Next() {
		var v int64
		var r appliedRow
		if err := rows.Scan(&v, &r.name, &r.checksum); err != nil {
			rows.Close()
			return fmt.Errorf("read schema_migrations: %w", err)
		}
		applied[v] = r
		maxApplied = v
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return fmt.Errorf("read schema_migrations: %w", err)
	}

	known := map[int64]bool{}
	for _, f := range files {
		known[f.Version] = true
		if r, ok := applied[f.Version]; ok {
			if r.checksum != f.Checksum || r.name != f.Name {
				return fmt.Errorf("migration %04d_%s.sql was modified after it was applied (recorded %04d_%s.sql sha256 %s, embedded sha256 %s); restore the original file and add a new migration instead",
					f.Version, f.Name, f.Version, r.name, r.checksum, f.Checksum)
			}
		}
	}
	for v, r := range applied {
		if !known[v] {
			return fmt.Errorf("database has migration %04d_%s.sql applied, which this binary does not contain; it was migrated by a newer release", v, r.name)
		}
	}

	for _, f := range files {
		if _, ok := applied[f.Version]; ok {
			continue
		}
		if f.Version < maxApplied {
			return fmt.Errorf("migration %04d_%s.sql is older than the newest applied migration %04d; migrations must be added in order", f.Version, f.Name, maxApplied)
		}
		if err := applyMigration(ctx, conn.Conn(), f); err != nil {
			return err
		}
		log.Printf("[migrate] applied %04d_%s.sql", f.Version, f.Name)
	}
	return nil
}

func applyMigration(ctx context.Context, conn *pgx.Conn, f Migration) error {
	tx, err := conn.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin migration %04d_%s.sql: %w", f.Version, f.Name, err)
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, f.SQL); err != nil {
		return fmt.Errorf("apply migration %04d_%s.sql: %w", f.Version, f.Name, err)
	}
	if _, err := tx.Exec(ctx, `INSERT INTO schema_migrations (version, name, checksum) VALUES ($1, $2, $3)`, f.Version, f.Name, f.Checksum); err != nil {
		return fmt.Errorf("record migration %04d_%s.sql: %w", f.Version, f.Name, err)
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit migration %04d_%s.sql: %w", f.Version, f.Name, err)
	}
	return nil
}
