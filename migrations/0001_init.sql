-- 0001_init.sql — application schema.
--
-- TYPES, EXPLAINED:
--   BIGSERIAL      auto-incrementing 64-bit integer (like other DBs' BIGINT AUTO_INCREMENT)
--   TIMESTAMPTZ    timestamp WITH time zone. ALWAYS store UTC; convert only for display.
--                  Plain TIMESTAMP loses the zone and causes daylight-saving bugs.
--   VARCHAR(n)     bounded text — the CHECK gives early feedback on bad input
--   BOOLEAN        a real boolean, not a 0/1 integer
--   CHECK          data integrity enforced by the database, not just the app

CREATE TABLE users (
    id            BIGSERIAL    PRIMARY KEY,
    username      VARCHAR(50)  NOT NULL,
    email         VARCHAR(255) NOT NULL,
    -- bcrypt output: 60 chars. Text so it stays readable/portable.
    password_hash TEXT         NOT NULL,
    created_at    TIMESTAMPTZ  NOT NULL DEFAULT now(),
    -- UNIQUE constraints automatically create an index (fast lookups) AND
    -- reject duplicates. Business rule enforced at the lowest layer.
    CONSTRAINT users_username_key UNIQUE (username),
    CONSTRAINT users_email_key    UNIQUE (email)
);

CREATE TABLE tasks (
    id           BIGSERIAL    PRIMARY KEY,
    -- ON DELETE CASCADE: deleting a user removes their tasks.
    -- Referential integrity: impossible to have an orphaned task.
    user_id      BIGINT       NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    title        VARCHAR(200) NOT NULL,
    description  TEXT         NOT NULL DEFAULT '',
    -- 1=Low 2=Medium 3=High 4=Urgent (integer sorts numerically, unlike text)
    priority     SMALLINT     NOT NULL DEFAULT 2,
    -- NULL means "no due date" — a valid state, hence not NOT NULL
    due_at       TIMESTAMPTZ,
    is_completed BOOLEAN      NOT NULL DEFAULT FALSE,
    -- Populated exactly when is_completed flips to TRUE, cleared when it flips back.
    completed_at TIMESTAMPTZ,
    created_at   TIMESTAMPTZ  NOT NULL DEFAULT now(),
    updated_at   TIMESTAMPTZ  NOT NULL DEFAULT now(),

    CONSTRAINT tasks_priority_range CHECK (priority BETWEEN 1 AND 4),

    -- Cross-column integrity: completed_at and is_completed must agree.
    CONSTRAINT tasks_completed_state CHECK (
        (is_completed = FALSE AND completed_at IS NULL)
        OR (is_completed = TRUE  AND completed_at IS NOT NULL)
    )
);

-- COMPOSITE INDEX, EXPLAINED (this is the heart of PostgreSQL performance):
--
--   Every query sorts/filters by (user_id, priority, due_at). A B-tree index
--   on exactly that column order lets PostgreSQL satisfy
--       WHERE user_id = 42 ORDER BY priority DESC, due_at
--   by scanning the index sequentially — no sort step at all.
--
--   Rule of thumb: index the WHERE columns FIRST, then ORDER BY columns.
--   Verify with:  EXPLAIN ANALYZE SELECT ...  (look for "Index Scan",
--   and confirm the sort disappears).
CREATE INDEX tasks_user_priority_due_idx
    ON tasks (user_id, priority DESC, due_at NULLS LAST);

-- Speeds up "hide completed" filtering.
CREATE INDEX tasks_user_completed_idx
    ON tasks (user_id, is_completed);

-- Keep updated_at honest even if an app forgets to set it.
-- A TRIGGER is a function PostgreSQL runs automatically on INSERT/UPDATE.
CREATE OR REPLACE FUNCTION set_updated_at() RETURNS TRIGGER AS $$
BEGIN
    NEW.updated_at := now();
    RETURN NEW;
END;
$$ LANGUAGE plpgsql;

CREATE TRIGGER tasks_touch_updated_at
    BEFORE UPDATE ON tasks
    FOR EACH ROW EXECUTE FUNCTION set_updated_at();
