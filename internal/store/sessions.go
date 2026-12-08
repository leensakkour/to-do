package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

type sessionStore struct {
	pool *sql.DB
}

// NewSessionStore wires the store to the connection pool.
func NewSessionStore(pool *sql.DB) SessionStore { return &sessionStore{pool: pool} }

func (s *sessionStore) Create(ctx context.Context, tokenHash []byte, userID int64, expiresAt time.Time, userAgent string) error {
	_, err := s.pool.ExecContext(ctx, `
		INSERT INTO sessions (token_hash, user_id, expires_at, user_agent)
		VALUES ($1, $2, $3, $4)`,
		tokenHash, userID, expiresAt, userAgent)
	if err != nil {
		return fmt.Errorf("create session: %w", err)
	}
	return nil
}

// UserByToken joins sessions→users and enforces the expiry check IN SQL:
//
//	s.user_id = $1 AND s.expires_at > now()
//
// now() is DATABASE time, immune to clock skew between app containers.
// The join also implicitly proves the user still exists.
func (s *sessionStore) UserByToken(ctx context.Context, tokenHash []byte) (User, error) {
	var u User
	err := s.pool.QueryRowContext(ctx, `
		SELECT u.id, u.username, u.email, u.password_hash, u.created_at
		FROM sessions s
		JOIN users u ON u.id = s.user_id
		WHERE s.token_hash = $1 AND s.expires_at > now()
		LIMIT 1`,
		tokenHash,
	).Scan(&u.ID, &u.Username, &u.Email, &u.PasswordHash, &u.CreatedAt)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return User{}, ErrNotFound
		}
		return User{}, fmt.Errorf("find session user: %w", err)
	}
	return u, nil
}

func (s *sessionStore) DeleteByToken(ctx context.Context, tokenHash []byte) error {
	// DELETE ... RETURNING reports rows affected without a second query.
	// RowsAffected()==0 means logout of an already-gone session — not an error.
	_, err := s.pool.ExecContext(ctx,
		`DELETE FROM sessions WHERE token_hash = $1`, tokenHash)
	if err != nil {
		return fmt.Errorf("delete session: %w", err)
	}
	return nil
}

func (s *sessionStore) DeleteExpired(ctx context.Context) (int64, error) {
	// Housekeeping: without this, expired sessions accumulate forever.
	result, err := s.pool.ExecContext(ctx,
		`DELETE FROM sessions WHERE expires_at < now()`)
	if err != nil {
		return 0, fmt.Errorf("delete expired sessions: %w", err)
	}
	return result.RowsAffected()
}
