# Student Attempt Integration Plan

## Goal

Replace the Flutter application's local, simulated multiple-choice attempt
workflow with an authenticated API flow whose server controls exam access,
deadlines, answer revisions, submission, and participant quota use.

## Scope

This phase supports **students taking published multiple-choice exams**. It
does not expose results, descriptive answers, practice attempts, or an
organizer result view; those follow in the results and descriptive phases.

## API Contract

All routes require a student bearer token.

| Route | Purpose |
| --- | --- |
| `GET /v1/exam-links/{slug}` | Resolve a published exam code to safe, participant-facing exam metadata. |
| `POST /v1/exams/{examID}/attempts/main` | Start the single main attempt or restore the existing attempt. |
| `GET /v1/attempts/{attemptID}` | Restore an owned attempt, answers, deadline, status, and revision. |
| `GET /v1/attempts/{attemptID}/booklet` | Stream the owned, active attempt's private PDF booklet. |
| `PUT /v1/attempts/{attemptID}/answers/{questionNumber}` | Persist one answer only when the supplied revision matches. |
| `POST /v1/attempts/{attemptID}/submit` | Idempotently submit an owned, still-writable attempt. |

Responses never include answer keys, results, organizer-only fields, or
descriptive data. The server rejects all client-provided times and durations.

## Backend Implementation

1. Add an `attempts.Repository` backed by PostgreSQL and use the existing
   `exam_attempts`, `attempt_answers`, `subscriptions`, and `quota_reservations`
   constraints.
2. Lock the exam and active subscription when creating a main attempt. Return
   an existing attempt before considering quota; otherwise atomically reserve a
   main-participant slot and create the attempt with a deadline derived from
   PostgreSQL time.
3. Reconcile an expired in-progress attempt to `timed_out` within each read or
   mutation, so a delayed worker cannot authorize a late write.
4. Lock the attempt for answer changes and submission. Answer writes require an
   exact `expected_revision`, validate the question/option, upsert the answer,
   and increment the revision atomically.
5. Authorize the booklet through the owned, active attempt; stream only the
   verified attached PDF from private storage, prevent browser caching, and
   audit every successful access.
6. Add authenticated HTTP handlers, typed error mapping, request-size limits,
   and process wiring. The public-slug lookup exposes only an exam currently
   available to students.
6. Unit-test timing and status mapping, then add PostgreSQL integration tests
   for ownership, stale revisions, expiration, idempotent submission, one-main
   attempt behavior, and quota exhaustion.

## Flutter Implementation

1. Make `AttemptRecord`, `AttemptStatus`, and `AttemptRepository` domain
   concepts rather than local-storage concepts. The local repository remains
   the offline/demo implementation.
2. Add Retrofit DTOs/routes and `RemoteAttemptRepository`, mapping server error
   codes to typed attempt failures.
3. Select local or remote attempt repositories from `AppDependencies`, as is
   already done for authentication and organizer exams.
4. Add a student **Enter exam code** page. It resolves the published exam and
   launches the existing participation UI with the remote repository.
5. Update the participation UI to use the injected repository, track the
   revision returned by the API, restore server answers/deadline, revert a
   failed optimistic answer, open the authorized remote booklet, and never
   create a local result in remote mode.
6. Add unit/widget coverage for repository mappings, the student code-entry
   states, and the remote attempt error states.

## Project Structure

```text
internal/
├── attempts/
│   ├── repository_postgres.go
│   ├── timing.go
│   └── timing_test.go
└── httpapi/
    ├── attempts.go
    ├── attempts_test.go
    └── router.go

lib/features/exam_participation/
├── cubit/
│   ├── exam_access_cubit.dart
│   └── exam_access_state.dart
├── data/
│   ├── attempt_repository.dart
│   ├── local_attempt_repository.dart
│   └── remote_attempt_repository.dart
├── models/
│   └── attempt_record.dart
└── view/
    ├── exam_code_page.dart
    └── exam_participation_page.dart
```

## Validation

- [x] The current schema already has main-attempt uniqueness, answer bounds,
  answer revision storage, and server-deadline columns.
- [x] The existing server plan defines these exact routes and server-authority
  invariants.
- [x] The app's existing participation UI has an isolated repository boundary
  suitable for remote injection.
- [x] Backend unit, race, static-analysis, linter, migration, and Docker image
  validation pass.
- [x] Flutter code generation, formatting, analysis, and tests pass.
- [ ] An authenticated student joins an active exam by code, resumes an
  attempt, saves answers, receives stale-revision protection, submits
  idempotently, and cannot write after submission. This requires a manual
  smoke run using an active published exam and a student account.
- [x] The API implementation authorizes active owned-attempt booklet access
  with private no-store response headers; a deadline-expired mutation persists
  `timed_out`.
