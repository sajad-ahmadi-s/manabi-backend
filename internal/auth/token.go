package auth

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"strings"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

const accessTokenAudience = "azmoon-saz-client"

// Tokens issues and validates access and refresh tokens.
type Tokens struct {
	issuer     string
	signingKey []byte
	accessTTL  time.Duration
	refreshTTL time.Duration
	now        func() time.Time
}

// NewTokens constructs a token issuer from validated configuration.
func NewTokens(issuer string, signingKey []byte, accessTTL, refreshTTL time.Duration) *Tokens {
	return &Tokens{
		issuer:     issuer,
		signingKey: append([]byte(nil), signingKey...),
		accessTTL:  accessTTL,
		refreshTTL: refreshTTL,
		now:        time.Now,
	}
}

// IssueAccess creates a short-lived access token for an active account.
func (tokens *Tokens) IssueAccess(account Account) (string, time.Time, error) {
	if account.ID == "" || !account.Role.Valid() {
		return "", time.Time{}, ErrInvalidSession
	}
	now := tokens.now().UTC()
	expiresAt := now.Add(tokens.accessTTL)
	tokenID, err := randomUUID()
	if err != nil {
		return "", time.Time{}, err
	}
	claims := accessClaims{
		Role: account.Role,
		RegisteredClaims: jwt.RegisteredClaims{
			Issuer:    tokens.issuer,
			Subject:   account.ID,
			Audience:  jwt.ClaimStrings{accessTokenAudience},
			ExpiresAt: jwt.NewNumericDate(expiresAt),
			IssuedAt:  jwt.NewNumericDate(now),
			NotBefore: jwt.NewNumericDate(now),
			ID:        tokenID,
		},
	}
	encoded, err := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString(tokens.signingKey)
	if err != nil {
		return "", time.Time{}, fmt.Errorf("sign access token: %w", err)
	}
	return encoded, expiresAt, nil
}

// ParseAccess verifies an access token's algorithm, issuer, audience, and time claims.
func (tokens *Tokens) ParseAccess(encoded string) (Account, error) {
	claims := accessClaims{}
	parsed, err := jwt.ParseWithClaims(
		encoded,
		&claims,
		func(token *jwt.Token) (any, error) {
			if token.Method != jwt.SigningMethodHS256 {
				return nil, fmt.Errorf("unexpected signing algorithm")
			}
			return tokens.signingKey, nil
		},
		jwt.WithValidMethods([]string{jwt.SigningMethodHS256.Alg()}),
		jwt.WithIssuer(tokens.issuer),
		jwt.WithAudience(accessTokenAudience),
		jwt.WithExpirationRequired(),
		jwt.WithIssuedAt(),
		jwt.WithTimeFunc(tokens.now),
	)
	if err != nil || !parsed.Valid || !claims.Role.Valid() || claims.Subject == "" {
		return Account{}, ErrInvalidSession
	}
	return Account{ID: claims.Subject, Role: claims.Role}, nil
}

func (tokens *Tokens) newRefreshToken() (string, refreshToken, error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", refreshToken{}, fmt.Errorf("generate refresh token: %w", err)
	}
	hash := sha256.Sum256(raw)
	familyID, err := randomUUID()
	if err != nil {
		return "", refreshToken{}, err
	}
	return base64.RawURLEncoding.EncodeToString(raw), refreshToken{
		FamilyID:  familyID,
		Hash:      hash[:],
		ExpiresAt: tokens.now().UTC().Add(tokens.refreshTTL),
	}, nil
}

func hashRefreshToken(encoded string) ([]byte, error) {
	raw, err := base64.RawURLEncoding.Strict().DecodeString(encoded)
	if err != nil || len(raw) != 32 {
		return nil, ErrInvalidSession
	}
	hash := sha256.Sum256(raw)
	return hash[:], nil
}

func newPasswordResetToken() (string, []byte, error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", nil, fmt.Errorf("generate password reset token: %w", err)
	}
	hash := sha256.Sum256(raw)
	return base64.RawURLEncoding.EncodeToString(raw), hash[:], nil
}

func hashPasswordResetToken(encoded string) ([]byte, error) {
	raw, err := base64.RawURLEncoding.Strict().DecodeString(strings.TrimSpace(encoded))
	if err != nil || len(raw) != 32 {
		return nil, ErrInvalidInput
	}
	hash := sha256.Sum256(raw)
	return hash[:], nil
}

func randomUUID() (string, error) {
	value := make([]byte, 16)
	if _, err := rand.Read(value); err != nil {
		return "", fmt.Errorf("generate random UUID: %w", err)
	}
	value[6] = (value[6] & 0x0f) | 0x40
	value[8] = (value[8] & 0x3f) | 0x80
	return fmt.Sprintf("%08x-%04x-%04x-%04x-%012x", value[0:4], value[4:6], value[6:8], value[8:10], value[10:16]), nil
}

type accessClaims struct {
	Role Role `json:"role"`
	jwt.RegisteredClaims
}
