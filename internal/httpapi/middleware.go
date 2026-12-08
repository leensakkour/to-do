package httpapi

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"log/slog"
	"net/http"
	"runtime/debug"
	"strings"
	"time"

	"todoapp/internal/auth"
	"todoapp/internal/metrics"
	"todoapp/internal/store"
)

// MIDDLEWARE = a function http.Handler -> http.Handler. Each layer wraps
// the next one, so a request flows through every layer on the way in and
// on the way out (like Russian dolls):
//
//	requestID → logging → metrics → recover → auth → your handler
//
// Order matters: logging is OUTSIDE metrics so it can read the status code
// that metrics' response recorder captured.

type ctxKey string

const (
	ctxKeyRequestID ctxKey = "request_id"
	ctxKeyUserID    ctxKey = "user_id"
)

// ---------------------------------------------------------------- recorder

// responseRecorder wraps http.ResponseWriter to remember the status code
// and byte count — the underlying ResponseWriter offers no getters for
// them, and WriteHeader may only be called once.
type responseRecorder struct {
	http.ResponseWriter
	status      int
	bytes       int
	wroteHeader bool
}

func (r *responseRecorder) WriteHeader(code int) {
	if r.wroteHeader {
		return // second call is ignored, matching net/http behaviour
	}
	r.status = code
	r.wroteHeader = true
	r.ResponseWriter.WriteHeader(code)
}

func (r *responseRecorder) Write(b []byte) (int, error) {
	if !r.wroteHeader {
		r.WriteHeader(http.StatusOK) // implicit 200 on first Write
	}
	n, err := r.ResponseWriter.Write(b)
	r.bytes += n
	return n, err
}

// Unwrap lets http.ResponseController reach the original writer
// (Go 1.20+ pattern for wrappers to stay transparent).
func (r *responseRecorder) Unwrap() http.ResponseWriter { return r.ResponseWriter }

// ------------------------------------------------------------- request ID

// withRequestID generates (or propagates) a correlation ID.
//
// WHY: in logs across many containers, "which lines belong to the request
// that failed?" is THE question. One ID in every line answers it. We also
// echo it in the X-Request-Id response header so users can quote it in bug
// reports.
func withRequestID(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := r.Header.Get("X-Request-Id")
		if id == "" || len(id) > 64 {
			id = newID()
		}
		w.Header().Set("X-Request-Id", id)
		r = r.WithContext(context.WithValue(r.Context(), ctxKeyRequestID, id))
		next.ServeHTTP(w, r)
	})
}

func newID() string {
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		return "noid"
	}
	return hex.EncodeToString(b)
}

func requestIDFrom(ctx context.Context) string {
	if v, ok := ctx.Value(ctxKeyRequestID).(string); ok {
		return v
	}
	return ""
}

// ---------------------------------------------------------------- metrics

// withMetrics records RED metrics for every request.
func withMetrics(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rec := &responseRecorder{ResponseWriter: w, status: http.StatusOK}

		metrics.InFlight.Inc()
		defer metrics.InFlight.Dec()

		next.ServeHTTP(rec, r)

		route := routeLabel(r)
		metrics.Observe(r.Method, route, rec.status, time.Since(start))
	})
}

// routeLabel maps a concrete URL to its route TEMPLATE for metric labels.
//
// CARDINALITY EXPLOSION, EXPLAINED:
//
//	/api/tasks/1, /api/tasks/2, ... /api/tasks/999999
//	→ one time series per task ID → Prometheus stores millions of series
//	→ high memory, useless graphs, slow queries.
//
// Template labels (/api/tasks/{id}) give ~15 series total. This is the
// single most common Prometheus mistake; guard against it everywhere.
func routeLabel(r *http.Request) string {
	p := r.URL.Path
	// Fast paths for static prefixes.
	if p == "/" || p == "" {
		return "/"
	}
	if strings.HasPrefix(p, "/static/") {
		return "/static/*"
	}
	segments := strings.Split(strings.Trim(p, "/"), "/")
	for i, seg := range segments {
		if looksLikeID(seg) {
			segments[i] = "{id}"
		}
	}
	return "/" + strings.Join(segments, "/")
}

func looksLikeID(s string) bool {
	if len(s) < 1 {
		return false
	}
	if len(s) >= 36 && strings.Count(s, "-") == 4 { // UUID
		return true
	}
	for _, c := range s {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}

// --------------------------------------------------------------- logging

// withLogging emits ONE structured line per request — the log pillar of
// observability. Fields are fixed keys so machines can query them:
//
//	level=INFO msg=request method=GET path=/api/tasks status=200
//	duration_ms=3 request_id=a1b2c3 user_id=42
func withLogging(log *slog.Logger) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			start := time.Now()

			// Our recorder sits OUTSIDE the metrics layer's recorder (this
			// middleware runs first on the way in), so both layers
			// independently observe status and bytes as writes pass through.
			rec := &responseRecorder{ResponseWriter: w, status: http.StatusOK}

			next.ServeHTTP(rec, r)

			// Log level by status: errors deserve WARNING/ERROR so they're
			// findable with `level>=WARNING` filters.
			level := slog.LevelInfo
			switch {
			case rec.status >= 500:
				level = slog.LevelError
			case rec.status >= 400:
				level = slog.LevelWarn
			}

			attrs := []slog.Attr{
				slog.String("method", r.Method),
				slog.String("path", r.URL.Path),
				slog.String("route", routeLabel(r)),
				slog.Int("status", rec.status),
				slog.Int("bytes", rec.bytes),
				slog.Duration("duration", time.Since(start)), // Duration → ms in text, ns in JSON
				slog.String("request_id", requestIDFrom(r.Context())),
				slog.String("remote", r.RemoteAddr),
			}
			if uid, ok := r.Context().Value(ctxKeyUserID).(int64); ok {
				attrs = append(attrs, slog.Int64("user_id", uid))
			}
			log.LogAttrs(r.Context(), level, "request", attrs...)
		})
	}
}

// ---------------------------------------------------------------- recover

// withRecover converts a PANIC into a 500 instead of a dead process.
//
// PANICS IN GO: unlike exceptions, a panic unwinds the stack. If nothing
// recovers it, the PROGRAM CRASHES. For a server, one bad request must not
// take down every user's connection — so we recover at the outer edge and
// log the full stack for debugging.
func withRecover(log *slog.Logger) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			defer func() {
				if rec := recover(); rec != nil {
					log.Error("panic recovered",
						"panic", rec,
						"stack", string(debug.Stack()), // Go's version of a stack trace
						"request_id", requestIDFrom(r.Context()),
						"path", r.URL.Path,
					)
					// Best effort: if headers already went out we can't
					// change the status, but the connection still ends.
					writeError(w, http.StatusInternalServerError,
						"internal server error", "internal")
				}
			}()
			next.ServeHTTP(w, r)
		})
	}
}

// ------------------------------------------------------------------ auth

// requireAuth protects routes: valid session cookie → context, else 401.
//
// MIDDLEWARE AS GATEKEEPER: instead of repeating cookie-reading code in
// every handler, handlers that need a user call userID(r) — and if the
// middleware didn't run, it returns an error we surface as 500 (a wiring
// bug, not a client bug).
func requireAuth(sessions store.SessionStore) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			cookie, err := r.Cookie(auth.SessionCookieName)
			if err != nil {
				// ErrNoCookie: not logged in.
				writeError(w, http.StatusUnauthorized, "authentication required", "unauthenticated")
				return
			}

			// Hash the presented token before lookup: we only ever store
			// hashes, so the query matches a hash, never the raw token.
			user, err := sessions.UserByToken(r.Context(), auth.HashToken(cookie.Value))
			if err == store.ErrNotFound {
				writeError(w, http.StatusUnauthorized, "session expired, please log in again", "session_expired")
				return
			}
			if err != nil {
				logInternal(r, err)
				writeError(w, http.StatusInternalServerError, "internal server error", "internal")
				return
			}

			ctx := context.WithValue(r.Context(), ctxKeyUserID, user.ID)
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

// userID extracts the authenticated user set by requireAuth.
func userID(r *http.Request) (int64, bool) {
	id, ok := r.Context().Value(ctxKeyUserID).(int64)
	return id, ok
}

// logInternal routes infrastructure errors to the log (NOT to the client —
// stack traces and SQL in responses are a security hole).
func logInternal(r *http.Request, err error) {
	slog.Default().Error("internal error",
		"err", err,
		"request_id", requestIDFrom(r.Context()),
		"path", r.URL.Path,
	)
}
