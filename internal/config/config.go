// Package config loads all runtime configuration from environment variables.
//
// WHY ENVIRONMENT VARIABLES?  Twelve-Factor App (the classic methodology for
// building SaaS apps) says config belongs in the environment. This is critical
// for Docker: the SAME image runs in dev, staging and prod — only the
// environment variables change between them. We never rebuild to reconfigure.
package config

import (
	"fmt"
	"os"
	"strconv"
	"time"
)

type Config struct {
	// Addr is the TCP address for the HTTP server, e.g. ":8080".
	Addr string

	// DatabaseURL is a PostgreSQL connection string, e.g.
	// postgres://user:pass@host:5432/dbname?sslmode=disable
	DatabaseURL string

	// Env is "development" or "production". Controls log format verbosity
	// and whether detailed errors are shown to clients.
	Env string

	// SessionTTL is how long a login session stays valid before the user
	// must log in again.
	SessionTTL time.Duration

	// ShutdownTimeout bounds graceful shutdown: we wait for in-flight
	// requests to finish, but never longer than this.
	ShutdownTimeout time.Duration

	// DBMaxConns caps the Go-side connection pool. PostgreSQL's default
	// max_connections is 100; several app replicas must share that budget.
	DBMaxConns int

	// CookieSecure marks session cookies "Secure" (HTTPS-only).
	//
	// SEPARATE FROM ENV ON PURPOSE: "production" controls log format,
	// "secure cookies" depends on whether TLS terminates in front of us.
	// A production deployment behind plain HTTP (internal network, dev
	// cluster) still needs Secure=false — coupling these two caused a real
	// bug: Secure cookies are silently DROPPED by clients over http://,
	// which looked like "everyone is logged out" for no visible reason.
	CookieSecure bool
}

// Load reads configuration from the process environment, applying sensible
// defaults so the app runs out-of-the-box in development.
func Load() (Config, error) {
	cfg := Config{
		Addr:            get("ADDR", ":8080"),
		DatabaseURL:     os.Getenv("DATABASE_URL"),
		Env:             get("ENV", "development"),
		SessionTTL:      getDuration("SESSION_TTL", 7*24*time.Hour),
		ShutdownTimeout: getDuration("SHUTDOWN_TIMEOUT", 10*time.Second),
		DBMaxConns:      getInt("DB_MAX_CONNS", 20),
		CookieSecure:    getBool("COOKIE_SECURE", false),
	}

	if cfg.DatabaseURL == "" {
		// %w would wrap an error; here we build a plain one. Returning an
		// error instead of panicking keeps failure handling explicit.
		return Config{}, fmt.Errorf("DATABASE_URL is required (e.g. postgres://todo:todo@localhost:5432/todo?sslmode=disable)")
	}
	return cfg, nil
}

func get(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func getInt(key string, fallback int) int {
	v := os.Getenv(key)
	if v == "" {
		return fallback
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return fallback
	}
	return n
}

func getDuration(key string, fallback time.Duration) time.Duration {
	v := os.Getenv(key)
	if v == "" {
		return fallback
	}
	d, err := time.ParseDuration(v)
	if err != nil {
		return fallback
	}
	return d
}

func getBool(key string, fallback bool) bool {
	v := os.Getenv(key)
	if v == "" {
		return fallback
	}
	b, err := strconv.ParseBool(v)
	if err != nil {
		return fallback
	}
	return b
}
