//go:build integration

package integration

import (
	"errors"
	"github.com/sajad-ahmadi-s/manabi-backend/internal/admin"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/sajad-ahmadi-s/manabi-backend/internal/attempts"
	"github.com/sajad-ahmadi-s/manabi-backend/internal/auth"
)

func TestLateStartConcurrentAnswersAndRepeatedSubmission(t *testing.T) {
	pool := openDatabase(t)
	defer pool.Close()
	applyMigrations(t, pool)
	ctx := t.Context()
	owner, student, _, _, _, _ := seedDescriptiveScenario(t, pool)
	admin.GrantTestSubscription(t, pool, owner)
	var exam string
	var closes time.Time
	if err := pool.QueryRow(ctx, `
 INSERT INTO exams(organizer_id,public_slug,title,type,lifecycle,question_count,opens_at,closes_at,duration_seconds)
 VALUES($1,$2,'Late start','multiple_choice','active',5,now()-interval '1 hour',now()+interval '2 minutes',600)
 RETURNING id,closes_at`, owner, uuid.NewString()).Scan(&exam, &closes); err != nil {
		t.Fatal(err)
	}
	repo := attempts.NewPostgresRepository(pool)
	meta := auth.RequestMeta{RequestID: "concurrent", SourceIP: "127.0.0.1"}
	original, err := repo.StartOrRestore(ctx, student, exam, "main", meta)
	if err != nil || !original.DeadlineAt.Equal(closes) {
		t.Fatalf("late start: %+v %v", original, err)
	}
	id := original.ID
	if restored, err := repo.StartOrRestore(ctx, student, exam, "main", meta); err != nil || restored.ID != id {
		t.Fatalf("restore: %+v %v", restored, err)
	}
	if _, err := repo.StartOrRestore(ctx, student, exam, "practice", meta); !errors.Is(err, attempts.ErrQuotaExceeded) {
		t.Fatalf("practice disabled: %v", err)
	}
	// Both clients edit the same revision. Exactly one may commit.
	type outcome struct {
		option int
		err    error
	}
	start := make(chan struct{})
	done := make(chan outcome, 2)
	for _, option := range []int{2, 3} {
		go func() {
			<-start
			_, err := repo.SaveAnswer(ctx, student, id, 5, option, 0, meta)
			done <- outcome{option, err}
		}()
	}
	close(start)
	winner, loser := <-done, <-done
	if winner.err != nil {
		winner, loser = loser, winner
	}
	if winner.err != nil || !errors.Is(loser.err, attempts.ErrStaleRevision) {
		t.Fatalf("concurrent writes: %v, %v", winner.err, loser.err)
	}
	restored, err := repo.Get(ctx, student, id)
	if err != nil || restored.AnswerRevision != 1 || len(restored.Answers) != 1 || restored.Answers[5] != winner.option {
		t.Fatalf("reload: %+v %v", restored, err)
	}
	if _, err := repo.Submit(ctx, student, id, meta, 0); !errors.Is(err, attempts.ErrStaleRevision) {
		t.Fatalf("stale submission: %v", err)
	}
	submitted, err := repo.Submit(ctx, student, id, meta, restored.AnswerRevision)
	if err != nil {
		t.Fatal(err)
	}
	again, err := repo.Submit(ctx, student, id, meta)
	if err != nil || again.SubmittedAt == nil || submitted.SubmittedAt == nil || !again.SubmittedAt.Equal(*submitted.SubmittedAt) {
		t.Fatalf("repeated submit: %+v %v", again, err)
	}
	var usage int
	if err := pool.QueryRow(ctx, "SELECT sum(quantity) FROM quota_reservations WHERE exam_id=$1 AND kind='main_participant'", exam).Scan(&usage); err != nil || usage != 1 {
		t.Fatalf("usage: %d %v", usage, err)
	}
}
