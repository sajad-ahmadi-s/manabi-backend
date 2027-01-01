// Package subscriptions owns organizer entitlement and usage reads.
package subscriptions

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

var ErrNotFound = errors.New("subscription not found")

type Summary struct {
	OrganizerID          string    `json:"organizer_id"`
	Status               string    `json:"status"`
	PeriodStartsAt       time.Time `json:"period_starts_at"`
	PeriodEndsAt         time.Time `json:"period_ends_at"`
	ActiveExamLimit      int       `json:"active_exam_limit"`
	MainParticipantLimit int       `json:"main_participant_limit"`
	PublicationLimit     int       `json:"publication_limit"`
	StorageLimitBytes    int64     `json:"storage_limit_bytes"`
	ActiveExams          int       `json:"active_exams"`
	MainParticipants     int       `json:"main_participants"`
	Publications         int       `json:"publications"`
	StorageBytes         int64     `json:"storage_bytes"`
}

type Repository interface {
	Read(context.Context, string) (Summary, error)
}

type PostgresRepository struct{ pool *pgxpool.Pool }

func NewPostgresRepository(pool *pgxpool.Pool) *PostgresRepository {
	return &PostgresRepository{pool: pool}
}

func (repository *PostgresRepository) Read(ctx context.Context, organizerID string) (Summary, error) {
	var summary Summary
	err := repository.pool.QueryRow(ctx, `
		SELECT organizer_id, status, period_starts_at, period_ends_at,
		       active_exam_limit, main_participant_limit, publication_limit,
		       storage_limit_bytes,
		       COALESCE((SELECT COUNT(*) FROM exams WHERE organizer_id=$1 AND lifecycle IN ('scheduled','active')), 0),
		       COALESCE((SELECT SUM(quantity) FROM quota_reservations WHERE organizer_id=$1 AND kind='main_participant' AND status='active'
		                 AND created_at>=subscriptions.period_starts_at AND created_at<subscriptions.period_ends_at), 0),
		       COALESCE((SELECT SUM(quantity) FROM quota_reservations WHERE organizer_id=$1 AND kind='publication' AND status='active'
		                 AND created_at>=subscriptions.period_starts_at AND created_at<subscriptions.period_ends_at), 0),
		       COALESCE((SELECT SUM(byte_size) FROM files WHERE owner_id=$1 AND state IN ('attached','verified')), 0)
		FROM subscriptions
		WHERE organizer_id=$1
	`, organizerID).Scan(
		&summary.OrganizerID, &summary.Status, &summary.PeriodStartsAt,
		&summary.PeriodEndsAt, &summary.ActiveExamLimit,
		&summary.MainParticipantLimit, &summary.PublicationLimit,
		&summary.StorageLimitBytes, &summary.ActiveExams,
		&summary.MainParticipants, &summary.Publications, &summary.StorageBytes,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return Summary{}, ErrNotFound
	}
	if err != nil {
		return Summary{}, fmt.Errorf("read subscription summary: %w", err)
	}
	return summary, nil
}
