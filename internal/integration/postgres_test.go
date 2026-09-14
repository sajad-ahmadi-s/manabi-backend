//go:build integration

package integration

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/sajad-ahmadi-s/azmoon-saz-backend/internal/auth"
)

func TestPostgresConcurrentRegistrationAndRefresh(t *testing.T) {
	pool := openDatabase(t)
	defer pool.Close()
	applyMigrations(t, pool)
	authenticator := auth.NewAuthenticator(auth.NewPostgresRepository(pool), auth.NewTokens("integration", []byte("integration-signing-key-that-is-long-enough"), time.Minute, time.Hour))
	metadata := auth.RequestMeta{RequestID: "integration-request", SourceIP: "127.0.0.1"}
	var group sync.WaitGroup
	results := make(chan error, 8)
	for range 8 {
		group.Add(1)
		go func() {
			defer group.Done()
			_, err := authenticator.Register(context.Background(), auth.RegisterInput{Email: "concurrent@example.com", Password: "IntegrationPassword2026", DisplayName: "Concurrent", Role: auth.RoleStudent}, metadata)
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
	session, err := authenticator.Login(context.Background(), auth.LoginInput{Email: "concurrent@example.com", Password: "IntegrationPassword2026"}, metadata)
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
	root, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	files, err := filepath.Glob(filepath.Join(root, "..", "..", "migrations", "*.up.sql"))
	if err != nil {
		t.Fatal(err)
	}
	sort.Strings(files)
	for _, file := range files {
		contents, err := os.ReadFile(file)
		if err != nil {
			t.Fatalf("read migration %s: %v", file, err)
		}
		if _, err := pool.Exec(context.Background(), string(contents)); err != nil {
			t.Fatalf("apply migration %s: %v", file, err)
		}
	}
}
