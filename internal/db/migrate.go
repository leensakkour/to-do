package db

import (
	"context"
	"database/sql"
	"fmt"
	"io/fs"
	"sort"
	"strings"
)

// schemaMigrations is our bookkeeping table: which migrations already ran.
// It's the simplest possible version of what tools like golang-migrate,
// Flyway or Alembic do. Because it lives in the SAME database as the data,
// migrations apply exactly once per environment.
const schemaMigrations = `
CREATE TABLE IF NOT EXISTS schema_migrations (
    version    TEXT        PRIMARY KEY,
    applied_at TIMESTAMPTZ NOT NULL DEFAULT now()
)`

// Migrate applies every unapplied *.sql file in fsys, each inside its own
// transaction, and returns how many were newly applied.
//
// TRANSACTIONAL MIGRATIONS: if statement 4 of a file fails, statements 1-3
// roll back too — the schema is never left half-migrated. (Exception: some
// statements like CREATE INDEX CONCURRENTLY can't run in a transaction;
// we don't use any of those.)
func Migrate(ctx context.Context, pool *sql.DB, fsys fs.FS) (int, error) {
	// IF NOT EXISTS makes this idempotent: safe on every boot.
	if _, err := pool.ExecContext(ctx, schemaMigrations); err != nil {
		return 0, fmt.Errorf("create schema_migrations: %w", err)
	}

	applied, err := appliedVersions(ctx, pool)
	if err != nil {
		return 0, err
	}

	files, err := migrationFiles(fsys)
	if err != nil {
		return 0, err
	}

	appliedNow := 0
	for _, f := range files {
		if applied[f] {
			continue // already ran in this database
		}

		// os.ReadFile-style: embed.FS implements io/fs.FS.
		body, err := fs.ReadFile(fsys, f)
		if err != nil {
			return appliedNow, fmt.Errorf("read migration %s: %w", f, err)
		}

		if err := applyOne(ctx, pool, f, string(body)); err != nil {
			return appliedNow, err
		}
		appliedNow++
	}
	return appliedNow, nil
}

func applyOne(ctx context.Context, pool *sql.DB, version, body string) error {
	// Tx = a transaction. QueryContext/ExecContext on the Tx run inside it;
	// tx.Commit() makes everything durable, tx.Rollback() undoes everything.
	// The deferred rollback is a no-op after a successful commit — a very
	// common Go idiom worth internalizing.
	tx, err := pool.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin migration %s: %w", version, err)
	}
	defer tx.Rollback() //nolint:errcheck // ignored after Commit

	if _, err := tx.ExecContext(ctx, body); err != nil {
		return fmt.Errorf("apply migration %s: %w", version, err)
	}

	if _, err := tx.ExecContext(ctx,
		`INSERT INTO schema_migrations (version, applied_at) VALUES ($1, now())`,
		version); err != nil {
		return fmt.Errorf("record migration %s: %w", version, err)
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit migration %s: %w", version, err)
	}
	return nil
}

func appliedVersions(ctx context.Context, pool *sql.DB) (map[string]bool, error) {
	rows, err := pool.QueryContext(ctx, `SELECT version FROM schema_migrations`)
	if err != nil {
		return nil, fmt.Errorf("list applied migrations: %w", err)
	}
	defer rows.Close() // rows must be closed; defer guarantees it on any return path

	out := map[string]bool{}
	for rows.Next() {
		var v string
		if err := rows.Scan(&v); err != nil {
			return nil, fmt.Errorf("scan version: %w", err)
		}
		out[v] = true
	}
	// rows.Err() surfaces errors that happen mid-iteration — easy to forget,
	// and forgetting silently drops rows. Always check it.
	return out, rows.Err()
}

func migrationFiles(fsys fs.FS) ([]string, error) {
	entries, err := fs.ReadDir(fsys, ".")
	if err != nil {
		return nil, fmt.Errorf("read migration dir: %w", err)
	}
	var files []string
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".sql") {
			files = append(files, e.Name())
		}
	}
	// Lexical order == creation order thanks to the 0001_, 0002_ prefixes.
	sort.Strings(files)
	if len(files) == 0 {
		return nil, fmt.Errorf("no .sql migrations found")
	}
	return files, nil
}

// AppliedCount reports how many migrations have run (used in logs/health).
func AppliedCount(ctx context.Context, pool *sql.DB) (int, error) {
	var n int
	err := pool.QueryRowContext(ctx, `SELECT count(*) FROM schema_migrations`).Scan(&n)
	return n, err
}
