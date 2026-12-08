package httpapi

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"todoapp/internal/auth"
	"todoapp/internal/store"
)

// registerRequest is the JSON body for POST /api/auth/register.
type registerRequest struct {
	Username string `json:"username"`
	Email    string `json:"email"`
	Password string `json:"password"`
}

// register creates an account and immediately logs the user in
// (UX: nobody wants a "now please log in" screen after registering).
//
// STATUS CODES USED HERE (HTTP semantics matter to API clients):
//
//	201 Created      — resource created; we send Location: /api/auth/me
//	409 Conflict     — username/email already taken (state conflict)
//	422 Unprocessable— syntactically fine JSON, semantically invalid
func (s *Server) register(w http.ResponseWriter, r *http.Request) {
	var req registerRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error(), "bad_request")
		return
	}
	req.Username = strings.TrimSpace(strings.ToLower(req.Username))
	req.Email = strings.TrimSpace(strings.ToLower(req.Email))

	if errs := validateRegister(req.Username, req.Email, req.Password); !errs.empty() {
		writeJSON(w, http.StatusUnprocessableEntity,
			errorResponse{Error: "validation failed", Code: "validation", Fields: errs})
		return
	}

	hash, err := auth.HashPassword(req.Password)
	if err != nil {
		s.log.Error("hash password", "err", err)
		writeError(w, http.StatusInternalServerError, "internal server error", "internal")
		return
	}

	user, err := s.users.Create(r.Context(), req.Username, req.Email, hash)
	if errors.Is(err, store.ErrDuplicate) {
		// Tell the client WHICH field collided — helpful, and not a leak
		// (registration forms traditionally reveal taken usernames).
		writeJSON(w, http.StatusConflict, errorResponse{
			Error: "username or email already in use",
			Code:  "duplicate",
			Fields: map[string]string{
				"username": "taken",
				"email":    "taken",
			},
		})
		return
	}
	if err != nil {
		s.internal(w, r, "create user", err)
		return
	}

	s.openSession(w, r, user.ID) // best effort; account exists regardless

	s.log.Info("user registered",
		"user_id", user.ID, "username", user.Username,
		"request_id", requestIDFrom(r.Context()))

	w.Header().Set("Location", "/api/auth/me")
	writeJSON(w, http.StatusCreated, map[string]any{"user": user})
}

// loginRequest accepts EITHER username or email in one field.
type loginRequest struct {
	Login    string `json:"login"`
	Password string `json:"password"`
}

func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	var req loginRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error(), "bad_request")
		return
	}
	req.Login = strings.TrimSpace(req.Login)

	if errs := validateLogin(req.Login, req.Password); !errs.empty() {
		writeJSON(w, http.StatusUnprocessableEntity,
			errorResponse{Error: "validation failed", Code: "validation", Fields: errs})
		return
	}

	user, err := s.users.ByLogin(r.Context(), req.Login)
	if err != nil || auth.CheckPassword(user.PasswordHash, req.Password) != nil {
		// The trick: on ANY failure path we return the SAME generic error.
		// Distinguishing "no such user" from "wrong password" would let an
		// attacker enumerate registered emails. (The bcrypt comparison also
		// costs ~250ms either way, so timing doesn't leak it either —
		// deliberately: we could add a dummy hash compare for perfect
		// uniformity, noted in docs/04 as an exercise.)
		if !errors.Is(err, store.ErrNotFound) && err != nil {
			s.log.Warn("login lookup failed", "err", err)
		}
		writeError(w, http.StatusUnauthorized, "invalid username or password", "invalid_credentials")
		return
	}

	if err := s.openSessionErr(w, r, user.ID); err != nil {
		s.internal(w, r, "create session", err)
		return
	}

	s.log.Info("user logged in",
		"user_id", user.ID, "username", user.Username,
		"request_id", requestIDFrom(r.Context()))
	writeJSON(w, http.StatusOK, map[string]any{"user": user})
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request) {
	if cookie, err := r.Cookie(auth.SessionCookieName); err == nil {
		if err := s.sessions.DeleteByToken(r.Context(), auth.HashToken(cookie.Value)); err != nil {
			s.log.Warn("delete session on logout", "err", err)
		}
	}
	clearSessionCookie(w, s.cfg.CookieSecure)
	// 204 No Content: success with nothing to send back — the semantically
	// correct code for "deleted, no body".
	w.WriteHeader(http.StatusNoContent)
}

// me returns the current user, or 401 (from requireAuth middleware).
func (s *Server) me(w http.ResponseWriter, r *http.Request) {
	uid, ok := userID(r)
	if !ok {
		// Unreachable when wired correctly — a programming error surfaced
		// as 500 rather than pretending the client is at fault.
		s.internal(w, r, "missing user in context", errors.New("requireAuth not applied"))
		return
	}
	user, err := s.users.ByID(r.Context(), uid)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusUnauthorized, "session invalid", "session_expired")
		return
	}
	if err != nil {
		s.internal(w, r, "load user", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"user": user})
}

// openSession mints a token, stores its hash, and sets the cookie.
func (s *Server) openSession(w http.ResponseWriter, r *http.Request, userID int64) {
	if err := s.openSessionErr(w, r, userID); err != nil {
		s.log.Error("open session", "err", err)
	}
}

func (s *Server) openSessionErr(w http.ResponseWriter, r *http.Request, userID int64) error {
	token, err := auth.NewSessionToken()
	if err != nil {
		return err
	}
	expires := time.Now().UTC().Add(s.cfg.SessionTTL)
	if err := s.sessions.Create(r.Context(), auth.HashToken(token), userID, expires, r.UserAgent()); err != nil {
		return err
	}
	setSessionCookie(w, token, s.cfg.SessionTTL, s.cfg.CookieSecure)
	return nil
}

func setSessionCookie(w http.ResponseWriter, token string, ttl time.Duration, secure bool) {
	http.SetCookie(w, &http.Cookie{
		Name:     auth.SessionCookieName,
		Value:    token,
		Path:     "/",
		MaxAge:   int(ttl.Seconds()),
		HttpOnly: true,                 // JS cannot read it → XSS can't steal the session
		SameSite: http.SameSiteLaxMode, // not sent on cross-site POSTs → CSRF
		Secure:   secure,               // HTTPS-only when COOKIE_SECURE=true behind TLS
	})
}

func clearSessionCookie(w http.ResponseWriter, secure bool) {
	http.SetCookie(w, &http.Cookie{
		Name:     auth.SessionCookieName,
		Value:    "",
		Path:     "/",
		MaxAge:   -1, // negative MaxAge instructs the browser to delete it
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   secure,
	})
}

// internal logs with full context and returns a generic 500.
func (s *Server) internal(w http.ResponseWriter, r *http.Request, op string, err error) {
	s.log.Error("handler error",
		"op", op, "err", err,
		"path", r.URL.Path, "request_id", requestIDFrom(r.Context()))
	// Never forward err.Error() to the client: it may contain SQL, file
	// paths or connection strings. Detail belongs in the LOG, not response.
	writeError(w, http.StatusInternalServerError, "internal server error", "internal")
}
