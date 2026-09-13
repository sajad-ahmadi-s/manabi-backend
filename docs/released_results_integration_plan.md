# Released Results Integration Plan

## Scope

Deliver the multiple-choice result release flow end-to-end. Descriptive answer uploads and marking stay separate because their persistence schema already exists but their participant and marker workflows are not yet wired.

## Delivery Steps

1. Add a `results` PostgreSQL repository that:
   - settles expired main attempts using database time;
   - computes objective scores with the existing exact-rational scorer;
   - assigns deterministic competition ranks before display rounding;
   - atomically writes result rows, a one-per-exam release record, lifecycle finalization, quota cleanup, and an audit record.
2. Expose safe API endpoints for:
   - an organizer's pre-release preview and released result list;
   - organizer finalization/release;
   - a student's own result, only after release.
3. Add HTTP and pure scoring coverage for safe error mapping, access checks, and response contracts.
4. Add API DTOs and a typed remote results repository in Flutter.
5. Make the existing organizer result action perform the real release request and make a student land on a pending/released result page after submission.
6. Regenerate serializers, format, analyze, test, vet, lint, and run a temporary isolated end-to-end smoke check.

## Safety Invariants

- The server's database clock decides when attempts are settled and when an exam can be finalized.
- Only the owning organizer can preview or release an exam's results.
- Only a student who owns an attempt can read its released result.
- Scores and rank ordering use exact fractions; decimal output is for display/storage only.
- Releasing an already finalized exam is idempotent and never recalculates or overwrites stored result rows.

## Deferred Work

- Descriptive attempt image uploads, marking, and descriptive result release.

## Current Validation

- [x] Backend route, repository, scoring, ranking, and safe-error tests pass.
- [x] Flutter DTO generation, results repository wiring, organizer release UI,
  student pending/released UI, analysis, and tests pass.
- [x] The local PostgreSQL schema is current and the production Docker image
  builds successfully.
- [ ] Run an end-to-end release smoke test with a closed exam, at least one
  submitted student attempt, and a second student verifying the release
  embargo.
