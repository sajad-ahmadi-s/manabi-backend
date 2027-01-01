package attempts

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/sajad-ahmadi-s/manabi-backend/internal/auth"
	"github.com/sajad-ahmadi-s/manabi-backend/internal/exams"
)

var (
	ErrNotFound        = errors.New("attempt not found")
	ErrAccessDenied    = errors.New("attempt access denied")
	ErrUnsupportedExam = errors.New("exam type is not supported for attempts")
	ErrQuotaExceeded   = errors.New("main participant quota exceeded")
	ErrInvalidAnswer   = errors.New("attempt answer is invalid")
)

const ModeMain = "main"

// ExamLink is the participant-safe metadata resolved from a published exam
// code. It deliberately excludes the answer key and organizer identity.
type ExamLink struct {
	ID                   string     `json:"id"`
	PublicSlug           string     `json:"public_slug"`
	Title                string     `json:"title"`
	Type                 exams.Type `json:"type"`
	QuestionCount        int        `json:"question_count"`
	OpensAt              time.Time  `json:"opens_at"`
	ClosesAt             time.Time  `json:"closes_at"`
	DurationSeconds      int        `json:"duration_seconds"`
	PracticeEnabled      bool       `json:"practice_enabled"`
	PracticeAttemptLimit int        `json:"practice_attempt_limit"`
}

// Attempt is the participant-safe server snapshot. AnswerRevision is the
// optimistic-concurrency token required for every answer mutation.
type Attempt struct {
	ServerTime     time.Time   `json:"server_time"`
	ID             string      `json:"id"`
	ExamID         string      `json:"exam_id"`
	Status         Status      `json:"status"`
	StartedAt      time.Time   `json:"started_at"`
	DeadlineAt     time.Time   `json:"deadline_at"`
	SubmittedAt    *time.Time  `json:"submitted_at,omitempty"`
	AnswerRevision int         `json:"answer_revision"`
	Answers        map[int]int `json:"answers"`
}

// Summary is the student-safe dashboard representation of an attempt.
type Summary struct {
	ID             string     `json:"id"`
	ExamID         string     `json:"exam_id"`
	ExamTitle      string     `json:"exam_title"`
	PublicSlug     string     `json:"public_slug"`
	ExamType       exams.Type `json:"exam_type"`
	Status         Status     `json:"status"`
	StartedAt      time.Time  `json:"started_at"`
	DeadlineAt     time.Time  `json:"deadline_at"`
	SubmittedAt    *time.Time `json:"submitted_at,omitempty"`
	OpensAt        time.Time  `json:"opens_at"`
	ClosesAt       time.Time  `json:"closes_at"`
	QuestionCount  int        `json:"question_count"`
	ResultReleased bool       `json:"result_released"`
}

// Booklet identifies an already-authorized private PDF object. Storage access
// remains in the HTTP layer, while this repository owns eligibility checks.
type Booklet struct {
	ObjectKey    string
	OriginalName string
	MediaType    string
	ByteSize     int64
}

// Repository is the persistence boundary for student main and practice attempts.
type Repository interface {
	ResolveExamLink(context.Context, string) (ExamLink, error)
	ListForStudent(context.Context, string) ([]Summary, error)
	StartOrRestore(context.Context, string, string, string, auth.RequestMeta) (Attempt, error)
	Get(context.Context, string, string) (Attempt, error)
	OpenBooklet(context.Context, string, string, auth.RequestMeta) (Booklet, error)
	SaveAnswer(context.Context, string, string, int, int, int, auth.RequestMeta) (Attempt, error)
	Submit(context.Context, string, string, auth.RequestMeta, ...int) (Attempt, error)
}

func (repository *PostgresRepository) ListForStudent(ctx context.Context, studentID string) ([]Summary, error) {
	rows, err := repository.pool.Query(ctx, `
		SELECT attempt.id, attempt.exam_id, exam.title, exam.public_slug, exam.type,
		       CASE
		         WHEN attempt.status = 'in_progress' AND attempt.deadline_at <= now() THEN 'timed_out'
		         ELSE attempt.status
		       END,
		       attempt.started_at, attempt.deadline_at, attempt.submitted_at,
		       exam.opens_at, exam.closes_at, exam.question_count,
		       (release.exam_id IS NOT NULL)
		FROM exam_attempts attempt
		JOIN exams exam ON exam.id = attempt.exam_id
		LEFT JOIN result_releases release ON release.exam_id = exam.id
		WHERE attempt.student_id = $1 AND attempt.mode = 'main'
		ORDER BY attempt.started_at DESC
	`, studentID)
	if err != nil {
		return nil, fmt.Errorf("list student attempts: %w", err)
	}
	defer rows.Close()

	items := make([]Summary, 0)
	for rows.Next() {
		var item Summary
		if err := rows.Scan(
			&item.ID,
			&item.ExamID,
			&item.ExamTitle,
			&item.PublicSlug,
			&item.ExamType,
			&item.Status,
			&item.StartedAt,
			&item.DeadlineAt,
			&item.SubmittedAt,
			&item.OpensAt,
			&item.ClosesAt,
			&item.QuestionCount,
			&item.ResultReleased,
		); err != nil {
			return nil, fmt.Errorf("scan student attempt summary: %w", err)
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate student attempts: %w", err)
	}
	return items, nil
}

// PostgresRepository uses row locks and database time for every mutable
// attempt transition. A client timestamp never influences eligibility.
type PostgresRepository struct {
	pool *pgxpool.Pool
}

func NewPostgresRepository(pool *pgxpool.Pool) *PostgresRepository {
	return &PostgresRepository{pool: pool}
}

func (repository *PostgresRepository) ResolveExamLink(ctx context.Context, slug string) (ExamLink, error) {
	var (
		exam        ExamLink
		lifecycle   exams.Lifecycle
		databaseNow time.Time
	)
	err := repository.pool.QueryRow(ctx, `
		SELECT id, public_slug, title, type, lifecycle, question_count, opens_at,
		       closes_at, duration_seconds, practice_enabled, practice_attempt_limit, now()
		FROM exams
		WHERE public_slug = $1 AND archived_at IS NULL
	`, slug).Scan(
		&exam.ID,
		&exam.PublicSlug,
		&exam.Title,
		&exam.Type,
		&lifecycle,
		&exam.QuestionCount,
		&exam.OpensAt,
		&exam.ClosesAt,
		&exam.DurationSeconds,
		&exam.PracticeEnabled,
		&exam.PracticeAttemptLimit,
		&databaseNow,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return ExamLink{}, ErrNotFound
	}
	if err != nil {
		return ExamLink{}, fmt.Errorf("resolve exam link: %w", err)
	}
	effective, err := exams.EffectiveLifecycle(lifecycle, exam.OpensAt, exam.ClosesAt, databaseNow)
	if err != nil || effective != exams.LifecycleActive {
		return ExamLink{}, ErrNotOpen
	}
	return exam, nil
}

func (repository *PostgresRepository) StartOrRestore(ctx context.Context, studentID, examID, mode string, metadata auth.RequestMeta) (Attempt, error) {
	if mode != "main" && mode != "practice" {
		return Attempt{}, ErrUnsupportedExam
	}
	transaction, err := repository.pool.Begin(ctx)
	if err != nil {
		return Attempt{}, fmt.Errorf("begin attempt start: %w", err)
	}
	defer func() { _ = transaction.Rollback(ctx) }()

	var (
		examType             exams.Type
		lifecycle            exams.Lifecycle
		opensAt              time.Time
		closesAt             time.Time
		durationSecond       int
		practiceEnabled      bool
		practiceAttemptLimit int
		databaseNow          time.Time
	)
	err = transaction.QueryRow(ctx, `
		SELECT type, lifecycle, opens_at, closes_at, duration_seconds, practice_enabled, practice_attempt_limit, now()
		FROM exams
		WHERE id = $1 AND archived_at IS NULL
		FOR UPDATE
	`, examID).Scan(&examType, &lifecycle, &opensAt, &closesAt, &durationSecond, &practiceEnabled, &practiceAttemptLimit, &databaseNow)
	if errors.Is(err, pgx.ErrNoRows) {
		return Attempt{}, ErrNotFound
	}
	if err != nil {
		return Attempt{}, fmt.Errorf("lock attempt exam: %w", err)
	}
	existing, found, err := loadAttemptForStudent(ctx, transaction, studentID, examID, mode)
	if err != nil {
		return Attempt{}, err
	}
	if found {
		existing, err = reconcileDeadline(ctx, transaction, existing, databaseNow)
		if err != nil {
			return Attempt{}, err
		}
	}
	// A main attempt is permanent. Only an unfinished practice can be resumed.
	if found && (mode == ModeMain || existing.Status == StatusInProgress) {
		if err := transaction.Commit(ctx); err != nil {
			return Attempt{}, fmt.Errorf("commit restored attempt: %w", err)
		}
		existing.ServerTime = databaseNow
		return existing, nil
	}
	// The exam lock serializes the count and insert. A denied retry must
	// still persist a timeout discovered above.
	denyStart := func(reason error) (Attempt, error) {
		if found {
			if err := transaction.Commit(ctx); err != nil {
				return Attempt{}, fmt.Errorf("commit expired practice: %w", err)
			}
		}
		return Attempt{}, reason
	}
	if mode == "practice" {
		if examType != exams.TypeMultipleChoice {
			return denyStart(ErrQuotaExceeded)
		}
		if !practiceEnabled || practiceAttemptLimit <= 0 {
			return denyStart(ErrQuotaExceeded)
		}
		var practiceCount int
		if err := transaction.QueryRow(ctx, `
			SELECT COUNT(*) FROM exam_attempts
			WHERE exam_id=$1 AND student_id=$2 AND mode='practice'
		`, examID, studentID).Scan(&practiceCount); err != nil {
			return Attempt{}, fmt.Errorf("count practice attempts: %w", err)
		}
		if practiceCount >= practiceAttemptLimit {
			return denyStart(ErrQuotaExceeded)
		}
	}

	effective, err := exams.EffectiveLifecycle(lifecycle, opensAt, closesAt, databaseNow)
	if err != nil || effective != exams.LifecycleActive {
		return denyStart(ErrNotOpen)
	}
	deadlineAt, err := DeadlineAt(opensAt, closesAt, databaseNow, time.Duration(durationSecond)*time.Second)
	if err != nil {
		return denyStart(err)
	}

	if mode == "practice" {
		var created Attempt
		err = transaction.QueryRow(ctx, `
			INSERT INTO exam_attempts (exam_id, student_id, mode, status, deadline_at)
			VALUES ($1, $2, 'practice', 'in_progress', $3)
			RETURNING id, exam_id, status, started_at, deadline_at, submitted_at, answer_revision
		`, examID, studentID, deadlineAt).Scan(
			&created.ID, &created.ExamID, &created.Status, &created.StartedAt,
			&created.DeadlineAt, &created.SubmittedAt, &created.AnswerRevision,
		)
		if err != nil {
			return Attempt{}, fmt.Errorf("create practice attempt: %w", err)
		}
		created.ServerTime = databaseNow
		created.Answers = map[int]int{}
		if err := recordAudit(ctx, transaction, studentID, "attempt.practice_started", created.ID, metadata); err != nil {
			return Attempt{}, err
		}
		if err := transaction.Commit(ctx); err != nil {
			return Attempt{}, fmt.Errorf("commit practice attempt: %w", err)
		}
		return created, nil
	}

	var (
		mainParticipantLimit int64
		periodStartsAt       time.Time
		usedParticipants     int64
	)
	err = transaction.QueryRow(ctx, `
		SELECT main_participant_limit, period_starts_at
		FROM subscriptions
		WHERE organizer_id = (SELECT organizer_id FROM exams WHERE id = $1)
		  AND status = 'active'
		  AND period_starts_at <= $2
		  AND $2 < period_ends_at
		FOR UPDATE
	`, examID, databaseNow).Scan(&mainParticipantLimit, &periodStartsAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return Attempt{}, ErrQuotaExceeded
	}
	if err != nil {
		return Attempt{}, fmt.Errorf("lock attempt subscription: %w", err)
	}
	err = transaction.QueryRow(ctx, `
		SELECT COALESCE(SUM(quantity), 0)
		FROM quota_reservations
		WHERE organizer_id = (SELECT organizer_id FROM exams WHERE id = $1)
		  AND kind = 'main_participant'
		  AND status = 'active'
		  AND created_at >= $2
	`, examID, periodStartsAt).Scan(&usedParticipants)
	if err != nil {
		return Attempt{}, fmt.Errorf("count main participant quota: %w", err)
	}
	if usedParticipants >= mainParticipantLimit {
		return Attempt{}, ErrQuotaExceeded
	}

	if _, err := transaction.Exec(ctx, `
		INSERT INTO quota_reservations (organizer_id, exam_id, kind, quantity, status)
		SELECT organizer_id, id, 'main_participant', 1, 'active'
		FROM exams
		WHERE id = $1
	`, examID); err != nil {
		return Attempt{}, fmt.Errorf("reserve main participant quota: %w", err)
	}

	var created Attempt
	err = transaction.QueryRow(ctx, `
		INSERT INTO exam_attempts (exam_id, student_id, mode, status, deadline_at)
		VALUES ($1, $2, 'main', 'in_progress', $3)
		RETURNING id, exam_id, status, started_at, deadline_at, submitted_at, answer_revision
	`, examID, studentID, deadlineAt).Scan(
		&created.ID,
		&created.ExamID,
		&created.Status,
		&created.StartedAt,
		&created.DeadlineAt,
		&created.SubmittedAt,
		&created.AnswerRevision,
	)
	if err != nil {
		return Attempt{}, fmt.Errorf("create main attempt: %w", err)
	}
	created.ServerTime = databaseNow
	created.Answers = map[int]int{}
	if err := recordAudit(ctx, transaction, studentID, "attempt.main_started", created.ID, metadata); err != nil {
		return Attempt{}, err
	}
	if err := transaction.Commit(ctx); err != nil {
		return Attempt{}, fmt.Errorf("commit main attempt: %w", err)
	}
	return created, nil
}

func (repository *PostgresRepository) Get(ctx context.Context, studentID, attemptID string) (Attempt, error) {
	transaction, err := repository.pool.Begin(ctx)
	if err != nil {
		return Attempt{}, fmt.Errorf("begin attempt read: %w", err)
	}
	defer func() { _ = transaction.Rollback(ctx) }()

	attempt, databaseNow, err := loadOwnedAttempt(ctx, transaction, studentID, attemptID)
	if err != nil {
		return Attempt{}, err
	}
	attempt, err = reconcileDeadline(ctx, transaction, attempt, databaseNow)
	if err != nil {
		return Attempt{}, err
	}
	if err := transaction.Commit(ctx); err != nil {
		return Attempt{}, fmt.Errorf("commit attempt read: %w", err)
	}
	return attempt, nil
}

// OpenBooklet authorizes an active main or practice attempt to read its immutable booklet.
// The object key is intentionally never returned to an API client.
func (repository *PostgresRepository) OpenBooklet(ctx context.Context, studentID, attemptID string, metadata auth.RequestMeta) (Booklet, error) {
	transaction, err := repository.pool.Begin(ctx)
	if err != nil {
		return Booklet{}, fmt.Errorf("begin booklet authorization: %w", err)
	}
	defer func() { _ = transaction.Rollback(ctx) }()

	attempt, databaseNow, err := loadOwnedAttempt(ctx, transaction, studentID, attemptID)
	if err != nil {
		return Booklet{}, err
	}
	if err := CanWrite(attempt.Status, attempt.DeadlineAt, databaseNow); err != nil {
		if errors.Is(err, ErrDeadlinePassed) {
			if err := reconcileAndCommitDeadline(ctx, transaction, attempt, databaseNow); err != nil {
				return Booklet{}, err
			}
		}
		return Booklet{}, err
	}

	var booklet Booklet
	err = transaction.QueryRow(ctx, `
		SELECT file.object_key, file.original_name, file.media_type, file.byte_size
		FROM exams exam
		JOIN files file ON file.id = exam.booklet_file_id
		WHERE exam.id = $1 AND file.state = 'attached'
	`, attempt.ExamID).Scan(
		&booklet.ObjectKey,
		&booklet.OriginalName,
		&booklet.MediaType,
		&booklet.ByteSize,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return Booklet{}, ErrNotFound
	}
	if err != nil {
		return Booklet{}, fmt.Errorf("load attempt booklet: %w", err)
	}
	if err := recordAudit(ctx, transaction, studentID, "attempt.booklet_opened", attempt.ID, metadata); err != nil {
		return Booklet{}, err
	}
	if err := transaction.Commit(ctx); err != nil {
		return Booklet{}, fmt.Errorf("commit booklet authorization: %w", err)
	}
	return booklet, nil
}

func (repository *PostgresRepository) SaveAnswer(ctx context.Context, studentID, attemptID string, questionNumber, selectedOption, expectedRevision int, metadata auth.RequestMeta) (Attempt, error) {
	if questionNumber <= 0 || selectedOption < 0 || selectedOption > 3 || expectedRevision < 0 {
		return Attempt{}, ErrInvalidAnswer
	}
	transaction, err := repository.pool.Begin(ctx)
	if err != nil {
		return Attempt{}, fmt.Errorf("begin answer save: %w", err)
	}
	defer func() { _ = transaction.Rollback(ctx) }()

	attempt, databaseNow, err := loadOwnedAttempt(ctx, transaction, studentID, attemptID)
	if err != nil {
		return Attempt{}, err
	}
	if err := CanWrite(attempt.Status, attempt.DeadlineAt, databaseNow); err != nil {
		if errors.Is(err, ErrDeadlinePassed) {
			if err := reconcileAndCommitDeadline(ctx, transaction, attempt, databaseNow); err != nil {
				return Attempt{}, err
			}
		}
		return Attempt{}, err
	}
	questionCount, err := attemptQuestionCount(ctx, transaction, attemptID)
	if err != nil {
		return Attempt{}, err
	}
	if questionNumber > questionCount {
		return Attempt{}, ErrInvalidAnswer
	}
	if err := requireObjectiveAttempt(ctx, transaction, attemptID); err != nil {
		return Attempt{}, err
	}
	nextRevision, err := NextRevision(attempt.AnswerRevision, expectedRevision)
	if err != nil {
		return Attempt{}, err
	}
	if _, err := transaction.Exec(ctx, `
		INSERT INTO attempt_answers (attempt_id, question_number, selected_option, revision)
		VALUES ($1, $2, $3, $4)
		ON CONFLICT (attempt_id, question_number) DO UPDATE
		SET selected_option = EXCLUDED.selected_option,
		    revision = EXCLUDED.revision,
		    updated_at = now()
	`, attemptID, questionNumber, selectedOption, nextRevision); err != nil {
		return Attempt{}, fmt.Errorf("upsert attempt answer: %w", err)
	}
	if _, err := transaction.Exec(ctx, `
		UPDATE exam_attempts
		SET answer_revision = $2, updated_at = $3
		WHERE id = $1
	`, attemptID, nextRevision, databaseNow); err != nil {
		return Attempt{}, fmt.Errorf("advance attempt revision: %w", err)
	}
	attempt.AnswerRevision = nextRevision
	if attempt.Answers == nil {
		attempt.Answers = make(map[int]int)
	}
	attempt.Answers[questionNumber] = selectedOption
	if err := recordAudit(ctx, transaction, studentID, "attempt.answer_saved", attempt.ID, metadata); err != nil {
		return Attempt{}, err
	}
	if err := transaction.Commit(ctx); err != nil {
		return Attempt{}, fmt.Errorf("commit attempt answer: %w", err)
	}
	return attempt, nil
}

func requireObjectiveAttempt(ctx context.Context, transaction pgx.Tx, attemptID string) error {
	var examType exams.Type
	if err := transaction.QueryRow(ctx, `
		SELECT exam.type
		FROM exam_attempts attempt
		JOIN exams exam ON exam.id = attempt.exam_id
		WHERE attempt.id = $1
	`, attemptID).Scan(&examType); err != nil {
		return fmt.Errorf("load attempt exam type: %w", err)
	}
	if examType != exams.TypeMultipleChoice {
		return ErrUnsupportedExam
	}
	return nil
}

func (repository *PostgresRepository) Submit(ctx context.Context, studentID, attemptID string, metadata auth.RequestMeta, expectedRevision ...int) (Attempt, error) {
	transaction, err := repository.pool.Begin(ctx)
	if err != nil {
		return Attempt{}, fmt.Errorf("begin attempt submission: %w", err)
	}
	defer func() { _ = transaction.Rollback(ctx) }()

	attempt, databaseNow, err := loadOwnedAttempt(ctx, transaction, studentID, attemptID)
	if err != nil {
		return Attempt{}, err
	}
	if err := requireObjectiveAttempt(ctx, transaction, attemptID); err != nil {
		return Attempt{}, err
	}
	if len(expectedRevision) > 0 && expectedRevision[0] != attempt.AnswerRevision {
		return Attempt{}, ErrStaleRevision
	}
	if attempt.Status == StatusSubmitted {
		if err := transaction.Commit(ctx); err != nil {
			return Attempt{}, fmt.Errorf("commit idempotent attempt submission: %w", err)
		}
		return attempt, nil
	}
	if err := CanWrite(attempt.Status, attempt.DeadlineAt, databaseNow); err != nil {
		if errors.Is(err, ErrDeadlinePassed) {
			if err := reconcileAndCommitDeadline(ctx, transaction, attempt, databaseNow); err != nil {
				return Attempt{}, err
			}
		}
		return Attempt{}, err
	}
	err = transaction.QueryRow(ctx, `
		UPDATE exam_attempts
		SET status = 'submitted', submitted_at = $2, updated_at = $2
		WHERE id = $1
		RETURNING submitted_at
	`, attemptID, databaseNow).Scan(&attempt.SubmittedAt)
	if err != nil {
		return Attempt{}, fmt.Errorf("submit attempt: %w", err)
	}
	attempt.Status = StatusSubmitted
	if err := recordAudit(ctx, transaction, studentID, "attempt.submitted", attempt.ID, metadata); err != nil {
		return Attempt{}, err
	}
	if err := transaction.Commit(ctx); err != nil {
		return Attempt{}, fmt.Errorf("commit attempt submission: %w", err)
	}
	return attempt, nil
}

func loadAttemptForStudent(ctx context.Context, transaction pgx.Tx, studentID, examID, mode string) (Attempt, bool, error) {
	var attempt Attempt
	err := transaction.QueryRow(ctx, `
		SELECT id, exam_id, status, started_at, deadline_at, submitted_at, answer_revision
		FROM exam_attempts
		WHERE exam_id = $1 AND student_id = $2 AND mode = $3
		  AND (mode = 'main' OR status = 'in_progress')
		FOR UPDATE
	`, examID, studentID, mode).Scan(
		&attempt.ID,
		&attempt.ExamID,
		&attempt.Status,
		&attempt.StartedAt,
		&attempt.DeadlineAt,
		&attempt.SubmittedAt,
		&attempt.AnswerRevision,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return Attempt{}, false, nil
	}
	if err != nil {
		return Attempt{}, false, fmt.Errorf("load student attempt: %w", err)
	}
	if err := loadAnswers(ctx, transaction, &attempt); err != nil {
		return Attempt{}, false, err
	}
	return attempt, true, nil
}

func loadOwnedAttempt(ctx context.Context, transaction pgx.Tx, studentID, attemptID string) (Attempt, time.Time, error) {
	var (
		attempt     Attempt
		databaseNow time.Time
	)
	err := transaction.QueryRow(ctx, `
		SELECT id, exam_id, status, started_at, deadline_at, submitted_at, answer_revision, now()
		FROM exam_attempts
		WHERE id = $1 AND student_id = $2 AND mode IN ('main', 'practice')
		FOR UPDATE
	`, attemptID, studentID).Scan(
		&attempt.ID,
		&attempt.ExamID,
		&attempt.Status,
		&attempt.StartedAt,
		&attempt.DeadlineAt,
		&attempt.SubmittedAt,
		&attempt.AnswerRevision,
		&databaseNow,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return Attempt{}, time.Time{}, ErrNotFound
	}
	if err != nil {
		return Attempt{}, time.Time{}, fmt.Errorf("load owned attempt: %w", err)
	}
	if err := loadAnswers(ctx, transaction, &attempt); err != nil {
		return Attempt{}, time.Time{}, err
	}
	attempt.ServerTime = databaseNow
	return attempt, databaseNow, nil
}

func loadAnswers(ctx context.Context, transaction pgx.Tx, attempt *Attempt) error {
	rows, err := transaction.Query(ctx, `
		SELECT question_number, selected_option
		FROM attempt_answers
		WHERE attempt_id = $1
		ORDER BY question_number ASC
	`, attempt.ID)
	if err != nil {
		return fmt.Errorf("load attempt answers: %w", err)
	}
	defer rows.Close()
	attempt.Answers = make(map[int]int)
	for rows.Next() {
		var questionNumber, selectedOption int
		if err := rows.Scan(&questionNumber, &selectedOption); err != nil {
			return fmt.Errorf("scan attempt answer: %w", err)
		}
		attempt.Answers[questionNumber] = selectedOption
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("iterate attempt answers: %w", err)
	}
	return nil
}

func reconcileDeadline(ctx context.Context, transaction pgx.Tx, attempt Attempt, databaseNow time.Time) (Attempt, error) {
	if attempt.Status != StatusInProgress || databaseNow.Before(attempt.DeadlineAt) {
		return attempt, nil
	}
	if _, err := transaction.Exec(ctx, `
		UPDATE exam_attempts
		SET status = 'timed_out', updated_at = $2
		WHERE id = $1 AND status = 'in_progress' AND deadline_at <= $2
	`, attempt.ID, databaseNow); err != nil {
		return Attempt{}, fmt.Errorf("reconcile attempt deadline: %w", err)
	}
	attempt.Status = StatusTimedOut
	return attempt, nil
}

func reconcileAndCommitDeadline(ctx context.Context, transaction pgx.Tx, attempt Attempt, databaseNow time.Time) error {
	if _, err := reconcileDeadline(ctx, transaction, attempt, databaseNow); err != nil {
		return err
	}
	if err := transaction.Commit(ctx); err != nil {
		return fmt.Errorf("commit reconciled attempt deadline: %w", err)
	}
	return nil
}

func attemptQuestionCount(ctx context.Context, transaction pgx.Tx, attemptID string) (int, error) {
	var questionCount int
	if err := transaction.QueryRow(ctx, `
		SELECT exam.question_count
		FROM exam_attempts attempt
		JOIN exams exam ON exam.id = attempt.exam_id
		WHERE attempt.id = $1
	`, attemptID).Scan(&questionCount); err != nil {
		return 0, fmt.Errorf("load attempt question count: %w", err)
	}
	return questionCount, nil
}

func recordAudit(ctx context.Context, transaction pgx.Tx, studentID, eventType, attemptID string, metadata auth.RequestMeta) error {
	requestID := metadata.RequestID
	if len(requestID) < 8 {
		requestID = "attempt-operation"
	}
	sourceIP := metadata.SourceIP
	if sourceIP == "" {
		sourceIP = "unknown"
	}
	if _, err := transaction.Exec(ctx, `
		INSERT INTO audit_events (actor_id, event_type, subject_type, subject_id, request_id, source_ip)
		VALUES ($1, $2, 'attempt', $3, $4, $5)
	`, studentID, eventType, attemptID, requestID, sourceIP); err != nil {
		return fmt.Errorf("record attempt audit: %w", err)
	}
	return nil
}
