# ============================================================================
# Makefile — one-word commands for the whole project.
#
# Usage:  make run | make test | make up | make logs ...
# (On Windows without make: PowerShell alternatives are in README.md.)
#
# HOW IT WORKS: each "target" is a rule:  target: dependencies \n <TAB>command
# `.PHONY` marks targets that don't produce a file — without it, a file
# named "build" would make `make build` think it's already done.
# ============================================================================

APP      := server
MODULE   := todoapp
GO       := go

.PHONY: all run build test vet fmt tidy up down logs psql clean help

all: vet test build ## Lint + test + build

help: ## Show available targets
	@grep -E '^[a-zA-Z_-]+:.*?## .*$$' $(MAKEFILE_LIST) | \
	  awk 'BEGIN {FS = ":.*?## "}; {printf "  \033[36m%-10s\033[0m %s\n", $$1, $$2}'

run: ## Start the app locally (needs a running PostgreSQL, see README)
	$(GO) run ./cmd/server

build: ## Compile a binary into ./bin/
	mkdir -p bin
	CGO_ENABLED=0 $(GO) build -trimpath -o bin/$(APP) ./cmd/server

test: ## Run unit tests
	$(GO) test ./...

vet: ## `go vet` — Go's built-in static analysis (catches real bugs)
	$(GO) vet ./...

fmt: ## Format all source files (do this BEFORE committing)
	gofmt -w .

tidy: ## Sync go.mod / go.sum with the code
	$(GO) mod tidy

up: ## Build & start the full stack (app + db + prometheus + grafana)
	docker compose up --build -d

down: ## Stop everything (add -v to also DELETE volumes/data)
	docker compose down

logs: ## Tail application logs (structured JSON in production)
	docker compose logs -f app

psql: ## Open a psql shell inside the database container
	docker compose exec db psql -U todo -d todo

clean: ## Remove local build artifacts
	rm -rf bin
