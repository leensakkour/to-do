# syntax=docker/dockerfile:1
# ============================================================================
# Dockerfile — MULTI-STAGE BUILD
#
# THE CORE IDEA: build tools (Go compiler, source code, module cache) are
# HUGE (~800MB). The runtime only needs one binary (~15MB). Multi-stage
# builds let each stage use the image it needs — and ONLY the artifacts
# from the last stage ship to production.
#
#   stage 1 "build"  → golang image, compiles the binary   (never shipped)
#   stage 2 "runtime"→ tiny alpine, copies just the binary (this is the image)
#
# LAYER CACHING, THE RULE: Docker caches each instruction's result and
# REUSES it if the instruction and its inputs are unchanged. Order matters:
#   1. Copy files that change rarely FIRST (go.mod) → cache hits forever
#   2. Copy files that change often LAST (source)  → only this re-runs
# `go mod download` is expensive (~30s); burying it behind a COPY . would
# force it to re-run on every code edit. This ordering makes rebuilds ~1s.
# ============================================================================

# ---- Stage 1: build --------------------------------------------------------
FROM golang:1.27-alpine AS build

# "cd /src" inside the container
WORKDIR /src

# Git is needed because `go mod download` fetches some modules via git.
RUN apk add --no-cache git

# Step 1: dependencies only (cached unless go.mod/go.sum change).
COPY go.mod go.sum ./
RUN go mod download

# Step 2: source code. This layer re-runs whenever any .go file changes —
# but the download above is already cached.
COPY . .

# CGO_ENABLED=0 → pure Go, no libc dependency → the binary runs on ANY
# Linux (and in a FROM-scratch image with no OS at all).
# -trimpath -ldflags="-s -w" → strip paths & debug info → smaller binary.
RUN CGO_ENABLED=0 GOOS=linux go build \
    -trimpath \
    -ldflags="-s -w" \
    -o /out/server ./cmd/server

# ---- Stage 2: runtime ------------------------------------------------------
FROM alpine:3.20 AS runtime

# ca-certificates: TLS roots (future HTTPS calls). tzdata: IANA timezone
# database — WITHOUT it, time.LoadLocation("Europe/Paris") fails and any
# non-UTC timezone panics. Cheap insurance.
RUN apk add --no-cache ca-certificates tzdata

# BEST PRACTICE: never run as root inside a container.
# If an attacker escapes the app, they'd be root in the container —
# a non-root user caps that blast radius. Create a dedicated UID/GID.
RUN addgroup -S app && adduser -S -G app -u 10001 app

# Copy ONLY the finished artifact from stage 1.
# No source, no compiler, no package manager — a small attack surface.
COPY --from=build /out/server /usr/local/bin/server

# Drop privileges for everything below — never run as root.
USER app

# Informational only: EXPOSE does NOT publish a port (that's `ports:` in
# compose). It documents intent and lets Docker network them automatically.
EXPOSE 8080

# exec form (JSON array): signals go DIRECTLY to our process.
# Shell form (sh -c "...") would put a shell in between, and SIGTERM
# (docker stop) would never reach the Go app → no graceful shutdown.
ENTRYPOINT ["/usr/local/bin/server"]
