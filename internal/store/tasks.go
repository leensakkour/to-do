package store

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"
)

type taskStore struct {
	pool *sql.DB
}

// NewTaskStore wires the store to the connection pool.
func NewTaskStore(pool *sql.DB) TaskStore { return &taskStore{pool: pool} }

// sortColumns is a WHITELIST mapping API sort keys to SQL column names.
//
// SQL INJECTION, EXPLAINED:
//
//	BAD:  fmt.Sprintf("ORDER BY %s", userInput)  with userInput = "id; DROP TABLE users--"
//	GOOD: userInput is compared against this map; unknown values are
//	      rejected. The SQL string we build contains ONLY trusted literals.
//
// This is rule #1 of handling user input in SQL. Placeholders ($1) protect
// VALUES; whitelists protect IDENTIFIERS (column/table names).
var sortColumns = map[string]string{
	"priority":   "priority",
	"due_at":     "due_at",
	"created_at": "created_at",
	"title":      "title",
}

const defaultSort = "priority"

// List returns one user's tasks, filtered and sorted per opts.
//
// THE QUERY SATISFIES OUR TWO PRODUCT REQUIREMENTS DIRECTLY:
//
//	"order them depending on the priority"   -> ORDER BY priority
//	"see them depending on the date and time"-> due_at filter + ORDER BY
//
// and the composite index (user_id, priority DESC, due_at) answers it
// without a sort step. Verify with EXPLAIN ANALYZE.
func (s *taskStore) List(ctx context.Context, userID int64, opts TaskListOptions) ([]Task, error) {
	col, ok := sortColumns[opts.Sort]
	if !ok {
		col = sortColumns[defaultSort]
	}

	// NULLS LAST matters for due_at: tasks without a due date sink to the
	// bottom instead of floating to the top (PostgreSQL default for ASC).
	// col is safe: it came from the whitelist map above, never from input.
	direction := "ASC"
	if opts.Desc {
		direction = "DESC"
	}
	orderBy := fmt.Sprintf("%s %s NULLS LAST", col, direction)

	// Build the WHERE clause incrementally. Each added condition consumes
	// the next placeholder number ($1, $2, ...) — placeholders are numbered
	// so arguments and conditions can never drift apart.
	var (
		conds []string
		args  []any
	)
	add := func(cond string, arg any) {
		args = append(args, arg)
		conds = append(conds, fmt.Sprintf(cond, len(args))) // $1, $2 ...
	}

	// user_id is ALWAYS first: the index leads with it, and it is the
	// authorization boundary (row-level isolation per user).
	// NOTE: the format string needs %d — Sprintf appends
	// "%!(EXTRA int=1)" to any unused argument, which produces invalid SQL
	// (found via the structured log: `syntax error at or near "int"`).
	add("user_id = $%d", userID)

	if opts.Completed != nil {
		add("is_completed = $%d", *opts.Completed)
	}
	if opts.From != nil {
		add("due_at >= $%d", *opts.From)
	}
	if opts.To != nil {
		// +1ms? No: `<=` with a date-only To (2026-01-15T00:00:00) would
		// exclude that whole day. Callers pass the end of the day; we keep
		// the semantics honest by using <= on an inclusive end instant.
		add("due_at <= $%d", *opts.To)
	}

	query := fmt.Sprintf(`
		SELECT id, user_id, title, description, priority, due_at,
		       is_completed, completed_at, created_at, updated_at
		FROM tasks
		WHERE %s
		ORDER BY %s, id %s`,
		strings.Join(conds, " AND "),
		orderBy,
		direction, // stable tie-breaker so pagination/reloads don't shuffle
	)

	rows, err := s.pool.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("list tasks: %w", err)
	}
	defer rows.Close()

	// Pre-allocate: we can't know the row count, but 32 is a common task
	// list size and saves repeated growth/copying.
	tasks := make([]Task, 0, 32)
	for rows.Next() {
		t, err := scanTask(rows)
		if err != nil {
			return nil, err
		}
		tasks = append(tasks, t)
	}
	// NOTE: an empty result is `tasks` (len 0, non-nil), NOT an error.
	// Handlers return 200 with [] so the UI can show its empty state.
	return tasks, rows.Err()
}

func (s *taskStore) Get(ctx context.Context, userID, taskID int64) (Task, error) {
	row := s.pool.QueryRowContext(ctx, `
		SELECT id, user_id, title, description, priority, due_at,
		       is_completed, completed_at, created_at, updated_at
		FROM tasks
		WHERE id = $1 AND user_id = $2`,
		taskID, userID)

	t, err := scanTask(row)
	if err != nil {
		if err == sql.ErrNoRows {
			return Task{}, ErrNotFound
		}
		return Task{}, fmt.Errorf("get task: %w", err)
	}
	return t, nil
}

func (s *taskStore) Create(ctx context.Context, userID int64, in NewTask) (Task, error) {
	row := s.pool.QueryRowContext(ctx, `
		INSERT INTO tasks (user_id, title, description, priority, due_at)
		VALUES ($1, $2, $3, $4, $5)
		RETURNING id, user_id, title, description, priority, due_at,
		          is_completed, completed_at, created_at, updated_at`,
		userID, in.Title, in.Description, in.Priority, in.DueAt,
	)
	t, err := scanTask(row)
	if err != nil {
		return Task{}, fmt.Errorf("create task: %w", err)
	}
	return t, nil
}

// Update applies a PARTIAL patch and returns the fresh row.
//
// The SET list is built only from fields the client actually sent, in a
// FIXED order (deterministic SQL, easy to reason about / log). Values are
// always placeholders — only trusted literals are interpolated.
func (s *taskStore) Update(ctx context.Context, userID, taskID int64, patch TaskPatch) (Task, error) {
	var (
		sets []string
		args []any
	)
	next := func(expr string, arg any) string {
		args = append(args, arg)
		return fmt.Sprintf(expr, len(args))
	}

	if patch.Title != nil {
		sets = append(sets, next("title = $%d", *patch.Title))
	}
	if patch.Description != nil {
		sets = append(sets, next("description = $%d", *patch.Description))
	}
	if patch.Priority != nil {
		sets = append(sets, next("priority = $%d", *patch.Priority))
	}
	if patch.DueSet {
		// nil DueAt + DueSet=true means "clear the due date" (SQL NULL).
		sets = append(sets, next("due_at = $%d", patch.DueAt))
	}
	if patch.Completed != nil {
		sets = append(sets, next("is_completed = $%d", *patch.Completed))
		if *patch.Completed {
			sets = append(sets, next("completed_at = $%d", time.Now().UTC()))
		} else {
			// The CHECK constraint requires completed_at IS NULL when
			// is_completed = FALSE, so we must clear it too.
			sets = append(sets, "completed_at = NULL")
		}
	}

	if len(sets) == 0 {
		return s.Get(ctx, userID, taskID) // nothing to change: not an error
	}

	// updated_at is refreshed here AND by the DB trigger — belt and braces.
	sets = append(sets, "updated_at = now()")

	// WHERE includes user_id: even with a valid task ID, another user's
	// task can never be updated. RowsAffected()==0 → not found.
	args = append(args, taskID, userID)
	query := fmt.Sprintf(`
		UPDATE tasks SET %s
		WHERE id = $%d AND user_id = $%d
		RETURNING id, user_id, title, description, priority, due_at,
		          is_completed, completed_at, created_at, updated_at`,
		strings.Join(sets, ", "),
		len(args)-1, len(args),
	)

	row := s.pool.QueryRowContext(ctx, query, args...)
	t, err := scanTask(row)
	if err != nil {
		if err == sql.ErrNoRows {
			return Task{}, ErrNotFound
		}
		return Task{}, fmt.Errorf("update task: %w", err)
	}
	return t, nil
}

func (s *taskStore) Delete(ctx context.Context, userID, taskID int64) error {
	result, err := s.pool.ExecContext(ctx,
		`DELETE FROM tasks WHERE id = $1 AND user_id = $2`,
		taskID, userID)
	if err != nil {
		return fmt.Errorf("delete task: %w", err)
	}
	n, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("delete task rows affected: %w", err)
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// rowScanner unifies *sql.Row and *sql.Rows for scanTask.
type rowScanner interface {
	Scan(dest ...any) error
}

func scanTask(r rowScanner) (Task, error) {
	var t Task
	// NULLable columns scan into pointers; everything else into plain values.
	err := r.Scan(
		&t.ID, &t.UserID, &t.Title, &t.Description, &t.Priority, &t.DueAt,
		&t.Completed, &t.CompletedAt, &t.CreatedAt, &t.UpdatedAt,
	)
	if err != nil {
		return Task{}, err
	}
	return t, nil
}
