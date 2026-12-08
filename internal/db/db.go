// Package db owns the PostgreSQL connection pool and schema migrations.
package db

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	// The blank import registers the "pgx" driver with database/sql.
	// We use the *standard* database/sql interface rather than pgx-specific
	// APIs so this code would work with any PostgreSQL driver (lib/pq, etc).
	_ "github.com/jackc/pgx/v5/stdlib"
)

// Open creates the connection pool and verifies connectivity with retries.
//
// WHY THE RETRY LOOP? In `docker compose up`, containers start in parallel:
// the app can boot before PostgreSQL accepts connections. We retry with
// exponential backoff instead of crashing — this is one half of a
// "readiness" strategy (the other is the /readyz endpoint).
func Open(ctx context.Context, databaseURL string, maxConns int) (*sql.DB, error) {
	// "pgx" is the driver name registered by the blank import above.
	pool, err := sql.Open("pgx", databaseURL)
	if err != nil {
		return nil, fmt.Errorf("open database: %w", err)
	}

	// sql.Open is lazy — it opens NO connection until the first use. These
	// setters tune the pool Go maintains behind the scenes.
	//
	// CONNECTION POOLING: opening a TCP+TLS connection to PostgreSQL costs
	// ~10-100ms. A web server handling 1000 req/s cannot handshake every
	// request. Go keeps idle connections warm and hands them out concurrently
	// — every method on *sql.DB is safe for concurrent use.
	pool.SetMaxOpenConns(maxConns)            // hard cap
	pool.SetMaxIdleConns(maxConns / 2)        // warm connections kept alive
	pool.SetConnMaxIdleTime(5 * time.Minute)  // close idle ones (scales down)
	pool.SetConnMaxLifetime(30 * time.Minute) // recycle: avoids stale/infinite conns

	if err := pingWithRetry(ctx, pool); err != nil {
		pool.Close()
		return nil, err
	}
	return pool, nil
}

func pingWithRetry(ctx context.Context, pool *sql.DB) error {
	const maxWait = 30 * time.Second
	backoff := 250 * time.Millisecond
	deadline := time.Now().Add(maxWait)

	for {
		// PingContext honors ctx so shutdown cancels a stuck retry loop.
		pingCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
		err := pool.PingContext(pingCtx)
		cancel()
		if err == nil {
			return nil
		}

		if time.Now().After(deadline) || ctx.Err() != nil {
			return fmt.Errorf("database unreachable after retries: %w", err)
		}

		select {
		case <-ctx.Done():
			return fmt.Errorf("database wait cancelled: %w", ctx.Err())
		case <-time.After(backoff):
		}
		if backoff < 2*time.Second {
			backoff *= 2 // exponential: 250ms, 500ms, 1s, 2s, 2s ...
		}
	}
}

// Ping checks a single round-trip. Used by /readyz.
func Ping(ctx context.Context, pool *sql.DB) error {
	return pool.PingContext(ctx)
}
