# ✓ Tasks — a multi-user to-do app that teaches four technologies

A complete, working to-do application built to teach **Docker, Go,
PostgreSQL, and Observability** end-to-end — not as slides, but as a real
system you can run, break, query, and watch.

**Register → log in → create tasks → sort by priority → filter by date →
complete, edit, delete** — with every layer of the stack underneath it open
for study.

## The four chapters (your course)

| # | Technology | Chapter | Hands-on highlight |
|---|---|---|---|
| 1 | **Docker** | [docs/01-docker.md](docs/01-docker.md) | Prove layer caching; break the DB and watch healthchecks react |
| 2 | **Go** | [docs/02-go.md](docs/02-go.md) | Trace one request through the middleware chain; add an endpoint |
| 3 | **PostgreSQL** | [docs/03-postgres.md](docs/03-postgres.md) | `EXPLAIN ANALYZE` with/without the index; violate constraints on purpose |
| 4 | **Observability** | [docs/04-observability.md](docs/04-observability.md) | PromQL queries, structured-log debugging, fire a real alert |

Each chapter ends with a checklist. Code comments throughout the repo point
back to the chapter that explains them.

---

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
| **App** | http://localhost:8080 | register a new account, or use `bob` / `password123` |
| **Prometheus** | http://localhost:9090 | — |
| **Grafana** | http://localhost:3000 | `admin` / `admin` |

That's it. The app applies its 2 migrations on boot, Prometheus starts
scraping `/metrics` within 10 seconds, and the Grafana dashboard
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
docs/              the four chapters
```

**Key design decisions** (each explained in its chapter):

- **Go stdlib only** — `net/http` with Go 1.22 method routing; no web framework.
- **`database/sql` + pgx** — hand-written SQL, no ORM; placeholders for
  values, whitelists for identifiers.
- **Server-side sessions** in Postgres — hashed tokens in an `HttpOnly`
  cookie, not JWTs.
- **Embedded frontend** — `//go:embed` compiles HTML/CSS/JS into the binary;
  the container ships one file.
- **Multi-stage Docker build** — ~15MB final image, non-root user.
- **RED metrics + structured logs** — the two observability pillars,
  provisioned dashboards and four alert rules included.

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
go test ./...         # unit tests (7 tests, no database needed)
gofmt -w .            # format before committing
docker compose up -d --build app     # rebuild & restart ONLY the app
```

Tests use `httptest` + in-memory fakes — see
[docs/02-go.md](docs/02-go.md) Exercise 4.

---

## Where to start reading?

1. [docs/01-docker.md](docs/01-docker.md) — how this thing ships.
2. [docs/02-go.md](docs/02-go.md) — how a request flows through the code.
3. [docs/03-postgres.md](docs/03-postgres.md) — how the data is shaped and indexed.
4. [docs/04-observability.md](docs/04-observability.md) — how you know what it's doing.

Or just open <http://localhost:8080>, break something, and use the logs,
metrics, and `EXPLAIN ANALYZE` to find out why. That's the course.
