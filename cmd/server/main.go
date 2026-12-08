// Command server is the application entrypoint: it wires dependencies,
// starts HTTP, and shuts down gracefully.
//
// GO PROGRAM EXECUTION MODEL:
//   - func main() runs in the MAIN GOROUTINE.
//   - go f() spawns a NEW GOROUTINE (lightweight thread: ~2KB stack,
//     millions of them are fine — cheap concurrency is Go's headline feature).
//   - Channels (chan T) are how goroutines synchronize without locks.
package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"todoapp/internal/config"
	"todoapp/internal/db"
	"todoapp/internal/httpapi"
	"todoapp/internal/logging"
	"todoapp/internal/metrics"
	"todoapp/internal/store"
	"todoapp/migrations"
)

func main() {
	// Config failure is fatal at boot: better to crash loudly immediately
	// than to run misconfigured and fail mysteriously later.
	cfg, err := config.Load()
	if err != nil {
		slog.Default().Error("configuration error", "err", err)
		os.Exit(1)
	}
	log := logging.New(cfg.Env)

	// signal.NotifyContext cancels ctx on SIGINT (Ctrl-C) or SIGTERM
	// (what `docker stop` sends). Everything below derives from ctx, so
	// one signal unwinds the whole app cleanly.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// ---- database -------------------------------------------------
	pool, err := db.Open(ctx, cfg.DatabaseURL, cfg.DBMaxConns)
	if err != nil {
		log.Error("database unavailable", "err", err)
		os.Exit(1)
	}
	defer pool.Close() // closes idle connections; runs at process exit

	applied, err := db.Migrate(ctx, pool, migrations.FS)
	if err != nil {
		log.Error("migrations failed", "err", err)
		os.Exit(1)
	}
	log.Info("database ready", "migrations_applied", applied)

	// From this point we CAN serve traffic: publish readiness immediately.
	// (Otherwise app_ready stays at its default 0 until the first /readyz
	// call, and the Grafana panel would lie "NOT READY" at boot.)
	metrics.Ready.Set(1)

	// ---- stores (data layer) --------------------------------------
	users := store.NewUserStore(pool)
	sessions := store.NewSessionStore(pool)
	tasks := store.NewTaskStore(pool)

	// ---- housekeeping ---------------------------------------------
	// goroutine: purge expired sessions every hour until ctx is cancelled.
	go sessionJanitor(ctx, log, sessions, time.Hour)

	// ---- HTTP server ----------------------------------------------
	handler := httpapi.NewRouter(cfg, log, users, sessions, tasks, pool)

	srv := &http.Server{
		Addr:    cfg.Addr,
		Handler: handler,
		// TIMEouts PROTECT THE PROCESS: without them a client can hold a
		// connection (and a goroutine + memory) forever — slowloris DoS.
		ReadHeaderTimeout: 5 * time.Second,   // headers must arrive fast
		ReadTimeout:       15 * time.Second,  // full request body
		WriteTimeout:      30 * time.Second,  // response must go out
		IdleTimeout:       120 * time.Second, // keep-alive between requests
		// ErrorLog defaults to stderr as plain text; route it to slog?
		// (Exercise: implement log/slog's log.Logger adapter.)
	}

	// ListenAndServe BLOCKS, so run it in its own goroutine and report the
	// result on a channel — the idiom for "background task + main flow".
	serverErr := make(chan error, 1)
	go func() {
		log.Info("server listening",
			"addr", cfg.Addr, "env", cfg.Env,
			"pid", os.Getpid())
		serverErr <- srv.ListenAndServe()
	}()

	// ---- wait for shutdown signal OR server failure ----------------
	select {
	case err := <-serverErr:
		if !errors.Is(err, http.ErrServerClosed) {
			log.Error("server failed", "err", err)
			os.Exit(1)
		}
	case <-ctx.Done():
		log.Info("shutdown signal received, draining connections...")
	}

	// GRACEFUL SHUTDOWN: stop accepting NEW connections, then give
	// IN-FLIGHT requests up to ShutdownTimeout to finish. Clients see no
	// dropped responses; a hard kill would cut them mid-flight.
	shutdownCtx, cancel := context.WithTimeout(context.Background(), cfg.ShutdownTimeout)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		log.Warn("forced shutdown", "err", err)
		_ = srv.Close() // last resort: kill remaining connections
	}
	log.Info("server stopped cleanly")
}

// sessionJanitor deletes expired rows on a ticker.
//
// LOOP + CONTEXT PATTERN: for { select { case <-ctx.Done(): return;
// case <-ticker.C: work } } — cancellable background work. select BLOCKS
// until one channel is ready (Go's `switch` over channel events).
func sessionJanitor(ctx context.Context, log *slog.Logger, sessions store.SessionStore, every time.Duration) {
	ticker := time.NewTicker(every)
	defer ticker.Stop() // ticker.Stop releases the runtime timer

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			jctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			n, err := sessions.DeleteExpired(jctx)
			cancel() // ALWAYS cancel a WithTimeout context (resource leak)
			if err != nil {
				log.Warn("session cleanup failed", "err", err)
				continue
			}
			if n > 0 {
				log.Info("purged expired sessions", "count", n)
			}
		}
	}
}
