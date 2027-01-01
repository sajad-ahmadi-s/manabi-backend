// Package exams owns organizer-facing lifecycle and publication rules.
package exams

import (
	"errors"
	"fmt"
	"time"
)

// Type identifies the answer format for an exam.
type Type string

const (
	TypeMultipleChoice Type = "multiple_choice"
	TypeDescriptive    Type = "descriptive"
)

// Lifecycle is persisted separately from an archive timestamp.
type Lifecycle string

const (
	LifecycleDraft     Lifecycle = "draft"
	LifecycleScheduled Lifecycle = "scheduled"
	LifecycleActive    Lifecycle = "active"
	LifecycleClosed    Lifecycle = "closed"
	LifecycleFinalized Lifecycle = "finalized"
	LifecycleCancelled Lifecycle = "cancelled"
)

var (
	ErrInvalidExam       = errors.New("invalid exam")
	ErrInvalidTransition = errors.New("invalid exam lifecycle transition")
	ErrExamFrozen        = errors.New("exam configuration is frozen")
)

// Publication is the complete state validated before a draft can be published.
type Publication struct {
	Type                    Type
	QuestionCount           int
	OpensAt                 time.Time
	ClosesAt                time.Time
	Duration                time.Duration
	BookletVerified         bool
	AnswerKeyQuestionCount  int
	NegativeMarkNumerator   int
	NegativeMarkDenominator int
	PracticeEnabled         bool
	PracticeAttemptLimit    int
}

// ValidatePublication rejects incomplete or incoherent server-side state.
func ValidatePublication(publication Publication, now time.Time) error {
	if publication.Type != TypeMultipleChoice && publication.Type != TypeDescriptive || publication.QuestionCount <= 0 || publication.QuestionCount > 1000 || !publication.BookletVerified || !publication.OpensAt.Before(publication.ClosesAt) || !publication.OpensAt.After(now) || publication.Duration <= 0 || publication.Duration > publication.ClosesAt.Sub(publication.OpensAt) {
		return ErrInvalidExam
	}
	if publication.NegativeMarkNumerator < 0 || publication.NegativeMarkDenominator <= 0 {
		return ErrInvalidExam
	}
	if publication.Type == TypeMultipleChoice && publication.AnswerKeyQuestionCount != publication.QuestionCount {
		return ErrInvalidExam
	}
	if publication.Type == TypeDescriptive && publication.AnswerKeyQuestionCount != 0 {
		return ErrInvalidExam
	}
	if publication.Type == TypeDescriptive && (publication.PracticeEnabled || publication.PracticeAttemptLimit != 0 || publication.NegativeMarkNumerator != 0) {
		return ErrInvalidExam
	}
	if publication.PracticeEnabled != (publication.PracticeAttemptLimit > 0) {
		return ErrInvalidExam
	}
	return nil
}

// EffectiveLifecycle derives time-driven access without relying on a delayed job.
func EffectiveLifecycle(stored Lifecycle, opensAt, closesAt, now time.Time) (Lifecycle, error) {
	switch stored {
	case LifecycleDraft, LifecycleCancelled, LifecycleFinalized:
		return stored, nil
	case LifecycleScheduled, LifecycleActive, LifecycleClosed:
		if !opensAt.Before(closesAt) {
			return "", fmt.Errorf("%w: invalid schedule", ErrInvalidExam)
		}
		if now.Before(opensAt) {
			return LifecycleScheduled, nil
		}
		if now.Before(closesAt) {
			return LifecycleActive, nil
		}
		return LifecycleClosed, nil
	default:
		return "", fmt.Errorf("%w: unknown lifecycle", ErrInvalidExam)
	}
}

// CanEdit reports whether organizer-controlled configuration can change.
func CanEdit(stored Lifecycle, opensAt, now time.Time) bool {
	return (stored == LifecycleDraft || stored == LifecycleScheduled) && now.Before(opensAt)
}

// CanCancel reports whether the MVP cancellation rule permits a cancellation.
func CanCancel(stored Lifecycle, opensAt, now time.Time) bool {
	return (stored == LifecycleDraft || stored == LifecycleScheduled) && now.Before(opensAt)
}

// CanFinalize reports whether a closed exam can atomically release results.
func CanFinalize(stored Lifecycle, closesAt, now time.Time, allEligibleAttemptsSettled bool) bool {
	return stored != LifecycleCancelled && stored != LifecycleFinalized && !now.Before(closesAt) && allEligibleAttemptsSettled
}
