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
	"github.com/sajad-ahmadi-s/manabi-backend/internal/subscriptions"
)

func TestOrganizerQuotas(t *testing.T) {
	pool := openDatabase(t)
	defer pool.Close()
	applyMigrations(t, pool)
	ctx := t.Context()
	owner, student, other, _, _, _ := seedDescriptiveScenario(t, pool)
	repo := exams.NewPostgresRepository(pool)
	quotas := subscriptions.NewPostgresRepository(pool)
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, query, args...); err != nil {
			t.Fatal(err)
		}
	}
	draft := func() string {
		t.Helper()
		var id string
		if err := pool.QueryRow(ctx, `INSERT INTO exams (organizer_id, public_slug,title,type,lifecycle,question_count,opens_at,closes_at,duration_seconds)
 VALUES ($1,$2,'Quota test','descriptive','draft',1,now()+interval '1 hour',now()+interval '2 hours',600) RETURNING id`, owner, uuid.NewString()).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	attach := func(id string, size int64, want error) string {
		t.Helper()
		file, err := repo.AttachBooklet(ctx, owner, id, exams.BookletInput{ObjectKey: uuid.NewString(), OriginalName: "test.pdf", ByteSize: size})
		if !errors.Is(err, want) {
			t.Errorf("attach %d bytes: got %v, want %v", size, err, want)
		}
		return file
	}
	check := func(active, published, participants int, storage int64) {
		t.Helper()
		q, err := quotas.Read(ctx, owner)
		if err != nil || q.ActiveExams != active || q.Publications != published || q.MainParticipants != participants || q.StorageBytes != storage {
			t.Errorf("unexpected summary %+v, %v", q, err)
		}
	}
	first, second := draft(), draft()
	if _, err := quotas.Read(ctx, owner); !errors.Is(err, subscriptions.ErrNotFound) {
		t.Fatal(err)
	}
	attach(first, 8, exams.ErrQuotaExceeded)
	admin.GrantTestSubscription(t, pool, owner)
	exec(`UPDATE subscriptions SET storage_limit_bytes=16,publication_limit=1,active_exam_limit=2,main_participant_limit=1 WHERE organizer_id=$1`, owner)
	exec(`INSERT INTO quota_reservations (organizer_id,kind,quantity,status,created_at) VALUES ($1,'publication',1,'active',now()-interval '1 day'),($1,'main_participant',1,'active',now()-interval '1 day')`, owner)
	attach(first, 10, nil)
	current := attach(first, 8, nil)
	attach(second, 8, nil)
	attach(first, 9, exams.ErrQuotaExceeded)
	if _, err := repo.OpenBooklet(ctx, owner, current); err != nil {
		t.Errorf("previous file lost: %v", err)
	}
	check(0, 0, 0, 16)
	if _, err := repo.Publish(ctx, owner, first); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.Publish(ctx, owner, second); !errors.Is(err, exams.ErrQuotaExceeded) {
		t.Fatalf("publication limit: %v", err)
	}
	exec(`UPDATE subscriptions SET publication_limit=2,active_exam_limit=1 WHERE organizer_id=$1`, owner)
	if _, err := repo.Publish(ctx, owner, second); !errors.Is(err, exams.ErrQuotaExceeded) {
		t.Fatalf("active limit: %v", err)
	}
	exec(`UPDATE exams SET lifecycle='active',opens_at=now()-interval '1 minute' WHERE id=$1`, first)
	students := attempts.NewPostgresRepository(pool)
	meta := auth.RequestMeta{RequestID: "quota-test", SourceIP: "127.0.0.1"}
	for range 2 {
		if _, err := students.StartOrRestore(ctx, student, first, "main", meta); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := students.StartOrRestore(ctx, other, first, "main", meta); !errors.Is(err, attempts.ErrQuotaExceeded) {
		t.Fatalf("participant limit: %v", err)
	}
	check(1, 1, 1, 16)
	admin.GrantTestSubscription(t, pool, owner)
	check(1, 0, 0, 16)
	exec(`UPDATE subscriptions SET period_starts_at=now()-interval '1 day', period_ends_at=now() WHERE organizer_id=$1`, owner)
	attach(second, 7, exams.ErrQuotaExceeded)
	if _, err := repo.Publish(ctx, owner, second); !errors.Is(err, exams.ErrQuotaExceeded) {
		t.Fatalf("expired: %v", err)
	}
	if _, err := students.StartOrRestore(ctx, other, first, "main", meta); !errors.Is(err, attempts.ErrQuotaExceeded) {
		t.Fatalf("expired participant: %v", err)
	}

	// Two independent drafts compete for the last eight bytes.
	admin.GrantTestSubscription(t, pool, owner)
	exec(`UPDATE subscriptions SET storage_limit_bytes=24 WHERE organizer_id=$1`, owner)
	results := make(chan error, 2)
	for _, id := range []string{draft(), draft()} {
		go func() {
			_, err := repo.AttachBooklet(ctx, owner, id, exams.BookletInput{ObjectKey: uuid.NewString(), OriginalName: "race.pdf", ByteSize: 8})
			results <- err
		}()
	}
	var accepted, denied int
	for range 2 {
		err := <-results
		switch {
		case err == nil:
			accepted++
		case errors.Is(err, exams.ErrQuotaExceeded):
			denied++
		default:
			t.Errorf("concurrent attachment: %v", err)
		}
	}
	if accepted != 1 || denied != 1 {
		t.Errorf("accepted %d, denied %d", accepted, denied)
	}
	check(1, 0, 0, 24)
}
