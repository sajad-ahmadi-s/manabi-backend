package httpapi

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/sajad-ahmadi-s/azmoon-saz-backend/internal/auth"
	"github.com/sajad-ahmadi-s/azmoon-saz-backend/internal/results"
)

func TestResultReleaseRequiresOrganizer(t *testing.T) {
	handlers := resultHandlers{repository: resultRepositoryStub{}}
	request := httptest.NewRequest(http.MethodPost, "/v1/exams/34b513c2-3c5e-4ac7-b822-d5df3409ad73/results/release", nil)
	request.SetPathValue("examID", "34b513c2-3c5e-4ac7-b822-d5df3409ad73")
	request = request.WithContext(context.WithValue(request.Context(), principalContextKey{}, auth.Account{
		ID:   "11c4dcef-a27f-4b21-bc02-9c39ad4d8888",
		Role: auth.RoleStudent,
	}))
	response := httptest.NewRecorder()

	handlers.release(response, request)

	if response.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusForbidden)
	}
	if code := responseErrorCode(t, response); code != "access_denied" {
		t.Fatalf("error code = %q, want access_denied", code)
	}
}

func TestStudentResultMapsPendingWithoutLeakingStorageError(t *testing.T) {
	handlers := resultHandlers{repository: resultRepositoryStub{studentError: results.ErrPending}}
	request := httptest.NewRequest(http.MethodGet, "/v1/attempts/34b513c2-3c5e-4ac7-b822-d5df3409ad73/result", nil)
	request.SetPathValue("attemptID", "34b513c2-3c5e-4ac7-b822-d5df3409ad73")
	request = request.WithContext(context.WithValue(request.Context(), principalContextKey{}, auth.Account{
		ID:   "11c4dcef-a27f-4b21-bc02-9c39ad4d8888",
		Role: auth.RoleStudent,
	}))
	response := httptest.NewRecorder()

	handlers.getForStudent(response, request)

	if response.Code != http.StatusConflict {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusConflict)
	}
	if code := responseErrorCode(t, response); code != "results_pending" {
		t.Fatalf("error code = %q, want results_pending", code)
	}
}

func TestWriteResultErrorMapsSafeResponses(t *testing.T) {
	testCases := []struct {
		name       string
		err        error
		subject    string
		wantStatus int
		wantCode   string
	}{
		{"not found", results.ErrNotFound, "attempt", http.StatusNotFound, "attempt_not_found"},
		{"not released", results.ErrPending, "attempt", http.StatusConflict, "results_pending"},
		{"not ready", results.ErrNotReady, "exam", http.StatusConflict, "results_not_ready"},
		{"internal", errors.New("database not available"), "exam", http.StatusInternalServerError, "internal_error"},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			response := httptest.NewRecorder()
			writeResultError(response, testCase.err, testCase.subject)
			if response.Code != testCase.wantStatus {
				t.Fatalf("status = %d, want %d", response.Code, testCase.wantStatus)
			}
			if code := responseErrorCode(t, response); code != testCase.wantCode {
				t.Fatalf("error code = %q, want %q", code, testCase.wantCode)
			}
		})
	}
}

type resultRepositoryStub struct {
	studentError error
}

func (stub resultRepositoryStub) ListForOrganizer(context.Context, string, string) (results.ExamResults, error) {
	return results.ExamResults{}, nil
}

func (stub resultRepositoryStub) Release(context.Context, string, string, auth.RequestMeta) (results.ExamResults, error) {
	return results.ExamResults{}, nil
}

func (stub resultRepositoryStub) GetForStudent(context.Context, string, string) (results.StudentResult, error) {
	if stub.studentError != nil {
		return results.StudentResult{}, stub.studentError
	}
	return results.StudentResult{FinalizedAt: time.Now()}, nil
}
