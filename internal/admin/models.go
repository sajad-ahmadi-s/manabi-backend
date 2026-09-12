// Package admin implements the staff-only QOR5 administration application.
package admin

import (
	"fmt"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	qorlogin "github.com/qor5/x/v3/login"
	"gorm.io/gorm"
)

// StaffRole defines the administrative privileges available in the browser
// administration application.
type StaffRole string

const (
	StaffRoleAdmin      StaffRole = "admin"
	StaffRoleSuperAdmin StaffRole = "super_admin"
)

// Valid reports whether the role is allowed to access the admin application.
func (role StaffRole) Valid() bool {
	return role == StaffRoleAdmin || role == StaffRoleSuperAdmin
}

// StaffUser is deliberately independent from the mobile application's account
// table. QOR5's embedded credentials provide password login, lockout, and TOTP.
type StaffUser struct {
	ID uint `gorm:"column:id;primaryKey"`
	qorlogin.UserPass
	DisplayName string    `gorm:"column:display_name"`
	Role        StaffRole `gorm:"column:role"`
	IsActive    bool      `gorm:"column:is_active"`
	CreatedAt   time.Time `gorm:"column:created_at"`
	UpdatedAt   time.Time `gorm:"column:updated_at"`
}

func (StaffUser) TableName() string {
	return "admin_users"
}

// FindUser prevents inactive staff members from completing a password login.
// The middleware guard independently checks the same invariant for old cookies.
func (user *StaffUser) FindUser(database *gorm.DB, model any, account string) (any, error) {
	if err := database.Where("account = ? AND is_active = TRUE", strings.ToLower(strings.TrimSpace(account))).First(model).Error; err != nil {
		return nil, err
	}
	return model, nil
}

// Account is a safe administrative projection of a mobile account. It never
// contains password hashes or refresh-token state.
type Account struct {
	ID          string    `gorm:"column:id;primaryKey"`
	Email       string    `gorm:"column:email"`
	DisplayName string    `gorm:"column:display_name"`
	Role        string    `gorm:"column:role"`
	IsActive    bool      `gorm:"column:is_active"`
	CreatedAt   time.Time `gorm:"column:created_at"`
	UpdatedAt   time.Time `gorm:"column:updated_at"`
}

func (Account) TableName() string {
	return "accounts"
}

// Subscription is the permitted entitlement-management projection.
type Subscription struct {
	ID                   string    `gorm:"column:id;type:uuid;default:gen_random_uuid();primaryKey"`
	OrganizerID          string    `gorm:"column:organizer_id"`
	Status               string    `gorm:"column:status"`
	PeriodStartsAt       time.Time `gorm:"column:period_starts_at"`
	PeriodEndsAt         time.Time `gorm:"column:period_ends_at"`
	ActiveExamLimit      int       `gorm:"column:active_exam_limit"`
	MainParticipantLimit int       `gorm:"column:main_participant_limit"`
	PublicationLimit     int       `gorm:"column:publication_limit"`
	StorageLimitBytes    int64     `gorm:"column:storage_limit_bytes"`
	CreatedAt            time.Time `gorm:"column:created_at"`
	UpdatedAt            time.Time `gorm:"column:updated_at"`
}

func (Subscription) TableName() string {
	return "subscriptions"
}

// Exam intentionally excludes answer keys and file-object locations.
type Exam struct {
	ID            string     `gorm:"column:id;primaryKey"`
	OrganizerID   string     `gorm:"column:organizer_id"`
	Title         string     `gorm:"column:title"`
	Type          string     `gorm:"column:type"`
	Lifecycle     string     `gorm:"column:lifecycle"`
	QuestionCount int        `gorm:"column:question_count"`
	OpensAt       time.Time  `gorm:"column:opens_at"`
	ClosesAt      time.Time  `gorm:"column:closes_at"`
	ArchivedAt    *time.Time `gorm:"column:archived_at"`
	CreatedAt     time.Time  `gorm:"column:created_at"`
}

func (Exam) TableName() string {
	return "exams"
}

// Attempt is a read-only operational projection that excludes student answers.
type Attempt struct {
	ID          string     `gorm:"column:id;primaryKey"`
	ExamID      string     `gorm:"column:exam_id"`
	StudentID   string     `gorm:"column:student_id"`
	Mode        string     `gorm:"column:mode"`
	Status      string     `gorm:"column:status"`
	StartedAt   time.Time  `gorm:"column:started_at"`
	DeadlineAt  time.Time  `gorm:"column:deadline_at"`
	SubmittedAt *time.Time `gorm:"column:submitted_at"`
}

func (Attempt) TableName() string {
	return "exam_attempts"
}

// ResultRelease maps the one-per-exam release record. The primary key is
// intentionally exposed as ID so QOR5 can use it as a standard resource.
type ResultRelease struct {
	ID          string    `gorm:"column:exam_id;primaryKey"`
	FinalizedBy string    `gorm:"column:finalized_by"`
	FinalizedAt time.Time `gorm:"column:finalized_at"`
	CreatedAt   time.Time `gorm:"column:created_at"`
}

func (ResultRelease) TableName() string {
	return "result_releases"
}

// AuditEvent is the existing immutable audit history. Metadata remains stored
// but is omitted from the UI until a structured redaction policy is added.
type AuditEvent struct {
	ID          string    `gorm:"column:id;primaryKey"`
	ActorID     *string   `gorm:"column:actor_id"`
	EventType   string    `gorm:"column:event_type"`
	SubjectType string    `gorm:"column:subject_type"`
	SubjectID   *string   `gorm:"column:subject_id"`
	RequestID   string    `gorm:"column:request_id"`
	SourceIP    string    `gorm:"column:source_ip"`
	CreatedAt   time.Time `gorm:"column:created_at"`
}

func (AuditEvent) TableName() string {
	return "audit_events"
}

func canonicalStaffAccount(account string) string {
	return strings.ToLower(strings.TrimSpace(account))
}

func validateStaffPassword(password string) error {
	if !utf8.ValidString(password) || utf8.RuneCountInString(password) < 12 || len(password) > 72 {
		return fmt.Errorf("password must contain 12 to 72 bytes")
	}

	letters := 0
	digits := 0
	for _, character := range password {
		if unicode.IsControl(character) || unicode.IsSpace(character) {
			return fmt.Errorf("password must not contain whitespace or control characters")
		}
		if unicode.IsLetter(character) {
			letters++
		}
		if unicode.IsDigit(character) {
			digits++
		}
	}
	if letters == 0 || digits == 0 {
		return fmt.Errorf("password must contain at least one letter and one digit")
	}
	return nil
}
