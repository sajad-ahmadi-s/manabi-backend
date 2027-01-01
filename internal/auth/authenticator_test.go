package auth

import (
	"context"
	"testing"
	"time"
)

func TestRegisterCreatesSessionWithImmutableRole(t *testing.T) {
	repository := &memoryRepository{}
	issuer := NewTokens("test-issuer", []byte("this-is-a-long-enough-signing-key-for-tests"), time.Minute, time.Hour)
	authenticator := NewAuthenticator(repository, issuer)

	session, err := authenticator.Register(context.Background(), RegisterInput{
		Email:       "Organizer@Example.com",
		Password:    "CorrectHorseBattery42",
		DisplayName: "Exam Organizer",
		Role:        RoleOrganizer,
	}, RequestMeta{RequestID: "request-123", SourceIP: "127.0.0.1"})
	if err != nil {
		t.Fatalf("Register() error = %v", err)
	}
	if session.Account.Email != "organizer@example.com" || session.Account.Role != RoleOrganizer {
		t.Fatalf("Register() account = %#v", session.Account)
	}
	if !session.RefreshExpiresAt.After(session.ExpiresAt) {
		t.Fatal("expected refresh expiry after access expiry")
	}
	if session.AccessToken == "" || session.RefreshToken == "" || !repository.sessionCreated {
		t.Fatal("Register() did not issue and persist a complete session")
	}
}

func TestLoginDoesNotHideRepositoryFailures(t *testing.T) {
	authenticator := NewAuthenticator(failingRepository{}, NewTokens("test-issuer", []byte("this-is-a-long-enough-signing-key-for-tests"), time.Minute, time.Hour))
	if _, err := authenticator.Login(context.Background(), LoginInput{
		Email:    "student@example.com",
		Password: "CorrectHorseBattery42",
	}, RequestMeta{}); err == nil {
		t.Fatal("Login() error = nil, want repository failure")
	}
}

type memoryRepository struct {
	credentials    accountCredentials
	sessionCreated bool
}

func (repository *memoryRepository) CreateAccount(_ context.Context, credentials accountCredentials, _ RequestMeta) (Account, error) {
	credentials.ID = "11c4dcef-a27f-4b21-bc02-9c39ad4d8888"
	repository.credentials = credentials
	return credentials.Account, nil
}

func (repository *memoryRepository) AccountByEmail(_ context.Context, _ string) (accountCredentials, error) {
	return repository.credentials, nil
}

func (repository *memoryRepository) AccountByID(_ context.Context, _ string) (Account, error) {
	return repository.credentials.Account, nil
}

func (repository *memoryRepository) CreateSession(_ context.Context, _ string, token refreshToken, _ RequestMeta) error {
	repository.sessionCreated = len(token.Hash) == 32 && token.FamilyID != ""
	return nil
}

func (repository *memoryRepository) RotateSession(_ context.Context, _ []byte, _ refreshToken, _ RequestMeta) (Account, error) {
	return repository.credentials.Account, nil
}

func (repository *memoryRepository) RevokeSession(_ context.Context, _ []byte, _ RequestMeta) error {
	return nil
}

func (repository *memoryRepository) ChangePassword(context.Context, string, string, string, RequestMeta) error {
	return nil
}
func (repository *memoryRepository) UpdateProfile(context.Context, string, string, RequestMeta) (Account, error) {
	return repository.credentials.Account, nil
}
func (repository *memoryRepository) RevokeAllSessions(context.Context, string, RequestMeta) error {
	return nil
}
func (repository *memoryRepository) CreatePasswordReset(context.Context, string, []byte, time.Time, RequestMeta) (Account, error) {
	return repository.credentials.Account, nil
}
func (repository *memoryRepository) ConsumePasswordReset(context.Context, []byte, string, RequestMeta) error {
	return nil
}

type failingRepository struct{}

func (failingRepository) CreateAccount(context.Context, accountCredentials, RequestMeta) (Account, error) {
	return Account{}, ErrInvalidSession
}

func (failingRepository) AccountByEmail(context.Context, string) (accountCredentials, error) {
	return accountCredentials{}, context.DeadlineExceeded
}

func (failingRepository) AccountByID(context.Context, string) (Account, error) {
	return Account{}, ErrInvalidSession
}

func (failingRepository) CreateSession(context.Context, string, refreshToken, RequestMeta) error {
	return ErrInvalidSession
}

func (failingRepository) RotateSession(context.Context, []byte, refreshToken, RequestMeta) (Account, error) {
	return Account{}, ErrInvalidSession
}

func (failingRepository) RevokeSession(context.Context, []byte, RequestMeta) error {
	return ErrInvalidSession
}

func (failingRepository) ChangePassword(context.Context, string, string, string, RequestMeta) error {
	return ErrInvalidSession
}
func (failingRepository) UpdateProfile(context.Context, string, string, RequestMeta) (Account, error) {
	return Account{}, ErrInvalidSession
}
func (failingRepository) RevokeAllSessions(context.Context, string, RequestMeta) error {
	return ErrInvalidSession
}
func (failingRepository) CreatePasswordReset(context.Context, string, []byte, time.Time, RequestMeta) (Account, error) {
	return Account{}, ErrInvalidSession
}
func (failingRepository) ConsumePasswordReset(context.Context, []byte, string, RequestMeta) error {
	return ErrInvalidSession
}
