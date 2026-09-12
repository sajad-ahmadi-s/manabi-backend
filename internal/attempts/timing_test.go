package attempts

import (
	"errors"
	"testing"
	"time"
)

func TestDeadlineAtShortensLateStartAtExamClose(t *testing.T) {
	opensAt := time.Date(2026, time.September, 11, 12, 0, 0, 0, time.UTC)
	closesAt := opensAt.Add(time.Hour)
	deadline, err := DeadlineAt(opensAt, closesAt, opensAt.Add(45*time.Minute), 30*time.Minute)
	if err != nil || !deadline.Equal(closesAt) {
		t.Fatalf("DeadlineAt() = (%s, %v), want (%s, nil)", deadline, err, closesAt)
	}
}

func TestCanWriteRejectsExactDeadline(t *testing.T) {
	deadline := time.Date(2026, time.September, 11, 12, 0, 0, 0, time.UTC)
	if err := CanWrite(StatusInProgress, deadline, deadline); !errors.Is(err, ErrDeadlinePassed) {
		t.Fatalf("CanWrite() error = %v, want ErrDeadlinePassed", err)
	}
}

func TestNextRevisionRejectsStaleTab(t *testing.T) {
	if _, err := NextRevision(4, 3); !errors.Is(err, ErrStaleRevision) {
		t.Fatalf("NextRevision() error = %v, want ErrStaleRevision", err)
	}
}
