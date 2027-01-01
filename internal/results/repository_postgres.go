package results

import (
	"context"
	"errors"
	"fmt"
	"math/big"
	"sort"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/sajad-ahmadi-s/manabi-backend/internal/auth"
	"github.com/sajad-ahmadi-s/manabi-backend/internal/exams"
)

var (
	ErrNotFound        = errors.New("result resource not found")
	ErrUnsupportedExam = errors.New("exam type is not supported for results")
	ErrNotReady        = errors.New("results are not ready")
	ErrPending         = errors.New("results have not been released")
)

// AttemptResult is a safe, finalized or previewable objective result. Decimal
// fields are strings so clients cannot accidentally affect ranks through binary
// floating-point parsing; rank assignment always happened on exact fractions.
type AttemptResult struct {
	AttemptID          string `json:"attempt_id"`
	StudentID          string `json:"student_id"`
	StudentDisplayName string `json:"student_display_name"`
	Score              string `json:"score"`
	MaxScore           string `json:"max_score"`
	Percentage         string `json:"percentage"`
	CorrectCount       int    `json:"correct_count"`
	WrongCount         int    `json:"wrong_count"`
	UnansweredCount    int    `json:"unanswered_count"`
	Rank               int    `json:"rank"`
}

// ExamResults is the organizer-owned release view. Before release, Attempts is
// an ephemeral preview calculated from the immutable answer key and settled
// attempt snapshots; after release it is read from the persisted result rows.
type ExamResults struct {
	ExamID      string          `json:"exam_id"`
	ExamTitle   string          `json:"exam_title"`
	Released    bool            `json:"released"`
	FinalizedAt *time.Time      `json:"finalized_at,omitempty"`
	Attempts    []AttemptResult `json:"attempts"`
}

// StudentResult is returned only for the authenticated student's released
// main attempt.
type StudentResult struct {
	ExamID      string    `json:"exam_id"`
	ExamTitle   string    `json:"exam_title"`
	FinalizedAt time.Time `json:"finalized_at"`
	AttemptResult
}

// Repository is the persistence boundary for release and result reads.
type Repository interface {
	ListForOrganizer(context.Context, string, string) (ExamResults, error)
	Release(context.Context, string, string, auth.RequestMeta) (ExamResults, error)
	GetForStudent(context.Context, string, string) (StudentResult, error)
}

// PostgresRepository keeps all result finalization transitions transactional.
type PostgresRepository struct {
	pool *pgxpool.Pool
}

func NewPostgresRepository(pool *pgxpool.Pool) *PostgresRepository {
	return &PostgresRepository{pool: pool}
}

// ListForOrganizer returns a read-only preview after closing, or the immutable
// stored release after finalization. It also durably settles any expired main
// attempts before calculating a preview.
func (repository *PostgresRepository) ListForOrganizer(ctx context.Context, organizerID, examID string) (ExamResults, error) {
	transaction, err := repository.pool.Begin(ctx)
	if err != nil {
		return ExamResults{}, fmt.Errorf("begin result listing: %w", err)
	}
	defer func() { _ = transaction.Rollback(ctx) }()

	exam, databaseNow, err := lockOrganizerExam(ctx, transaction, organizerID, examID)
	if err != nil {
		return ExamResults{}, err
	}
	if err := requireObjectiveResults(exam, databaseNow); err != nil {
		return ExamResults{}, err
	}
	if err := settleExpiredMainAttempts(ctx, transaction, exam.ID, databaseNow); err != nil {
		return ExamResults{}, err
	}

	released, finalizedAt, err := releaseState(ctx, transaction, exam.ID)
	if err != nil {
		return ExamResults{}, err
	}
	var response ExamResults
	if released {
		response, err = loadStoredExamResults(ctx, transaction, exam, finalizedAt)
	} else {
		response, err = previewExamResults(ctx, transaction, exam)
	}
	if err != nil {
		return ExamResults{}, err
	}
	if err := transaction.Commit(ctx); err != nil {
		return ExamResults{}, fmt.Errorf("commit result listing: %w", err)
	}
	return response, nil
}

// Release scores and ranks every settled main attempt exactly once. Repeating a
// successful request returns the original immutable release.
func (repository *PostgresRepository) Release(ctx context.Context, organizerID, examID string, metadata auth.RequestMeta) (ExamResults, error) {
	transaction, err := repository.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.Serializable})
	if err != nil {
		return ExamResults{}, fmt.Errorf("begin result release: %w", err)
	}
	defer func() { _ = transaction.Rollback(ctx) }()

	exam, databaseNow, err := lockOrganizerExam(ctx, transaction, organizerID, examID)
	if err != nil {
		return ExamResults{}, err
	}
	released, finalizedAt, err := releaseState(ctx, transaction, exam.ID)
	if err != nil {
		return ExamResults{}, err
	}
	if released {
		response, err := loadStoredExamResults(ctx, transaction, exam, finalizedAt)
		if err != nil {
			return ExamResults{}, err
		}
		if err := transaction.Commit(ctx); err != nil {
			return ExamResults{}, fmt.Errorf("commit idempotent result release: %w", err)
		}
		return response, nil
	}
	if err := requireObjectiveResults(exam, databaseNow); err != nil {
		return ExamResults{}, err
	}
	if !exams.CanFinalize(exam.Lifecycle, exam.ClosesAt, databaseNow, true) {
		return ExamResults{}, ErrNotReady
	}
	if err := settleExpiredMainAttempts(ctx, transaction, exam.ID, databaseNow); err != nil {
		return ExamResults{}, err
	}
	settled, err := mainAttemptsSettled(ctx, transaction, exam.ID)
	if err != nil {
		return ExamResults{}, err
	}
	if !exams.CanFinalize(exam.Lifecycle, exam.ClosesAt, databaseNow, settled) {
		return ExamResults{}, ErrNotReady
	}

	response, err := previewExamResults(ctx, transaction, exam)
	if err != nil {
		return ExamResults{}, err
	}
	for _, result := range response.Attempts {
		if _, err := transaction.Exec(ctx, `
			INSERT INTO attempt_results (
				attempt_id, score, max_score, percentage, correct_count,
				wrong_count, unanswered_count, rank, scoring_version, scored_at
			) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,1,$9)
		`, result.AttemptID, result.Score, result.MaxScore, result.Percentage,
			result.CorrectCount, result.WrongCount, result.UnansweredCount, result.Rank, databaseNow); err != nil {
			return ExamResults{}, fmt.Errorf("store attempt result: %w", err)
		}
	}
	if _, err := transaction.Exec(ctx, `
		INSERT INTO result_releases (exam_id, finalized_by, finalized_at)
		VALUES ($1,$2,$3)
	`, exam.ID, organizerID, databaseNow); err != nil {
		return ExamResults{}, fmt.Errorf("create result release: %w", err)
	}
	if _, err := transaction.Exec(ctx, `
		UPDATE exams
		SET lifecycle = 'finalized', frozen_at = COALESCE(frozen_at, $2)
		WHERE id = $1
	`, exam.ID, databaseNow); err != nil {
		return ExamResults{}, fmt.Errorf("finalize exam: %w", err)
	}
	if _, err := transaction.Exec(ctx, `
		UPDATE quota_reservations
		SET status = 'released', released_at = $2
		WHERE exam_id = $1 AND kind = 'active_exam' AND status = 'active'
	`, exam.ID, databaseNow); err != nil {
		return ExamResults{}, fmt.Errorf("release finalized exam capacity: %w", err)
	}
	if err := recordReleaseAudit(ctx, transaction, organizerID, exam.ID, metadata); err != nil {
		return ExamResults{}, err
	}
	response.Released = true
	response.FinalizedAt = &databaseNow
	if err := transaction.Commit(ctx); err != nil {
		return ExamResults{}, fmt.Errorf("commit result release: %w", err)
	}
	return response, nil
}

// GetForStudent returns a result only when its exam has a persisted release.
func (repository *PostgresRepository) GetForStudent(ctx context.Context, studentID, attemptID string) (StudentResult, error) {
	var result StudentResult
	err := repository.pool.QueryRow(ctx, `
		SELECT exam.id, exam.title, release.finalized_at,
		       attempt.id, attempt.student_id, account.display_name,
		       stored.score::text, stored.max_score::text, stored.percentage::text,
		       stored.correct_count, stored.wrong_count, stored.unanswered_count, stored.rank
		FROM exam_attempts attempt
		JOIN exams exam ON exam.id = attempt.exam_id
		JOIN attempt_results stored ON stored.attempt_id = attempt.id
		JOIN result_releases release ON release.exam_id = exam.id
		JOIN accounts account ON account.id = attempt.student_id
		WHERE attempt.id = $1 AND attempt.student_id = $2 AND attempt.mode = 'main'
	`, attemptID, studentID).Scan(
		&result.ExamID,
		&result.ExamTitle,
		&result.FinalizedAt,
		&result.AttemptID,
		&result.StudentID,
		&result.StudentDisplayName,
		&result.Score,
		&result.MaxScore,
		&result.Percentage,
		&result.CorrectCount,
		&result.WrongCount,
		&result.UnansweredCount,
		&result.Rank,
	)
	if err == nil {
		result.Score = normalizeDecimal(result.Score)
		result.MaxScore = normalizeDecimal(result.MaxScore)
		result.Percentage = normalizeDecimal(result.Percentage)
		return result, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return StudentResult{}, fmt.Errorf("get student result: %w", err)
	}
	var owned bool
	if err := repository.pool.QueryRow(ctx, `
		SELECT EXISTS(
			SELECT 1 FROM exam_attempts
			WHERE id = $1 AND student_id = $2 AND mode = 'main'
		)
	`, attemptID, studentID).Scan(&owned); err != nil {
		return StudentResult{}, fmt.Errorf("check result ownership: %w", err)
	}
	if !owned {
		return StudentResult{}, ErrNotFound
	}
	return StudentResult{}, ErrPending
}

type lockedExam struct {
	ID                      string
	Title                   string
	Type                    exams.Type
	Lifecycle               exams.Lifecycle
	QuestionCount           int
	ClosesAt                time.Time
	NegativeMarkNumerator   int64
	NegativeMarkDenominator int64
}

func lockOrganizerExam(ctx context.Context, transaction pgx.Tx, organizerID, examID string) (lockedExam, time.Time, error) {
	var (
		exam        lockedExam
		opensAt     time.Time
		databaseNow time.Time
	)
	err := transaction.QueryRow(ctx, `
		SELECT id, title, type, lifecycle, question_count, opens_at, closes_at,
		       negative_mark_numerator, negative_mark_denominator, now()
		FROM exams
		WHERE id = $1 AND organizer_id = $2 AND archived_at IS NULL
		FOR UPDATE
	`, examID, organizerID).Scan(
		&exam.ID,
		&exam.Title,
		&exam.Type,
		&exam.Lifecycle,
		&exam.QuestionCount,
		&opensAt,
		&exam.ClosesAt,
		&exam.NegativeMarkNumerator,
		&exam.NegativeMarkDenominator,
		&databaseNow,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return lockedExam{}, time.Time{}, ErrNotFound
	}
	if err != nil {
		return lockedExam{}, time.Time{}, fmt.Errorf("lock organizer result exam: %w", err)
	}
	if _, err := exams.EffectiveLifecycle(exam.Lifecycle, opensAt, exam.ClosesAt, databaseNow); err != nil {
		return lockedExam{}, time.Time{}, fmt.Errorf("derive result exam lifecycle: %w", err)
	}
	return exam, databaseNow, nil
}

func requireObjectiveResults(exam lockedExam, databaseNow time.Time) error {
	if exam.Type != exams.TypeMultipleChoice && exam.Type != exams.TypeDescriptive {
		return ErrUnsupportedExam
	}
	if exam.Lifecycle == exams.LifecycleFinalized {
		return nil
	}
	if exam.Lifecycle != exams.LifecycleScheduled &&
		exam.Lifecycle != exams.LifecycleActive &&
		exam.Lifecycle != exams.LifecycleClosed {
		return ErrNotReady
	}
	if databaseNow.Before(exam.ClosesAt) {
		return ErrNotReady
	}
	return nil
}

func settleExpiredMainAttempts(ctx context.Context, transaction pgx.Tx, examID string, databaseNow time.Time) error {
	if _, err := transaction.Exec(ctx, `
		UPDATE exam_attempts
		SET status = 'timed_out', updated_at = $2
		WHERE exam_id = $1 AND mode = 'main' AND status = 'in_progress' AND deadline_at <= $2
	`, examID, databaseNow); err != nil {
		return fmt.Errorf("settle expired attempts: %w", err)
	}
	return nil
}

func mainAttemptsSettled(ctx context.Context, transaction pgx.Tx, examID string) (bool, error) {
	var settled bool
	if err := transaction.QueryRow(ctx, `
		SELECT NOT EXISTS(
			SELECT 1 FROM exam_attempts
			WHERE exam_id = $1 AND mode = 'main' AND status = 'in_progress'
		)
	`, examID).Scan(&settled); err != nil {
		return false, fmt.Errorf("check settled attempts: %w", err)
	}
	return settled, nil
}

func releaseState(ctx context.Context, transaction pgx.Tx, examID string) (bool, *time.Time, error) {
	var finalizedAt time.Time
	err := transaction.QueryRow(ctx, `SELECT finalized_at FROM result_releases WHERE exam_id = $1`, examID).Scan(&finalizedAt)
	if err == nil {
		return true, &finalizedAt, nil
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil, nil
	}
	return false, nil, fmt.Errorf("load result release: %w", err)
}

type scoringAttempt struct {
	ID                 string
	StudentID          string
	StudentDisplayName string
	Answers            map[int]int
}

func previewExamResults(ctx context.Context, transaction pgx.Tx, exam lockedExam) (ExamResults, error) {
	if exam.Type == exams.TypeDescriptive {
		return previewDescriptiveResults(ctx, transaction, exam)
	}
	answerKey, err := loadAnswerKey(ctx, transaction, exam.ID, exam.QuestionCount)
	if err != nil {
		return ExamResults{}, err
	}
	attempts, err := loadScoringAttempts(ctx, transaction, exam.ID)
	if err != nil {
		return ExamResults{}, err
	}

	type calculated struct {
		scoringAttempt
		score Score
	}
	calculatedAttempts := make([]calculated, 0, len(attempts))
	ranked := make([]RankedResult, 0, len(attempts))
	settings := ScoringSettings{
		QuestionCount:           exam.QuestionCount,
		NegativeMarkNumerator:   exam.NegativeMarkNumerator,
		NegativeMarkDenominator: exam.NegativeMarkDenominator,
	}
	for _, attempt := range attempts {
		score, err := Calculate(attempt.Answers, answerKey, settings)
		if err != nil {
			return ExamResults{}, fmt.Errorf("calculate attempt result: %w", err)
		}
		calculatedAttempts = append(calculatedAttempts, calculated{scoringAttempt: attempt, score: score})
		ranked = append(ranked, RankedResult{AttemptID: attempt.ID, Score: score.Value})
	}
	ranks := make(map[string]int, len(ranked))
	for _, rankedResult := range AssignCompetitionRanks(ranked) {
		ranks[rankedResult.AttemptID] = rankedResult.Rank
	}
	response := ExamResults{
		ExamID:    exam.ID,
		ExamTitle: exam.Title,
		Attempts:  make([]AttemptResult, 0, len(calculatedAttempts)),
	}
	for _, attempt := range calculatedAttempts {
		response.Attempts = append(response.Attempts, AttemptResult{
			AttemptID:          attempt.ID,
			StudentID:          attempt.StudentID,
			StudentDisplayName: attempt.StudentDisplayName,
			Score:              decimalString(attempt.score.Value),
			MaxScore:           decimalString(attempt.score.Maximum),
			Percentage:         percentageString(attempt.score.Percentage),
			CorrectCount:       attempt.score.Correct,
			WrongCount:         attempt.score.Wrong,
			UnansweredCount:    attempt.score.Unanswered,
			Rank:               ranks[attempt.ID],
		})
	}
	sort.Slice(response.Attempts, func(left, right int) bool {
		if response.Attempts[left].Rank == response.Attempts[right].Rank {
			return response.Attempts[left].AttemptID < response.Attempts[right].AttemptID
		}
		return response.Attempts[left].Rank < response.Attempts[right].Rank
	})
	return response, nil
}

func previewDescriptiveResults(ctx context.Context, transaction pgx.Tx, exam lockedExam) (ExamResults, error) {
	rows, err := transaction.Query(ctx, `
		SELECT attempt.id, attempt.student_id, account.display_name, score.score::text
		FROM exam_attempts attempt
		JOIN accounts account ON account.id = attempt.student_id
		LEFT JOIN descriptive_scores score ON score.attempt_id = attempt.id
		WHERE attempt.exam_id = $1 AND attempt.mode = 'main'
		  AND attempt.status IN ('submitted', 'timed_out')
		ORDER BY attempt.id ASC
	`, exam.ID)
	if err != nil {
		return ExamResults{}, fmt.Errorf("load descriptive results: %w", err)
	}
	defer rows.Close()
	type item struct {
		id, studentID, name string
		score               *big.Rat
	}
	items := make([]item, 0)
	ranked := make([]RankedResult, 0)
	for rows.Next() {
		var id, studentID, name string
		var scoreText *string
		if err := rows.Scan(&id, &studentID, &name, &scoreText); err != nil {
			return ExamResults{}, fmt.Errorf("scan descriptive result: %w", err)
		}
		if scoreText == nil {
			return ExamResults{}, ErrNotReady
		}
		score, ok := new(big.Rat).SetString(*scoreText)
		if !ok || descriptiveScoreOutOfRange(score) {
			return ExamResults{}, fmt.Errorf("%w: invalid descriptive score", ErrNotReady)
		}
		items = append(items, item{id: id, studentID: studentID, name: name, score: score})
		ranked = append(ranked, RankedResult{AttemptID: id, Score: score})
	}
	if err := rows.Err(); err != nil {
		return ExamResults{}, fmt.Errorf("iterate descriptive results: %w", err)
	}
	ranks := make(map[string]int, len(ranked))
	for _, result := range AssignCompetitionRanks(ranked) {
		ranks[result.AttemptID] = result.Rank
	}
	response := ExamResults{ExamID: exam.ID, ExamTitle: exam.Title, Attempts: make([]AttemptResult, 0, len(items))}
	for _, item := range items {
		percentage := new(big.Rat).Mul(item.score, big.NewRat(5, 1))
		response.Attempts = append(response.Attempts, AttemptResult{AttemptID: item.id, StudentID: item.studentID, StudentDisplayName: item.name, Score: decimalString(item.score), MaxScore: "20.00000000", Percentage: percentageString(percentage), Rank: ranks[item.id]})
	}
	sort.Slice(response.Attempts, func(left, right int) bool {
		if response.Attempts[left].Rank == response.Attempts[right].Rank {
			return response.Attempts[left].AttemptID < response.Attempts[right].AttemptID
		}
		return response.Attempts[left].Rank < response.Attempts[right].Rank
	})
	return response, nil
}

func descriptiveScoreOutOfRange(score *big.Rat) bool {
	return score == nil || score.Sign() < 0 || score.Cmp(big.NewRat(20, 1)) > 0 || new(big.Rat).Mul(score, big.NewRat(100, 1)).Denom().Cmp(big.NewInt(1)) != 0
}

func loadAnswerKey(ctx context.Context, transaction pgx.Tx, examID string, questionCount int) (map[int]int, error) {
	rows, err := transaction.Query(ctx, `
		SELECT question_number, correct_option
		FROM exam_answer_keys
		WHERE exam_id = $1
		ORDER BY question_number ASC
	`, examID)
	if err != nil {
		return nil, fmt.Errorf("load result answer key: %w", err)
	}
	defer rows.Close()
	answerKey := make(map[int]int, questionCount)
	for rows.Next() {
		var questionNumber, option int
		if err := rows.Scan(&questionNumber, &option); err != nil {
			return nil, fmt.Errorf("scan result answer key: %w", err)
		}
		answerKey[questionNumber] = option
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate result answer key: %w", err)
	}
	if len(answerKey) != questionCount {
		return nil, fmt.Errorf("%w: answer key is incomplete", ErrNotReady)
	}
	return answerKey, nil
}

func loadScoringAttempts(ctx context.Context, transaction pgx.Tx, examID string) ([]scoringAttempt, error) {
	rows, err := transaction.Query(ctx, `
		SELECT attempt.id, attempt.student_id, account.display_name
		FROM exam_attempts attempt
		JOIN accounts account ON account.id = attempt.student_id
		WHERE attempt.exam_id = $1
		  AND attempt.mode = 'main'
		  AND attempt.status IN ('submitted', 'timed_out')
		ORDER BY attempt.id ASC
	`, examID)
	if err != nil {
		return nil, fmt.Errorf("load scoring attempts: %w", err)
	}
	defer rows.Close()
	attempts := make([]scoringAttempt, 0)
	byID := make(map[string]int)
	for rows.Next() {
		var attempt scoringAttempt
		if err := rows.Scan(&attempt.ID, &attempt.StudentID, &attempt.StudentDisplayName); err != nil {
			return nil, fmt.Errorf("scan scoring attempt: %w", err)
		}
		attempt.Answers = make(map[int]int)
		byID[attempt.ID] = len(attempts)
		attempts = append(attempts, attempt)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate scoring attempts: %w", err)
	}
	if len(attempts) == 0 {
		return attempts, nil
	}
	answerRows, err := transaction.Query(ctx, `
		SELECT answer.attempt_id, answer.question_number, answer.selected_option
		FROM attempt_answers answer
		JOIN exam_attempts attempt ON attempt.id = answer.attempt_id
		WHERE attempt.exam_id = $1 AND attempt.mode = 'main'
		ORDER BY answer.attempt_id ASC, answer.question_number ASC
	`, examID)
	if err != nil {
		return nil, fmt.Errorf("load scoring answers: %w", err)
	}
	defer answerRows.Close()
	for answerRows.Next() {
		var (
			attemptID      string
			questionNumber int
			option         int
		)
		if err := answerRows.Scan(&attemptID, &questionNumber, &option); err != nil {
			return nil, fmt.Errorf("scan scoring answer: %w", err)
		}
		if index, found := byID[attemptID]; found {
			attempts[index].Answers[questionNumber] = option
		}
	}
	if err := answerRows.Err(); err != nil {
		return nil, fmt.Errorf("iterate scoring answers: %w", err)
	}
	return attempts, nil
}

func loadStoredExamResults(ctx context.Context, transaction pgx.Tx, exam lockedExam, finalizedAt *time.Time) (ExamResults, error) {
	if finalizedAt == nil {
		return ExamResults{}, fmt.Errorf("%w: finalized result release has no timestamp", ErrNotReady)
	}
	rows, err := transaction.Query(ctx, `
		SELECT attempt.id, attempt.student_id, account.display_name,
		       stored.score::text, stored.max_score::text, stored.percentage::text,
		       stored.correct_count, stored.wrong_count, stored.unanswered_count, stored.rank
		FROM attempt_results stored
		JOIN exam_attempts attempt ON attempt.id = stored.attempt_id
		JOIN accounts account ON account.id = attempt.student_id
		WHERE attempt.exam_id = $1 AND attempt.mode = 'main'
		ORDER BY stored.rank ASC, attempt.id ASC
	`, exam.ID)
	if err != nil {
		return ExamResults{}, fmt.Errorf("load stored exam results: %w", err)
	}
	defer rows.Close()
	response := ExamResults{
		ExamID:      exam.ID,
		ExamTitle:   exam.Title,
		Released:    true,
		FinalizedAt: finalizedAt,
		Attempts:    make([]AttemptResult, 0),
	}
	for rows.Next() {
		var result AttemptResult
		if err := rows.Scan(
			&result.AttemptID,
			&result.StudentID,
			&result.StudentDisplayName,
			&result.Score,
			&result.MaxScore,
			&result.Percentage,
			&result.CorrectCount,
			&result.WrongCount,
			&result.UnansweredCount,
			&result.Rank,
		); err != nil {
			return ExamResults{}, fmt.Errorf("scan stored attempt result: %w", err)
		}
		result.Score = normalizeDecimal(result.Score)
		result.MaxScore = normalizeDecimal(result.MaxScore)
		result.Percentage = normalizeDecimal(result.Percentage)
		response.Attempts = append(response.Attempts, result)
	}
	if err := rows.Err(); err != nil {
		return ExamResults{}, fmt.Errorf("iterate stored exam results: %w", err)
	}
	return response, nil
}

func recordReleaseAudit(ctx context.Context, transaction pgx.Tx, organizerID, examID string, metadata auth.RequestMeta) error {
	requestID := metadata.RequestID
	if len(requestID) < 8 {
		requestID = "result-release"
	}
	sourceIP := metadata.SourceIP
	if sourceIP == "" {
		sourceIP = "unknown"
	}
	if _, err := transaction.Exec(ctx, `
		INSERT INTO audit_events (actor_id, event_type, subject_type, subject_id, request_id, source_ip)
		VALUES ($1, 'results.released', 'exam', $2, $3, $4)
	`, organizerID, examID, requestID, sourceIP); err != nil {
		return fmt.Errorf("record result release audit: %w", err)
	}
	return nil
}

// Match the persisted numeric(8,4) percentage on preview and first release.
// Ranking continues to use the full rational score.
func percentageString(value *big.Rat) string {
	return normalizeDecimal(value.FloatString(4))
}

func decimalString(value *big.Rat) string {
	return value.FloatString(8)
}

func normalizeDecimal(value string) string {
	parsed, ok := new(big.Rat).SetString(value)
	if !ok {
		return value
	}
	return decimalString(parsed)
}
