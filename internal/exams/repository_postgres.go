package exams

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

var (
	ErrNotFound      = errors.New("exam not found")
	ErrAccessDenied  = errors.New("exam access denied")
	ErrSlugCollision = errors.New("exam slug collision")
	ErrQuotaExceeded = errors.New("exam quota exceeded")
	ErrNotReady      = errors.New("exam is not ready for publication")
)

// Exam is the organizer-safe representation of an exam draft or published exam.
type Exam struct {
	ID                      string     `json:"id"`
	PublicSlug              string     `json:"public_slug"`
	Title                   string     `json:"title"`
	Type                    Type       `json:"type"`
	Lifecycle               Lifecycle  `json:"lifecycle"`
	QuestionCount           int        `json:"question_count"`
	OpensAt                 time.Time  `json:"opens_at"`
	ClosesAt                time.Time  `json:"closes_at"`
	DurationSeconds         int        `json:"duration_seconds"`
	NegativeMarkNumerator   int        `json:"negative_mark_numerator"`
	NegativeMarkDenominator int        `json:"negative_mark_denominator"`
	PracticeEnabled         bool       `json:"practice_enabled"`
	PracticeAttemptLimit    int        `json:"practice_attempt_limit"`
	BookletFileID           *string    `json:"booklet_file_id,omitempty"`
	ArchivedAt              *time.Time `json:"archived_at,omitempty"`
	CreatedAt               time.Time  `json:"created_at"`
}

// DraftInput contains only fields that remain editable before opening.
type DraftInput struct {
	Title                   string
	Type                    Type
	QuestionCount           int
	OpensAt                 time.Time
	ClosesAt                time.Time
	DurationSeconds         int
	NegativeMarkNumerator   int
	NegativeMarkDenominator int
	PracticeEnabled         bool
	PracticeAttemptLimit    int
}

// BookletInput contains server-verified metadata for an immutable object.
type BookletInput struct {
	ObjectKey    string
	OriginalName string
	ByteSize     int64
	Checksum     [sha256.Size]byte
}

type OrganizerBooklet struct {
	ObjectKey    string
	OriginalName string
	MediaType    string
	ByteSize     int64
}

// Repository is the feature persistence boundary used by HTTP routes.
type Repository interface {
	CreateDraft(context.Context, string, DraftInput) (Exam, error)
	ListForOrganizer(context.Context, string, bool) ([]Exam, error)
	GetForOrganizer(context.Context, string, string) (Exam, error)
	ReadAnswerKey(context.Context, string, string) (map[int]int, error)
	UpdateDraft(context.Context, string, string, DraftInput) (Exam, error)
	ReplaceAnswerKey(context.Context, string, string, map[int]int) error
	Publish(context.Context, string, string) (Exam, error)
	Cancel(context.Context, string, string) error
	Archive(context.Context, string, string) error
	AttachBooklet(context.Context, string, string, BookletInput) (string, error)
	OpenBooklet(context.Context, string, string) (OrganizerBooklet, error)
}

func (repository *PostgresRepository) OpenBooklet(ctx context.Context, organizerID, examID string) (OrganizerBooklet, error) {
	var booklet OrganizerBooklet
	err := repository.pool.QueryRow(ctx, `
		SELECT file.object_key, file.original_name, file.media_type, file.byte_size
		FROM exams exam
		JOIN files file ON file.id = exam.booklet_file_id
		WHERE (exam.id=$1 OR file.id=$1) AND exam.organizer_id=$2 AND file.state='attached'
	`, examID, organizerID).Scan(&booklet.ObjectKey, &booklet.OriginalName, &booklet.MediaType, &booklet.ByteSize)
	if errors.Is(err, pgx.ErrNoRows) {
		return OrganizerBooklet{}, ErrNotFound
	}
	if err != nil {
		return OrganizerBooklet{}, fmt.Errorf("open organizer booklet: %w", err)
	}
	return booklet, nil
}

// AttachBooklet records a verified, non-overwritable object against an editable exam.
func (repository *PostgresRepository) AttachBooklet(ctx context.Context, organizerID, examID string, input BookletInput) (string, error) {
	if input.ObjectKey == "" || strings.TrimSpace(input.OriginalName) == "" || len([]rune(input.OriginalName)) > 255 || input.ByteSize <= 0 {
		return "", ErrInvalidExam
	}
	transaction, err := repository.pool.Begin(ctx)
	if err != nil {
		return "", fmt.Errorf("begin booklet attachment: %w", err)
	}
	defer func() { _ = transaction.Rollback(ctx) }()
	var lifecycle Lifecycle
	var opensAt, databaseNow time.Time
	var oldFileID *string
	err = transaction.QueryRow(ctx, `SELECT lifecycle,opens_at,now(),booklet_file_id FROM exams WHERE id=$1 AND organizer_id=$2 FOR UPDATE`, examID, organizerID).Scan(&lifecycle, &opensAt, &databaseNow, &oldFileID)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrNotFound
	}
	if err != nil {
		return "", fmt.Errorf("lock booklet exam: %w", err)
	}
	if !CanEdit(lifecycle, opensAt, databaseNow) {
		return "", ErrExamFrozen
	}
	// Serialize uploads across this organizer's drafts, then read committed
	// usage under the lock. A replacement releases the old file atomically.
	var limit, used int64
	err = transaction.QueryRow(ctx, `SELECT storage_limit_bytes FROM subscriptions
		WHERE organizer_id=$1 AND status='active' AND period_starts_at<=now() AND now()<period_ends_at
		FOR UPDATE`, organizerID).Scan(&limit)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrQuotaExceeded
	}
	if err != nil {
		return "", fmt.Errorf("lock booklet subscription: %w", err)
	}
	if err := transaction.QueryRow(ctx, `SELECT COALESCE(SUM(byte_size),0) FROM files
		WHERE owner_id=$1 AND state IN ('attached','verified') AND id IS DISTINCT FROM $2::uuid`,
		organizerID, oldFileID).Scan(&used); err != nil {
		return "", fmt.Errorf("count booklet storage: %w", err)
	}
	if input.ByteSize > limit-used {
		return "", ErrQuotaExceeded
	}
	var fileID string
	err = transaction.QueryRow(ctx, `INSERT INTO files (owner_id,purpose,object_key,original_name,media_type,byte_size,checksum_sha256,state,verified_at) VALUES ($1,'booklet',$2,$3,'application/pdf',$4,$5,'attached',now()) RETURNING id`, organizerID, input.ObjectKey, input.OriginalName, input.ByteSize, input.Checksum[:]).Scan(&fileID)
	if err != nil {
		return "", fmt.Errorf("create booklet record: %w", err)
	}
	if _, err := transaction.Exec(ctx, `UPDATE exams SET booklet_file_id=$3 WHERE id=$1 AND organizer_id=$2`, examID, organizerID, fileID); err != nil {
		return "", fmt.Errorf("attach booklet to exam: %w", err)
	}
	if oldFileID != nil {
		if _, err := transaction.Exec(ctx, `UPDATE files SET state='deleted',deleted_at=now() WHERE id=$1 AND state IN ('attached','verified')`, *oldFileID); err != nil {
			return "", fmt.Errorf("retire replaced booklet record: %w", err)
		}
	}
	if err := transaction.Commit(ctx); err != nil {
		return "", fmt.Errorf("commit booklet attachment: %w", err)
	}
	return fileID, nil
}

// PostgresRepository persists organizer exam drafts with parameterized SQL.
type PostgresRepository struct {
	pool *pgxpool.Pool
	now  func() time.Time
}

// NewPostgresRepository creates an exam repository from the shared pool.
func NewPostgresRepository(pool *pgxpool.Pool) *PostgresRepository {
	return &PostgresRepository{pool: pool, now: time.Now}
}

// CreateDraft creates an organizer-owned draft. It verifies the caller's role
// in the insert itself so a handler check cannot become the only control.
func (repository *PostgresRepository) CreateDraft(ctx context.Context, organizerID string, input DraftInput) (Exam, error) {
	if err := validateDraftInput(input, repository.now().UTC()); err != nil {
		return Exam{}, err
	}
	for range 3 {
		slug, err := newPublicSlug()
		if err != nil {
			return Exam{}, err
		}
		exam, err := scanExam(repository.pool.QueryRow(ctx, `
			INSERT INTO exams (
				organizer_id, public_slug, title, type, question_count, opens_at,
				closes_at, duration_seconds, negative_mark_numerator,
				negative_mark_denominator, practice_enabled, practice_attempt_limit
			)
			SELECT $1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12
			FROM accounts WHERE id = $1 AND role = 'organizer' AND is_active = TRUE
			RETURNING id, public_slug, title, type, lifecycle, question_count, opens_at,
			          closes_at, duration_seconds, negative_mark_numerator,
			          negative_mark_denominator, practice_enabled, practice_attempt_limit,
			          booklet_file_id, archived_at, created_at
		`, organizerID, slug, input.Title, input.Type, input.QuestionCount, input.OpensAt.UTC(), input.ClosesAt.UTC(), input.DurationSeconds, input.NegativeMarkNumerator, input.NegativeMarkDenominator, input.PracticeEnabled, input.PracticeAttemptLimit))
		if errors.Is(err, pgx.ErrNoRows) {
			return Exam{}, ErrAccessDenied
		}
		if err == nil {
			return exam, nil
		}
		if isUniqueViolation(err) {
			continue
		}
		return Exam{}, fmt.Errorf("create exam draft: %w", err)
	}
	return Exam{}, ErrSlugCollision
}

// ListForOrganizer returns only the owner's exams, optionally including archived records.
func (repository *PostgresRepository) ListForOrganizer(ctx context.Context, organizerID string, includeArchived bool) ([]Exam, error) {
	rows, err := repository.pool.Query(ctx, `
		SELECT id, public_slug, title, type, lifecycle, question_count, opens_at,
		       closes_at, duration_seconds, negative_mark_numerator,
		       negative_mark_denominator, practice_enabled, practice_attempt_limit,
		       booklet_file_id, archived_at, created_at
		FROM exams
		WHERE organizer_id = $1 AND ($2 OR archived_at IS NULL)
		ORDER BY created_at DESC
	`, organizerID, includeArchived)
	if err != nil {
		return nil, fmt.Errorf("list organizer exams: %w", err)
	}
	defer rows.Close()

	exams := make([]Exam, 0)
	for rows.Next() {
		exam, err := scanExam(rows)
		if err != nil {
			return nil, fmt.Errorf("scan organizer exam: %w", err)
		}
		exams = append(exams, exam)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate organizer exams: %w", err)
	}
	return exams, nil
}

// GetForOrganizer reads one exam without allowing cross-organizer discovery.
func (repository *PostgresRepository) GetForOrganizer(ctx context.Context, organizerID, examID string) (Exam, error) {
	exam, err := scanExam(repository.pool.QueryRow(ctx, examSelect+` WHERE id = $1 AND organizer_id = $2`, examID, organizerID))
	if errors.Is(err, pgx.ErrNoRows) {
		return Exam{}, ErrNotFound
	}
	if err != nil {
		return Exam{}, fmt.Errorf("get organizer exam: %w", err)
	}
	return exam, nil
}

// ReadAnswerKey returns the current organizer-owned objective key.
func (repository *PostgresRepository) ReadAnswerKey(ctx context.Context, organizerID, examID string) (map[int]int, error) {
	rows, err := repository.pool.Query(ctx, `
		SELECT key.question_number, key.correct_option
		FROM exam_answer_keys key
		JOIN exams exam ON exam.id = key.exam_id
		WHERE key.exam_id = $1 AND exam.organizer_id = $2
		ORDER BY key.question_number
	`, examID, organizerID)
	if err != nil {
		return nil, fmt.Errorf("read answer key: %w", err)
	}
	defer rows.Close()
	answers := make(map[int]int)
	for rows.Next() {
		var question, option int
		if err := rows.Scan(&question, &option); err != nil {
			return nil, fmt.Errorf("scan answer key: %w", err)
		}
		answers[question] = option
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate answer key: %w", err)
	}
	return answers, nil
}

// UpdateDraft locks one organizer-owned exam and rejects edits after opening.
func (repository *PostgresRepository) UpdateDraft(ctx context.Context, organizerID, examID string, input DraftInput) (Exam, error) {
	if err := validateDraftInput(input, repository.now().UTC()); err != nil {
		return Exam{}, err
	}
	transaction, err := repository.pool.Begin(ctx)
	if err != nil {
		return Exam{}, fmt.Errorf("begin exam update: %w", err)
	}
	defer func() { _ = transaction.Rollback(ctx) }()
	var lifecycle Lifecycle
	var opensAt, databaseNow time.Time
	err = transaction.QueryRow(ctx, `SELECT lifecycle, opens_at, now() FROM exams WHERE id = $1 AND organizer_id = $2 FOR UPDATE`, examID, organizerID).Scan(&lifecycle, &opensAt, &databaseNow)
	if errors.Is(err, pgx.ErrNoRows) {
		return Exam{}, ErrNotFound
	}
	if err != nil {
		return Exam{}, fmt.Errorf("lock exam update: %w", err)
	}
	if !CanEdit(lifecycle, opensAt, databaseNow) {
		return Exam{}, ErrExamFrozen
	}
	exam, err := scanExam(transaction.QueryRow(ctx, `
		UPDATE exams SET title=$3, type=$4, question_count=$5, opens_at=$6, closes_at=$7,
		 duration_seconds=$8, negative_mark_numerator=$9, negative_mark_denominator=$10,
		 practice_enabled=$11, practice_attempt_limit=$12
		WHERE id=$1 AND organizer_id=$2
		RETURNING id, public_slug, title, type, lifecycle, question_count, opens_at, closes_at,
		 duration_seconds, negative_mark_numerator, negative_mark_denominator, practice_enabled,
		 practice_attempt_limit, booklet_file_id, archived_at, created_at
	`, examID, organizerID, input.Title, input.Type, input.QuestionCount, input.OpensAt.UTC(), input.ClosesAt.UTC(), input.DurationSeconds, input.NegativeMarkNumerator, input.NegativeMarkDenominator, input.PracticeEnabled, input.PracticeAttemptLimit))
	if err != nil {
		return Exam{}, fmt.Errorf("update exam: %w", err)
	}
	if err := transaction.Commit(ctx); err != nil {
		return Exam{}, fmt.Errorf("commit exam update: %w", err)
	}
	return exam, nil
}

// ReplaceAnswerKey atomically replaces an editable objective answer key.
func (repository *PostgresRepository) ReplaceAnswerKey(ctx context.Context, organizerID, examID string, key map[int]int) error {
	transaction, err := repository.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin answer-key update: %w", err)
	}
	defer func() { _ = transaction.Rollback(ctx) }()
	var lifecycle Lifecycle
	var opensAt, databaseNow time.Time
	var examType Type
	var questionCount int
	err = transaction.QueryRow(ctx, `SELECT lifecycle, opens_at, now(), type, question_count FROM exams WHERE id=$1 AND organizer_id=$2 FOR UPDATE`, examID, organizerID).Scan(&lifecycle, &opensAt, &databaseNow, &examType, &questionCount)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("lock answer-key exam: %w", err)
	}
	if examType != TypeMultipleChoice || !CanEdit(lifecycle, opensAt, databaseNow) {
		return ErrExamFrozen
	}
	for question, option := range key {
		if question < 1 || question > questionCount || option < 0 || option > 3 {
			return ErrInvalidExam
		}
	}
	if _, err := transaction.Exec(ctx, `DELETE FROM exam_answer_keys WHERE exam_id=$1`, examID); err != nil {
		return fmt.Errorf("clear answer key: %w", err)
	}
	for question, option := range key {
		if _, err := transaction.Exec(ctx, `INSERT INTO exam_answer_keys (exam_id, question_number, correct_option) VALUES ($1,$2,$3)`, examID, question, option); err != nil {
			return fmt.Errorf("insert answer key: %w", err)
		}
	}
	if err := transaction.Commit(ctx); err != nil {
		return fmt.Errorf("commit answer-key update: %w", err)
	}
	return nil
}

func validateDraftInput(input DraftInput, now time.Time) error {
	publication := Publication{
		Type:                    input.Type,
		QuestionCount:           input.QuestionCount,
		OpensAt:                 input.OpensAt,
		ClosesAt:                input.ClosesAt,
		Duration:                time.Duration(input.DurationSeconds) * time.Second,
		BookletVerified:         true,
		AnswerKeyQuestionCount:  0,
		NegativeMarkNumerator:   input.NegativeMarkNumerator,
		NegativeMarkDenominator: input.NegativeMarkDenominator,
		PracticeEnabled:         input.PracticeEnabled,
		PracticeAttemptLimit:    input.PracticeAttemptLimit,
	}
	if strings.TrimSpace(input.Title) == "" || len([]rune(strings.TrimSpace(input.Title))) > 200 || input.DurationSeconds <= 0 || input.NegativeMarkNumerator < 0 || input.NegativeMarkDenominator <= 0 || input.PracticeEnabled != (input.PracticeAttemptLimit > 0) {
		return ErrInvalidExam
	}
	// Drafts intentionally do not require a booklet or complete answer key; all
	// remaining schedule/configuration invariants are shared with publication.
	publication.BookletVerified = true
	publication.AnswerKeyQuestionCount = input.QuestionCount
	if input.Type == TypeDescriptive {
		publication.AnswerKeyQuestionCount = 0
	}
	if err := ValidatePublication(publication, now); err != nil {
		return ErrInvalidExam
	}
	return nil
}

func newPublicSlug() (string, error) {
	bytes := make([]byte, 24)
	if _, err := rand.Read(bytes); err != nil {
		return "", fmt.Errorf("generate exam link slug: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(bytes), nil
}

func scanExam(row pgx.Row) (Exam, error) {
	var exam Exam
	if err := row.Scan(
		&exam.ID,
		&exam.PublicSlug,
		&exam.Title,
		&exam.Type,
		&exam.Lifecycle,
		&exam.QuestionCount,
		&exam.OpensAt,
		&exam.ClosesAt,
		&exam.DurationSeconds,
		&exam.NegativeMarkNumerator,
		&exam.NegativeMarkDenominator,
		&exam.PracticeEnabled,
		&exam.PracticeAttemptLimit,
		&exam.BookletFileID,
		&exam.ArchivedAt,
		&exam.CreatedAt,
	); err != nil {
		return Exam{}, err
	}
	return exam, nil
}

const examSelect = `
SELECT id, public_slug, title, type, lifecycle, question_count, opens_at,
       closes_at, duration_seconds, negative_mark_numerator,
       negative_mark_denominator, practice_enabled, practice_attempt_limit,
       booklet_file_id, archived_at, created_at
FROM exams`

// Publish validates the complete, locked draft and reserves organizer capacity atomically.
func (repository *PostgresRepository) Publish(ctx context.Context, organizerID, examID string) (Exam, error) {
	transaction, err := repository.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.Serializable})
	if err != nil {
		return Exam{}, fmt.Errorf("begin exam publication: %w", err)
	}
	defer func() { _ = transaction.Rollback(ctx) }()
	var exam Exam
	var bookletVerified bool
	var answerKeyCount int
	var databaseNow time.Time
	err = transaction.QueryRow(ctx, `
		SELECT e.id,e.public_slug,e.title,e.type,e.lifecycle,e.question_count,e.opens_at,e.closes_at,
		 e.duration_seconds,e.negative_mark_numerator,e.negative_mark_denominator,e.practice_enabled,
		 e.practice_attempt_limit,e.booklet_file_id,e.archived_at,e.created_at,
		 COALESCE(f.state IN ('verified','attached'),FALSE),now(),
		 (SELECT count(*) FROM exam_answer_keys key WHERE key.exam_id=e.id)
		FROM exams e LEFT JOIN files f ON f.id=e.booklet_file_id
		WHERE e.id=$1 AND e.organizer_id=$2 FOR UPDATE OF e
	`, examID, organizerID).Scan(&exam.ID, &exam.PublicSlug, &exam.Title, &exam.Type, &exam.Lifecycle, &exam.QuestionCount, &exam.OpensAt, &exam.ClosesAt, &exam.DurationSeconds, &exam.NegativeMarkNumerator, &exam.NegativeMarkDenominator, &exam.PracticeEnabled, &exam.PracticeAttemptLimit, &exam.BookletFileID, &exam.ArchivedAt, &exam.CreatedAt, &bookletVerified, &databaseNow, &answerKeyCount)
	if errors.Is(err, pgx.ErrNoRows) {
		return Exam{}, ErrNotFound
	}
	if err != nil {
		return Exam{}, fmt.Errorf("lock exam publication: %w", err)
	}
	if exam.Lifecycle != LifecycleDraft {
		return Exam{}, ErrInvalidTransition
	}
	if err := ValidatePublication(Publication{Type: exam.Type, QuestionCount: exam.QuestionCount, OpensAt: exam.OpensAt, ClosesAt: exam.ClosesAt, Duration: time.Duration(exam.DurationSeconds) * time.Second, BookletVerified: bookletVerified, AnswerKeyQuestionCount: answerKeyCount, NegativeMarkNumerator: exam.NegativeMarkNumerator, NegativeMarkDenominator: exam.NegativeMarkDenominator, PracticeEnabled: exam.PracticeEnabled, PracticeAttemptLimit: exam.PracticeAttemptLimit}, databaseNow); err != nil {
		return Exam{}, ErrNotReady
	}
	var activeLimit, publicationLimit int
	err = transaction.QueryRow(ctx, `SELECT active_exam_limit,publication_limit FROM subscriptions WHERE organizer_id=$1 AND status='active' AND period_starts_at <= now() AND now() < period_ends_at FOR UPDATE`, organizerID).Scan(&activeLimit, &publicationLimit)
	if errors.Is(err, pgx.ErrNoRows) {
		return Exam{}, ErrQuotaExceeded
	}
	if err != nil {
		return Exam{}, fmt.Errorf("lock organizer subscription: %w", err)
	}
	var activeExams, publications int
	if err := transaction.QueryRow(ctx, `SELECT count(*) FROM exams WHERE organizer_id=$1 AND lifecycle IN ('scheduled','active')`, organizerID).Scan(&activeExams); err != nil {
		return Exam{}, fmt.Errorf("count active exams: %w", err)
	}
	if err := transaction.QueryRow(ctx, `SELECT COALESCE(sum(q.quantity),0) FROM quota_reservations q
		JOIN subscriptions s ON s.organizer_id=q.organizer_id
		WHERE q.organizer_id=$1 AND q.kind='publication' AND q.status='active'
		AND q.created_at>=s.period_starts_at AND q.created_at<s.period_ends_at`, organizerID).Scan(&publications); err != nil {
		return Exam{}, fmt.Errorf("count publications: %w", err)
	}
	if activeExams >= activeLimit || publications >= publicationLimit {
		return Exam{}, ErrQuotaExceeded
	}
	if _, err := transaction.Exec(ctx, `INSERT INTO quota_reservations (organizer_id,exam_id,kind,quantity,status) VALUES ($1,$2,'active_exam',1,'active'),($1,$2,'publication',1,'active')`, organizerID, examID); err != nil {
		return Exam{}, fmt.Errorf("reserve exam quota: %w", err)
	}
	exam.Lifecycle = LifecycleScheduled
	if _, err := transaction.Exec(ctx, `UPDATE exams SET lifecycle='scheduled' WHERE id=$1`, examID); err != nil {
		return Exam{}, fmt.Errorf("publish exam: %w", err)
	}
	if err := transaction.Commit(ctx); err != nil {
		return Exam{}, fmt.Errorf("commit exam publication: %w", err)
	}
	return exam, nil
}

// Cancel releases active-exam capacity only before opening, preserving audit records.
func (repository *PostgresRepository) Cancel(ctx context.Context, organizerID, examID string) error {
	transaction, err := repository.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin exam cancellation: %w", err)
	}
	defer func() { _ = transaction.Rollback(ctx) }()
	var lifecycle Lifecycle
	var opensAt, databaseNow time.Time
	err = transaction.QueryRow(ctx, `SELECT lifecycle,opens_at,now() FROM exams WHERE id=$1 AND organizer_id=$2 FOR UPDATE`, examID, organizerID).Scan(&lifecycle, &opensAt, &databaseNow)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("lock exam cancellation: %w", err)
	}
	if !CanCancel(lifecycle, opensAt, databaseNow) {
		return ErrInvalidTransition
	}
	if _, err := transaction.Exec(ctx, `UPDATE exams SET lifecycle='cancelled',cancelled_at=now() WHERE id=$1`, examID); err != nil {
		return fmt.Errorf("cancel exam: %w", err)
	}
	if _, err := transaction.Exec(ctx, `UPDATE quota_reservations SET status='released',released_at=now() WHERE exam_id=$1 AND kind='active_exam' AND status='active'`, examID); err != nil {
		return fmt.Errorf("release exam capacity: %w", err)
	}
	if err := transaction.Commit(ctx); err != nil {
		return fmt.Errorf("commit exam cancellation: %w", err)
	}
	return nil
}

// Archive hides only cancelled or finalized exams from the default organizer list.
func (repository *PostgresRepository) Archive(ctx context.Context, organizerID, examID string) error {
	command, err := repository.pool.Exec(ctx, `UPDATE exams SET archived_at=COALESCE(archived_at,now()) WHERE id=$1 AND organizer_id=$2 AND lifecycle IN ('cancelled','finalized')`, examID, organizerID)
	if err != nil {
		return fmt.Errorf("archive exam: %w", err)
	}
	if command.RowsAffected() != 1 {
		return ErrInvalidTransition
	}
	return nil
}

func isUniqueViolation(err error) bool {
	var databaseError *pgconn.PgError
	return errors.As(err, &databaseError) && databaseError.Code == "23505"
}
