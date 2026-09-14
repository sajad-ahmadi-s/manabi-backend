# Local Development: Docker, PostgreSQL, API, and Admin Panel

This guide explains the recommended local setup for the Azmoon Saz backend.
Run all commands from the backend root:

```bash
cd /Users/masishta/Development/projects/azmoon_saz_backend
```

The commands below are intentionally shown in the order they should be run.
Lines beginning with `#` are comments for a developer learning the backend;
they are not commands to copy. Keep one terminal open for a long-running API
or admin process and use another terminal for health checks.

There are two different database addresses in this guide:

- `localhost:<POSTGRES_HOST_PORT>` is for Go programs running directly on your
  Mac.
- `postgres:5432` is for a program running inside the Compose network. The
  name `postgres` is the Compose service name; it is not a hostname on your
  Mac.

## Prerequisites

Install and verify:

```bash
# Confirm that the Go toolchain is available.
go version
# Confirm that Docker Engine is running.
docker --version
# Confirm that the Docker Compose plugin is available.
docker compose version
# Confirm that the golang-migrate CLI is installed.
migrate -version
```

The `migrate` CLI is required for applying PostgreSQL migrations.

## First-time setup

Create the local environment file:

```bash
# Run this once, from the backend root.
cp .env.example .env
```

Choose the PostgreSQL host port in `.env`:

```dotenv
# This is the Mac-side port. Use 5433 if another local PostgreSQL uses 5432.
POSTGRES_HOST_PORT=5433
```

Use `5433` when another PostgreSQL installation is already using `5432`.
Otherwise, `5432` is fine.

## Recommended development mode

This mode runs PostgreSQL in Docker and runs the Go API directly on macOS.
It provides fast code reloads and simple debugging.

### 1. Start PostgreSQL

```bash
# Start only the database in the background. The API is still run by Go below.
docker compose --env-file .env -f deploy/docker-compose.yml up -d postgres
# Check the container state and wait for the health status to become healthy.
docker compose --env-file .env -f deploy/docker-compose.yml ps
```

Wait until the PostgreSQL container reports `healthy`.

### 2. Set the host database URL

If `.env` contains `POSTGRES_HOST_PORT=5433`, run:

```bash
# This URL is for commands running directly on the Mac.
# The port must equal POSTGRES_HOST_PORT in .env (5432 or 5433).
export DATABASE_URL='postgres://azmoon_saz:azmoon_saz@localhost:5433/azmoon_saz?sslmode=disable'
```

If it contains `POSTGRES_HOST_PORT=5432`, use:

```bash
export DATABASE_URL='postgres://azmoon_saz:azmoon_saz@localhost:5432/azmoon_saz?sslmode=disable'
```

The URL uses `localhost` because the Go process is running on the host Mac.
The port must match `POSTGRES_HOST_PORT` in `.env`.

### 3. Apply migrations

```bash
# Create/update the application schema in the database named azmoon_saz.
make migrate-up
```

This creates or updates the application tables. Run it after pulling new
migrations and before starting a newer backend version.

### 4. Start the API

```bash
# Confirm PostgreSQL is accepting connections before starting the API.
docker compose --env-file .env -f deploy/docker-compose.yml exec postgres \
  pg_isready -U azmoon_saz -d azmoon_saz
# Start the Go API in this terminal. Leave it running while using the app.
make run
```

The API listens on `http://localhost:8080`.

Check it from another terminal:

```bash
curl http://localhost:8080/healthz
curl http://localhost:8080/readyz
curl http://localhost:8080/metrics
```

Expected health response:

```json
{"status":"ok"}
```

The metrics response is Prometheus text intended for a private monitoring
network. It currently reports request and response-status counters.

### Password reset delivery

In development, leave the SMTP variables empty. The API logs the one-time
reset token, which can be entered in the app's reset dialog. For production,
configure an SMTP relay in `.env`:

```dotenv
APP_PASSWORD_RESET_BASE_URL=https://app.example.com
APP_PASSWORD_RESET_TOKEN_TTL=1h
APP_SMTP_HOST=smtp.example.com
APP_SMTP_PORT=587
APP_SMTP_USERNAME=your-smtp-user
APP_SMTP_PASSWORD=your-smtp-password
APP_SMTP_FROM=no-reply@example.com
```

The request endpoint always returns a generic accepted response so account
existence is not disclosed. Reset tokens are single-use, expire automatically,
and revoke existing sessions after the password is changed.

### 5. Start the admin panel (optional)

Open a second terminal and run:

```bash
cd /Users/masishta/Development/projects/azmoon_saz_backend
export DATABASE_URL='postgres://azmoon_saz:azmoon_saz@localhost:5433/azmoon_saz?sslmode=disable'
export APP_ADMIN_BOOTSTRAP_EMAIL='admin@example.com'
export APP_ADMIN_BOOTSTRAP_PASSWORD='ChangeThisAdminPassword2026'
export APP_ADMIN_SESSION_SECRET="$(openssl rand -base64 48)"
export APP_SECURE_COOKIES=false
# Start the admin panel in this second terminal.
make admin
```

If your `.env` uses `POSTGRES_HOST_PORT=5432`, change `localhost:5433` in the
admin `DATABASE_URL` to `localhost:5432`.

Open `http://localhost:8081`. The bootstrap account is created only when the
staff table is empty. Keep the same `APP_ADMIN_SESSION_SECRET` on later starts.
See [admin_panel.md](admin_panel.md) for the complete admin workflow.

## Run the PostgreSQL integration/concurrency tests

These tests exercise concurrent registration and refresh-token behavior against
real PostgreSQL. They are separate from the normal application database. The
test harness applies migrations itself, so do not run `make migrate-up` against
the integration database first.

```bash
# Ensure PostgreSQL is running (the API does not need to be running for tests).
docker compose --env-file .env -f deploy/docker-compose.yml up -d postgres

# Create a fresh disposable test database. If it already exists, use a new
# name (for example azmoon_saz_integration_2) instead of reusing old test data.
docker compose --env-file .env -f deploy/docker-compose.yml exec postgres \
  createdb -U azmoon_saz azmoon_saz_integration

# Point the integration test at the separate database, not azmoon_saz.
export INTEGRATION_DATABASE_URL='postgres://azmoon_saz:azmoon_saz@localhost:5433/azmoon_saz_integration?sslmode=disable'

# Run only tests tagged "integration" and force a fresh test process.
make test-integration
```

If `createdb` says the database already exists, do not reuse it blindly: choose
a new database name (for example `azmoon_saz_integration_2`) and update the URL.
The harness applies migrations and does not delete existing data, so a database
used by an earlier run may already contain its migration tables.

If `.env` uses `POSTGRES_HOST_PORT=5432`, replace `localhost:5433` in the
integration URL with `localhost:5432`.

If you omit `INTEGRATION_DATABASE_URL`, the Makefile supplies a default URL;
always override it as shown above so an integration run cannot modify the
normal development database.

## Run the API entirely in Docker

Use this mode when you want the API to run in the same Docker network as
PostgreSQL. Do not run `make run` at the same time: both processes use port
8080.

The Compose API container uses the internal service hostname `postgres`, not
`localhost`:

```text
postgres://azmoon_saz:azmoon_saz@postgres:5432/azmoon_saz?sslmode=disable
```

Start PostgreSQL and apply migrations from the host first:

```bash
# Start PostgreSQL first; migrations run from the Mac and use localhost.
docker compose --env-file .env -f deploy/docker-compose.yml up -d postgres
# Match this port to POSTGRES_HOST_PORT in .env.
export DATABASE_URL='postgres://azmoon_saz:azmoon_saz@localhost:5433/azmoon_saz?sslmode=disable'
# The host-side migrate CLI can reach the published database port.
make migrate-up
```

Then build and start the API container:

```bash
# Build the image and run the API in Docker's network.
docker compose --env-file .env -f deploy/docker-compose.yml up --build api
```

The Compose file mounts the persistent `files-data` volume at
`/var/lib/azmoon-saz/files`, which is the configured storage directory for
booklets and descriptive uploads. The image prepares this directory for its
non-root runtime user.

For a detached startup with live API logs, run it in the background:

```bash
# Detached mode: return to the shell after starting the container.
docker compose --env-file .env -f deploy/docker-compose.yml up -d --build api
# Follow API logs in the current terminal.
docker compose --env-file .env -f deploy/docker-compose.yml logs -f api
```

Verify the container and API health from another terminal:

```bash
docker compose --env-file .env -f deploy/docker-compose.yml ps
curl http://localhost:8080/healthz
curl http://localhost:8080/readyz
```

The API image runs as a non-root user. Its persistent `files-data` volume is
mounted at `/var/lib/azmoon-saz/files`; keep that mount in place when starting
the container. If an older local image reports `mkdir /var/lib/azmoon-saz:
permission denied`, rebuild the image and recreate the API container:

```bash
docker compose --env-file .env -f deploy/docker-compose.yml down
docker compose --env-file .env -f deploy/docker-compose.yml up -d --build api
```

Start the admin container when needed:

```bash
# Build and start the admin container with its optional Compose profile.
docker compose --env-file .env -f deploy/docker-compose.yml --profile admin up -d --build admin
```

The Docker admin panel is available at `http://localhost:8081`. It uses the
same database and storage volume as the API. To follow its logs:

```bash
docker compose --env-file .env -f deploy/docker-compose.yml logs -f admin
```

## Build the Go programs without starting them

These commands compile both entry points and place the binaries in `bin/`:

```bash
mkdir -p bin
go build -o bin/azmoon-saz-api ./cmd/api
go build -o bin/azmoon-saz-admin ./cmd/admin
```

Run the compiled API or admin panel with the same environment variables shown
above:

```bash
./bin/azmoon-saz-api
./bin/azmoon-saz-admin
```

## If port 8080 or 8081 is already in use

Check which process owns the port before starting another API or admin panel:

```bash
lsof -nP -iTCP:8080 -sTCP:LISTEN
lsof -nP -iTCP:8081 -sTCP:LISTEN
```

Stop the existing `make run`, `make admin`, or Docker service before starting
the other mode. For Docker, inspect and stop only this project's containers:

```bash
docker compose --env-file .env -f deploy/docker-compose.yml ps
docker compose --env-file .env -f deploy/docker-compose.yml down
```

## Stop services

```bash
docker compose --env-file .env -f deploy/docker-compose.yml down
```

To remove the database volume and all local database data, use this only when
you intentionally want a clean database:

```bash
docker compose --env-file .env -f deploy/docker-compose.yml down --volumes
```

After removing the volume, start PostgreSQL and run `make migrate-up` again.

## Build and test the Go backend

```bash
gofmt -w $(find . -name '*.go' -not -path './vendor/*')
go build ./cmd/api
go build ./cmd/admin
go test ./...
go vet ./...
```

The Makefile equivalents are:

```bash
make format
make test
make vet
```

Run the local audit checks when the optional `govulncheck` tool is installed:

```bash
make audit
```

For production deployment and backup/restore verification, see
[production_deployment.md](production_deployment.md) and
[operations_runbook.md](operations_runbook.md).

## Common connection mistakes

Use the correct hostname for the process location:

| Process | Database URL host and port |
| --- | --- |
| Go API on macOS | `localhost:<POSTGRES_HOST_PORT>` |
| API container in Compose | `postgres:5432` |
| Admin on macOS | `localhost:<POSTGRES_HOST_PORT>` |
| Admin container in Compose | `postgres:5432` |

If you see `role "azmoon_saz" does not exist`, the connection is probably
reaching a different PostgreSQL instance. Check the Compose port mapping and
make sure `DATABASE_URL` uses the same port as `POSTGRES_HOST_PORT`.

If you see `connect: connection refused` for `localhost:5433` (or `5432`),
PostgreSQL is not listening on that port. Start it with the PostgreSQL command
in step 1, wait for `healthy`, and verify the published port with:

```bash
docker compose --env-file .env -f deploy/docker-compose.yml ps
docker compose --env-file .env -f deploy/docker-compose.yml logs postgres
```

If Docker reports that `.env` is missing, create it from `.env.example` before
running Compose commands.
