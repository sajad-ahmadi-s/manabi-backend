package httpapi

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/sajad-ahmadi-s/azmoon-saz-backend/internal/attempts"
	"github.com/sajad-ahmadi-s/azmoon-saz-backend/internal/auth"
)

func TestSaveAnswerRequiresBothMutationFields(t *testing.T) {
	handlers := attemptHandlers{repository: attemptRepositoryStub{}}
	request := httptest.NewRequest(
		http.MethodPut,
		"/v1/attempts/34b513c2-3c5e-4ac7-b822-d5df3409ad73/answers/1",
		strings.NewReader(`{"selected_option":0}`),
	)
	request.Header.Set("Content-Type", "application/json")
	request.SetPathValue("attemptID", "34b513c2-3c5e-4ac7-b822-d5df3409ad73")
	request.SetPathValue("questionNumber", "1")
	request = request.WithContext(context.WithValue(request.Context(), principalContextKey{}, auth.Account{
		ID:   "11c4dcef-a27f-4b21-bc02-9c39ad4d8888",
		Role: auth.RoleStudent,
	}))
	response := httptest.NewRecorder()

	handlers.saveAnswer(response, request)

	if response.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusBadRequest)
	}
	if code := responseErrorCode(t, response); code != "invalid_request" {
		t.Fatalf("error code = %q, want invalid_request", code)
	}
}

func TestWriteAttemptErrorMapsSafeResponses(t *testing.T) {
	testCases := []struct {
		name       string
		err        error
		subject    string
		wantStatus int
		wantCode   string
	}{
		{
			name:       "missing exam",
			err:        attempts.ErrNotFound,
			subject:    "exam",
			wantStatus: http.StatusNotFound,
			wantCode:   "exam_not_found",
		},
		{
			name:       "expired attempt",
			err:        attempts.ErrDeadlinePassed,
			subject:    "attempt",
			wantStatus: http.StatusConflict,
			wantCode:   "attempt_closed",
		},
		{
			name:       "stale answer revision",
			err:        attempts.ErrStaleRevision,
			subject:    "attempt",
			wantStatus: http.StatusConflict,
			wantCode:   "stale_revision",
		},
		{
			name:       "unexpected error",
			err:        errors.New("database unavailable"),
			subject:    "attempt",
			wantStatus: http.StatusInternalServerError,
			wantCode:   "internal_error",
		},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			response := httptest.NewRecorder()

			writeAttemptError(response, testCase.err, testCase.subject)

			if response.Code != testCase.wantStatus {
				t.Fatalf("status = %d, want %d", response.Code, testCase.wantStatus)
			}
			if code := responseErrorCode(t, response); code != testCase.wantCode {
				t.Fatalf("error code = %q, want %q", code, testCase.wantCode)
			}
		})
	}
}

func TestAttemptRouteIdentifierValidation(t *testing.T) {
	if validCanonicalUUID("not-a-uuid") {
		t.Fatal("validCanonicalUUID() = true, want false")
	}
	if !validCanonicalUUID("11c4dcef-a27f-4b21-bc02-9c39ad4d8888") {
		t.Fatal("validCanonicalUUID() = false, want true")
	}
	if validCanonicalUUID("11C4DCEF-A27F-4B21-BC02-9C39AD4D8888") {
		t.Fatal("validCanonicalUUID() accepted a non-canonical UUID")
	}
	if validExamSlug("too short") {
		t.Fatal("validExamSlug() accepted invalid characters and a short slug")
	}
	if !validExamSlug("h8JNYPmKazTxZWiu4QAn_3WGKQAPKnwt") {
		t.Fatal("validExamSlug() rejected a valid public slug")
	}
}

func TestBookletStreamsAnAuthorizedPrivatePDF(t *testing.T) {
	handlers := attemptHandlers{
		repository: bookletRepositoryStub{},
		fileStore:  fileStoreStub{content: "%PDF-1.7\n"},
	}
	request := httptest.NewRequest(http.MethodGet, "/v1/attempts/34b513c2-3c5e-4ac7-b822-d5df3409ad73/booklet", nil)
	request.SetPathValue("attemptID", "34b513c2-3c5e-4ac7-b822-d5df3409ad73")
	request = request.WithContext(context.WithValue(request.Context(), principalContextKey{}, auth.Account{
		ID:   "11c4dcef-a27f-4b21-bc02-9c39ad4d8888",
		Role: auth.RoleStudent,
	}))
	response := httptest.NewRecorder()

	handlers.booklet(response, request)

	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusOK)
	}
	if got := response.Header().Get("Cache-Control"); got != "private, no-store" {
		t.Fatalf("Cache-Control = %q, want private, no-store", got)
	}
	if got := response.Header().Get("Content-Type"); got != "application/pdf" {
		t.Fatalf("Content-Type = %q, want application/pdf", got)
	}
	if body := response.Body.String(); body != "%PDF-1.7\n" {
		t.Fatalf("body = %q, want PDF body", body)
	}
}

func responseErrorCode(t *testing.T, response *httptest.ResponseRecorder) string {
	t.Helper()
	var payload struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	if err := json.NewDecoder(response.Body).Decode(&payload); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	return payload.Error.Code
}

type attemptRepositoryStub struct{}

func (attemptRepositoryStub) ResolveExamLink(context.Context, string) (attempts.ExamLink, error) {
	return attempts.ExamLink{}, nil
}

func (attemptRepositoryStub) ListForStudent(context.Context, string) ([]attempts.Summary, error) {
	return nil, nil
}

func (attemptRepositoryStub) StartOrRestore(context.Context, string, string, string, auth.RequestMeta) (attempts.Attempt, error) {
	return attempts.Attempt{}, nil
}

func (attemptRepositoryStub) Get(context.Context, string, string) (attempts.Attempt, error) {
	return attempts.Attempt{}, nil
}

func (attemptRepositoryStub) OpenBooklet(context.Context, string, string, auth.RequestMeta) (attempts.Booklet, error) {
	return attempts.Booklet{}, nil
}

func (attemptRepositoryStub) SaveAnswer(context.Context, string, string, int, int, int, auth.RequestMeta) (attempts.Attempt, error) {
	return attempts.Attempt{}, nil
}

func (attemptRepositoryStub) Submit(context.Context, string, string, auth.RequestMeta) (attempts.Attempt, error) {
	return attempts.Attempt{}, nil
}

type bookletRepositoryStub struct{ attemptRepositoryStub }

func (bookletRepositoryStub) OpenBooklet(context.Context, string, string, auth.RequestMeta) (attempts.Booklet, error) {
	return attempts.Booklet{
		ObjectKey:    "booklets/attempt.pdf",
		OriginalName: "attempt.pdf",
		MediaType:    "application/pdf",
		ByteSize:     int64(len("%PDF-1.7\n")),
	}, nil
}

type fileStoreStub struct {
	content string
}

func (fileStoreStub) Put(context.Context, string, io.Reader, int64) ([sha256.Size]byte, int64, error) {
	return [sha256.Size]byte{}, 0, nil
}

func (stub fileStoreStub) Open(context.Context, string) (io.ReadCloser, error) {
	return io.NopCloser(strings.NewReader(stub.content)), nil
}

func (fileStoreStub) Delete(context.Context, string) error { return nil }
