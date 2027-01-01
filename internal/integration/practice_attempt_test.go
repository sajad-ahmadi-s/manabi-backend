//go:build integration

package integration

import (
	"errors"
	"testing"

	"github.com/google/uuid"
	"github.com/sajad-ahmadi-s/manabi-backend/internal/admin"
	"github.com/sajad-ahmadi-s/manabi-backend/internal/attempts"
	"github.com/sajad-ahmadi-s/manabi-backend/internal/auth"
	"github.com/sajad-ahmadi-s/manabi-backend/internal/exams"
)

func TestPracticeAttemptLifecycle(t *testing.T) {
	pool := openDatabase(t)
	defer pool.Close()
	applyMigrations(t, pool)
	ctx := t.Context()
	owner, student, other, _, _, _ := seedDescriptiveScenario(t, pool)
	admin.GrantTestSubscription(t, pool, owner)
	var exam string
	if err := pool.QueryRow(ctx, `INSERT INTO exams
 (organizer_id, public_slug, title, type, lifecycle, question_count, opens_at, closes_at, duration_seconds, practice_enabled, practice_attempt_limit)
 VALUES ($1,$2,'Practice','multiple_choice','draft',3,now()+interval '1 hour',now()+interval '2 hours',600,true,2) RETURNING id`, owner, uuid.NewString()).Scan(&exam); err != nil {
		t.Fatal(err)
	}

	key := "booklets/" + exam + "/practice.pdf"
	_, err := exams.NewPostgresRepository(pool).AttachBooklet(ctx, owner, exam, exams.BookletInput{ObjectKey: key, OriginalName: "practice.pdf", ByteSize: 10})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, "UPDATE exams SET lifecycle='active', opens_at=now()-interval '1 minute' WHERE id=$1", exam); err != nil {
		t.Fatal(err)
	}

	repo := attempts.NewPostgresRepository(pool)
	meta := auth.RequestMeta{RequestID: "practice-regression", SourceIP: "127.0.0.1"}
	practice, err := repo.StartOrRestore(ctx, student, exam, "practice", meta)
	if err != nil {
		t.Fatal(err)
	}
	id := practice.ID

	if _, err := repo.Get(ctx, other, id); !errors.Is(err, attempts.ErrNotFound) {
		t.Fatalf("foreign read: %v", err)
	}
	if _, err := repo.OpenBooklet(ctx, other, id, meta); !errors.Is(err, attempts.ErrNotFound) {
		t.Fatalf("foreign booklet: %v", err)
	}
	if _, err := repo.SaveAnswer(ctx, other, id, 1, 2, 0, meta); !errors.Is(err, attempts.ErrNotFound) {
		t.Fatalf("foreign save: %v", err)
	}
	if _, err := repo.Submit(ctx, other, id, meta); !errors.Is(err, attempts.ErrNotFound) {
		t.Fatalf("foreign submit: %v", err)
	}

	if _, err := repo.Get(ctx, student, id); err != nil {
		t.Fatalf("practice read: %v", err)
	}
	if file, err := repo.OpenBooklet(ctx, student, id, meta); err != nil || file.ObjectKey != key {
		t.Fatalf("practice booklet: %+v %v", file, err)
	}
	if _, err := repo.SaveAnswer(ctx, student, id, 1, 2, 0, meta); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.SaveAnswer(ctx, student, id, 1, 3, 0, meta); !errors.Is(err, attempts.ErrStaleRevision) {
		t.Fatalf("stale save: %v", err)
	}
	restored, err := repo.StartOrRestore(ctx, student, exam, "practice", meta)
	if err != nil || restored.ID != id || restored.AnswerRevision != 1 || restored.Answers[1] != 2 || !restored.DeadlineAt.Equal(practice.DeadlineAt) {
		t.Fatalf("restore: %+v %v", restored, err)
	}

	main, err := repo.StartOrRestore(ctx, student, exam, "main", meta)
	if err != nil {
		t.Fatal(err)
	}
	if submitted, err := repo.Submit(ctx, student, id, meta); err != nil || submitted.Status != attempts.StatusSubmitted {
		t.Fatalf("submit: %+v %v", submitted, err)
	}
	// Two retries racing for the last slot must converge on one fresh attempt.
	type outcome struct {
		attempt attempts.Attempt
		err     error
	}
	starts := make(chan outcome, 2)
	for range 2 {
		go func() {
			a, e := repo.StartOrRestore(ctx, student, exam, "practice", meta)
			starts <- outcome{a, e}
		}()
	}
	first, second := <-starts, <-starts
	next := first.attempt
	if first.err != nil || second.err != nil || next.ID == id || next.ID == main.ID || next.ID != second.attempt.ID || next.Status != attempts.StatusInProgress || next.AnswerRevision != 0 || len(next.Answers) != 0 || !next.DeadlineAt.Equal(second.attempt.DeadlineAt) {
		t.Fatalf("concurrent practice retries: %+v %+v", first, second)
	}
	if _, err := repo.SaveAnswer(ctx, student, next.ID, 1, 0, 0, meta); err != nil {
		t.Fatal(err)
	}
	if saved, err := repo.Get(ctx, student, id); err != nil || saved.Status != attempts.StatusSubmitted || saved.Answers[1] != 2 {
		t.Fatalf("first practice changed: %+v %v", saved, err)
	}
	if _, err := repo.Submit(ctx, student, next.ID, meta); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.StartOrRestore(ctx, student, exam, "practice", meta); !errors.Is(err, attempts.ErrQuotaExceeded) {
		t.Fatalf("third practice: %v", err)
	}

	// An expired attempt consumes a slot, even without an intervening read.
	var previous string
	for range 2 {
		a, err := repo.StartOrRestore(ctx, other, exam, "practice", meta)
		if err != nil || a.ID == previous || a.Status != attempts.StatusInProgress {
			t.Fatalf("retry after timeout: %+v %v", a, err)
		}
		if _, err := pool.Exec(ctx, "UPDATE exam_attempts SET started_at=now()-interval '30 seconds', deadline_at=now()-interval '1 second' WHERE id=$1", a.ID); err != nil {
			t.Fatal(err)
		}
		previous = a.ID
	}
	if _, err := repo.StartOrRestore(ctx, other, exam, "practice", meta); !errors.Is(err, attempts.ErrQuotaExceeded) {
		t.Fatalf("timeout quota: %v", err)
	}
	var expired int
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM exam_attempts WHERE exam_id=$1 AND student_id=$2 AND mode='practice' AND status='timed_out'", exam, other).Scan(&expired); err != nil || expired != 2 {
		t.Fatalf("persisted timeouts: %d %v", expired, err)
	}
	current, err := repo.Get(ctx, student, main.ID)
	if err != nil || current.ID == id || current.Status != attempts.StatusInProgress || current.AnswerRevision != 0 || len(current.Answers) != 0 {
		t.Fatalf("main: %+v %v", current, err)
	}

	history, err := repo.ListForStudent(ctx, student)
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range history {
		if item.ID == id || item.ID == next.ID {
			t.Fatal("practice appeared in main history")
		}
	}
	var count int
	if err := pool.QueryRow(ctx, "SELECT COALESCE(sum(quantity),0) FROM quota_reservations WHERE exam_id=$1 AND kind='main_participant'", exam).Scan(&count); err != nil || count != 1 {
		t.Fatalf("main participants: %d %v", count, err)
	}
}
