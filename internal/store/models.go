// Package store contains all SQL. Nothing outside this package writes SQL.
//
// WHY A DEDICATED LAYER?  Handlers (HTTP) shouldn't know about SQL, and SQL
// shouldn't know about HTTP. This boundary makes both testable and lets us
// swap the database without touching business logic.
//
// The dependency direction is:
//
//	handlers  ──►  store  ──►  database/sql  ──►  PostgreSQL
package store

import (
	"context"
	"errors"
	"time"
)

// ErrNotFound is returned when the requested row doesn't exist (or doesn't
// belong to this user — we deliberately don't distinguish those two to users).
var ErrNotFound = errors.New("not found")

// ErrDuplicate is returned when a UNIQUE constraint rejects the write
// (username/email already taken).
var ErrDuplicate = errors.New("already exists")

// User maps to the users table.
type User struct {
	ID           int64     `json:"id"`
	Username     string    `json:"username"`
	Email        string    `json:"email"`
	PasswordHash string    `json:"-"` // json:"-" keeps secrets out of API responses
	CreatedAt    time.Time `json:"created_at"`
}

// Task maps to the tasks table.
//
// DueAt/CompletedAt are POINTERS because the columns are nullable:
//
//	nil            <-> SQL NULL   (no due date)
//	&time.Time     <-> a real timestamp
//
// Go cannot represent NULL with a plain time.Time — this pointer idiom is
// the standard solution.
type Task struct {
	ID          int64      `json:"id"`
	UserID      int64      `json:"-"`
	Title       string     `json:"title"`
	Description string     `json:"description"`
	Priority    int        `json:"priority"` // 1=Low 2=Medium 3=High 4=Urgent
	DueAt       *time.Time `json:"due_at"`
	Completed   bool       `json:"completed"`
	CompletedAt *time.Time `json:"completed_at"`
	CreatedAt   time.Time  `json:"created_at"`
	UpdatedAt   time.Time  `json:"updated_at"`
}

// Priority labels for the API/UI.
const (
	PriorityLow      = 1
	PriorityMedium   = 2
	PriorityHigh     = 3
	PriorityUrgent   = 4
	MaxPriorityValue = PriorityUrgent
	MinPriorityValue = PriorityLow
)

// TaskListOptions filters and sorts the task list. Every field is optional.
type TaskListOptions struct {
	// Sort is one of: priority | due_at | created_at | title.
	// It is WHITELISTED before becoming SQL — never interpolate user input
	// into a query (that is SQL injection).
	Sort string

	// Desc reverses the sort direction.
	Desc bool

	// Completed, when non-nil, filters to completed=true/false.
	Completed *bool

	// From/To bound due_at inclusively ("see tasks between these dates").
	From *time.Time
	To   *time.Time
}

// UserStore performs users-table operations.
type UserStore interface {
	Create(ctx context.Context, username, email, passwordHash string) (User, error)
	ByLogin(ctx context.Context, login string) (User, error) // username OR email
	ByID(ctx context.Context, id int64) (User, error)
}

// SessionStore performs sessions-table operations.
type SessionStore interface {
	Create(ctx context.Context, tokenHash []byte, userID int64, expiresAt time.Time, userAgent string) error
	// UserByToken returns the user owning a still-valid session token.
	UserByToken(ctx context.Context, tokenHash []byte) (User, error)
	DeleteByToken(ctx context.Context, tokenHash []byte) error
	DeleteExpired(ctx context.Context) (int64, error)
}

// TaskStore performs tasks-table operations. All methods are scoped to one
// user — every query includes `WHERE user_id = $1`, so user A can never read
// user B's tasks even by guessing an ID (authorization at the query level).
type TaskStore interface {
	List(ctx context.Context, userID int64, opts TaskListOptions) ([]Task, error)
	Get(ctx context.Context, userID, taskID int64) (Task, error)
	Create(ctx context.Context, userID int64, in NewTask) (Task, error)
	Update(ctx context.Context, userID, taskID int64, patch TaskPatch) (Task, error)
	Delete(ctx context.Context, userID, taskID int64) error
}

// NewTask is the validated input for creating a task.
type NewTask struct {
	Title       string
	Description string
	Priority    int
	DueAt       *time.Time
}

// TaskPatch is a PARTIAL update: only non-nil fields are written.
// This maps directly onto HTTP PATCH semantics.
//
// DueAt needs its own Set flag — otherwise "client sent no due date field"
// is indistinguishable from "client wants to clear the due date".
type TaskPatch struct {
	Title       *string
	Description *string
	Priority    *int
	DueAt       *time.Time
	DueSet      bool
	Completed   *bool
}
