package httpapi

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"todoapp/internal/metrics"
	"todoapp/internal/store"
)

// newTaskRequest — POST /api/tasks
type newTaskRequest struct {
	Title       string     `json:"title"`
	Description string     `json:"description"`
	Priority    int        `json:"priority"`
	DueAt       *time.Time `json:"due_at"` // JSON null / absent → no due date
}

// listTasks — GET /api/tasks?sort=priority&order=desc&completed=false&from=&to=
//
// QUERY PARAMETERS are optional filters/sorts — the HTTP way to express
// "give me a view of a collection". Every parameter has a sane default so
// GET /api/tasks alone is meaningful.
func (s *Server) listTasks(w http.ResponseWriter, r *http.Request) {
	uid, _ := userID(r)
	q := r.URL.Query()

	opts := store.TaskListOptions{
		Sort: q.Get("sort"), // store whitelists it; "" falls back to priority
		Desc: q.Get("order") == "desc",
	}

	// tri-state: absent = no filter, "true"/"false" = filter.
	if v := q.Get("completed"); v != "" {
		b, err := strconv.ParseBool(v)
		if err != nil {
			writeError(w, http.StatusBadRequest, "completed must be true or false", "bad_param")
			return
		}
		opts.Completed = &b
	}

	from, err := parseTimeParam(q.Get("from"), false)
	if err != nil {
		writeError(w, http.StatusBadRequest, "from: "+err.Error(), "bad_param")
		return
	}
	to, err := parseTimeParam(q.Get("to"), true)
	if err != nil {
		writeError(w, http.StatusBadRequest, "to: "+err.Error(), "bad_param")
		return
	}
	opts.From, opts.To = from, to

	tasks, err := s.tasks.List(r.Context(), uid, opts)
	if err != nil {
		s.internal(w, r, "list tasks", err)
		return
	}
	// tasks is [] (never null) when empty → frontend renders its empty state.
	writeJSON(w, http.StatusOK, map[string]any{"tasks": tasks})
}

func (s *Server) createTask(w http.ResponseWriter, r *http.Request) {
	uid, _ := userID(r)

	var req newTaskRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error(), "bad_request")
		return
	}
	req.Title = strings.TrimSpace(req.Title)
	req.Description = strings.TrimSpace(req.Description)

	// Priority 0 (Go's zero value for a missing JSON field) means the
	// client didn't send one → default to Medium. This is why defaults
	// belong at the boundary, not scattered through business logic.
	if req.Priority == 0 {
		req.Priority = store.PriorityMedium
	}

	if errs := validateNewTask(req.Title, req.Description, req.Priority); !errs.empty() {
		writeJSON(w, http.StatusUnprocessableEntity,
			errorResponse{Error: "validation failed", Code: "validation", Fields: errs})
		return
	}

	task, err := s.tasks.Create(r.Context(), uid, store.NewTask{
		Title:       req.Title,
		Description: req.Description,
		Priority:    req.Priority,
		DueAt:       req.DueAt,
	})
	if err != nil {
		s.internal(w, r, "create task", err)
		return
	}

	metrics.TasksCreated.Inc() // business metric: product usage

	s.log.Info("task created",
		"task_id", task.ID, "user_id", uid, "priority", task.Priority,
		"request_id", requestIDFrom(r.Context()))

	w.Header().Set("Location", "/api/tasks/"+strconv.FormatInt(task.ID, 10))
	writeJSON(w, http.StatusCreated, map[string]any{"task": task})
}

// getTask — GET /api/tasks/{id}
func (s *Server) getTask(w http.ResponseWriter, r *http.Request) {
	uid, _ := userID(r)
	id, ok := s.taskID(w, r)
	if !ok {
		return
	}
	task, err := s.tasks.Get(r.Context(), uid, id)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "task not found", "not_found")
		return
	}
	if err != nil {
		s.internal(w, r, "get task", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"task": task})
}

// updateTask — PATCH /api/tasks/{id}
//
// PATCH semantics: send ONLY the fields you want to change.
// {"title": "new"} changes nothing else.
func (s *Server) updateTask(w http.ResponseWriter, r *http.Request) {
	uid, _ := userID(r)
	id, ok := s.taskID(w, r)
	if !ok {
		return
	}

	patch, fieldErrs, err := decodeTaskPatch(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error(), "bad_request")
		return
	}
	if !fieldErrs.empty() {
		writeJSON(w, http.StatusUnprocessableEntity,
			errorResponse{Error: "validation failed", Code: "validation", Fields: fieldErrs})
		return
	}

	task, err := s.tasks.Update(r.Context(), uid, id, patch)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "task not found", "not_found")
		return
	}
	if err != nil {
		s.internal(w, r, "update task", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"task": task})
}

// decodeTaskPatch handles the one genuinely tricky part of PATCH:
// distinguishing "field absent" (leave alone) from "field present but null"
// (clear it) — JSON has no other way to say "erase this".
//
// We unmarshal TWICE: once into a map to see which keys exist, once into
// typed fields for parsing.
func decodeTaskPatch(r *http.Request) (store.TaskPatch, fieldErrors, error) {
	body, err := readRawBody(r)
	if err != nil {
		return store.TaskPatch{}, nil, err
	}
	if len(body) == 0 {
		return store.TaskPatch{}, nil, errors.New("body required")
	}

	var raw map[string]json.RawMessage
	if err := json.Unmarshal(body, &raw); err != nil {
		return store.TaskPatch{}, nil, err
	}

	var typed struct {
		Title       *string    `json:"title"`
		Description *string    `json:"description"`
		Priority    *int       `json:"priority"`
		DueAt       *time.Time `json:"due_at"`
		Completed   *bool      `json:"completed"`
	}
	if err := json.Unmarshal(body, &typed); err != nil {
		return store.TaskPatch{}, nil, err
	}

	patch := store.TaskPatch{
		Title:       typed.Title,
		Description: typed.Description,
		Priority:    typed.Priority,
		Completed:   typed.Completed,
	}

	// Presence check for due_at: key exists → we must apply it, even if null.
	if _, present := raw["due_at"]; present {
		patch.DueSet = true
		patch.DueAt = typed.DueAt // nil when JSON null → clears the date
	}

	errs := fieldErrors{}
	if patch.Title != nil {
		t := strings.TrimSpace(*patch.Title)
		patch.Title = &t
	}
	if patch.Description != nil {
		d := strings.TrimSpace(*patch.Description)
		patch.Description = &d
	}
	if patch.Priority != nil && (*patch.Priority < 1 || *patch.Priority > 4) {
		errs["priority"] = "must be 1 (Low) through 4 (Urgent)"
	}
	if patch.Title != nil && *patch.Title == "" {
		errs["title"] = "title cannot be empty"
	} else if patch.Title != nil && len(*patch.Title) > 200 {
		errs["title"] = "max 200 characters"
	}
	if patch.Description != nil && len(*patch.Description) > 5000 {
		errs["description"] = "max 5000 characters"
	}
	return patch, errs, nil
}

// toggleTask — POST /api/tasks/{id}/toggle
//
// A dedicated endpoint for the most common action (complete ⇄ uncomplete).
// POST (not GET) because it CHANGES state — GET must stay safe/repeatable
// ("safe methods" are the foundation of HTTP caching and prefetching).
func (s *Server) toggleTask(w http.ResponseWriter, r *http.Request) {
	uid, _ := userID(r)
	id, ok := s.taskID(w, r)
	if !ok {
		return
	}

	// Read-modify-write: fetch current state, flip it, persist.
	task, err := s.tasks.Get(r.Context(), uid, id)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "task not found", "not_found")
		return
	}
	if err != nil {
		s.internal(w, r, "get task for toggle", err)
		return
	}

	next := !task.Completed
	task, err = s.tasks.Update(r.Context(), uid, id, store.TaskPatch{Completed: &next})
	if err != nil {
		s.internal(w, r, "toggle task", err)
		return
	}

	s.log.Info("task toggled",
		"task_id", id, "user_id", uid, "completed", next,
		"request_id", requestIDFrom(r.Context()))
	writeJSON(w, http.StatusOK, map[string]any{"task": task})
}

// deleteTask — DELETE /api/tasks/{id} → 204 No Content
func (s *Server) deleteTask(w http.ResponseWriter, r *http.Request) {
	uid, _ := userID(r)
	id, ok := s.taskID(w, r)
	if !ok {
		return
	}
	if err := s.tasks.Delete(r.Context(), uid, id); errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "task not found", "not_found")
		return
	} else if err != nil {
		s.internal(w, r, "delete task", err)
		return
	}
	s.log.Info("task deleted",
		"task_id", id, "user_id", uid,
		"request_id", requestIDFrom(r.Context()))
	w.WriteHeader(http.StatusNoContent)
}

// taskID extracts {id} from the URL and validates it.
//
// r.PathValue("id") is Go 1.22+'s built-in path parameter support — no
// third-party router needed. Path wildcards: mux.Handle("GET /x/{id}", ...).
func (s *Server) taskID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	raw := r.PathValue("id")
	id, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || id <= 0 {
		writeError(w, http.StatusBadRequest, "invalid task id", "bad_param")
		return 0, false
	}
	return id, true
}
