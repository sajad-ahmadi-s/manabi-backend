// Package auth implements identity, authentication, and authorization rules.
package auth

import (
	"context"
	"errors"
	"strings"
	"time"
)

// Role describes the immutable privilege class assigned at registration.
type Role string

const (
	RoleOrganizer Role = "organizer"
	RoleStudent   Role = "student"
)

// Valid reports whether a role is supported by the API.
func (role Role) Valid() bool {
	return role == RoleOrganizer || role == RoleStudent
}

// Account is the authenticated account safe to expose to the client.
type Account struct {
	ID          string `json:"id"`
	Email       string `json:"email"`
	DisplayName string `json:"display_name"`
	Role        Role   `json:"role"`
}

type accountCredentials struct {
	Account
	passwordHash string
	isActive     bool
}

// RequestMeta records non-sensitive context for audits and session management.
type RequestMeta struct {
	RequestID string
	SourceIP  string
	UserAgent string
}

// PasswordResetSender delivers a one-time reset token to the account owner.
type PasswordResetSender interface {
	SendPasswordReset(context.Context, Account, string) error
}

// RegisterInput contains the required account-registration fields.
type RegisterInput struct {
	Email       string
	Password    string
	DisplayName string
	Role        Role
}

// LoginInput contains the credentials accepted at sign-in.
type LoginInput struct {
	Email    string
	Password string
}

// Session contains the short-lived access token and a rotating refresh token.
type Session struct {
	Account          Account   `json:"account"`
	AccessToken      string    `json:"access_token"`
	RefreshToken     string    `json:"refresh_token"`
	RefreshExpiresAt time.Time `json:"-"`
	ExpiresAt        time.Time `json:"expires_at"`
}

var (
	ErrInvalidInput       = errors.New("invalid authentication input")
	ErrEmailAlreadyUsed   = errors.New("email is already registered")
	ErrInvalidCredentials = errors.New("invalid credentials")
	ErrInvalidSession     = errors.New("invalid session")
	ErrRefreshTokenReuse  = errors.New("refresh token reuse detected")
	ErrAccountInactive    = errors.New("account is inactive")
)

func normalizeEmail(email string) string {
	return strings.ToLower(strings.TrimSpace(email))
}

func normalizeDisplayName(displayName string) string {
	return strings.TrimSpace(displayName)
}

// Repository persists authentication data. All methods that change credentials
// or session state perform their audit write in the same database transaction.
type Repository interface {
	CreateAccount(context.Context, accountCredentials, RequestMeta) (Account, error)
	AccountByEmail(context.Context, string) (accountCredentials, error)
	AccountByID(context.Context, string) (Account, error)
	CreateSession(context.Context, string, refreshToken, RequestMeta) error
	RotateSession(context.Context, []byte, refreshToken, RequestMeta) (Account, error)
	RevokeSession(context.Context, []byte, RequestMeta) error
	ChangePassword(context.Context, string, string, string, RequestMeta) error
	UpdateProfile(context.Context, string, string, RequestMeta) (Account, error)
	RevokeAllSessions(context.Context, string, RequestMeta) error
	CreatePasswordReset(context.Context, string, []byte, time.Time, RequestMeta) (Account, error)
	ConsumePasswordReset(context.Context, []byte, string, RequestMeta) error
}

type refreshToken struct {
	FamilyID  string
	Hash      []byte
	ExpiresAt time.Time
}
