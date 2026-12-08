// Package logging configures structured logging with log/slog (stdlib since
// Go 1.21).
//
// STRUCTURED vs PLAIN LOGS
//
//	Plain:   2024-01-01 user bob logged in           <- humans parse this
//	Structured (JSON):
//	  {"time":"...","level":"INFO","msg":"user logged in",
//	   "user":"bob","request_id":"a1b2"}             <- machines parse this
//
// In Docker, containers write to stdout and the logging driver ships the
// lines elsewhere. Machines (and Grafana/Loki/Elasticsearch) need JSON so
// they can search by field: `request_id:a1b2 AND level:ERROR`.
// Go's log/slog gives us this for free with zero third-party dependencies.
package logging

import (
	"log/slog"
	"os"
)

// New builds the root logger used by the whole process.
//
// env=development -> pretty, human-readable text (easy to read in a terminal)
// env=production   -> one JSON object per line (easy for machines to parse)
//
// Notice this returns an *slog.Logger, not a concrete type: functions in this
// codebase accept the interface so they don't care which implementation runs.
func New(env string) *slog.Logger {
	opts := &slog.HandlerOptions{
		// Below INFO in production to avoid drowning the logs; verbose in dev.
		Level: slog.LevelInfo,
	}

	var handler slog.Handler
	if env == "production" {
		handler = slog.NewJSONHandler(os.Stdout, opts)
	} else {
		// TextHandler indents nested groups readably.
		handler = slog.NewTextHandler(os.Stdout, opts)
	}

	// sloggers are concurrency-safe: every goroutine may log through the
	// same handle (Go protects the underlying writer with a mutex).
	return slog.New(handler)
}
