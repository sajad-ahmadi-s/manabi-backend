// Package attempts owns server-authoritative attempt timing rules.
package attempts

import (
	"errors"
	"time"
)

// Status is independent from the exam lifecycle and HTTP request status.
type Status string

const (
	StatusInProgress Status = "in_progress"
	StatusSubmitted  Status = "submitted"
	StatusTimedOut   Status = "timed_out"
)

var (
	ErrNotOpen        = errors.New("exam is not open")
	ErrDeadlinePassed = errors.New("attempt deadline has passed")
	ErrNotWritable    = errors.New("attempt is not writable")
	ErrStaleRevision  = errors.New("attempt revision is stale")
)

// DeadlineAt calculates the immutable deadline for a newly started attempt.
func DeadlineAt(opensAt, closesAt, now time.Time, duration time.Duration) (time.Time, error) {
	if !opensAt.Before(closesAt) || duration <= 0 || now.Before(opensAt) || !now.Before(closesAt) {
		return time.Time{}, ErrNotOpen
	}
	deadline := now.Add(duration)
	if deadline.After(closesAt) {
		deadline = closesAt
	}
	if !now.Before(deadline) {
		return time.Time{}, ErrNotOpen
	}
	return deadline, nil
}

// CanWrite enforces the strict server-side deadline and state guard.
func CanWrite(status Status, deadlineAt, now time.Time) error {
	if status != StatusInProgress {
		return ErrNotWritable
	}
	if !now.Before(deadlineAt) {
		return ErrDeadlinePassed
	}
	return nil
}

// NextRevision rejects stale browser tabs before an answer upsert occurs.
func NextRevision(currentRevision, expectedRevision int) (int, error) {
	if expectedRevision != currentRevision || currentRevision < 0 {
		return 0, ErrStaleRevision
	}
	return currentRevision + 1, nil
}
