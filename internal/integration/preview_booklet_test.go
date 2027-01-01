//go:build integration

package integration

import (
	"crypto/sha256"
	"errors"
	"testing"

	"github.com/google/uuid"
	"github.com/sajad-ahmadi-s/manabi-backend/internal/admin"
	"github.com/sajad-ahmadi-s/manabi-backend/internal/attempts"
	"github.com/sajad-ahmadi-s/manabi-backend/internal/auth"
	"github.com/sajad-ahmadi-s/manabi-backend/internal/exams"
)

func TestPreviewBookletIdentificationAndReplacement(t *testing.T) {
	pool := openDatabase(t)
	defer pool.Close()
	applyMigrations(t, pool)
	ctx := t.Context()
	owner, student, otherStudent, otherOwner, _, _ := seedDescriptiveScenario(t, pool)
	admin.GrantTestSubscription(t, pool, owner)
	var exam string
	if err := pool.QueryRow(ctx, `INSERT INTO exams (organizer_id, public_slug, title, type, lifecycle, question_count, opens_at, closes_at, duration_seconds)
 VALUES ($1,$2,'Booklet preview','multiple_choice','draft',5,now()+interval '1 hour',now()+interval '2 hours',600) RETURNING id`, owner, uuid.NewString()).Scan(&exam); err != nil {
		t.Fatal(err)
	}
	repo := exams.NewPostgresRepository(pool)
	if _, err := repo.OpenBooklet(ctx, owner, exam); !errors.Is(err, exams.ErrNotFound) {
		t.Fatalf("missing: %v", err)
	}
	attach := func(name string) string {
		t.Helper()
		content := []byte("%PDF-" + name)
		id, err := repo.AttachBooklet(ctx, owner, exam, exams.BookletInput{ObjectKey: "booklets/" + exam + "/" + name, OriginalName: name, ByteSize: int64(len(content)), Checksum: sha256.Sum256(content)})
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	first := attach("first.pdf")
	if _, err := pool.Exec(ctx, "UPDATE exams SET lifecycle='scheduled' WHERE id=$1", exam); err != nil {
		t.Fatal(err)
	}
	current := attach("current.pdf")
	for _, id := range []string{exam, current} {
		file, err := repo.OpenBooklet(ctx, owner, id)
		if err != nil || file.OriginalName != "current.pdf" {
			t.Fatalf("owner read %s: %+v %v", id, file, err)
		}
		if _, err = repo.OpenBooklet(ctx, otherOwner, id); !errors.Is(err, exams.ErrNotFound) {
			t.Fatalf("unrelated owner: %v", err)
		}
	}
	if _, err := repo.OpenBooklet(ctx, owner, first); !errors.Is(err, exams.ErrNotFound) {
		t.Fatalf("retired attachment: %v", err)
	}
	var count int
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM exam_attempts WHERE exam_id=$1", exam).Scan(&count); err != nil || count != 0 {
		t.Fatalf("preview attempts: %d %v", count, err)
	}
	var attempt string
	if _, err := pool.Exec(ctx, "UPDATE exams SET lifecycle='active', opens_at=now()-interval '5 minutes' WHERE id=$1", exam); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO exam_attempts (student_id,exam_id,mode,status,deadline_at) VALUES ($1,$2,'main','in_progress',now()+interval '10 minutes') RETURNING id`, student, exam).Scan(&attempt); err != nil {
		t.Fatal(err)
	}
	if exam == attempt || exam == current || attempt == current {
		t.Fatal("fixture requires distinct IDs")
	}
	students := attempts.NewPostgresRepository(pool)
	meta := auth.RequestMeta{RequestID: "booklet-test", SourceIP: "127.0.0.1"}
	file, err := students.OpenBooklet(ctx, student, attempt, meta)
	if err != nil || file.OriginalName != "current.pdf" {
		t.Fatalf("student read: %+v %v", file, err)
	}
	for _, id := range []string{exam, current} {
		if _, err = students.OpenBooklet(ctx, student, id, meta); !errors.Is(err, attempts.ErrNotFound) {
			t.Fatalf("student used wrong identifier: %v", err)
		}
	}
	if _, err = students.OpenBooklet(ctx, otherStudent, attempt, meta); !errors.Is(err, attempts.ErrNotFound) {
		t.Fatalf("unrelated student: %v", err)
	}
}
