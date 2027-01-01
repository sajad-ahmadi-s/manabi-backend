package auth

import (
	"context"
	"errors"
	"net/mail"
	"strings"
	"time"
	"unicode/utf8"
)

// Authenticator coordinates secure account and token workflows.
type Authenticator struct {
	repository  Repository
	tokens      *Tokens
	resetSender PasswordResetSender
}

// NewAuthenticator creates a feature entry point with explicit dependencies.
func NewAuthenticator(repository Repository, tokens *Tokens) *Authenticator {
	return &Authenticator{repository: repository, tokens: tokens}
}

// SetPasswordResetSender configures delivery for password-reset tokens before serving requests.
func (authenticator *Authenticator) SetPasswordResetSender(sender PasswordResetSender) {
	authenticator.resetSender = sender
}

// Register creates an immutable-role account and starts a new session.
func (authenticator *Authenticator) Register(ctx context.Context, input RegisterInput, metadata RequestMeta) (Session, error) {
	input.Email = normalizeEmail(input.Email)
	input.DisplayName = normalizeDisplayName(input.DisplayName)
	if err := validateRegistration(input); err != nil {
		return Session{}, err
	}
	passwordHash, err := hashPassword(input.Password)
	if err != nil {
		return Session{}, err
	}
	account, err := authenticator.repository.CreateAccount(ctx, accountCredentials{
		Account:      Account{Email: input.Email, DisplayName: input.DisplayName, Role: input.Role},
		passwordHash: passwordHash,
		isActive:     true,
	}, metadata)
	if err != nil {
		return Session{}, err
	}
	return authenticator.startSession(ctx, account, metadata)
}

// Login verifies credentials without disclosing whether the email exists.
func (authenticator *Authenticator) Login(ctx context.Context, input LoginInput, metadata RequestMeta) (Session, error) {
	email := normalizeEmail(input.Email)
	if err := validateEmail(email); err != nil || input.Password == "" {
		return Session{}, ErrInvalidCredentials
	}
	credentials, err := authenticator.repository.AccountByEmail(ctx, email)
	if err != nil {
		if errors.Is(err, ErrInvalidCredentials) {
			consumeUnknownPasswordCost(input.Password)
			return Session{}, ErrInvalidCredentials
		}
		return Session{}, err
	}
	if !credentials.isActive || !verifyPassword(input.Password, credentials.passwordHash) {
		return Session{}, ErrInvalidCredentials
	}
	return authenticator.startSession(ctx, credentials.Account, metadata)
}

// Refresh rotates a single-use refresh token and returns a replacement session.
func (authenticator *Authenticator) Refresh(ctx context.Context, encodedRefreshToken string, metadata RequestMeta) (Session, error) {
	hash, err := hashRefreshToken(encodedRefreshToken)
	if err != nil {
		return Session{}, ErrInvalidSession
	}
	encodedNextToken, nextToken, err := authenticator.tokens.newRefreshToken()
	if err != nil {
		return Session{}, err
	}
	account, err := authenticator.repository.RotateSession(ctx, hash, nextToken, metadata)
	if err != nil {
		return Session{}, err
	}
	accessToken, expiresAt, err := authenticator.tokens.IssueAccess(account)
	if err != nil {
		return Session{}, err
	}
	return Session{Account: account, AccessToken: accessToken, RefreshToken: encodedNextToken, RefreshExpiresAt: nextToken.ExpiresAt, ExpiresAt: expiresAt}, nil
}

// Logout revokes a session when the supplied refresh token is valid. It is
// intentionally idempotent so clients can clear local state after retries.
func (authenticator *Authenticator) Logout(ctx context.Context, encodedRefreshToken string, metadata RequestMeta) error {
	hash, err := hashRefreshToken(encodedRefreshToken)
	if err != nil {
		return nil
	}
	return authenticator.repository.RevokeSession(ctx, hash, metadata)
}

// ChangePassword verifies the current credential, replaces the password hash,
// and revokes existing refresh sessions so old devices must authenticate again.
func (authenticator *Authenticator) ChangePassword(ctx context.Context, accountID, currentPassword, newPassword string, metadata RequestMeta) error {
	return authenticator.repository.ChangePassword(ctx, accountID, currentPassword, newPassword, metadata)
}

func (authenticator *Authenticator) UpdateProfile(ctx context.Context, accountID, displayName string, metadata RequestMeta) (Account, error) {
	return authenticator.repository.UpdateProfile(ctx, accountID, displayName, metadata)
}

func (authenticator *Authenticator) RevokeAllSessions(ctx context.Context, accountID string, metadata RequestMeta) error {
	return authenticator.repository.RevokeAllSessions(ctx, accountID, metadata)
}

// RequestPasswordReset creates a short-lived token without revealing whether
// an account exists to the HTTP layer.
func (authenticator *Authenticator) RequestPasswordReset(ctx context.Context, email string, metadata RequestMeta, expiresAt time.Time) error {
	email = normalizeEmail(email)
	if validateEmail(email) != nil {
		return ErrInvalidInput
	}
	raw, hash, err := newPasswordResetToken()
	if err != nil {
		return err
	}
	account, err := authenticator.repository.CreatePasswordReset(ctx, email, hash, expiresAt, metadata)
	if errors.Is(err, ErrInvalidCredentials) {
		return nil
	}
	if err != nil {
		return err
	}
	if authenticator.resetSender == nil {
		return errors.New("password reset sender is not configured")
	}
	return authenticator.resetSender.SendPasswordReset(ctx, account, raw)
}

// ConfirmPasswordReset consumes a reset token, changes the password, and
// revokes all existing refresh sessions.
func (authenticator *Authenticator) ConfirmPasswordReset(ctx context.Context, token, newPassword string, metadata RequestMeta) error {
	if strings.TrimSpace(token) == "" {
		return ErrInvalidInput
	}
	if err := validatePassword(newPassword); err != nil {
		return ErrInvalidInput
	}
	hash, err := hashPasswordResetToken(token)
	if err != nil {
		return ErrInvalidInput
	}
	newHash, err := hashPassword(newPassword)
	if err != nil {
		return err
	}
	return authenticator.repository.ConsumePasswordReset(ctx, hash, newHash, metadata)
}

// Authenticate validates a bearer token and confirms that the account remains active.
func (authenticator *Authenticator) Authenticate(ctx context.Context, encodedAccessToken string) (Account, error) {
	principal, err := authenticator.tokens.ParseAccess(encodedAccessToken)
	if err != nil {
		return Account{}, err
	}
	account, err := authenticator.repository.AccountByID(ctx, principal.ID)
	if err != nil {
		return Account{}, ErrInvalidSession
	}
	if account.Role != principal.Role {
		return Account{}, ErrInvalidSession
	}
	return account, nil
}

func (authenticator *Authenticator) startSession(ctx context.Context, account Account, metadata RequestMeta) (Session, error) {
	encodedRefreshToken, refreshToken, err := authenticator.tokens.newRefreshToken()
	if err != nil {
		return Session{}, err
	}
	if err := authenticator.repository.CreateSession(ctx, account.ID, refreshToken, metadata); err != nil {
		return Session{}, err
	}
	accessToken, expiresAt, err := authenticator.tokens.IssueAccess(account)
	if err != nil {
		return Session{}, err
	}
	return Session{Account: account, AccessToken: accessToken, RefreshToken: encodedRefreshToken, RefreshExpiresAt: refreshToken.ExpiresAt, ExpiresAt: expiresAt}, nil
}

func validateRegistration(input RegisterInput) error {
	if !input.Role.Valid() || validateEmail(input.Email) != nil || !validDisplayName(input.DisplayName) {
		return ErrInvalidInput
	}
	return validatePassword(input.Password)
}

func validateEmail(email string) error {
	if !utf8.ValidString(email) || len(email) < 3 || len(email) > 254 || strings.ContainsAny(email, "\r\n") {
		return ErrInvalidInput
	}
	parsed, err := mail.ParseAddress(email)
	if err != nil || parsed.Address != email || !strings.Contains(parsed.Address, "@") {
		return ErrInvalidInput
	}
	return nil
}

func validDisplayName(displayName string) bool {
	if !utf8.ValidString(displayName) || utf8.RuneCountInString(displayName) == 0 || utf8.RuneCountInString(displayName) > 120 {
		return false
	}
	return !strings.ContainsAny(displayName, "\r\n\t")
}
