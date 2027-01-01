//go:build integration

package integration

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"math/big"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/sajad-ahmadi-s/manabi-backend/internal/auth"
	"github.com/sajad-ahmadi-s/manabi-backend/internal/descriptive"
	"github.com/sajad-ahmadi-s/manabi-backend/internal/exams"
	"github.com/sajad-ahmadi-s/manabi-backend/internal/files"
	"github.com/sajad-ahmadi-s/manabi-backend/internal/results"
)

var integrationMigrations struct {
	sync.Once
	err error
}

func TestPostgresConcurrentRegistrationAndRefresh(t *testing.T) {
	pool := openDatabase(t)
	defer pool.Close()
	applyMigrations(t, pool)
	authenticator := auth.NewAuthenticator(auth.NewPostgresRepository(pool), auth.NewTokens("integration", []byte("integration-signing-key-that-is-long-enough"), time.Minute, time.Hour))
	metadata := auth.RequestMeta{RequestID: "integration-request", SourceIP: "127.0.0.1"}
	email := fmt.Sprintf("concurrent-%s@example.com", uuid.NewString())
	var group sync.WaitGroup
	results := make(chan error, 8)
	for range 8 {
		group.Add(1)
		go func() {
			defer group.Done()
			_, err := authenticator.Register(context.Background(), auth.RegisterInput{Email: email, Password: "IntegrationPassword2026", DisplayName: "Concurrent", Role: auth.RoleStudent}, metadata)
			results <- err
		}()
	}
	group.Wait()
	close(results)
	successes, duplicates := 0, 0
	for err := range results {
		switch {
		case err == nil:
			successes++
		case errors.Is(err, auth.ErrEmailAlreadyUsed):
			duplicates++
		default:
			t.Fatalf("concurrent registration error = %v", err)
		}
	}
	if successes != 1 || duplicates != 7 {
		t.Fatalf("registration outcomes = successes %d, duplicates %d", successes, duplicates)
	}
	session, err := authenticator.Login(context.Background(), auth.LoginInput{Email: email, Password: "IntegrationPassword2026"}, metadata)
	if err != nil {
		t.Fatalf("Login() error = %v", err)
	}
	refreshResults := make(chan error, 2)
	for range 2 {
		group.Add(1)
		go func() {
			defer group.Done()
			_, err := authenticator.Refresh(context.Background(), session.RefreshToken, metadata)
			refreshResults <- err
		}()
	}
	group.Wait()
	close(refreshResults)
	refreshSuccesses := 0
	for err := range refreshResults {
		if err == nil {
			refreshSuccesses++
		} else if !errors.Is(err, auth.ErrInvalidSession) && !errors.Is(err, auth.ErrRefreshTokenReuse) {
			t.Fatalf("concurrent refresh error = %v", err)
		}
	}
	if refreshSuccesses != 1 {
		t.Fatalf("concurrent refresh successes = %d, want 1", refreshSuccesses)
	}
}

func TestPostgresDescriptiveStorageAndRelease(t *testing.T) {
	pool := openDatabase(t)
	defer pool.Close()
	applyMigrations(t, pool)

	ctx := context.Background()
	organizerID, studentID, otherStudentID, otherOrganizerID, examID, attemptID := seedDescriptiveScenario(t, pool)
	store, err := files.NewLocalStore(t.TempDir())
	if err != nil {
		t.Fatalf("NewLocalStore() error = %v", err)
	}
	descriptiveRepository := descriptive.NewPostgresRepository(pool)
	metadata := auth.RequestMeta{RequestID: "descriptive-integration", SourceIP: "127.0.0.1"}

	firstContent := []byte("first-answer-image")
	firstKey := "descriptive/" + attemptID + "/first.png"
	firstChecksum, firstSize, err := store.Put(ctx, firstKey, bytes.NewReader(firstContent), descriptive.MaximumImageBytes)
	if err != nil {
		t.Fatalf("store first image: %v", err)
	}
	firstImage, err := descriptiveRepository.AddImage(ctx, studentID, attemptID, descriptive.ImageInput{
		ObjectKey: firstKey, OriginalName: "first.png", MediaType: "image/png", ByteSize: firstSize, Checksum: firstChecksum,
	}, metadata)
	if err != nil {
		t.Fatalf("AddImage(first): %v", err)
	}
	removed, err := descriptiveRepository.RemoveImage(ctx, studentID, attemptID, firstImage.ID, metadata)
	if err != nil {
		t.Fatalf("RemoveImage(first): %v", err)
	}
	if removed.ObjectKey != firstKey {
		t.Fatalf("removed object key = %q, want %q", removed.ObjectKey, firstKey)
	}
	if err := store.Delete(ctx, removed.ObjectKey); err != nil {
		t.Fatalf("delete removed image: %v", err)
	}
	if _, err := store.Open(ctx, firstKey); err == nil {
		t.Fatal("Open(removed image) error = nil, want missing object")
	}
	var removedState string
	if err := pool.QueryRow(ctx, `SELECT state FROM files WHERE object_key = $1`, firstKey).Scan(&removedState); err != nil {
		t.Fatalf("read removed file state: %v", err)
	}
	if removedState != "deleted" {
		t.Fatalf("removed file state = %q, want deleted", removedState)
	}

	secondContent := []byte("final-answer-image")
	secondKey := "descriptive/" + attemptID + "/final.png"
	secondChecksum, secondSize, err := store.Put(ctx, secondKey, bytes.NewReader(secondContent), descriptive.MaximumImageBytes)
	if err != nil {
		t.Fatalf("store final image: %v", err)
	}
	secondImage, err := descriptiveRepository.AddImage(ctx, studentID, attemptID, descriptive.ImageInput{
		ObjectKey: secondKey, OriginalName: "final.png", MediaType: "image/png", ByteSize: secondSize, Checksum: secondChecksum,
	}, metadata)
	if err != nil {
		t.Fatalf("AddImage(final): %v", err)
	}

	studentImages, err := descriptiveRepository.ListForStudent(ctx, studentID, attemptID)
	if err != nil {
		t.Fatalf("ListForStudent(): %v", err)
	}
	if len(studentImages) != 1 || studentImages[0].ID != secondImage.ID {
		t.Fatalf("student images = %#v, final image = %#v", studentImages, secondImage)
	}
	if _, err := descriptiveRepository.OpenImage(ctx, otherStudentID, auth.RoleStudent, attemptID, secondImage.ID); !errors.Is(err, descriptive.ErrNotFound) {
		t.Fatalf("OpenImage(other student) error = %v, want ErrNotFound", err)
	}
	if _, err := descriptiveRepository.OpenImage(ctx, otherOrganizerID, auth.RoleOrganizer, attemptID, secondImage.ID); !errors.Is(err, descriptive.ErrNotFound) {
		t.Fatalf("OpenImage(other organizer) error = %v, want ErrNotFound", err)
	}
	opened, err := descriptiveRepository.OpenImage(ctx, organizerID, auth.RoleOrganizer, attemptID, secondImage.ID)
	if err != nil {
		t.Fatalf("OpenImage(organizer): %v", err)
	}
	reader, err := store.Open(ctx, opened.ObjectKey)
	if err != nil {
		t.Fatalf("open stored final image: %v", err)
	}
	openedContent, readErr := io.ReadAll(reader)
	_ = reader.Close()
	if readErr != nil || !bytes.Equal(openedContent, secondContent) {
		t.Fatalf("stored final image = %q, read error = %v", openedContent, readErr)
	}

	finalized, err := descriptiveRepository.Finalize(ctx, studentID, attemptID, metadata)
	if err != nil {
		t.Fatalf("Finalize(): %v", err)
	}
	if finalized.Status != "submitted" || len(finalized.Images) != 1 || finalized.Images[0].FrozenAt == nil {
		t.Fatalf("finalized attempt = %#v, want submitted attempt with frozen image", finalized)
	}
	if _, err := descriptiveRepository.RemoveImage(ctx, studentID, attemptID, secondImage.ID, metadata); !errors.Is(err, descriptive.ErrNotWritable) {
		t.Fatalf("RemoveImage(after finalize) error = %v, want ErrNotWritable", err)
	}

	organizerAttempts, err := descriptiveRepository.ListForOrganizer(ctx, organizerID, examID)
	if err != nil {
		t.Fatalf("ListForOrganizer(): %v", err)
	}
	if len(organizerAttempts) != 1 || organizerAttempts[0].ID != attemptID || organizerAttempts[0].Images[0].FrozenAt == nil {
		t.Fatalf("organizer attempts = %#v, want submitted frozen attempt", organizerAttempts)
	}

	resultRepository := results.NewPostgresRepository(pool)
	if _, err := resultRepository.GetForStudent(ctx, studentID, attemptID); !errors.Is(err, results.ErrPending) {
		t.Fatalf("GetForStudent(before release) error = %v, want ErrPending", err)
	}
	if _, err := resultRepository.Release(ctx, organizerID, examID, metadata); !errors.Is(err, results.ErrNotReady) {
		t.Fatalf("Release(before mark) error = %v, want ErrNotReady", err)
	}
	marked, err := descriptiveRepository.Mark(ctx, organizerID, attemptID, descriptive.MarkInput{Score: big.NewRat(17, 1), Feedback: "Good work"}, metadata)
	if err != nil {
		t.Fatalf("Mark(): %v", err)
	}
	if marked.Score == nil || *marked.Score != "17.00" {
		t.Fatalf("marked score = %v, want 17.00", marked.Score)
	}

	retry, err := descriptiveRepository.Finalize(ctx, studentID, attemptID, metadata)
	if err != nil || retry.Score != nil || retry.Feedback != nil {
		t.Fatalf("student retry leaked unreleased grade: %+v %v", retry, err)
	}
	released, err := resultRepository.Release(ctx, organizerID, examID, metadata)
	if err != nil {
		t.Fatalf("Release(): %v", err)
	}
	if !released.Released || len(released.Attempts) != 1 || released.Attempts[0].Score != "17.00000000" || released.Attempts[0].Percentage != "85.00000000" {
		t.Fatalf("released results = %#v, want one 17/20 result at 85%%", released)
	}
	if _, err := descriptiveRepository.Mark(ctx, organizerID, attemptID, descriptive.MarkInput{Score: big.NewRat(0, 1)}, metadata); !errors.Is(err, descriptive.ErrNotWritable) {
		t.Fatalf("released mark changed: %v", err)
	}
	repeated, err := resultRepository.Release(ctx, organizerID, examID, metadata)
	if err != nil {
		t.Fatalf("Release(repeated): %v", err)
	}
	if repeated.FinalizedAt == nil || released.FinalizedAt == nil || !repeated.FinalizedAt.Equal(*released.FinalizedAt) || len(repeated.Attempts) != 1 {
		t.Fatalf("repeated release = %#v, want immutable original release", repeated)
	}
	studentResult, err := resultRepository.GetForStudent(ctx, studentID, attemptID)
	if err != nil {
		t.Fatalf("GetForStudent(after release): %v", err)
	}
	if studentResult.Score != "17.00000000" || studentResult.MaxScore != "20.00000000" || studentResult.Percentage != "85.00000000" {
		t.Fatalf("student result = %#v, want persisted descriptive result", studentResult)
	}
}

func seedDescriptiveScenario(t *testing.T, pool *pgxpool.Pool) (organizerID, studentID, otherStudentID, otherOrganizerID, examID, attemptID string) {
	t.Helper()
	ctx := context.Background()
	seed := uuid.NewString()
	accounts := []struct {
		role  string
		name  string
		email string
	}{
		{role: "organizer", name: "Integration Organizer", email: "organizer-" + seed + "@example.com"},
		{role: "student", name: "Integration Student", email: "student-" + seed + "@example.com"},
		{role: "student", name: "Other Student", email: "other-student-" + seed + "@example.com"},
		{role: "organizer", name: "Other Organizer", email: "other-organizer-" + seed + "@example.com"},
	}
	ids := make([]string, 0, len(accounts))
	for _, account := range accounts {
		var id string
		if err := pool.QueryRow(ctx, `
			INSERT INTO accounts (email, password_hash, role, display_name)
			VALUES ($1, 'integration-only', $2, $3)
			RETURNING id
		`, account.email, account.role, account.name).Scan(&id); err != nil {
			t.Fatalf("seed %s account: %v", account.role, err)
		}
		ids = append(ids, id)
	}
	organizerID, studentID, otherStudentID, otherOrganizerID = ids[0], ids[1], ids[2], ids[3]
	now := time.Now().UTC()
	if err := pool.QueryRow(ctx, `
		INSERT INTO exams (
			organizer_id, public_slug, title, type, lifecycle, question_count,
			opens_at, closes_at, duration_seconds
		) VALUES ($1, $2, 'Descriptive integration exam', $3, 'closed', 1, $4, $5, 3600)
		RETURNING id
	`, organizerID, "integration-"+seed, exams.TypeDescriptive, now.Add(-2*time.Hour), now.Add(-time.Hour)).Scan(&examID); err != nil {
		t.Fatalf("seed descriptive exam: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO exam_attempts (exam_id, student_id, mode, status, started_at, deadline_at)
		VALUES ($1, $2, 'main', 'in_progress', $3, $4)
		RETURNING id
	`, examID, studentID, now.Add(-30*time.Minute), now.Add(30*time.Minute)).Scan(&attemptID); err != nil {
		t.Fatalf("seed descriptive attempt: %v", err)
	}
	return organizerID, studentID, otherStudentID, otherOrganizerID, examID, attemptID
}

func openDatabase(t *testing.T) *pgxpool.Pool {
	t.Helper()
	url := os.Getenv("INTEGRATION_DATABASE_URL")
	if url == "" {
		t.Skip("INTEGRATION_DATABASE_URL is not set")
	}
	pool, err := pgxpool.New(context.Background(), url)
	if err != nil {
		t.Fatalf("open integration database: %v", err)
	}
	if err := pool.Ping(context.Background()); err != nil {
		pool.Close()
		t.Fatalf("ping integration database: %v", err)
	}
	return pool
}

func applyMigrations(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	integrationMigrations.Do(func() {
		root, err := os.Getwd()
		if err != nil {
			integrationMigrations.err = err
			return
		}
		migrationFiles, err := filepath.Glob(filepath.Join(root, "..", "..", "migrations", "*.up.sql"))
		if err != nil {
			integrationMigrations.err = err
			return
		}
		sort.Strings(migrationFiles)
		for _, file := range migrationFiles {
			contents, err := os.ReadFile(file)
			if err != nil {
				integrationMigrations.err = fmt.Errorf("read migration %s: %w", file, err)
				return
			}
			if _, err := pool.Exec(context.Background(), string(contents)); err != nil {
				integrationMigrations.err = fmt.Errorf("apply migration %s: %w", file, err)
				return
			}
		}
	})
	if integrationMigrations.err != nil {
		t.Fatalf("apply integration migrations: %v", integrationMigrations.err)
	}
}
