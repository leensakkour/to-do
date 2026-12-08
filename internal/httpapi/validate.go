package httpapi

import (
	"fmt"
	"regexp"
	"strings"
	"time"
)

// Input validation lives BEFORE any SQL runs. Never trust the client:
// browsers validate too, but attackers don't use browsers.

var (
	usernameRe = regexp.MustCompile(`^[a-z0-9_]{3,50}$`)
	// Deliberately simple email check: it only needs to reject obvious
	// garbage. Full RFC 5322 validation is a known trap (regexes for it are
	// thousands of characters long). Real systems also send a confirmation
	// email — the address's owner is the only true validator.
	emailRe = regexp.MustCompile(`^[^@\s]+@[^@\s]+\.[a-z]{2,}$`)
)

type fieldErrors map[string]string

func (f fieldErrors) empty() bool { return len(f) == 0 }

// validateRegister checks the registration payload.
func validateRegister(username, email, password string) fieldErrors {
	errs := fieldErrors{}

	if !usernameRe.MatchString(username) {
		errs["username"] = "3-50 characters: lowercase letters, digits, underscore"
	}
	if len(email) > 255 || !emailRe.MatchString(strings.ToLower(email)) {
		errs["email"] = "enter a valid email address"
	}
	if len(password) < 8 {
		errs["password"] = "at least 8 characters"
	} else if len(password) > 72 {
		// bcrypt silently truncates input longer than 72 bytes — the user
		// would think they set a longer password than actually counts.
		errs["password"] = "at most 72 characters"
	}
	return errs
}

// validateLogin: minimal — we check the password's correctness against the
// stored hash later, so only presence/length matter here.
func validateLogin(login, password string) fieldErrors {
	errs := fieldErrors{}
	if strings.TrimSpace(login) == "" {
		errs["login"] = "username or email is required"
	}
	if password == "" {
		errs["password"] = "password is required"
	}
	return errs
}

// validateNewTask checks task creation input.
func validateNewTask(title, description string, priority int) fieldErrors {
	errs := fieldErrors{}
	if t := strings.TrimSpace(title); t == "" {
		errs["title"] = "title is required"
	} else if len(t) > 200 {
		errs["title"] = "max 200 characters"
	}
	if len(description) > 5000 {
		errs["description"] = "max 5000 characters"
	}
	if priority < 1 || priority > 4 {
		errs["priority"] = "must be 1 (Low) through 4 (Urgent)"
	}
	return errs
}

// parseTimeParam accepts either a full RFC3339 timestamp or a bare date
// ("2026-01-15"). Bare dates are expanded by `endOfDay`:
//
//	2026-01-15 from -> 2026-01-15T00:00:00Z
//	2026-01-15 to   -> 2026-01-15T23:59:59.999Z
//
// Without endOfDay, filtering "to 2026-01-15" would silently exclude that
// entire day — the classic off-by-one-day bug.
func parseTimeParam(v string, endOfDay bool) (*time.Time, error) {
	if v == "" {
		return nil, nil
	}
	if t, err := time.Parse(time.RFC3339, v); err == nil {
		return &t, nil
	}
	t, err := time.Parse("2006-01-02", v)
	if err != nil {
		return nil, fmt.Errorf("expected date (2006-01-02) or RFC3339 timestamp")
	}
	if endOfDay {
		t = t.Add(24*time.Hour - time.Millisecond)
	}
	return &t, nil
}
