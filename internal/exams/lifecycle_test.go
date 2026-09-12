package exams

import (
	"errors"
	"testing"
	"time"
)

func TestValidatePublicationRequiresCompleteObjectiveKey(t *testing.T) {
	now := time.Date(2026, time.September, 11, 12, 0, 0, 0, time.UTC)
	publication := Publication{
		Type:                    TypeMultipleChoice,
		QuestionCount:           10,
		OpensAt:                 now.Add(time.Hour),
		ClosesAt:                now.Add(2 * time.Hour),
		Duration:                45 * time.Minute,
		BookletVerified:         true,
		AnswerKeyQuestionCount:  9,
		NegativeMarkDenominator: 1,
	}
	if err := ValidatePublication(publication, now); !errors.Is(err, ErrInvalidExam) {
		t.Fatalf("ValidatePublication() error = %v, want ErrInvalidExam", err)
	}
}

func TestEffectiveLifecycleUsesServerTime(t *testing.T) {
	base := time.Date(2026, time.September, 11, 12, 0, 0, 0, time.UTC)
	for _, testCase := range []struct {
		name string
		now  time.Time
		want Lifecycle
	}{
		{name: "before opening", now: base, want: LifecycleScheduled},
		{name: "at opening", now: base.Add(time.Hour), want: LifecycleActive},
		{name: "at closing", now: base.Add(2 * time.Hour), want: LifecycleClosed},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			actual, err := EffectiveLifecycle(LifecycleScheduled, base.Add(time.Hour), base.Add(2*time.Hour), testCase.now)
			if err != nil || actual != testCase.want {
				t.Fatalf("EffectiveLifecycle() = (%q, %v), want (%q, nil)", actual, err, testCase.want)
			}
		})
	}
}
