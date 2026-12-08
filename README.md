# ✓ Tasks

A multi-user to-do application with accounts, priorities, due dates, and
filtering — built with Go, PostgreSQL, Docker, Prometheus, and Grafana.

**Register → log in → create tasks → sort by priority → filter by date →
complete, edit, delete.** Every user sees only their own tasks.

## Features

- **Accounts** — register, login, logout; bcrypt-hashed passwords;
  server-side sessions stored in PostgreSQL
- **Tasks** — create, edit, delete, complete/uncomplete (toggle)
- **Priorities** — Low / Medium / High / Urgent (1–4), ordered numerically
- **Dates** — optional due date & time, filter by a date range,
  sort by priority, due date, creation time, or title
- **Multi-user isolation** — every query is scoped to the logged-in user;
  another user's task ID returns 404
- **Validation** — per-field error messages (`422`) and a consistent JSON
  error envelope across the API
- **Observability** — structured JSON logs with request IDs, Prometheus
  metrics (RED), alert rules, and a provisioned Grafana dashboard

## Tech stack

| Layer | Technology |
|---|---|
| Backend | Go 1.27, stdlib `net/http` (Go 1.22 routing), no framework |
| Database | PostgreSQL 16, `database/sql` + pgx driver, SQL migrations |
| Frontend | Hand-written HTML + CSS + vanilla JS, embedded in the binary |
| Packaging | Docker, multi-stage build, Docker Compose (4 services) |
| Metrics | Prometheus + Grafana + alert rules |

## Quick start

### Prerequisites

- **Docker Desktop** (with WSL2) — bundles the Engine + Compose; no Go or
  PostgreSQL install needed.
- Optional, for local development without containers: **Go ≥ 1.26**.

### Run everything

```powershell
docker compose up --build -d
docker compose ps          # all four services should be (healthy)
```

| Service | URL | Credentials |
|---|---|---|
| **App** | http://localhost:8080 | register a new account |
| **Prometheus** | http://localhost:9090 | — |
| **Grafana** | http://localhost:3000 | `admin` / `admin` |

The app applies its migrations on boot, Prometheus starts scraping
`/metrics` within 10 seconds, and the Grafana dashboard
(**"RED dashboard — todo-app"**) is provisioned automatically.

### Stop

```powershell
docker compose down        # stop, KEEP your data (named volumes)
docker compose down -v     # stop and DELETE all data — start fresh
```

---

## No `make`? PowerShell equivalents

The [`Makefile`](Makefile) targets map to plain commands:

| `make …` | PowerShell equivalent |
|---|---|
| `make up` | `docker compose up --build -d` |
| `make down` | `docker compose down` |
| `make logs` | `docker compose logs -f app` |
| `make psql` | `docker compose exec db psql -U todo -d todo` |
| `make test` | `go test ./...` |
| `make vet` | `go vet ./...` |
| `make fmt` | `gofmt -w .` |
| `make build` | `go build -o bin/server ./cmd/server` |
| `make run` | `go run ./cmd/server` |

> **Windows note:** in a fresh PowerShell window you may need
> `$env:Path = "C:\Program Files\Go\bin;" + $env:Path` if Go isn't on PATH.

---

## Architecture

```
Browser ── HTML/CSS/JS (embedded in the Go binary)
   │
   ▼ :8080
┌──────────────────────────────────────────────┐
│ app  (Go, net/http + middleware chain)       │
│   requestID → logging → metrics → recover    │
│   → routing → auth → handler → store (SQL)   │
└──────┬───────────────────────────────────────┘
       │ db:5432 (service DNS)          │ /metrics scraped every 10s
       ▼                               ▼
┌─────────────────┐            ┌────────────────┐
│ db  (PostgreSQL │            │ prometheus     │──PromQL──▶ grafana :3000
│ 16, migrations) │            │ :9090 (+alerts)│            (provisioned)
└─────────────────┘            └────────────────┘
```

**Layout:**

```
cmd/server/        entrypoint: wiring, graceful shutdown, session janitor
internal/config/   env-var configuration
internal/db/       connection pool + transactional migration runner
internal/httpapi/  router, handlers, middleware, metrics wiring (+ tests)
internal/store/    SQL layer: users, tasks, sessions
internal/auth/     bcrypt hashing, session tokens
internal/logging/  log/slog: JSON in production, text in dev
internal/metrics/  Prometheus metrics (RED)
migrations/        0001_init.sql, 0002_sessions.sql  (embedded)
web/               index/login/register + css/js      (embedded)
deployments/       prometheus config+alerts, grafana provisioning
```

**Key design decisions:**

- **Go stdlib only** — `net/http` with Go 1.22 method routing; no web framework.
- **`database/sql` + pgx** — hand-written SQL, no ORM; placeholders for
  values, whitelists for identifiers (SQL-injection safe).
- **Server-side sessions** in Postgres — hashed tokens in an `HttpOnly`
  cookie, not JWTs.
- **Embedded frontend** — `//go:embed` compiles HTML/CSS/JS into the binary;
  the container ships one file.
- **Multi-stage Docker build** — ~15MB final image, non-root user.
- **RED metrics + structured logs** — request/error/duration metrics with
  dashboards and alert rules included.

---

## API reference

All endpoints are JSON. Session cookie (`todo_session`) is set on
login/register; protected routes return `401` without it.

| Method | Path | Description |
|---|---|---|
| `POST` | `/api/auth/register` | `{username, email, password}` → creates user + session |
| `POST` | `/api/auth/login` | `{login, password}` (username *or* email) → session |
| `POST` | `/api/auth/logout` | clears the session |
| `GET` | `/api/auth/me` | current user |
| `GET` | `/api/tasks` | list — query params below |
| `POST` | `/api/tasks` | `{title, description?, priority?, due_at?}` → `201` |
| `GET` | `/api/tasks/{id}` | one task (404 if not yours) |
| `PATCH` | `/api/tasks/{id}` | partial update (title/description/priority/due_at/completed) |
| `POST` | `/api/tasks/{id}/toggle` | complete ↔ uncomplete |
| `DELETE` | `/api/tasks/{id}` | `204 No Content` |
| `GET` | `/healthz` | liveness (no auth) |
| `GET` | `/readyz` | readiness — pings the DB (no auth) |
| `GET` | `/metrics` | Prometheus metrics (no auth) |

**List query params:** `sort=priority|due_at|created_at|title`,
`order=asc|desc`, `completed=true|false`, `from=YYYY-MM-DD`, `to=YYYY-MM-DD`.

**Errors** use one envelope everywhere:
`{"error": "human message", "code": "machine_code", "fields": {...}}`.

Quick try (PowerShell):

```powershell
$s = New-Object Microsoft.PowerShell.Commands.WebRequestSession
Invoke-RestMethod http://localhost:8080/api/auth/login -Method Post `
  -ContentType 'application/json' -Body (@{login='bob';password='password123'}|ConvertTo-Json) `
  -WebSession $s
(Invoke-RestMethod 'http://localhost:8080/api/tasks?sort=priority&order=desc' -WebSession $s).tasks
```

---

## Development loop

```powershell
go vet ./...          # static analysis
go test ./...         # unit tests (no database needed — in-memory fakes)
gofmt -w .            # format before committing
docker compose up -d --build app     # rebuild & restart ONLY the app
```

Tests use `httptest` + in-memory fakes, so the HTTP layer runs without a
database. Open `internal/httpapi/httpapi_test.go` for examples of
table-driven tests.

## Configuration

Environment variables (see `.env.example` and `docker-compose.yml`):

| Variable | Default | Purpose |
|---|---|---|
| `DATABASE_URL` | — | PostgreSQL connection string |
| `ADDR` | `:8080` | HTTP listen address |
| `ENV` | `development` | `production` = JSON logs |
| `COOKIE_SECURE` | `false` | `true` only behind HTTPS |
| `SESSION_TTL` | `168h` | session lifetime |
| `DB_MAX_CONNS` | `20` | Go connection-pool size |
| `SHUTDOWN_TIMEOUT` | `10s` | graceful-shutdown drain time |
