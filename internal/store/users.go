package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5/pgconn"
)

// userStore implements UserStore using database/sql.
type userStore struct {
	pool *sql.DB
}

// NewUserStore wires the store to the connection pool.
func NewUserStore(pool *sql.DB) UserStore { return &userStore{pool: pool} }

func (s *userStore) Create(ctx context.Context, username, email, passwordHash string) (User, error) {
	var u User
	// RETURNING lets INSERT behave like a query: one round-trip, and we get
	// every column back (including defaults filled by the server).
	err := s.pool.QueryRowContext(ctx, `
		INSERT INTO users (username, email, password_hash)
		VALUES ($1, $2, $3)
		RETURNING id, username, email, password_hash, created_at`,
		username, email, passwordHash,
	).Scan(&u.ID, &u.Username, &u.Email, &u.PasswordHash, &u.CreatedAt)
	if err != nil {
		return User{}, classify(err)
	}
	return u, nil
}

// ByLogin finds a user by username OR email in a single query:
//
//	WHERE username = $1 OR email = $1
//
// One query, one lookup — no "check then act" race condition.
func (s *userStore) ByLogin(ctx context.Context, login string) (User, error) {
	var u User
	err := s.pool.QueryRowContext(ctx, `
		SELECT id, username, email, password_hash, created_at
		FROM users
		WHERE username = $1 OR email = $1
		LIMIT 1`,
		login,
	).Scan(&u.ID, &u.Username, &u.Email, &u.PasswordHash, &u.CreatedAt)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return User{}, ErrNotFound
		}
		return User{}, fmt.Errorf("find user by login: %w", err)
	}
	return u, nil
}

func (s *userStore) ByID(ctx context.Context, id int64) (User, error) {
	var u User
	err := s.pool.QueryRowContext(ctx, `
		SELECT id, username, email, password_hash, created_at
		FROM users WHERE id = $1`, id,
	).Scan(&u.ID, &u.Username, &u.Email, &u.PasswordHash, &u.CreatedAt)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return User{}, ErrNotFound
		}
		return User{}, fmt.Errorf("find user by id: %w", err)
	}
	return u, nil
}

// classify maps raw PostgreSQL driver errors onto our sentinel errors so
// handlers can translate them to HTTP status codes (409 Conflict, etc).
//
// errors.As unwraps until it finds *pgconn.PgError — then we read the
// SQLSTATE code, the machine-readable error class PostgreSQL defines.
func classify(err error) error {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		// 23505 = unique_violation (PostgreSQL SQLSTATE)
		if pgErr.Code == "23505" {
			return ErrDuplicate
		}
	}
	return err
}
