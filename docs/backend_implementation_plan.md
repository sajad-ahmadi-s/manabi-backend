# Azmoon Saz Go Backend — Implementation Plan

## Goal

Deliver a production-oriented REST API for the Persian-first Azmoon Saz exam platform. The API is authoritative for identity, authorization, exam lifecycle, timing, attempts, scoring, results, quota enforcement, and protected-file access. The Flutter app remains a client only; it must never be trusted to determine eligibility, time remaining, scores, ranks, or entitlements.

## Scope and Explicit Defaults

This plan implements the MVP described in `azmoon_saz/docs/azmoon_saz_app_plan.md` as a standalone backend at `/Users/masishta/Development/projects/azmoon_saz_backend`.

The original client plan marks several commercial/product choices unresolved. To avoid silently leaving security-sensitive behavior undefined, this backend will use the following development defaults. Every value is configurable through environment variables or persisted exam settings before production use.

| Area | Implementation default |
| --- | --- |
| Identity | Email/password accounts, verified-email requirement disabled only in development; one immutable role per account (`organizer` or `student`). |
| Auth sessions | Short-lived signed access token and rotating, hashed refresh token in an HttpOnly Secure cookie (web) or JSON response for native clients. Refresh-token reuse revokes the whole token family. |
| Time | All persisted timestamps are UTC. Exam schedules are absolute instants supplied as RFC 3339; `Asia/Tehran` conversion remains a client concern. |
| Objective scoring | `correct - wrong × negative_mark_per_wrong`; no negative-mark floor; unrounded decimal values are ranked, displayed values round to two decimal places. The persisted scoring configuration is frozen at opening. |
| Ranking | Eligible main attempts only, competition ranking (`1, 2, 2, 4`), assigned atomically at finalization. |
| Practice | Disabled by default. When enabled, it becomes available only after main-result release, has a configured positive limit, and never affects main results or ranks. |
| Descriptive scoring | One total score from 0 to 20 with two decimal places; `NULL` means unmarked and is distinct from zero. |
| Development quotas | A seeded organizer entitlement controls scheduled/active exams, unique main participants, monthly publication volume, and retained storage. Production plan values must be configured before launch. |
| File limits | PDFs: 25 MiB; answer images: JPEG/PNG/WebP only, 10 MiB each, at most 20 per attempt and 100 MiB total. Content sniffing, size checks, UUID object names, and storage reservations are mandatory. |

## Architecture

- Go 1.27, PostgreSQL 16+, and the standard `net/http` request stack with a deliberately small dependency set: `pgx` for PostgreSQL and `golang-jwt/jwt/v5` for signed tokens.
- PostgreSQL is the consistency boundary. Transactions and row locks implement concurrent attempt creation, answer revisions, quota reservations, scoring, marking, and finalization. A background worker is only a reconciliation mechanism, never the authority for accepting a write.
- A modular, feature-oriented `internal/` layout keeps HTTP transport, feature orchestration, persistence, and pure rules separate without speculative layers.
- Database access uses parameterized SQL only. Every mutation has an authenticated actor, authorization check, typed input validation, bounded context, and audit trail.
- Private object storage is abstracted behind an interface. The initial local filesystem adapter supports development; the S3-compatible adapter is selected by configuration for production. File access is always authorized by the API and served through a short-lived signed URL or a controlled download stream.
- JSON is a versioned `/v1` contract. Responses use one error envelope and request IDs; handlers never return raw database, token, filesystem, or internal errors.

## API Contract

All routes except health and authentication require `Authorization: Bearer <access-token>`. Mutating routes require an idempotency key where a retry could duplicate work. Responses include `X-Request-ID`.

| Area | Routes | Required guarantees |
| --- | --- | --- |
| Health | `GET /healthz`, `GET /readyz` | Liveness never discloses dependencies; readiness verifies PostgreSQL. |
| Auth | `POST /v1/auth/register`, `POST /v1/auth/login`, `POST /v1/auth/refresh`, `POST /v1/auth/logout`, `GET /v1/me` | Generic credential errors, password hashing with Argon2id, token rotation/revocation, role immutable by profile update. |
| Organizer exams | `GET/POST /v1/exams`, `GET/PATCH /v1/exams/{examID}`, `POST /v1/exams/{examID}/publish`, `POST /v1/exams/{examID}/cancel`, `POST /v1/exams/{examID}/archive` | Organizer ownership, immutable opening-time fields, state-transition checks, atomic quota reservation, random public slug. |
| Booklets and keys | `POST /v1/exams/{examID}/booklet/upload`, `GET /v1/exams/{examID}/booklet`, `PUT /v1/exams/{examID}/answer-key` | Private files, content validation, complete objective key required at publication, no key change after opening. |
| Exam access and attempts | `GET /v1/exam-links/{slug}`, `POST /v1/exams/{examID}/attempts/main`, `GET /v1/attempts/{attemptID}`, `GET /v1/attempts/{attemptID}/booklet`, `PUT /v1/attempts/{attemptID}/answers/{questionNumber}`, `POST /v1/attempts/{attemptID}/submit` | Server clock, one main-attempt unique constraint, existing attempt returned on concurrent starts, revision precondition, idempotent submit, strict deadline, private booklet access. |
| Results | `GET /v1/exams/{examID}/results`, `POST /v1/exams/{examID}/results/release`, `GET /v1/attempts/{attemptID}/result` | Result embargo at every query, retry-safe scoring, rank snapshot frozen at release, finalization blocked by unsettled attempts. |
| Descriptive | `POST /v1/attempts/{attemptID}/images/upload`, `DELETE /v1/attempts/{attemptID}/images/{imageID}`, `POST /v1/attempts/{attemptID}/images/finalize`, `PUT /v1/attempts/{attemptID}/mark` | Image ownership and deadline checks, object reservation cleanup, immutable submitted image set, organizer-only marking. |
| Subscription | `GET /v1/subscription`, `GET /v1/quota` | Organizer-only entitlement and usage; payment-event application remains an authenticated provider webhook extension. |

## Data Model and Database Rules

Migrations are forward-only SQL and are applied in numeric order. PostgreSQL enum/check constraints enforce finite states; UUID primary keys, UTC `timestamptz`, foreign keys, uniqueness constraints, and audit timestamps appear on every relevant relation.

| Migration phase | Relations and non-negotiable constraints |
| --- | --- |
| 1. Identity | `accounts`, `refresh_tokens`, `audit_events`; unique normalized email; Argon2id hash only; token hashes only; refresh-family revocation and expiry indexes. |
| 2. Entitlement/exams | `subscriptions`, `quota_reservations`, `files`, `exams`, `exam_answer_keys`; organizer ownership; draft/scheduled/active/closed/finalized/cancelled values; valid dates; `question_count > 0`; duration positive and no longer than exam window; immutable/frozen values protected in transactions. |
| 3. Objective attempts | `exam_attempts`, `attempt_answers`; unique `(exam_id, student_id)` partial index for `main` attempts; unique answer per `(attempt_id, question_number)`; revision guard; deadline and submission states. |
| 4. Results | `attempt_results`, `result_releases`; exactly one protected result per attempt and one release per exam; results never join into student responses before release. |
| 5. Descriptive | `descriptive_answer_images`, `descriptive_scores`; immutable accepted image records; total bytes/image-count constraints in transactions; one nullable score per attempt with score check. |

Important transaction rules:

1. Publish locks the exam and organizer quota rows, validates the complete ready state, reserves quota, and changes lifecycle in one transaction.
2. Attempt start locks the exam, checks server time and entitlement, inserts the unique main attempt or returns the existing row without changing its deadline.
3. Answer upsert requires the owner, writable state, a matching revision, a valid question number and option index, and `now() < deadline_at`; it increments revision atomically.
4. Submission, timeout reconciliation, scoring, descriptive marking, and finalization lock the relevant rows. They are idempotent and never calculate from client-provided answers, scores, times, or rankings.
5. Result release uses a serializable transaction; it rejects unresolved processing or descriptive marks, writes the ranking snapshot, and exposes the release atomically.

## Security and Operational Design

- Strict JSON decoding rejects unknown fields, duplicate-sensitive body reads, unsupported media types, trailing payloads, and oversized bodies.
- Global middleware applies request IDs, structured logs, panic recovery, deadlines, concurrency limits, security headers, CORS allowlist, and endpoint-specific rate limits. Auth endpoints use IP and account-keyed limits without storing plaintext passwords.
- Password comparisons use constant-time functions; registration/login avoid account enumeration. Secrets load only from the environment and are rejected if default, short, or malformed outside development.
- SQL uses least-privilege application credentials. Migration credentials are distinct. The API does not expose a direct database endpoint.
- File paths and object keys are generated server-side; MIME type is sniffed and re-validated; accepted objects are never overwritten. Unattached reservations expire and are reconciled by the worker.
- Structured logs redact authorization headers, passwords, tokens, cookies, and file bytes. Metrics/trace hooks are interface points; no personally identifying label values are emitted.
- Docker Compose provides local PostgreSQL and object-storage-compatible development only. Production deployment requires TLS termination, managed backups, monitoring, storage lifecycle rules, migration execution, secret rotation, and a non-default CORS origin list.

## Implementation Phases

### Phase 1 — Foundation and operation

- [x] Initialize module, reproducible Docker development stack, configuration parser, health/readiness endpoints, graceful shutdown, logging, error contract, security middleware, and CI quality commands.
- [x] Add ordered migration support through the Makefile and Docker stack; apply, roll back, and rebuild all migrations against an isolated PostgreSQL 18 instance.
- [x] Verify formatting, static analysis, tests, race detection, and lint.

### Phase 2 — Identity and authorization

- [x] Implement account schema, Argon2id password policy, registration/login/refresh/logout/me routes, signed access tokens, rotating refresh token families, and audit records.
- [x] Add bearer authentication, immutable roles, generic credential errors, request/account-keyed login limits, and unit/race/static checks.
- [x] Run PostgreSQL-backed registration, invalid-credential, anonymous-access, refresh rotation, refresh-token-reuse, and family-revocation checks against an isolated PostgreSQL 18 instance.

### Phase 3 — Organizer exam management and quotas

- [x] Implement entitlement, quota reservation, exam/key/booklet metadata schemas, protected local file storage, and lifecycle/publication validation rules.
- [x] Wire authenticated organizer draft creation and owner-scoped listing to PostgreSQL; end-to-end verification returned 201 for create and 200 for list.
- [x] Wire organizer detail/update, answer-key, verified PDF booklet, publish/cancel/archive, and serializable publication quota transaction routes.
- [x] Validate the complete organizer happy path against PostgreSQL: draft (201), booklet attachment (201), complete key (204), publication (200), and cancellation (204) with active-exam quota release.
- [ ] Add file-storage quota reservations, background deletion of retired objects, and concurrent quota/lifecycle integration tests.

### Phase 4 — Objective participation

- [x] Implement attempt schema constraints and server-authoritative timing/revision rules with boundary tests.
- [x] Wire authenticated exam-link, booklet, start/restore, answer, submission, timeout-reconciliation, and idempotent-submit routes to PostgreSQL.
- [x] Run PostgreSQL concurrency and authorization integration tests for the complete attempt flow.

### Phase 5 — Objective results and release

- [x] Implement protected result/release schema and exact rational scoring/competition-ranking rules with edge-case tests.
- [x] Wire close reconciliation during result reads/releases, scoring persistence, organizer review, serializable finalization, result APIs, and release embargo handling.
- [x] Run PostgreSQL result-release concurrency and embargo integration tests.

### Phase 6 — Descriptive attempts and marking

- [x] Implement descriptive schema plus image-signature/size/count and nullable-mark validation rules with tests.
- [x] Wire authenticated image reservation/upload/finalization/remove, marking, closure, release, cleanup, and integration tests to PostgreSQL and storage.

### Phase 7 — Hardening and handoff

- [x] Add production configuration examples, an OpenAPI contract, backup/restore verification, and operational runbooks.
- [x] Add a Prometheus-compatible request metrics endpoint and documented alerting/load-test scenarios.
- [ ] Complete dependency/license/security scanning with a Go 1.27-compatible `govulncheck` and a license policy tool. The local `govulncheck` currently fails because it was compiled against Go 1.26.
- [ ] Execute the documented load tests and physical-device/Web/RTL/accessibility validation against staging; the repository now contains the checklists but cannot perform those environment-dependent runs automatically.
- [ ] Add a payment webhook seam with replay-safe event storage but no provider-specific integration until a provider is selected.
- [x] Run the repository quality gates and PostgreSQL-backed integration suites; record environment-dependent prerequisites in the local development and operations docs.

## Project Structure

```text
backend/
├── cmd/
│   └── api/
│       └── main.go
├── internal/
│   ├── app/                 # dependency wiring and lifecycle
│   ├── auth/                # accounts, sessions, JWTs, authorization
│   ├── config/              # strict environment configuration
│   ├── database/            # PostgreSQL pool and transaction helpers
│   ├── exams/               # exams, keys, lifecycle, quota use
│   ├── attempts/            # start/restore, answer revisions, submission
│   ├── results/             # scoring, ranking, release and report views
│   ├── descriptive/         # image and manual-mark workflows
│   ├── files/               # private object storage adapters
│   ├── httpapi/             # JSON transport, middleware, routes
│   ├── jobs/                # bounded reconciliation work
│   └── platform/            # reusable pure/security primitives
├── migrations/              # ordered, forward-only PostgreSQL SQL
├── openapi/                 # versioned public API contract
├── deploy/
│   ├── Dockerfile
│   └── docker-compose.yml
├── docs/                    # plan, setup, operations and security notes
├── .env.example
├── Makefile
├── go.mod
└── go.sum
```

## Validation Gates

The plan is valid only if all of the following are true before implementation begins:

- [x] Go 1.27.1, PostgreSQL 18.6 client, `migrate` 4.19.1, `sqlc` 1.31.1, and `golangci-lint` 2.13.2 are available locally.
- [x] Every Flutter MVP capability maps to an API area, storage policy, transaction rule, and test phase above: identity, protected booklets, lifecycle, objective and descriptive attempts, result embargo/release, ranks, and quotas are each explicit.
- [x] Existing Flutter local repositories use client storage and are treated as temporary; the plan assigns their authority-sensitive behavior to server transactions and authenticated routes.
- [x] Each unresolved product input has a safe development default or is deliberately isolated as a future provider-specific extension.
- [x] Every concurrency-sensitive invariant has a database constraint and/or locked transaction rule: publication/quota, main-attempt uniqueness, answer revision, submission/timeout, marking, and release.
- [x] The scope remains MVP-only: no payment provider, export renderer, multi-staff organization model, or post-release regrade workflow is implied.

### Validation Result — 2026-09-11

The plan is validated and suitable for implementation. Docker is installed but its daemon is not running, so the Compose path remains unverified. This does not block the backend: an isolated PostgreSQL 18 instance was initialized under `/private/tmp`, every migration applied cleanly, all migrations rolled back and rebuilt cleanly, and end-to-end authentication checks passed. The temporary instance was then stopped.

## Acceptance Criteria

- The backend builds and starts with `make run` against the local development stack.
- `go test ./...`, `go test -race ./...`, `go vet ./...`, and the configured linter pass without ignored findings.
- Migration-up and migration-down/rebuild paths are verified against PostgreSQL.
- Direct HTTP integration tests prove anonymous, student, organizer, cross-owner, expiry, retry, concurrency, and embargo behavior.
- The Flutter client can replace its local repositories with typed HTTP repositories without receiving secrets or gaining authority over protected rules.
