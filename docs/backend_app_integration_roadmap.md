# Manabi Backend and App Integration Roadmap

This is the living roadmap for completing the server-backed Manabi workflow across the Flutter app and Go backend.

Repositories:

- Flutter app: `/Users/masishta/Development/projects/manabi`
- Go backend: `/Users/masishta/Development/projects/manabi_backend`

New gaps discovered during development should be added to the backlog section first, then moved into the appropriate phase.

## Current Baseline

- [x] Authentication and session restoration are API-backed.
- [x] Organizer exam creation, editing, scheduling, publishing, cancellation, and archiving are API-backed.
- [x] Answer-key and booklet upload flows are API-backed.
- [x] Student exam-code resolution, attempt start/restore, answer saving, and submission are API-backed.
- [x] Objective result calculation, organizer release, and student result lookup are API-backed.
- [x] Descriptive upload, removal, finalization, organizer listing, image download, and marking routes exist in the backend and have Flutter repository wiring.
- [x] The admin panel can grant a standard organizer subscription.
- [x] Local/demo repositories remain available when `API_BASE_URL` is absent.
- [ ] Full database-backed end-to-end smoke validation has not been completed for attempts, results, and descriptive marking.

## Project Structure

```text
Flutter app
├── lib/core/network/                 # API client, DTOs, logging, config
├── lib/features/subscription/        # subscription UI and repository
├── lib/features/exam_creation/       # organizer exams, keys, booklets
├── lib/features/exam_participation/  # student access and attempts
├── lib/features/results/              # objective results and release UI
├── lib/features/descriptive_participation/
└── lib/features/descriptive_marking/

Go backend
├── internal/httpapi/                 # versioned HTTP routes and transport
├── internal/auth/                    # identity and sessions
├── internal/exams/                   # lifecycle and publication quotas
├── internal/attempts/                # timing, answers, submission
├── internal/results/                 # scoring, ranking, release
├── internal/descriptive/             # image and marking workflows
├── internal/files/                   # private object storage
├── internal/admin/                   # administrative workspace
├── migrations/                       # PostgreSQL schema
└── openapi/                          # API contract (to be added)
```

## Phase 0 — Documentation and Contract Alignment

- [ ] Update `docs/backend_connection.md` to describe the routes that now exist for attempts, results, descriptive workflows, and protected booklet access.
- [ ] Mark the remaining local-only behavior accurately: subscription management and organizer booklet read-back.
- [ ] Add an endpoint matrix mapping every app repository method to its backend route, authorization role, and error codes.
- [ ] Add this roadmap to the project handoff and review it whenever a new API route or repository is introduced.

Acceptance criteria:

- The documentation does not claim implemented endpoints are missing.
- Every remote repository method has a documented server contract.

## Phase 1 — Subscription and Quota Synchronization

### Backend

- [ ] Add authenticated organizer endpoints for subscription and quota reads, for example `GET /v1/subscription` and `GET /v1/quota`.
- [ ] Return the effective period, status, limits, current usage, and expiry state from server-side data.
- [ ] Keep subscription provisioning administrative; do not allow the client to change entitlement limits.
- [ ] Add authorization, expiry, and response-contract tests.

### Flutter app

- [ ] Add typed API DTOs and a `RemoteSubscriptionRepository`.
- [ ] Select the remote repository from `AppDependencies` when API mode is enabled; retain local mode for offline/demo use.
- [ ] Make the subscription page display server quota values.
- [ ] Remove or clearly label local plan selection when no purchase workflow exists.
- [ ] Handle expired, missing, and unavailable subscriptions without silently showing local defaults.

Acceptance criteria:

- The app displays the same limits used by backend publication and attempt enforcement.
- A local plan change cannot alter server entitlements.

## Phase 2 — Organizer Booklet Read-Back

### Backend

- [ ] Add an organizer-authorized booklet metadata/download endpoint, or document that organizer read-back is intentionally unavailable.
- [ ] Preserve private storage, ownership checks, `no-store`, and content-type protections.

### Flutter app

- [ ] Implement `readForOwner` and `readBytesForOwner` in `RemoteFileStorageRepository`, if the endpoint is added.
- [ ] Restore booklet metadata after app restart.
- [ ] Provide a clear unavailable state when a file was deleted or cannot be downloaded.

Acceptance criteria:

- An organizer can reopen a previously uploaded booklet in remote mode after restarting the app.
- Cross-organizer access is denied by the backend.

## Phase 3 — Descriptive Workflow Completion

- [ ] Replace `dynamic` values in `RemoteDescriptiveRepository` with typed API models.
- [ ] Ensure upload updates the complete server image list instead of replacing the local in-memory list with only the newest image.
- [ ] Persist or reliably restore the active attempt identity across app restarts.
- [ ] Add image-byte download/preview support where the UI displays previews; do not represent server images as empty content strings.
- [ ] Map duplicate upload, deadline, frozen-image, quota, and retry errors to explicit user-facing states.
- [ ] Verify that finalization is idempotent and that submitted images cannot be removed.

Acceptance criteria:

- A student can upload multiple pages, restart the app, review them, remove an unfrozen page, and finalize exactly once.
- An organizer can open every submitted image, mark it, and see the mark after refreshing.

## Phase 4 — PostgreSQL End-to-End Verification

### Attempts

- [ ] Test concurrent main-attempt creation and uniqueness.
- [ ] Test stale answer revisions and retry behavior.
- [ ] Test deadline expiry, timeout reconciliation, submission idempotency, and cross-student access.

### Results

- [ ] Test result embargo before release.
- [ ] Test concurrent release requests and frozen ranking snapshots.
- [ ] Test unresolved descriptive marks blocking release.

### Descriptive

- [ ] Test image size/count/total-byte limits against PostgreSQL and storage.
- [ ] Test organizer ownership, student ownership, frozen images, marking, and cleanup after failed uploads.

Acceptance criteria:

- The complete tests run against an isolated PostgreSQL instance, not only repository stubs.
- Race and retry cases prove that server invariants remain authoritative.

## Phase 5 — Backend Production Hardening

- [ ] Add storage quota reservations and reconciliation for unattached or retired files.
- [ ] Add a bounded cleanup/reconciliation worker.
- [ ] Add an S3-compatible object-storage adapter while retaining local storage for development.
- [ ] Add a versioned OpenAPI contract under `openapi/` and validate routes in CI.
- [ ] Add production configuration examples, backup/restore procedures, migration runbooks, and deployment guidance.
- [ ] Add dependency/license auditing and representative load-test scenarios.
- [ ] Add a replay-safe payment webhook seam only after a payment provider is selected.

Acceptance criteria:

- Production deployment does not depend on a local filesystem or undocumented manual database commands.
- API contract and operational procedures are versioned with the backend.

## Phase 6 — Admin Panel Completion

- [ ] Add result-release and descriptive-marking mutations to the admin panel if operational workflows require them.
- [ ] Add staff-user provisioning and password-reset delivery.
- [ ] Add Persian/RTL styling when Persian admin support becomes a requirement.
- [ ] Add admin audit views for subscription changes and privileged mutations.

## Phase 7 — Release Readiness

- [ ] Run Flutter formatting, analysis, unit/widget tests, and integration tests.
- [ ] Run Go formatting, vet, race tests, lint, migration checks, and PostgreSQL integration tests.
- [ ] Run a manual smoke test using separate organizer and student accounts: register → grant subscription → create → publish → join → answer → submit → release → view result.
- [ ] Run the descriptive smoke test: upload pages → finalize → mark → release → view result.
- [ ] Verify Dio logs are enabled only for development builds and that release builds do not log tokens or sensitive payloads.
- [ ] Update setup and integration instructions after every contract change.

## Discovered Backlog

Add newly discovered gaps here before assigning them to a phase.

- [ ] Confirm whether organizer booklet read-back is a required product capability or intentionally upload-only.
- [ ] Decide whether subscription plans are informational, admin-provisioned, or connected to a future payment provider.
- [ ] Decide whether student exam discovery will remain code-based or gain a server-backed published-exam catalog.
- [ ] Decide whether result export (CSV/PDF) is part of the first production release.

## Definition of Done

The integration is complete when:

1. Every production app flow uses a typed remote repository in API mode.
2. No authority-sensitive behavior depends on local preferences when the API is configured.
3. Backend invariants are covered by PostgreSQL-backed integration tests.
4. Subscription, file storage, and operational behavior are documented and deployable without undocumented manual steps.
5. Both repositories pass their quality gates and the organizer/student smoke tests succeed.
