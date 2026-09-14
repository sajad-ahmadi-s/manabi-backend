package auth

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// PostgresRepository persists accounts and sessions in PostgreSQL.
type PostgresRepository struct {
	pool *pgxpool.Pool
}

// NewPostgresRepository creates an authentication repository over a shared pool.
func NewPostgresRepository(pool *pgxpool.Pool) *PostgresRepository {
	return &PostgresRepository{pool: pool}
}

// CreateAccount inserts an account and its audit event atomically.
func (repository *PostgresRepository) CreateAccount(ctx context.Context, credentials accountCredentials, metadata RequestMeta) (Account, error) {
	transaction, err := repository.pool.Begin(ctx)
	if err != nil {
		return Account{}, fmt.Errorf("begin account creation: %w", err)
	}
	defer func() { _ = transaction.Rollback(ctx) }()

	account, err := scanAccount(transaction.QueryRow(ctx, `
		INSERT INTO accounts (email, password_hash, role, display_name)
		VALUES ($1, $2, $3, $4)
		RETURNING id, email::text, display_name, role
	`, credentials.Email, credentials.passwordHash, credentials.Role, credentials.DisplayName))
	if err != nil {
		if isUniqueViolation(err) {
			return Account{}, ErrEmailAlreadyUsed
		}
		return Account{}, fmt.Errorf("insert account: %w", err)
	}
	if err := recordAudit(ctx, transaction, account.ID, "auth.account_registered", "account", account.ID, metadata); err != nil {
		return Account{}, err
	}
	if err := transaction.Commit(ctx); err != nil {
		return Account{}, fmt.Errorf("commit account creation: %w", err)
	}
	return account, nil
}

// AccountByEmail returns credentials for a potential sign-in without exposing
// whether an unknown or inactive account caused the lookup to fail.
func (repository *PostgresRepository) AccountByEmail(ctx context.Context, email string) (accountCredentials, error) {
	credentials, err := scanCredentials(repository.pool.QueryRow(ctx, `
		SELECT id, email::text, display_name, role, password_hash, is_active
		FROM accounts
		WHERE email = $1
	`, email))
	if errors.Is(err, pgx.ErrNoRows) {
		return accountCredentials{}, ErrInvalidCredentials
	}
	if err != nil {
		return accountCredentials{}, fmt.Errorf("query account by email: %w", err)
	}
	return credentials, nil
}

// AccountByID confirms that a token's principal remains active.
func (repository *PostgresRepository) AccountByID(ctx context.Context, accountID string) (Account, error) {
	account, err := scanAccount(repository.pool.QueryRow(ctx, `
		SELECT id, email::text, display_name, role
		FROM accounts
		WHERE id = $1 AND is_active = TRUE
	`, accountID))
	if errors.Is(err, pgx.ErrNoRows) {
		return Account{}, ErrInvalidSession
	}
	if err != nil {
		return Account{}, fmt.Errorf("query active account: %w", err)
	}
	return account, nil
}

func (repository *PostgresRepository) ChangePassword(ctx context.Context, accountID, currentPassword, newPassword string, metadata RequestMeta) error {
	if err := validatePassword(newPassword); err != nil {
		return ErrInvalidInput
	}
	transaction, err := repository.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin password change: %w", err)
	}
	defer func() { _ = transaction.Rollback(ctx) }()
	var currentHash string
	if err := transaction.QueryRow(ctx, `SELECT password_hash FROM accounts WHERE id=$1 AND is_active=TRUE FOR UPDATE`, accountID).Scan(&currentHash); errors.Is(err, pgx.ErrNoRows) {
		return ErrInvalidSession
	} else if err != nil {
		return fmt.Errorf("load password hash: %w", err)
	}
	if !verifyPassword(currentPassword, currentHash) {
		return ErrInvalidCredentials
	}
	newHash, err := hashPassword(newPassword)
	if err != nil {
		return err
	}
	if _, err := transaction.Exec(ctx, `UPDATE accounts SET password_hash=$2, updated_at=now() WHERE id=$1`, accountID, newHash); err != nil {
		return fmt.Errorf("update password hash: %w", err)
	}
	if _, err := transaction.Exec(ctx, `UPDATE refresh_tokens SET revoked_at=now() WHERE account_id=$1 AND revoked_at IS NULL`, accountID); err != nil {
		return fmt.Errorf("revoke account sessions: %w", err)
	}
	if err := recordAudit(ctx, transaction, accountID, "auth.password_changed", "account", accountID, metadata); err != nil {
		return err
	}
	if err := transaction.Commit(ctx); err != nil {
		return fmt.Errorf("commit password change: %w", err)
	}
	return nil
}

func (repository *PostgresRepository) UpdateProfile(ctx context.Context, accountID, displayName string, metadata RequestMeta) (Account, error) {
	displayName = normalizeDisplayName(displayName)
	if !validDisplayName(displayName) {
		return Account{}, ErrInvalidInput
	}
	transaction, err := repository.pool.Begin(ctx)
	if err != nil {
		return Account{}, fmt.Errorf("begin profile update: %w", err)
	}
	defer func() { _ = transaction.Rollback(ctx) }()
	account, err := scanAccount(transaction.QueryRow(ctx, `
		UPDATE accounts SET display_name=$2, updated_at=now()
		WHERE id=$1 AND is_active=TRUE
		RETURNING id, email::text, display_name, role
	`, accountID, displayName))
	if errors.Is(err, pgx.ErrNoRows) {
		return Account{}, ErrInvalidSession
	}
	if err != nil {
		return Account{}, fmt.Errorf("update profile: %w", err)
	}
	if err := recordAudit(ctx, transaction, accountID, "auth.profile_updated", "account", accountID, metadata); err != nil {
		return Account{}, err
	}
	if err := transaction.Commit(ctx); err != nil {
		return Account{}, fmt.Errorf("commit profile update: %w", err)
	}
	return account, nil
}

func (repository *PostgresRepository) RevokeAllSessions(ctx context.Context, accountID string, metadata RequestMeta) error {
	transaction, err := repository.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin session revocation: %w", err)
	}
	defer func() { _ = transaction.Rollback(ctx) }()
	if _, err := transaction.Exec(ctx, `UPDATE refresh_tokens SET revoked_at=now() WHERE account_id=$1 AND revoked_at IS NULL`, accountID); err != nil {
		return fmt.Errorf("revoke sessions: %w", err)
	}
	if err := recordAudit(ctx, transaction, accountID, "auth.sessions_revoked", "account", accountID, metadata); err != nil {
		return err
	}
	if err := transaction.Commit(ctx); err != nil {
		return fmt.Errorf("commit session revocation: %w", err)
	}
	return nil
}

func (repository *PostgresRepository) CreatePasswordReset(ctx context.Context, email string, tokenHash []byte, expiresAt time.Time, metadata RequestMeta) (Account, error) {
	transaction, err := repository.pool.Begin(ctx)
	if err != nil {
		return Account{}, fmt.Errorf("begin password reset creation: %w", err)
	}
	defer func() { _ = transaction.Rollback(ctx) }()
	account, err := scanAccount(transaction.QueryRow(ctx, `
		SELECT id, email::text, display_name, role
		FROM accounts WHERE email=$1 AND is_active=TRUE
	`, email))
	if errors.Is(err, pgx.ErrNoRows) {
		return Account{}, ErrInvalidCredentials
	}
	if err != nil {
		return Account{}, fmt.Errorf("load password reset account: %w", err)
	}
	if _, err := transaction.Exec(ctx, `DELETE FROM password_reset_tokens WHERE account_id=$1 AND used_at IS NULL`, account.ID); err != nil {
		return Account{}, fmt.Errorf("replace password reset tokens: %w", err)
	}
	if _, err := transaction.Exec(ctx, `
		INSERT INTO password_reset_tokens (account_id, token_hash, expires_at, created_ip, user_agent)
		VALUES ($1, $2, $3, $4, $5)
	`, account.ID, tokenHash, expiresAt, auditIP(metadata), auditUserAgent(metadata)); err != nil {
		return Account{}, fmt.Errorf("insert password reset token: %w", err)
	}
	if err := recordAudit(ctx, transaction, "", "auth.password_reset_requested", "account", account.ID, metadata); err != nil {
		return Account{}, err
	}
	if err := transaction.Commit(ctx); err != nil {
		return Account{}, fmt.Errorf("commit password reset creation: %w", err)
	}
	return account, nil
}

func (repository *PostgresRepository) ConsumePasswordReset(ctx context.Context, tokenHash []byte, newPasswordHash string, metadata RequestMeta) error {
	transaction, err := repository.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin password reset confirmation: %w", err)
	}
	defer func() { _ = transaction.Rollback(ctx) }()
	var tokenID, accountID string
	var expiresAt time.Time
	if err := transaction.QueryRow(ctx, `
		SELECT id, account_id, expires_at FROM password_reset_tokens
		WHERE token_hash=$1 AND used_at IS NULL FOR UPDATE
	`, tokenHash).Scan(&tokenID, &accountID, &expiresAt); errors.Is(err, pgx.ErrNoRows) {
		return ErrInvalidSession
	} else if err != nil {
		return fmt.Errorf("load password reset token: %w", err)
	}
	if !expiresAt.After(time.Now()) {
		return ErrInvalidSession
	}
	if _, err := transaction.Exec(ctx, `UPDATE accounts SET password_hash=$2, updated_at=now() WHERE id=$1 AND is_active=TRUE`, accountID, newPasswordHash); err != nil {
		return fmt.Errorf("update reset password: %w", err)
	}
	if _, err := transaction.Exec(ctx, `UPDATE password_reset_tokens SET used_at=now() WHERE id=$1`, tokenID); err != nil {
		return fmt.Errorf("consume password reset token: %w", err)
	}
	if _, err := transaction.Exec(ctx, `UPDATE refresh_tokens SET revoked_at=now() WHERE account_id=$1 AND revoked_at IS NULL`, accountID); err != nil {
		return fmt.Errorf("revoke reset sessions: %w", err)
	}
	if err := recordAudit(ctx, transaction, accountID, "auth.password_reset_completed", "account", accountID, metadata); err != nil {
		return err
	}
	if err := transaction.Commit(ctx); err != nil {
		return fmt.Errorf("commit password reset confirmation: %w", err)
	}
	return nil
}

// CreateSession stores a hashed refresh token and audit event atomically.
func (repository *PostgresRepository) CreateSession(ctx context.Context, accountID string, token refreshToken, metadata RequestMeta) error {
	transaction, err := repository.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin session creation: %w", err)
	}
	defer func() { _ = transaction.Rollback(ctx) }()

	if _, err := transaction.Exec(ctx, `
		INSERT INTO refresh_tokens (account_id, family_id, token_hash, expires_at, created_ip, user_agent)
		VALUES ($1, $2, $3, $4, $5, $6)
	`, accountID, token.FamilyID, token.Hash, token.ExpiresAt, auditIP(metadata), auditUserAgent(metadata)); err != nil {
		return fmt.Errorf("insert refresh token: %w", err)
	}
	if err := recordAudit(ctx, transaction, accountID, "auth.session_created", "account", accountID, metadata); err != nil {
		return err
	}
	if err := transaction.Commit(ctx); err != nil {
		return fmt.Errorf("commit session creation: %w", err)
	}
	return nil
}

// RotateSession invalidates the supplied single-use token and stores its successor.
// Reuse of a revoked token revokes the entire token family before returning.
func (repository *PostgresRepository) RotateSession(ctx context.Context, hash []byte, next refreshToken, metadata RequestMeta) (Account, error) {
	transaction, err := repository.pool.Begin(ctx)
	if err != nil {
		return Account{}, fmt.Errorf("begin session rotation: %w", err)
	}
	defer func() { _ = transaction.Rollback(ctx) }()

	var (
		currentID   string
		familyID    string
		expiresAt   time.Time
		revokedAt   *time.Time
		databaseNow time.Time
		account     Account
		isActive    bool
	)
	err = transaction.QueryRow(ctx, `
		SELECT r.id, r.family_id, r.expires_at, r.revoked_at, now(),
		       a.id, a.email::text, a.display_name, a.role, a.is_active
		FROM refresh_tokens r
		JOIN accounts a ON a.id = r.account_id
		WHERE r.token_hash = $1
		FOR UPDATE OF r
	`, hash).Scan(
		&currentID,
		&familyID,
		&expiresAt,
		&revokedAt,
		&databaseNow,
		&account.ID,
		&account.Email,
		&account.DisplayName,
		&account.Role,
		&isActive,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return Account{}, ErrInvalidSession
	}
	if err != nil {
		return Account{}, fmt.Errorf("lock refresh token: %w", err)
	}
	if !account.Role.Valid() {
		return Account{}, fmt.Errorf("stored account role is invalid")
	}
	if revokedAt != nil {
		if _, err := transaction.Exec(ctx, `UPDATE refresh_tokens SET revoked_at = now() WHERE family_id = $1 AND revoked_at IS NULL`, familyID); err != nil {
			return Account{}, fmt.Errorf("revoke reused refresh-token family: %w", err)
		}
		if err := recordAudit(ctx, transaction, account.ID, "auth.refresh_reuse_detected", "account", account.ID, metadata); err != nil {
			return Account{}, err
		}
		if err := transaction.Commit(ctx); err != nil {
			return Account{}, fmt.Errorf("commit refresh-token reuse handling: %w", err)
		}
		return Account{}, ErrRefreshTokenReuse
	}
	if !expiresAt.After(databaseNow) {
		if _, err := transaction.Exec(ctx, `UPDATE refresh_tokens SET revoked_at = now() WHERE id = $1`, currentID); err != nil {
			return Account{}, fmt.Errorf("revoke expired refresh token: %w", err)
		}
		if err := recordAudit(ctx, transaction, account.ID, "auth.refresh_expired", "account", account.ID, metadata); err != nil {
			return Account{}, err
		}
		if err := transaction.Commit(ctx); err != nil {
			return Account{}, fmt.Errorf("commit expired refresh-token handling: %w", err)
		}
		return Account{}, ErrInvalidSession
	}
	if !isActive {
		if _, err := transaction.Exec(ctx, `UPDATE refresh_tokens SET revoked_at = now() WHERE family_id = $1 AND revoked_at IS NULL`, familyID); err != nil {
			return Account{}, fmt.Errorf("revoke inactive-account refresh-token family: %w", err)
		}
		if err := recordAudit(ctx, transaction, account.ID, "auth.inactive_account_session_rejected", "account", account.ID, metadata); err != nil {
			return Account{}, err
		}
		if err := transaction.Commit(ctx); err != nil {
			return Account{}, fmt.Errorf("commit inactive-account refresh handling: %w", err)
		}
		return Account{}, ErrAccountInactive
	}

	next.FamilyID = familyID
	var nextID string
	if err := transaction.QueryRow(ctx, `
		INSERT INTO refresh_tokens (account_id, family_id, token_hash, expires_at, created_ip, user_agent)
		VALUES ($1, $2, $3, $4, $5, $6)
		RETURNING id
	`, account.ID, next.FamilyID, next.Hash, next.ExpiresAt, auditIP(metadata), auditUserAgent(metadata)).Scan(&nextID); err != nil {
		return Account{}, fmt.Errorf("insert replacement refresh token: %w", err)
	}
	if _, err := transaction.Exec(ctx, `UPDATE refresh_tokens SET revoked_at = now(), replaced_by_id = $2 WHERE id = $1`, currentID, nextID); err != nil {
		return Account{}, fmt.Errorf("revoke previous refresh token: %w", err)
	}
	if err := recordAudit(ctx, transaction, account.ID, "auth.session_rotated", "account", account.ID, metadata); err != nil {
		return Account{}, err
	}
	if err := transaction.Commit(ctx); err != nil {
		return Account{}, fmt.Errorf("commit session rotation: %w", err)
	}
	return account, nil
}

// RevokeSession makes logout idempotent while recording successful revocations.
func (repository *PostgresRepository) RevokeSession(ctx context.Context, hash []byte, metadata RequestMeta) error {
	transaction, err := repository.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin session revocation: %w", err)
	}
	defer func() { _ = transaction.Rollback(ctx) }()

	var tokenID, accountID string
	err = transaction.QueryRow(ctx, `
		SELECT id, account_id FROM refresh_tokens WHERE token_hash = $1 FOR UPDATE
	`, hash).Scan(&tokenID, &accountID)
	if errors.Is(err, pgx.ErrNoRows) {
		return transaction.Commit(ctx)
	}
	if err != nil {
		return fmt.Errorf("lock refresh token for revocation: %w", err)
	}
	command, err := transaction.Exec(ctx, `UPDATE refresh_tokens SET revoked_at = now() WHERE id = $1 AND revoked_at IS NULL`, tokenID)
	if err != nil {
		return fmt.Errorf("revoke refresh token: %w", err)
	}
	if command.RowsAffected() == 1 {
		if err := recordAudit(ctx, transaction, accountID, "auth.session_revoked", "account", accountID, metadata); err != nil {
			return err
		}
	}
	if err := transaction.Commit(ctx); err != nil {
		return fmt.Errorf("commit session revocation: %w", err)
	}
	return nil
}

func scanAccount(row pgx.Row) (Account, error) {
	var account Account
	if err := row.Scan(&account.ID, &account.Email, &account.DisplayName, &account.Role); err != nil {
		return Account{}, err
	}
	if !account.Role.Valid() {
		return Account{}, fmt.Errorf("stored account role is invalid")
	}
	return account, nil
}

func scanCredentials(row pgx.Row) (accountCredentials, error) {
	var credentials accountCredentials
	if err := row.Scan(
		&credentials.ID,
		&credentials.Email,
		&credentials.DisplayName,
		&credentials.Role,
		&credentials.passwordHash,
		&credentials.isActive,
	); err != nil {
		return accountCredentials{}, err
	}
	if !credentials.Role.Valid() {
		return accountCredentials{}, fmt.Errorf("stored account role is invalid")
	}
	return credentials, nil
}

func recordAudit(ctx context.Context, transaction pgx.Tx, actorID, eventType, subjectType, subjectID string, metadata RequestMeta) error {
	if _, err := transaction.Exec(ctx, `
		INSERT INTO audit_events (actor_id, event_type, subject_type, subject_id, request_id, source_ip)
		VALUES (NULLIF($1, '')::uuid, $2, $3, NULLIF($4, '')::uuid, $5, $6)
	`, actorID, eventType, subjectType, subjectID, auditRequestID(metadata), auditIP(metadata)); err != nil {
		return fmt.Errorf("record audit event: %w", err)
	}
	return nil
}

func auditRequestID(metadata RequestMeta) string {
	requestID := strings.TrimSpace(metadata.RequestID)
	if requestID == "" {
		return "system-request"
	}
	return truncateRunes(requestID, 128)
}

func auditIP(metadata RequestMeta) string {
	sourceIP := strings.TrimSpace(metadata.SourceIP)
	if sourceIP == "" {
		return "unknown"
	}
	return truncateRunes(sourceIP, 64)
}

func auditUserAgent(metadata RequestMeta) string {
	return truncateRunes(strings.TrimSpace(metadata.UserAgent), 512)
}

func truncateRunes(value string, maximum int) string {
	if utf8.RuneCountInString(value) <= maximum {
		return value
	}
	return string([]rune(value)[:maximum])
}

func isUniqueViolation(err error) bool {
	var databaseError *pgconn.PgError
	return errors.As(err, &databaseError) && databaseError.Code == "23505"
}
