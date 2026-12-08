package httpapi

// UNIT TESTS FOR THE HTTP LAYER.
//
// TECHNIQUES DEMONSTRATED:
//  1. httptest — spin up the real router in-process, no port, no browser.
//  2. Fakes   — in-memory implementations of the store interfaces, so we
//               test handlers WITHOUT PostgreSQL. (Integration tests with a
//               real DB would live in a separate `//go:build integration`.)
//  3. Table-driven tests — the idiomatic Go way to cover many cases with
//               one function: a slice of structs + a loop.
//
// Run:  go test ./...          all tests
//       go test -v ./internal/httpapi   verbose, see each case

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"todoapp/internal/config"
	"todoapp/internal/store"
)

// ---- fakes ---------------------------------------------------------------

type fakePinger struct{}

func (fakePinger) PingContext(context.Context) error { return nil }

type fakeUsers struct{ next int64 }

func (f *fakeUsers) Create(_ context.Context, username, email, hash string) (store.User, error) {
	f.next++
	return store.User{ID: f.next, Username: username, Email: email,
		PasswordHash: hash, CreatedAt: time.Now()}, nil
}
func (f *fakeUsers) ByLogin(context.Context, string) (store.User, error) {
	return store.User{}, store.ErrNotFound
}
func (f *fakeUsers) ByID(context.Context, int64) (store.User, error) {
	return store.User{}, store.ErrNotFound
}

type fakeSessions struct{ valid bool }

func (f *fakeSessions) Create(context.Context, []byte, int64, time.Time, string) error {
	return nil
}
func (f *fakeSessions) UserByToken(context.Context, []byte) (store.User, error) {
	if !f.valid {
		return store.User{}, store.ErrNotFound
	}
	return store.User{ID: 7, Username: "alice"}, nil
}
func (f *fakeSessions) DeleteByToken(context.Context, []byte) error  { return nil }
func (f *fakeSessions) DeleteExpired(context.Context) (int64, error) { return 0, nil }

// fakeTasks keeps tasks in a slice — enough to verify handler behaviour
// (validation, status codes, JSON shape) without touching SQL.
type fakeTasks struct {
	items []store.Task
	next  int64
}

func (f *fakeTasks) List(_ context.Context, userID int64, _ store.TaskListOptions) ([]store.Task, error) {
	out := make([]store.Task, 0, len(f.items))
	for _, t := range f.items {
		if t.UserID == userID {
			out = append(out, t)
		}
	}
	return out, nil
}

func (f *fakeTasks) Get(_ context.Context, userID, id int64) (store.Task, error) {
	for _, t := range f.items {
		if t.ID == id && t.UserID == userID {
			return t, nil
		}
	}
	return store.Task{}, store.ErrNotFound
}

func (f *fakeTasks) Create(_ context.Context, userID int64, in store.NewTask) (store.Task, error) {
	f.next++
	t := store.Task{
		ID: f.next, UserID: userID, Title: in.Title, Description: in.Description,
		Priority: in.Priority, DueAt: in.DueAt,
		CreatedAt: time.Now(), UpdatedAt: time.Now(),
	}
	f.items = append(f.items, t)
	return t, nil
}

func (f *fakeTasks) Update(_ context.Context, userID, id int64, patch store.TaskPatch) (store.Task, error) {
	for i := range f.items {
		t := &f.items[i]
		if t.ID != id || t.UserID != userID {
			continue
		}
		if patch.Title != nil {
			t.Title = *patch.Title
		}
		if patch.Completed != nil {
			t.Completed = *patch.Completed
		}
		t.UpdatedAt = time.Now()
		return *t, nil
	}
	return store.Task{}, store.ErrNotFound
}

func (f *fakeTasks) Delete(_ context.Context, userID, id int64) error {
	for i := range f.items {
		if f.items[i].ID == id && f.items[i].UserID == userID {
			f.items = append(f.items[:i], f.items[i+1:]...)
			return nil
		}
	}
	return store.ErrNotFound
}

// ---- helpers -------------------------------------------------------------

// newTestServer wires the router with fakes. `sessions.valid` controls
// whether the session cookie will be accepted.
func newTestServer(sessions *fakeSessions) http.Handler {
	cfg := config.Config{
		Addr:       ":0",
		Env:        "test",
		SessionTTL: time.Hour,
		DBMaxConns: 5,
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil)) // silence test output
	return NewRouter(cfg, log, &fakeUsers{}, sessions, &fakeTasks{}, fakePinger{})
}

// do runs one request against the router and returns the response recorder.
func do(t *testing.T, h http.Handler, method, path, body string, cookie *http.Cookie) *httptest.ResponseRecorder {
	t.Helper() // marks this as a helper: failures report the CALLER's line
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if cookie != nil {
		req.AddCookie(cookie)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

// ---- tests ---------------------------------------------------------------

// Table-driven test: one function, many cases.
func TestRouteLabel(t *testing.T) {
	cases := []struct {
		path string
		want string
	}{
		{"/", "/"},
		{"/api/tasks", "/api/tasks"},
		{"/api/tasks/12345", "/api/tasks/{id}"}, // ID must NOT become a label
		{"/api/tasks/999/toggle", "/api/tasks/{id}/toggle"},
		{"/static/css/style.css", "/static/*"}, // one label for ALL assets
		{"/login", "/login"},
	}
	for _, c := range cases {
		got := routeLabel(&http.Request{URL: mustURL(t, c.path)})
		if got != c.want {
			t.Errorf("routeLabel(%q) = %q, want %q", c.path, got, c.want)
		}
	}
}

func mustURL(t *testing.T, raw string) *url.URL {
	t.Helper()
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatalf("parse %q: %v", raw, err)
	}
	return u
}

func TestValidateRegister(t *testing.T) {
	cases := []struct {
		name     string
		username string
		email    string
		password string
		wantErrs int
	}{
		{"valid", "alice", "alice@example.com", "securepass", 0},
		{"username too short", "ab", "alice@example.com", "securepass", 1},
		{"uppercase username rejected", "Alice", "alice@example.com", "securepass", 1},
		{"bad email", "alice", "not-an-email", "securepass", 1},
		{"short password", "alice", "alice@example.com", "1234567", 1},
		{"everything wrong", "x", "nope", "123", 3},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			errs := validateRegister(c.username, c.email, c.password)
			if len(errs) != c.wantErrs {
				t.Errorf("got %d field errors %v, want %d", len(errs), errs, c.wantErrs)
			}
		})
	}
}

// An unauthenticated request to a protected route must be 401 JSON.
func TestProtectedRouteWithoutSession(t *testing.T) {
	h := newTestServer(&fakeSessions{valid: false})

	rec := do(t, h, http.MethodGet, "/api/tasks", "", nil)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", rec.Code)
	}
	var body errorResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("response is not JSON: %v", err)
	}
	if body.Code != "unauthenticated" {
		t.Errorf("code = %q, want %q", body.Code, "unauthenticated")
	}
}

// Full happy path: create a task, then list it back.
func TestCreateThenListTasks(t *testing.T) {
	h := newTestServer(&fakeSessions{valid: true})
	cookie := &http.Cookie{Name: "todo_session", Value: "test-token"}

	rec := do(t, h, http.MethodPost, "/api/tasks",
		`{"title":"Write tests","priority":4}`, cookie)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create status = %d, want 201; body=%s", rec.Code, rec.Body)
	}
	if loc := rec.Header().Get("Location"); loc == "" {
		t.Error("Location header missing on 201")
	}

	rec = do(t, h, http.MethodGet, "/api/tasks", "", cookie)
	if rec.Code != http.StatusOK {
		t.Fatalf("list status = %d, want 200", rec.Code)
	}
	var out struct {
		Tasks []store.Task `json:"tasks"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(out.Tasks) != 1 || out.Tasks[0].Title != "Write tests" {
		t.Fatalf("unexpected tasks: %+v", out.Tasks)
	}
	if out.Tasks[0].Priority != 4 {
		t.Errorf("priority = %d, want 4", out.Tasks[0].Priority)
	}
}

// Validation must reject an empty title with 422 + a per-field message.
func TestCreateTaskValidation(t *testing.T) {
	h := newTestServer(&fakeSessions{valid: true})
	cookie := &http.Cookie{Name: "todo_session", Value: "t"}

	rec := do(t, h, http.MethodPost, "/api/tasks", `{"title":"   "}`, cookie)
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422", rec.Code)
	}
	var body errorResponse
	_ = json.Unmarshal(rec.Body.Bytes(), &body)
	if body.Fields["title"] == "" {
		t.Error("expected a field error for title")
	}
}

// Sending the WRONG METHOD is a 405 with an Allow header — provided free
// by Go 1.22+ ServeMux patterns.
func TestMethodNotAllowed(t *testing.T) {
	h := newTestServer(&fakeSessions{valid: false})
	rec := do(t, h, http.MethodGet, "/api/auth/login", "", nil)
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("status = %d, want 405", rec.Code)
	}
	if allow := rec.Header().Get("Allow"); allow == "" {
		t.Error("Allow header should list the permitted method")
	}
}

// Health endpoints must not require auth.
func TestHealthz(t *testing.T) {
	h := newTestServer(&fakeSessions{valid: false})
	rec := do(t, h, http.MethodGet, "/healthz", "", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("healthz status = %d, want 200", rec.Code)
	}
	rec = do(t, h, http.MethodGet, "/readyz", "", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("readyz status = %d, want 200 (fake ping)", rec.Code)
	}
}
