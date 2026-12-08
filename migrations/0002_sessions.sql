-- 0002_sessions.sql — server-side login sessions.
--
-- WHY SERVER-SIDE SESSIONS (not JWT)?  The login token is a random string
-- the user's browser stores in a cookie. We store only its HASH here:
--   * A database leak does NOT hand out live cookies (like password hashes).
--   * We can invalidate a session instantly (DELETE the row) — try doing
--     that with a self-contained JWT before it expires.

CREATE TABLE sessions (
    id         BIGSERIAL    PRIMARY KEY,
    -- BYTEA = raw bytes. SHA-256 of the cookie token (base64 is reversible).
    token_hash BYTEA        NOT NULL,
    user_id    BIGINT       NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    expires_at TIMESTAMPTZ  NOT NULL,
    created_at TIMESTAMPTZ  NOT NULL DEFAULT now(),
    user_agent TEXT         NOT NULL DEFAULT '',

    CONSTRAINT sessions_token_hash_key UNIQUE (token_hash)
);

-- Login lookup: WHERE user_id = ? AND expires_at > now()
CREATE INDEX sessions_user_idx  ON sessions (user_id);
-- A background job (or lazily on login) cleans expired rows:
--   DELETE FROM sessions WHERE expires_at < now();
CREATE INDEX sessions_expiry_idx ON sessions (expires_at);
