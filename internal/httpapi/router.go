package httpapi

import (
	"context"
	"io/fs"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"todoapp/internal/config"
	"todoapp/internal/metrics"
	"todoapp/internal/store"
	"todoapp/web"
)

// Server holds every dependency the HTTP layer needs.
//
// DEPENDENCY INJECTION: main() creates the stores/logger/config and passes
// them HERE. Handlers never call constructors themselves — so tests can
// substitute fakes, and there are no hidden global singletons.
type Server struct {
	cfg       config.Config
	log       *slog.Logger
	users     store.UserStore
	sessions  store.SessionStore
	tasks     store.TaskStore
	pool      DBPinger
	startedAt time.Time
}

// DBPinger is the tiny slice of *sql.DB that /readyz needs.
// Depending on interfaces (not concrete types) keeps the surface minimal.
type DBPinger interface {
	PingContext(ctx context.Context) error
}

// NewRouter builds the complete HTTP handler with the middleware chain.
//
// MIDDLEWARE ORDER (outermost first — a request passes left to right):
//
//	requestID → logging → metrics → recover → routing → auth → handler
//
// Why this order?
//
//	requestID first  → every later layer can log the same correlation ID
//	logging outside metrics → it can read the status metrics recorded
//	recover inside metrics → a panic still produces a logged 5xx metric
func NewRouter(
	cfg config.Config,
	log *slog.Logger,
	users store.UserStore,
	sessions store.SessionStore,
	tasks store.TaskStore,
	pool DBPinger,
) http.Handler {
	s := &Server{
		cfg:       cfg,
		log:       log,
		users:     users,
		sessions:  sessions,
		tasks:     tasks,
		pool:      pool,
		startedAt: time.Now(),
	}
	return s.routes()
}

func (s *Server) routes() http.Handler {
	mux := http.NewServeMux()

	// ---- operations -------------------------------------------------
	mux.HandleFunc("GET /healthz", s.healthz) // liveness: process is up
	mux.HandleFunc("GET /readyz", s.readyz)   // readiness: dependencies OK
	mux.Handle("GET /metrics", metrics.Handler())

	// ---- public auth API --------------------------------------------
	mux.HandleFunc("POST /api/auth/register", s.register)
	mux.HandleFunc("POST /api/auth/login", s.login)
	mux.HandleFunc("POST /api/auth/logout", s.logout)

	// ---- protected auth API -----------------------------------------
	// Go 1.22 ServeMux patterns: "METHOD /path" + {wildcards}.
	// A wrong method automatically returns 405 + an Allow header.
	authed := requireAuth(s.sessions)
	mux.Handle("GET /api/auth/me", authed(http.HandlerFunc(s.me)))

	// ---- protected task API -----------------------------------------
	mux.Handle("GET /api/tasks", authed(http.HandlerFunc(s.listTasks)))
	mux.Handle("POST /api/tasks", authed(http.HandlerFunc(s.createTask)))
	mux.Handle("GET /api/tasks/{id}", authed(http.HandlerFunc(s.getTask)))
	mux.Handle("PATCH /api/tasks/{id}", authed(http.HandlerFunc(s.updateTask)))
	mux.Handle("POST /api/tasks/{id}/toggle", authed(http.HandlerFunc(s.toggleTask)))
	mux.Handle("DELETE /api/tasks/{id}", authed(http.HandlerFunc(s.deleteTask)))

	// ---- frontend ---------------------------------------------------
	// static/* is served from the embedded filesystem (compiled INTO the
	// binary — the container needs nothing but the executable).
	staticFS, err := fs.Sub(web.FS, "static")
	if err != nil {
		// Programming error (embed path wrong) — fail fast at startup.
		panic("embedded static assets missing: " + err.Error())
	}
	mux.Handle("GET /static/", http.StripPrefix("/static/",
		cacheable(http.FileServer(http.FS(staticFS)))))

	mux.HandleFunc("GET /{$}", s.page("index.html")) // {$} = exact match only
	mux.HandleFunc("GET /login", s.page("login.html"))
	mux.HandleFunc("GET /register", s.page("register.html"))

	// Unknown routes: JSON for the API, JSON 404 for browsers too (uniform
	// envelope). NOTE: stdlib ServeMux has no NotFoundHandler field (that's
	// third-party routers) — the idiomatic fallback is a catch-all "/"
	// pattern, which has the LOWEST priority and only matches when no
	// more specific pattern (e.g. "/static/", "/{$}") does.
	//
	// TRADE-OFF: registering "/" also swallows ServeMux's built-in 405
	// (method mismatch) detection — so we keep our own path→methods table
	// to answer 405 with a correct Allow header. This duplicates routing
	// info; a third-party router would derive it automatically.
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api") {
			if allow, ok := apiRouteMethods[routeLabel(r)]; ok && !methodAllowed(r.Method, allow) {
				w.Header().Set("Allow", allow)
				writeError(w, http.StatusMethodNotAllowed,
					"method not allowed for this endpoint", "method_not_allowed")
				return
			}
			writeError(w, http.StatusNotFound, "endpoint not found", "not_found")
			return
		}
		writeError(w, http.StatusNotFound, "page not found", "not_found")
	})

	// Assemble the chain (innermost first, then wrap outward).
	var h http.Handler = mux
	h = withRecover(s.log)(h)
	h = withMetrics(h)
	h = withLogging(s.log)(h)
	h = withRequestID(h)
	return h
}

// apiRouteMethods mirrors the routes registered above, keyed by their
// normalized pattern (see routeLabel). Used only for 405 responses.
var apiRouteMethods = map[string]string{
	"/api/auth/register":     "POST",
	"/api/auth/login":        "POST",
	"/api/auth/logout":       "POST",
	"/api/auth/me":           "GET",
	"/api/tasks":             "GET, POST",
	"/api/tasks/{id}":        "GET, PATCH, DELETE",
	"/api/tasks/{id}/toggle": "POST",
}

// methodAllowed reports whether method appears in an Allow-style list.
func methodAllowed(method, allow string) bool {
	for _, m := range strings.Split(allow, ",") {
		if strings.TrimSpace(m) == method {
			return true
		}
	}
	return false
}

// ---- health handlers ----------------------------------------------------

// healthz = LIVENESS. "Is the process alive and able to answer?"
// Never touches dependencies: if THIS fails, the container should restart.
func (s *Server) healthz(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"status":  "ok",
		"uptime":  time.Since(s.startedAt).Round(time.Second).String(),
		"version": "1.0.0",
	})
}

// readyz = READINESS. "Should traffic be routed HERE right now?"
// Checks dependencies: DB down → 503 → (in a real deployment) Kubernetes
// stops sending traffic while liveness stays green. Confusing the two is a
// classic outage: restarting pods because the DATABASE is sick just makes
// the database sicker.
func (s *Server) readyz(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()

	if err := s.pool.PingContext(ctx); err != nil {
		metrics.Ready.Set(0)
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{
			"status": "unready", "reason": "database unreachable",
		})
		return
	}
	metrics.Ready.Set(1)
	writeJSON(w, http.StatusOK, map[string]any{"status": "ready"})
}

// ---- static pages -------------------------------------------------------

// page serves one embedded HTML file.
func (s *Server) page(name string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		data, err := fs.ReadFile(web.FS, name)
		if err != nil {
			s.internal(w, r, "read page "+name, err)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		// HTML must never be cached aggressively: we redeploy often, and a
		// stale index.html points at a stale API. (Browsers revalidate.)
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(data)
	}
}

// cacheable adds a short max-age to fingerprinted-ish static assets.
// NOTE: without content hashes in filenames, keep this SHORT (or use
// no-cache and rely on ETags — see docs/01-docker.md, "static assets").
func cacheable(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "public, max-age=300")
		next.ServeHTTP(w, r)
	})
}
