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

## Storage cleanup

File metadata is authoritative. Never delete an object solely because it is
absent from a directory listing. Cleanup jobs must select only rows explicitly
marked `deleted` or expired reservations, delete the object, and then record
the cleanup result so retries are safe.

## Load and concurrency checks

Exercise concurrent attempt starts, answer writes, submissions, quota
reservations, and result release requests. Verify one main attempt, monotonic
answer revisions, idempotent submissions, and a single released snapshot.

## PostgreSQL integration harness

Start a disposable PostgreSQL instance and run:

```bash
export INTEGRATION_DATABASE_URL='postgres://azmoon_saz:azmoon_saz@localhost:5433/azmoon_saz?sslmode=disable'
make test-integration
```

The harness applies every migration, verifies concurrent registration creates
one account, and verifies concurrent refresh rotates a token exactly once. Use
a fresh disposable database for each run; the harness never deletes data.
