.DEFAULT_GOAL := help

.PHONY: help format test test-integration test-race vet lint audit verify-backup load-test check run admin reconcile-files migrate-up migrate-down docker-db-up docker-up docker-admin docker-migrate docker-all-up docker-down

help:
	@grep -E '^[a-zA-Z_-]+:.*?## ' $(MAKEFILE_LIST) | awk 'BEGIN {FS = ":.*?## "}; {printf "%-18s %s\n", $$1, $$2}'

format: ## Format Go source files.
	gofmt -w $$(find . -name '*.go' -not -path './vendor/*')

test: ## Run unit and integration tests available to the current environment.
	go test ./...

test-integration: ## Run PostgreSQL concurrency tests against an isolated database.
	INTEGRATION_DATABASE_URL="$${INTEGRATION_DATABASE_URL:-postgres://azmoon_saz:azmoon_saz@localhost:5433/azmoon_saz?sslmode=disable}" go test -tags=integration ./internal/integration -count=1

test-race: ## Run tests with the Go race detector.
	go test -race ./...

vet: ## Run Go's static analyzer.
	go vet ./...

lint: ## Run the configured Go linter.
	golangci-lint run ./...

audit: ## Run local static and dependency vulnerability checks.
	go vet ./...
	go list -m all
	@if command -v govulncheck >/dev/null 2>&1; then govulncheck ./...; else echo 'govulncheck is not installed; install golang.org/x/vuln/cmd/govulncheck for vulnerability scanning.'; fi

verify-backup: ## Back up PostgreSQL and restore it into an explicitly supplied disposable database.
	SOURCE_DATABASE_URL="$${SOURCE_DATABASE_URL:?Set SOURCE_DATABASE_URL}" RESTORE_DATABASE_URL="$${RESTORE_DATABASE_URL:?Set RESTORE_DATABASE_URL}" bash docs/scripts/verify_postgres_backup.sh

load-test: ## Run the dependency-free readiness smoke load test.
	bash docs/scripts/load_test_health.sh

check: format test test-race vet lint ## Run all local quality gates.

run: ## Start the API against DATABASE_URL.
	go run ./cmd/api

admin: ## Start the internal admin panel against DATABASE_URL.
	go run ./cmd/admin

reconcile-files: ## Remove expired reservations and deleted file objects.
	go run ./cmd/reconcile-files

migrate-up: ## Apply forward PostgreSQL migrations.
	migrate -path migrations -database "$$DATABASE_URL" up

migrate-down: ## Revert the latest PostgreSQL migration.
	migrate -path migrations -database "$$DATABASE_URL" down 1

docker-up: ## Start the local PostgreSQL and API containers.
	docker compose --env-file .env -f deploy/docker-compose.yml up --build

docker-admin: ## Start the internal admin panel container and its dependencies.
	docker compose --env-file .env -f deploy/docker-compose.yml --profile admin up --build admin

docker-migrate: ## Apply database migrations through a temporary Docker container.
	docker compose --env-file .env -f deploy/docker-compose.yml --profile migrate run --rm migrate

docker-all-up: ## Migrate and start PostgreSQL, the API, and the admin panel in the background.
	docker compose --env-file .env -f deploy/docker-compose.yml up -d postgres
	docker compose --env-file .env -f deploy/docker-compose.yml --profile migrate run --rm migrate
	docker compose --env-file .env -f deploy/docker-compose.yml --profile admin up -d --build

docker-db-up: ## Start only the local PostgreSQL container.
	docker compose --env-file .env -f deploy/docker-compose.yml up -d postgres

docker-down: ## Stop the local development containers.
	docker compose --env-file .env -f deploy/docker-compose.yml down
