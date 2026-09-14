# Local Development: Docker, PostgreSQL, API, and Admin Panel

This guide explains the recommended local setup for the Azmoon Saz backend.
Run all commands from the backend root:

```bash
cd /Users/masishta/Development/projects/azmoon_saz_backend
```

## Prerequisites

Install and verify:

```bash
go version
docker --version
docker compose version
migrate -version
```

The `migrate` CLI is required for applying PostgreSQL migrations.

## First-time setup

Create the local environment file:

```bash
cp .env.example .env
```

Choose the PostgreSQL host port in `.env`:

```dotenv
POSTGRES_HOST_PORT=5433
```

Use `5433` when another PostgreSQL installation is already using `5432`.
Otherwise, `5432` is fine.

## Recommended development mode

This mode runs PostgreSQL in Docker and runs the Go API directly on macOS.
It provides fast code reloads and simple debugging.

### 1. Start PostgreSQL

```bash
docker compose --env-file .env -f deploy/docker-compose.yml up -d postgres
docker compose --env-file .env -f deploy/docker-compose.yml ps
```

Wait until the PostgreSQL container reports `healthy`.

### 2. Set the host database URL

If `.env` contains `POSTGRES_HOST_PORT=5433`, run:

```bash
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
make migrate-up
```

This creates or updates the application tables. Run it after pulling new
migrations and before starting a newer backend version.

### 4. Start the API

```bash
make run
```

The API listens on `http://localhost:8080`.

Check it from another terminal:

```bash
curl http://localhost:8080/healthz
curl http://localhost:8080/readyz
```

Expected health response:

```json
{"status":"ok"}
```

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
make admin
```

Open `http://localhost:8081`. The bootstrap account is created only when the
staff table is empty. Keep the same `APP_ADMIN_SESSION_SECRET` on later starts.
See [admin_panel.md](admin_panel.md) for the complete admin workflow.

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
docker compose --env-file .env -f deploy/docker-compose.yml up -d postgres
export DATABASE_URL='postgres://azmoon_saz:azmoon_saz@localhost:5433/azmoon_saz?sslmode=disable'
make migrate-up
```

Then build and start the API container:

```bash
docker compose --env-file .env -f deploy/docker-compose.yml up --build api
```

The Compose file mounts the persistent `files-data` volume at
`/var/lib/azmoon-saz/files`, which is the configured storage directory for
booklets and descriptive uploads. The image prepares this directory for its
non-root runtime user.

For a detached startup with live API logs, run it in the background:

```bash
docker compose --env-file .env -f deploy/docker-compose.yml up -d --build api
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

If Docker reports that `.env` is missing, create it from `.env.example` before
running Compose commands.
