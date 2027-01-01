# Manabi backend

Manabi's backend powers the connected exam lifecycle, from authentication and exam publication to saved answers, written submissions and released results. It also includes a separate staff administration application.

### Engineering details

- **Attempt consistency.** [PostgreSQL attempt handling](internal/attempts/repository_postgres.go) uses transactions, row locks and answer upserts to coordinate attempt state and saved responses. The [concurrent attempt tests](internal/integration/concurrent_attempt_test.go) exercise concurrent requests against a disposable database.
- **Browser and native sessions.** The [authentication handlers](internal/httpapi/auth.go) provide refresh and logout endpoints, with HTTP-only refresh cookies and configurable cookie settings for browser clients.
- **Operational visibility.** Health, readiness and metrics endpoints support service monitoring. The [staff panel](internal/admin/resources.go) exposes audit records and records administrative actions.
- **API and verification.** The [OpenAPI specification](docs/openapi.yaml), [HTTP contract tests](internal/httpapi/answer_contract_test.go) and [integration tests](internal/integration/) document and exercise the connected interface.

### Connected workflow

1. An organizer creates an exam, configures its answer key and booklet, and publishes it.
2. A student resolves an exam link, starts or restores an attempt, saves answers and submits. Written attempts can include uploaded images.
3. The organizer reviews written work, marks it and releases results. Students can retrieve their released results, and organizers can export a CSV.

The [OpenAPI contract](docs/openapi.yaml) documents the HTTP interface. HTTP handlers delegate to feature-specific repositories, which use PostgreSQL and configured file storage. Authentication and session endpoints, health and readiness checks, and a separate QOR5 staff application are included.

```mermaid
flowchart LR
  APP[Flutter client] --> API[Go HTTP API]
  API --> AUTH[Authentication and sessions]
  API --> EX[Exams and attempts]
  API --> RESULTS[Marking and results]
  AUTH --> DB[(PostgreSQL)]
  EX --> DB
  RESULTS --> DB
  EX --> FILES[File storage]
  ADMIN[QOR5 staff admin] --> DB
```

Unit and race checks are configured in CI. A separate CI job uses a disposable PostgreSQL instance for integration tests covering workflows such as attempts, quotas and written pages. The offline classroom in the Flutter app is a local simulation and does not exercise these server routes.


Go API and separate QOR5 staff administration application for Manabi. PostgreSQL stores accounts, exams, attempts, results and audit records. Files use a configured storage directory.

## Architecture

The API under `cmd/api` wires HTTP handlers to feature packages and PostgreSQL repositories. The staff application under `cmd/admin` uses separate staff authentication. Forward SQL migrations live in `migrations/`. The API contract is in `docs/openapi.yaml` and the operational guides are in `docs/`.

The Flutter app can run entirely locally. Connected mode uses the API for server-backed workflows and requires a reachable database and file storage. The app's offline classroom is a simulation and does not establish server behavior. See the Flutter README for the connection matrix.

## Quick start

Use Go 1.27.5 or newer compatible with go.mod, Docker Compose and the golang-migrate CLI. Run from this repository. Create a local environment file only if one does not already exist.

```sh
cp -n .env.example .env
docker compose --env-file .env -f deploy/docker-compose.yml up -d postgres
```

Wait for PostgreSQL to become healthy. Set the host URL to match `POSTGRES_HOST_PORT` in your local file. The example below uses the default port. Use a separate database for tests.

```sh
export DATABASE_URL='postgres://azmoon_saz:azmoon_saz@localhost:5432/azmoon_saz?sslmode=disable'
make migrate-up
make run
```

In another terminal, check `curl http://localhost:8080/healthz` and `curl http://localhost:8080/readyz`. The Go process reads environment variables from its process environment. For non-default settings, export the required values from your secure local configuration before starting it. Do not source or commit production secrets.

Alternatively, use `make docker-all-up` with a configured local .env. Compose maps API and admin host ports through `API_HOST_PORT` and `ADMIN_HOST_PORT`. See [local development](docs/local_development.md) and [staff administration](docs/admin_panel.md) for bootstrap and host/container differences.

## Configuration

| Variables | Purpose |
| --- | --- |
| DATABASE_URL | PostgreSQL connection URL |
| APP_ENV, APP_HTTP_ADDRESS | Environment and API listener |
| APP_JWT_SIGNING_KEY, APP_JWT_ISSUER | Token signing and issuer |
| APP_ACCESS_TOKEN_TTL, APP_REFRESH_TOKEN_TTL | Session lifetimes |
| APP_ALLOWED_ORIGINS, APP_SECURE_COOKIES, APP_REFRESH_COOKIE_SAME_SITE | Browser access and cookie policy |
| APP_FILE_STORAGE_DIRECTORY | Absolute path for file storage |
| APP_PASSWORD_RESET_BASE_URL, APP_PASSWORD_RESET_TOKEN_TTL, APP_SMTP_* | Password reset delivery |
| APP_ADMIN_HTTP_ADDRESS, APP_ADMIN_SESSION_SECRET, APP_ADMIN_BOOTSTRAP_EMAIL, APP_ADMIN_BOOTSTRAP_PASSWORD | Staff listener and initial account |

Production requires TLS, secure cookies, private persistent storage, distinct secrets and SMTP configuration. See [deployment](docs/production_deployment.md). Never publish .env, backups, uploaded files or student records.

## Checks

```sh
sh scripts/check.sh
make test-race
```

The check script runs gofmt inspection, unit tests and go vet without rewriting files. `make lint` additionally requires golangci-lint. PostgreSQL integration tests require an explicitly verified disposable database and `INTEGRATION_DATABASE_URL`. Review [the operations runbook](docs/operations_runbook.md) before running migration, backup or restore commands. Never point integration tests at production.

## Limits and sharing

The service is a development implementation. Review authorization, concurrency, migration and recovery tests before deploying. A passing unit suite alone does not validate a live database or mobile upgrade. Deployment requires environment-specific configuration and verification.

## Continuous integration

The Go workflow runs formatting inspection, tests, vet and race checks. A separate job starts a disposable PostgreSQL 18 service for `make test-integration`. Its credentials are limited to the ephemeral CI database. Local integration runs require an explicit disposable `INTEGRATION_DATABASE_URL`.
