package descriptive

import (
	"context"
	"errors"
	"fmt"
	"math/big"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/sajad-ahmadi-s/manabi-backend/internal/auth"
	"github.com/sajad-ahmadi-s/manabi-backend/internal/exams"
)

var (
	ErrNotFound       = errors.New("descriptive resource not found")
	ErrAccessDenied   = errors.New("descriptive resource access denied")
	ErrUnsupported    = errors.New("exam is not descriptive")
	ErrDeadlinePassed = errors.New("descriptive attempt deadline has passed")
	ErrNotWritable    = errors.New("descriptive attempt is not writable")
	ErrNoImages       = errors.New("descriptive attempt has no answer images")
	ErrInvalidMark    = errors.New("descriptive mark is invalid")
	ErrNotReady       = errors.New("descriptive attempts are not ready")
)

type Image struct {
	ID           string     `json:"id"`
	Position     int        `json:"position"`
	OriginalName string     `json:"original_name"`
	MediaType    string     `json:"media_type"`
	ByteSize     int64      `json:"byte_size"`
	ObjectKey    string     `json:"-"`
	FrozenAt     *time.Time `json:"frozen_at,omitempty"`
}

type Attempt struct {
	ID          string     `json:"id"`
	ExamID      string     `json:"exam_id"`
	StudentID   string     `json:"student_id"`
	StudentName string     `json:"student_display_name"`
	Status      string     `json:"status"`
	DeadlineAt  time.Time  `json:"deadline_at"`
	SubmittedAt *time.Time `json:"submitted_at,omitempty"`
	Images      []Image    `json:"images"`
	Score       *string    `json:"score,omitempty"`
	Feedback    *string    `json:"feedback,omitempty"`
}

type ImageInput struct {
	ObjectKey    string
	OriginalName string
	MediaType    string
	ByteSize     int64
	Checksum     [32]byte
}

type MarkInput struct {
	Score    *big.Rat
	Feedback string
}

type Repository interface {
	AddImage(context.Context, string, string, ImageInput, auth.RequestMeta) (Image, error)
	RemoveImage(context.Context, string, string, string, auth.RequestMeta) (Image, error)
	Finalize(context.Context, string, string, auth.RequestMeta) (Attempt, error)
	ListForOrganizer(context.Context, string, string) ([]Attempt, error)
	OpenImage(context.Context, string, auth.Role, string, string) (Image, error)
	ListForStudent(context.Context, string, string) ([]Image, error)
	Mark(context.Context, string, string, MarkInput, auth.RequestMeta) (Attempt, error)
}

type PostgresRepository struct{ pool *pgxpool.Pool }

func NewPostgresRepository(pool *pgxpool.Pool) *PostgresRepository {
	return &PostgresRepository{pool: pool}
}

type lockedAttempt struct {
	ID          string
	ExamID      string
	OrganizerID string
	StudentID   string
	Status      string
	DeadlineAt  time.Time
	SubmittedAt *time.Time
	DatabaseNow time.Time
}

func (repository *PostgresRepository) AddImage(ctx context.Context, studentID, attemptID string, input ImageInput, metadata auth.RequestMeta) (Image, error) {
	transaction, err := repository.pool.Begin(ctx)
	if err != nil {
		return Image{}, fmt.Errorf("begin descriptive image upload: %w", err)
	}
	defer func() { _ = transaction.Rollback(ctx) }()
	attempt, err := lockStudentAttempt(ctx, transaction, studentID, attemptID)
	if err != nil {
		return Image{}, err
	}
	if err := ensureWritable(attempt); err != nil {
		return Image{}, err
	}
	var count int
	var bytes int64
	if err := transaction.QueryRow(ctx, `
		SELECT count(*), COALESCE(sum(file.byte_size), 0)
		FROM descriptive_answer_images image
		JOIN files file ON file.id = image.file_id
		WHERE image.attempt_id = $1 AND file.state = 'attached'
	`, attemptID).Scan(&count, &bytes); err != nil {
		return Image{}, fmt.Errorf("count descriptive images: %w", err)
	}
	// The HTTP layer validates the actual bytes. This second check protects
	// direct repository callers from oversized metadata and quota overflow.
	if input.ByteSize <= 0 || input.ByteSize > MaximumImageBytes || count >= MaximumImageCount || bytes+input.ByteSize > MaximumAttemptImageBytes {
		return Image{}, ErrInvalidImage
	}
	// Earlier deletions can leave gaps. Compact in ascending order under
	// the attempt lock so that every move targets a free unique position.
	rows, err := transaction.Query(ctx, `SELECT id, position FROM descriptive_answer_images WHERE attempt_id = $1 ORDER BY position`, attemptID)
	if err != nil {
		return Image{}, fmt.Errorf("load answer positions: %w", err)
	}
	positions, err := pgx.CollectRows(rows, pgx.RowToStructByPos[struct {
		ID       string
		Position int
	}])
	if err != nil {
		return Image{}, fmt.Errorf("read answer positions: %w", err)
	}
	for index, page := range positions {
		if page.Position == index {
			continue
		}
		if _, err := transaction.Exec(ctx, `UPDATE descriptive_answer_images SET position = $2 WHERE id = $1`, page.ID, index); err != nil {
			return Image{}, fmt.Errorf("compact answer positions: %w", err)
		}
	}
	position := count
	var image Image
	var fileID string
	err = transaction.QueryRow(ctx, `
		INSERT INTO files (owner_id, purpose, object_key, original_name, media_type, byte_size, checksum_sha256, state, verified_at)
		VALUES ($1, 'descriptive_answer', $2, $3, $4, $5, $6, 'attached', now())
		RETURNING id, object_key, original_name, media_type, byte_size
	`, studentID, input.ObjectKey, input.OriginalName, input.MediaType, input.ByteSize, input.Checksum[:]).Scan(
		&fileID, &image.ObjectKey, &image.OriginalName, &image.MediaType, &image.ByteSize,
	)
	if err != nil {
		return Image{}, fmt.Errorf("record descriptive image file: %w", err)
	}
	image.Position = position
	if err := transaction.QueryRow(ctx, `
		INSERT INTO descriptive_answer_images (attempt_id, file_id, position)
		VALUES ($1, $2, $3)
		RETURNING id, accepted_at
	`, attemptID, fileID, position).Scan(&image.ID, new(time.Time)); err != nil {
		return Image{}, fmt.Errorf("attach descriptive image: %w", err)
	}
	if err := recordAudit(ctx, transaction, studentID, "descriptive.image_added", attemptID, metadata); err != nil {
		return Image{}, err
	}
	if err := transaction.Commit(ctx); err != nil {
		return Image{}, fmt.Errorf("commit descriptive image upload: %w", err)
	}
	return image, nil
}

func (repository *PostgresRepository) RemoveImage(ctx context.Context, studentID, attemptID, imageID string, metadata auth.RequestMeta) (Image, error) {
	transaction, err := repository.pool.Begin(ctx)
	if err != nil {
		return Image{}, fmt.Errorf("begin descriptive image removal: %w", err)
	}
	defer func() { _ = transaction.Rollback(ctx) }()
	attempt, err := lockStudentAttempt(ctx, transaction, studentID, attemptID)
	if err != nil {
		return Image{}, err
	}
	if err := ensureWritable(attempt); err != nil {
		return Image{}, err
	}
	var image Image
	var fileID string
	var frozenAt *time.Time
	err = transaction.QueryRow(ctx, `
		SELECT image.id, file.id, image.position, file.object_key, file.original_name, file.media_type, file.byte_size, image.frozen_at
		FROM descriptive_answer_images image
		JOIN files file ON file.id = image.file_id
		WHERE image.id = $1 AND image.attempt_id = $2 AND file.state = 'attached'
		FOR UPDATE OF image, file
	`, imageID, attemptID).Scan(&image.ID, &fileID, &image.Position, &image.ObjectKey, &image.OriginalName, &image.MediaType, &image.ByteSize, &frozenAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return Image{}, ErrNotFound
	}
	if err != nil {
		return Image{}, fmt.Errorf("load descriptive image: %w", err)
	}
	if frozenAt != nil {
		return Image{}, ErrNotWritable
	}
	if _, err := transaction.Exec(ctx, `DELETE FROM descriptive_answer_images WHERE id = $1`, imageID); err != nil {
		return Image{}, fmt.Errorf("remove descriptive image: %w", err)
	}
	if _, err := transaction.Exec(ctx, `UPDATE files SET state = 'deleted', deleted_at = now() WHERE id = $1`, fileID); err != nil {
		return Image{}, fmt.Errorf("retire descriptive image file: %w", err)
	}
	if err := recordAudit(ctx, transaction, studentID, "descriptive.image_removed", attemptID, metadata); err != nil {
		return Image{}, err
	}
	if err := transaction.Commit(ctx); err != nil {
		return Image{}, fmt.Errorf("commit descriptive image removal: %w", err)
	}
	return image, nil
}

func (repository *PostgresRepository) Finalize(ctx context.Context, studentID, attemptID string, metadata auth.RequestMeta) (Attempt, error) {
	transaction, err := repository.pool.Begin(ctx)
	if err != nil {
		return Attempt{}, fmt.Errorf("begin descriptive finalization: %w", err)
	}
	defer func() { _ = transaction.Rollback(ctx) }()
	attempt, err := lockStudentAttempt(ctx, transaction, studentID, attemptID)
	if err != nil {
		return Attempt{}, err
	}
	if attempt.Status == "submitted" {
		if err := transaction.Commit(ctx); err != nil {
			return Attempt{}, fmt.Errorf("commit repeated submission: %w", err)
		}
		return repository.studentSubmission(ctx, attemptID)
	}
	if err := ensureWritable(attempt); err != nil {
		return Attempt{}, err
	}
	var imageCount int
	if err := transaction.QueryRow(ctx, `SELECT count(*) FROM descriptive_answer_images WHERE attempt_id = $1`, attemptID).Scan(&imageCount); err != nil {
		return Attempt{}, fmt.Errorf("count final descriptive images: %w", err)
	}
	if imageCount == 0 {
		return Attempt{}, ErrNoImages
	}
	if _, err := transaction.Exec(ctx, `UPDATE descriptive_answer_images SET frozen_at = $2 WHERE attempt_id = $1 AND frozen_at IS NULL`, attemptID, attempt.DatabaseNow); err != nil {
		return Attempt{}, fmt.Errorf("freeze descriptive images: %w", err)
	}
	if err := transaction.QueryRow(ctx, `UPDATE exam_attempts SET status = 'submitted', submitted_at = $2, updated_at = $2 WHERE id = $1 RETURNING submitted_at`, attemptID, attempt.DatabaseNow).Scan(&attempt.SubmittedAt); err != nil {
		return Attempt{}, fmt.Errorf("submit descriptive attempt: %w", err)
	}
	attempt.Status = "submitted"
	if err := recordAudit(ctx, transaction, studentID, "descriptive.attempt_submitted", attemptID, metadata); err != nil {
		return Attempt{}, err
	}
	if err := transaction.Commit(ctx); err != nil {
		return Attempt{}, fmt.Errorf("commit descriptive finalization: %w", err)
	}
	return repository.studentSubmission(ctx, attemptID)
}

func (repository *PostgresRepository) ListForOrganizer(ctx context.Context, organizerID, examID string) ([]Attempt, error) {
	var owned bool
	if err := repository.pool.QueryRow(ctx, `SELECT EXISTS (
  SELECT 1 FROM exams WHERE id = $1 AND organizer_id = $2 AND type = 'descriptive'
 )`, examID, organizerID).Scan(&owned); err != nil {
		return nil, fmt.Errorf("verify written exam: %w", err)
	}
	if !owned {
		return nil, ErrNotFound
	}

	// Settle expired submissions even when the student never reconnects.
	// A prior attempt read may already have changed the status to timed_out.
	if _, err := repository.pool.Exec(ctx, `
  WITH expired AS (
   UPDATE exam_attempts SET status = 'timed_out', updated_at = now()
   WHERE exam_id = $1 AND mode = 'main' AND status = 'in_progress' AND deadline_at <= now()
   RETURNING id, deadline_at
  ), settled AS (
   SELECT id, deadline_at FROM expired
   UNION ALL
   SELECT id, deadline_at FROM exam_attempts
   WHERE exam_id = $1 AND mode = 'main' AND status = 'timed_out'
  )
  UPDATE descriptive_answer_images image SET frozen_at = settled.deadline_at
  FROM settled WHERE image.attempt_id = settled.id AND image.frozen_at IS NULL
 `, examID); err != nil {
		return nil, fmt.Errorf("settle written attempts: %w", err)
	}
	rows, err := repository.pool.Query(ctx, `
		SELECT attempt.id, attempt.exam_id, attempt.student_id, account.display_name,
		       attempt.status, attempt.deadline_at, attempt.submitted_at,
		       score.score::text, score.feedback
		FROM exam_attempts attempt
		JOIN exams exam ON exam.id = attempt.exam_id
		JOIN accounts account ON account.id = attempt.student_id
		LEFT JOIN descriptive_scores score ON score.attempt_id = attempt.id
		WHERE attempt.exam_id = $1 AND exam.organizer_id = $2 AND exam.type = 'descriptive'
		  AND attempt.mode = 'main' AND attempt.status IN ('submitted', 'timed_out')
		ORDER BY attempt.submitted_at ASC, attempt.id ASC
	`, examID, organizerID)
	if err != nil {
		return nil, fmt.Errorf("list descriptive attempts: %w", err)
	}
	defer rows.Close()
	items := make([]Attempt, 0)
	for rows.Next() {
		var item Attempt
		if err := rows.Scan(&item.ID, &item.ExamID, &item.StudentID, &item.StudentName, &item.Status, &item.DeadlineAt, &item.SubmittedAt, &item.Score, &item.Feedback); err != nil {
			return nil, fmt.Errorf("scan descriptive attempt: %w", err)
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate descriptive attempts: %w", err)
	}
	rows.Close()
	if len(items) == 0 {
		return items, nil
	}
	images, err := repository.pool.Query(ctx, `
		SELECT image.attempt_id, image.id, image.position, file.object_key,
		       file.original_name, file.media_type, file.byte_size, image.frozen_at
		FROM descriptive_answer_images image
		JOIN files file ON file.id = image.file_id
		JOIN exam_attempts attempt ON attempt.id = image.attempt_id
		JOIN exams exam ON exam.id = attempt.exam_id
		WHERE exam.id = $1 AND exam.organizer_id = $2 AND exam.type = 'descriptive'
		  AND attempt.mode = 'main' AND attempt.status IN ('submitted', 'timed_out')
		  AND file.state = 'attached'
		ORDER BY image.attempt_id, image.position
	`, examID, organizerID)
	if err != nil {
		return nil, fmt.Errorf("list written image metadata: %w", err)
	}
	defer images.Close()
	byAttempt := make(map[string][]Image)
	for images.Next() {
		var id string
		var image Image
		if err := images.Scan(&id, &image.ID, &image.Position, &image.ObjectKey, &image.OriginalName, &image.MediaType, &image.ByteSize, &image.FrozenAt); err != nil {
			return nil, fmt.Errorf("scan written image metadata: %w", err)
		}
		byAttempt[id] = append(byAttempt[id], image)
	}
	if err := images.Err(); err != nil {
		return nil, fmt.Errorf("iterate written image metadata: %w", err)
	}
	for i := range items {
		items[i].Images = byAttempt[items[i].ID]
		if items[i].Images == nil {
			items[i].Images = []Image{}
		}
	}
	return items, nil
}

func (repository *PostgresRepository) OpenImage(ctx context.Context, accountID string, role auth.Role, attemptID, imageID string) (Image, error) {
	var image Image
	query := `
		SELECT image.id, image.position, file.object_key, file.original_name, file.media_type, file.byte_size, image.frozen_at
		FROM descriptive_answer_images image
		JOIN files file ON file.id = image.file_id
		JOIN exam_attempts attempt ON attempt.id = image.attempt_id
		JOIN exams exam ON exam.id = attempt.exam_id
		WHERE image.id = $1 AND attempt.id = $2 AND file.state = 'attached' AND (
			($3 = 'student' AND attempt.student_id = $4) OR
			($3 = 'organizer' AND exam.organizer_id = $4)
		)
	`
	err := repository.pool.QueryRow(ctx, query, imageID, attemptID, role, accountID).Scan(&image.ID, &image.Position, &image.ObjectKey, &image.OriginalName, &image.MediaType, &image.ByteSize, &image.FrozenAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return Image{}, ErrNotFound
	}
	if err != nil {
		return Image{}, fmt.Errorf("open descriptive image: %w", err)
	}
	return image, nil
}

func (repository *PostgresRepository) ListForStudent(ctx context.Context, studentID, attemptID string) ([]Image, error) {
	var exists bool
	if err := repository.pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM exam_attempts WHERE id = $1 AND student_id = $2)`, attemptID, studentID).Scan(&exists); err != nil {
		return nil, fmt.Errorf("check descriptive attempt ownership: %w", err)
	}
	if !exists {
		return nil, ErrNotFound
	}
	return repository.loadImages(ctx, attemptID)
}

func (repository *PostgresRepository) Mark(ctx context.Context, organizerID, attemptID string, input MarkInput, metadata auth.RequestMeta) (Attempt, error) {
	if err := ValidateScore(input.Score); input.Score == nil || err != nil {
		return Attempt{}, ErrInvalidMark
	}
	if len([]rune(input.Feedback)) > 4000 {
		return Attempt{}, ErrInvalidMark
	}
	transaction, err := repository.pool.Begin(ctx)
	if err != nil {
		return Attempt{}, fmt.Errorf("begin descriptive marking: %w", err)
	}
	defer func() { _ = transaction.Rollback(ctx) }()
	var examType exams.Type
	var studentID, examID, status, lifecycle string
	var databaseNow time.Time
	err = transaction.QueryRow(ctx, `
		SELECT exam.type, exam.id, attempt.student_id, attempt.status, exam.lifecycle, now()
		FROM exam_attempts attempt JOIN exams exam ON exam.id = attempt.exam_id
		WHERE attempt.id = $1 AND exam.organizer_id = $2 AND attempt.mode = 'main'
		FOR UPDATE OF exam
	`, attemptID, organizerID).Scan(&examType, &examID, &studentID, &status, &lifecycle, &databaseNow)
	if errors.Is(err, pgx.ErrNoRows) {
		return Attempt{}, ErrNotFound
	}
	if err != nil {
		return Attempt{}, fmt.Errorf("lock descriptive marking attempt: %w", err)
	}
	if examType != exams.TypeDescriptive {
		return Attempt{}, ErrUnsupported
	}
	if lifecycle == "finalized" || (status != "submitted" && status != "timed_out") {
		return Attempt{}, ErrNotWritable
	}
	if _, err := transaction.Exec(ctx, `
		INSERT INTO descriptive_scores (attempt_id, score, feedback, marked_by, marked_at)
		VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT (attempt_id) DO UPDATE SET score = EXCLUDED.score, feedback = EXCLUDED.feedback, marked_by = EXCLUDED.marked_by, marked_at = EXCLUDED.marked_at
	`, attemptID, nullableRat(input.Score), input.Feedback, organizerID, databaseNow); err != nil {
		return Attempt{}, fmt.Errorf("save descriptive mark: %w", err)
	}
	if err := recordAudit(ctx, transaction, organizerID, "descriptive.mark_saved", attemptID, metadata); err != nil {
		return Attempt{}, err
	}
	if err := transaction.Commit(ctx); err != nil {
		return Attempt{}, fmt.Errorf("commit descriptive mark: %w", err)
	}
	return repository.loadAttempt(ctx, attemptID)
}

func lockStudentAttempt(ctx context.Context, transaction pgx.Tx, studentID, attemptID string) (lockedAttempt, error) {
	var attempt lockedAttempt
	err := transaction.QueryRow(ctx, `
		SELECT attempt.id, attempt.exam_id, exam.organizer_id, attempt.student_id,
		       attempt.status, attempt.deadline_at, attempt.submitted_at, now()
		FROM exam_attempts attempt JOIN exams exam ON exam.id = attempt.exam_id
		WHERE attempt.id = $1 AND attempt.student_id = $2 AND attempt.mode = 'main' AND exam.type = 'descriptive'
		FOR UPDATE OF attempt
	`, attemptID, studentID).Scan(&attempt.ID, &attempt.ExamID, &attempt.OrganizerID, &attempt.StudentID, &attempt.Status, &attempt.DeadlineAt, &attempt.SubmittedAt, &attempt.DatabaseNow)
	if errors.Is(err, pgx.ErrNoRows) {
		return lockedAttempt{}, ErrNotFound
	}
	if err != nil {
		return lockedAttempt{}, fmt.Errorf("lock descriptive attempt: %w", err)
	}
	return attempt, nil
}

func ensureWritable(attempt lockedAttempt) error {
	if attempt.Status != "in_progress" {
		return ErrNotWritable
	}
	if !attempt.DatabaseNow.Before(attempt.DeadlineAt) {
		return ErrDeadlinePassed
	}
	return nil
}

// Only the result endpoint may expose released grading data to students.
func (repository *PostgresRepository) studentSubmission(ctx context.Context, attemptID string) (Attempt, error) {
	item, err := repository.loadAttempt(ctx, attemptID)
	item.Score = nil
	item.Feedback = nil
	return item, err
}

func (repository *PostgresRepository) loadAttempt(ctx context.Context, attemptID string) (Attempt, error) {
	var item Attempt
	err := repository.pool.QueryRow(ctx, `
		SELECT attempt.id, attempt.exam_id, attempt.student_id, account.display_name, attempt.status, attempt.deadline_at, attempt.submitted_at, score.score::text, score.feedback
		FROM exam_attempts attempt JOIN accounts account ON account.id = attempt.student_id
		LEFT JOIN descriptive_scores score ON score.attempt_id = attempt.id
		WHERE attempt.id = $1
	`, attemptID).Scan(&item.ID, &item.ExamID, &item.StudentID, &item.StudentName, &item.Status, &item.DeadlineAt, &item.SubmittedAt, &item.Score, &item.Feedback)
	if errors.Is(err, pgx.ErrNoRows) {
		return Attempt{}, ErrNotFound
	}
	if err != nil {
		return Attempt{}, fmt.Errorf("load descriptive attempt: %w", err)
	}
	item.Images, err = repository.loadImages(ctx, attemptID)
	if err != nil {
		return Attempt{}, err
	}
	return item, nil
}

func (repository *PostgresRepository) loadImages(ctx context.Context, attemptID string) ([]Image, error) {
	rows, err := repository.pool.Query(ctx, `
		SELECT image.id, image.position, file.object_key, file.original_name, file.media_type, file.byte_size, image.frozen_at
		FROM descriptive_answer_images image JOIN files file ON file.id = image.file_id
		WHERE image.attempt_id = $1 AND file.state = 'attached' ORDER BY image.position
	`, attemptID)
	if err != nil {
		return nil, fmt.Errorf("load descriptive images: %w", err)
	}
	defer rows.Close()
	images := make([]Image, 0)
	for rows.Next() {
		var image Image
		if err := rows.Scan(&image.ID, &image.Position, &image.ObjectKey, &image.OriginalName, &image.MediaType, &image.ByteSize, &image.FrozenAt); err != nil {
			return nil, fmt.Errorf("scan descriptive image: %w", err)
		}
		images = append(images, image)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate descriptive images: %w", err)
	}
	return images, nil
}

func nullableRat(value *big.Rat) any {
	if value == nil {
		return nil
	}
	return value.FloatString(2)
}

func recordAudit(ctx context.Context, transaction pgx.Tx, actorID, eventType, subjectID string, metadata auth.RequestMeta) error {
	requestID := metadata.RequestID
	if len(requestID) < 8 {
		requestID = "descriptive-operation"
	}
	sourceIP := metadata.SourceIP
	if sourceIP == "" {
		sourceIP = "unknown"
	}
	if _, err := transaction.Exec(ctx, `INSERT INTO audit_events (actor_id, event_type, subject_type, subject_id, request_id, source_ip) VALUES ($1,$2,'attempt',$3,$4,$5)`, actorID, eventType, subjectID, requestID, sourceIP); err != nil {
		return fmt.Errorf("record descriptive audit: %w", err)
	}
	return nil
}
