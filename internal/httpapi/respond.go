package httpapi

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
)

// maxBodyBytes caps request bodies. Without it, a client could send a
// 10GB body and exhaust memory — a trivial denial-of-service.
const maxBodyBytes = 1 << 20 // 1 MiB

// errorResponse is our uniform error envelope. Clients (the JS frontend)
// can rely on: {"error": "human message", "code": "machine_code"}.
type errorResponse struct {
	Error  string            `json:"error"`
	Code   string            `json:"code,omitempty"`
	Fields map[string]string `json:"fields,omitempty"`
}

// writeJSON serializes v with the given status code.
// Content-Type is set EXPLICITLY: browsers and fetch() use it to decide how
// to parse the body (JSON vs HTML vs binary).
func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status) // must come before any body write

	// json.Marshal here (vs Encode) so encoding errors surface as a 500
	// instead of a truncated 200 body. Our types are simple, so this is
	// effectively unreachable — but fail loudly if it ever happens.
	body, err := json.Marshal(v)
	if err != nil {
		http.Error(w, `{"error":"internal encoding failure"}`, http.StatusInternalServerError)
		return
	}
	_, _ = w.Write(append(body, '\n')) // JSON Lines style: newline-terminated
}

func writeError(w http.ResponseWriter, status int, msg, code string) {
	writeJSON(w, status, errorResponse{Error: msg, Code: code})
}

// decodeJSON reads and parses a JSON request body into dst.
//
// TWO SAFETY FEATURES:
//  1. MaxBytesReader — rejects oversized bodies (see maxBodyBytes).
//  2. DisallowUnknownFields — a typo like "titel" becomes a 400 instead of
//     silently doing nothing. Strict input, strict validation.
func decodeJSON(r *http.Request, dst any) error {
	body := http.MaxBytesReader(nil, r.Body, maxBodyBytes)
	defer r.Body.Close()

	dec := json.NewDecoder(body)
	dec.DisallowUnknownFields()

	if err := dec.Decode(dst); err != nil {
		return fmt.Errorf("invalid JSON body: %w", err)
	}
	// After the first value, the stream must be empty: rejects
	// {"a":1}{"b":2} (two objects in one request).
	if dec.More() {
		return errors.New("body must contain a single JSON object")
	}
	return nil
}

// readRawBody returns the raw body bytes (used by PATCH, which needs to
// distinguish "field absent" from "field set to null").
func readRawBody(r *http.Request) ([]byte, error) {
	body := http.MaxBytesReader(nil, r.Body, maxBodyBytes)
	defer r.Body.Close()
	b, err := io.ReadAll(body)
	if err != nil {
		return nil, fmt.Errorf("read body: %w", err)
	}
	return b, nil
}
