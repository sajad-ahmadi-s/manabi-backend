//go:build integration

package integration

import (
	"errors"
	"testing"

	"github.com/google/uuid"
	"github.com/sajad-ahmadi-s/manabi-backend/internal/attempts"
	"github.com/sajad-ahmadi-s/manabi-backend/internal/auth"
)

func TestObjectiveAttemptRecovery(t *testing.T) {
	pool := openDatabase(t)
	defer pool.Close()
	applyMigrations(t, pool)
	ctx := t.Context()
	var student, exam, id string
	err := pool.QueryRow(ctx, `
 WITH organizer AS (
   INSERT INTO accounts (email,password_hash,role,display_name)
   VALUES ('organizer-'||$1||'@example.test','fixture','organizer','Organizer') RETURNING id
 ), student AS (
   INSERT INTO accounts (email,password_hash,role,display_name)
   VALUES ('student-'||$1||'@example.test','fixture','student','Student') RETURNING id
 ), exam AS (
   INSERT INTO exams (organizer_id,public_slug,title,type,lifecycle,question_count,opens_at,closes_at,duration_seconds)
   SELECT id,$1,'Recovery','multiple_choice','active',5,now()-interval '1 hour',now()+interval '1 hour',600 FROM organizer RETURNING id
 )
 INSERT INTO exam_attempts (student_id,exam_id,mode,status,deadline_at)
 SELECT student.id,exam.id,'main','in_progress',now()+interval '10 minutes' FROM student,exam
 RETURNING student_id,exam_id,id`, uuid.NewString()).Scan(&student, &exam, &id)
	if err != nil {
		t.Fatal(err)
	}
	repo := attempts.NewPostgresRepository(pool)
	meta := auth.RequestMeta{RequestID: "recovery", SourceIP: "127.0.0.1"}
	original, err := repo.StartOrRestore(ctx, student, exam, "main", meta)
	if err != nil || original.ID != id || original.ServerTime.IsZero() || !original.DeadlineAt.After(original.ServerTime) {
		t.Fatalf("restore existing attempt: %v", err)
	}
	if _, err = repo.SaveAnswer(ctx, student, id, 5, 3, 0, meta); err != nil {
		t.Fatal(err)
	}
	// Drop the success response. The client must recover the committed answer by ID.
	if _, err = repo.SaveAnswer(ctx, student, id, 4, 0, 1, meta); err != nil {
		t.Fatal(err)
	}
	if _, err = repo.SaveAnswer(ctx, student, id, 4, 2, 1, meta); !errors.Is(err, attempts.ErrStaleRevision) {
		t.Fatalf("stale save: %v", err)
	}
	restored, err := repo.Get(ctx, student, id)
	if err != nil || restored.ID != id || restored.AnswerRevision != 2 || len(restored.Answers) != 2 || restored.Answers[5] != 3 || restored.Answers[4] != 0 || !restored.DeadlineAt.Equal(original.DeadlineAt) || restored.ServerTime.Before(original.ServerTime) {
		t.Fatalf("unexpected recovered attempt: %+v, %v", restored, err)
	}
	submitted, err := repo.Submit(ctx, student, id, meta)
	if err != nil || submitted.Status != attempts.StatusSubmitted || submitted.ServerTime.IsZero() {
		t.Fatalf("submit: %v", err)
	}
	closed, err := repo.Get(ctx, student, id)
	if err != nil || closed.Status != attempts.StatusSubmitted || closed.AnswerRevision != 2 {
		t.Fatalf("read submitted attempt: %v", err)
	}
}
