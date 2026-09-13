# Descriptive Exam Integration Plan

## Goal

Move descriptive answer pages and marking from local demo storage to the
authenticated backend while preserving the existing local/demo flow.

## API Contract

All routes require an access token. Student routes require the attempt owner;
organizer routes require the exam owner.

| Route | Purpose |
| --- | --- |
| `POST /v1/attempts/{attemptID}/images` | Validate and persist one answer image. |
| `DELETE /v1/attempts/{attemptID}/images/{imageID}` | Remove an unfrozen answer image. |
| `POST /v1/attempts/{attemptID}/images/finalize` | Freeze the image set and submit the descriptive attempt. |
| `GET /v1/exams/{examID}/descriptive-attempts` | List submitted attempts awaiting or containing marks. |
| `GET /v1/attempts/{attemptID}/images/{imageID}` | Stream an authorized private answer image. |
| `PUT /v1/attempts/{attemptID}/mark` | Save an organizer mark and feedback. |
| `POST /v1/exams/{examID}/results/release` | Release objective or fully marked descriptive results. |

## Safety Invariants

1. PostgreSQL time controls deadlines; clients cannot submit a time or score.
2. Images are signature-checked, size-limited, count-limited, privately keyed,
   and immutable after finalization.
3. Cross-student and cross-organizer access returns not-found semantics.
4. Marking is organizer-owned, bounded to 0–20 with two decimal places, and
   idempotent for a given attempt.
5. Descriptive release is blocked until every submitted descriptive attempt is
   marked; ranks use exact rational scores.
6. Local repositories remain available when the API is disabled.

## Project Structure

```text
internal/descriptive/
├── images.go
├── repository_postgres.go
└── images_test.go

lib/features/descriptive_participation/
├── data/
│   ├── local_descriptive_repository.dart
│   └── remote_descriptive_repository.dart
└── view/descriptive_participation_page.dart

lib/core/network/
├── api_models.dart
└── azmoon_saz_api.dart
```

## Validation

- [x] Backend repository and HTTP code cover ownership, expiry, image limits,
  frozen images, mark validation, and incomplete release.
- [x] Flutter code generation, formatting, analysis, and tests pass.
- [ ] Manual smoke test covers upload, remove, finalize, organizer marking,
  release, and student result visibility.

The manual smoke test remains pending because it requires a running descriptive
exam plus student and organizer sessions; automated checks validate the code
paths and authorization boundaries.
