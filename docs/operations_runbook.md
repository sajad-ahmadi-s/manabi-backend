# Operations runbook

## Release checks

1. Copy `.env.example` to a deployment secret store; never commit secrets.
2. Apply migrations with `make migrate-up` before starting the new API image.
3. Verify `/healthz` and `/readyz`, then inspect structured logs for startup errors.
4. Run `go test ./...`, `go test -race ./...`, and `go vet ./...` in CI.

## PostgreSQL backup and restore

Use a versioned, encrypted `pg_dump` before migrations. Restore into an isolated
database first, apply migrations, and verify `/readyz` plus a test login before
promoting the restored instance.

The repository includes a repeatable verification script. It checks the
PostgreSQL cluster identifier and database OID through both connections before
backup and again before restore. It refuses matching or unverifiable identities.
Use stable, direct connections to a source and a distinct disposable target.
Routing changes between checks and restore cannot be ruled out by the script.
The restore uses `pg_restore --clean` and can drop objects in its target.
The database roles must be allowed to call `pg_control_system()` and inspect
`pg_database`. A denied or unsupported identity query stops verification.

```bash
# Database being backed up.
export SOURCE_DATABASE_URL='postgres://azmoon_saz:azmoon_saz@localhost:5433/azmoon_saz?sslmode=disable'
# Disposable database created specifically for recovery verification.
export RESTORE_DATABASE_URL='postgres://azmoon_saz:azmoon_saz@localhost:5433/azmoon_saz_restore_check?sslmode=disable'
# Optional backup destination; protect this dump with encrypted storage.
export BACKUP_FILE="./backups/azmoon-saz-$(date -u +%Y%m%dT%H%M%SZ).dump"
make verify-backup
```

The script verifies that the restored database contains public tables. Operators
must additionally call `/readyz` and perform a test login before promotion.

## Storage cleanup

File metadata is authoritative. Never delete an object solely because it is
absent from a directory listing. Cleanup jobs must select only rows explicitly
marked `deleted` or expired reservations, delete the object, and then record
the cleanup result so retries are safe.

## Load and concurrency checks

Exercise concurrent attempt starts, answer writes, submissions, quota
reservations, and result release requests. Verify one main attempt, monotonic
answer revisions, idempotent submissions, and a single released snapshot.

For sustained load, use a rate-limited HTTP load generator at the API edge and
record p95/p99 latency, error rate, database-pool saturation, and storage
latency. The API's `/metrics` endpoint exposes request totals and status counts.
For a repeatable lightweight release check, run `make load-test` (override
`BASE_URL`, `REQUESTS`, and `CONCURRENCY` as needed). It checks `/readyz`; use
k6, Vegeta, or Gatling with authenticated exam scenarios before capacity work.

## Metrics and alerting

`GET /metrics` returns Prometheus-compatible request counters. Scrape it only
from a private network or through an authenticated monitoring proxy. Alert on:

- readiness failures or missing scrapes;
- sustained 5xx or rate-limit responses;
- PostgreSQL pool saturation;
- storage cleanup failures and quota exhaustion;
- backup age and failed restore verification.

## PostgreSQL integration harness

Start PostgreSQL and create a separate disposable database once, then run:

```bash
# Run from the backend root. Use a new database name for each test run.
docker compose --env-file .env -f deploy/docker-compose.yml exec postgres \
  createdb -U azmoon_saz azmoon_saz_integration
# Use the integration database, never the normal application database.
export INTEGRATION_DATABASE_URL='postgres://azmoon_saz:azmoon_saz@localhost:5433/azmoon_saz_integration?sslmode=disable'
make test-integration
```

The harness applies every migration, verifies concurrent registration creates
one account, and verifies concurrent refresh rotates a token exactly once. Use
a fresh disposable database for each run; the harness never deletes data. If
your `.env` publishes PostgreSQL on port `5432`, replace `5433` in the URL.
