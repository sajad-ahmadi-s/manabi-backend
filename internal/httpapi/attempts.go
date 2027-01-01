package httpapi

import (
	"errors"
	"io"
	"mime"
	"net/http"
	"strconv"
	"strings"

	"github.com/google/uuid"

	"github.com/sajad-ahmadi-s/manabi-backend/internal/attempts"
	"github.com/sajad-ahmadi-s/manabi-backend/internal/auth"
	"github.com/sajad-ahmadi-s/manabi-backend/internal/files"
)

type attemptHandlers struct {
	repository attempts.Repository
	fileStore  files.Store
}

func (handlers attemptHandlers) listForStudent(responseWriter http.ResponseWriter, request *http.Request) {
	student, ok := requireStudent(responseWriter, request)
	if !ok {
		return
	}
	items, err := handlers.repository.ListForStudent(request.Context(), student.ID)
	if err != nil {
		writeError(responseWriter, http.StatusInternalServerError, "internal_error", "An unexpected error occurred.")
		return
	}
	writeJSON(responseWriter, http.StatusOK, map[string]any{"items": items})
}

type saveAnswerRequest struct {
	SelectedOption   *int `json:"selected_option"`
	ExpectedRevision *int `json:"expected_revision"`
}

func (handlers attemptHandlers) resolveExamLink(responseWriter http.ResponseWriter, request *http.Request) {
	if _, ok := requireStudent(responseWriter, request); !ok {
		return
	}
	slug := strings.TrimSpace(request.PathValue("slug"))
	if !validExamSlug(slug) {
		writeError(responseWriter, http.StatusNotFound, "exam_not_found", "The requested exam was not found.")
		return
	}
	exam, err := handlers.repository.ResolveExamLink(request.Context(), slug)
	if err != nil {
		writeAttemptError(responseWriter, err, "exam")
		return
	}
	writeJSON(responseWriter, http.StatusOK, exam)
}

func (handlers attemptHandlers) startOrRestore(responseWriter http.ResponseWriter, request *http.Request) {
	student, ok := requireStudent(responseWriter, request)
	if !ok {
		return
	}
	if !validCanonicalUUID(request.PathValue("examID")) {
		writeError(responseWriter, http.StatusNotFound, "exam_not_found", "The requested exam was not found.")
		return
	}
	mode := request.URL.Query().Get("mode")
	if mode == "" {
		mode = "main"
	}
	if mode != "main" && mode != "practice" {
		writeError(responseWriter, http.StatusBadRequest, "invalid_request", "The attempt mode is invalid.")
		return
	}
	attempt, err := handlers.repository.StartOrRestore(
		request.Context(),
		student.ID,
		request.PathValue("examID"),
		mode,
		requestMetadata(request),
	)
	if mode == "practice" && errors.Is(err, attempts.ErrQuotaExceeded) {
		writeError(responseWriter, http.StatusConflict, "participant_quota_exceeded", "No more practice attempts are available for this exam.")
		return
	}
	if err != nil {
		writeAttemptError(responseWriter, err, "exam")
		return
	}
	writeJSON(responseWriter, http.StatusOK, attempt)
}

func (handlers attemptHandlers) get(responseWriter http.ResponseWriter, request *http.Request) {
	student, ok := requireStudent(responseWriter, request)
	if !ok {
		return
	}
	if !validCanonicalUUID(request.PathValue("attemptID")) {
		writeError(responseWriter, http.StatusNotFound, "attempt_not_found", "The requested attempt was not found.")
		return
	}
	attempt, err := handlers.repository.Get(request.Context(), student.ID, request.PathValue("attemptID"))
	if err != nil {
		writeAttemptError(responseWriter, err, "attempt")
		return
	}
	writeJSON(responseWriter, http.StatusOK, attempt)
}

func (handlers attemptHandlers) booklet(responseWriter http.ResponseWriter, request *http.Request) {
	student, ok := requireStudent(responseWriter, request)
	if !ok {
		return
	}
	attemptID := request.PathValue("attemptID")
	if !validCanonicalUUID(attemptID) {
		writeError(responseWriter, http.StatusNotFound, "attempt_not_found", "The requested attempt was not found.")
		return
	}
	if handlers.fileStore == nil {
		writeError(responseWriter, http.StatusServiceUnavailable, "dependency_unavailable", "A required dependency is unavailable.")
		return
	}
	booklet, err := handlers.repository.OpenBooklet(
		request.Context(),
		student.ID,
		attemptID,
		requestMetadata(request),
	)
	if err != nil {
		writeAttemptError(responseWriter, err, "attempt")
		return
	}
	content, err := handlers.fileStore.Open(request.Context(), booklet.ObjectKey)
	if err != nil {
		writeError(responseWriter, http.StatusInternalServerError, "booklet_unavailable", "The booklet is currently unavailable.")
		return
	}
	defer func() { _ = content.Close() }()

	responseWriter.Header().Set("Cache-Control", "private, no-store")
	responseWriter.Header().Set("Content-Type", booklet.MediaType)
	responseWriter.Header().Set("Content-Disposition", mime.FormatMediaType("inline", map[string]string{"filename": booklet.OriginalName}))
	responseWriter.Header().Set("Content-Length", strconv.FormatInt(booklet.ByteSize, 10))
	responseWriter.Header().Set("X-Content-Type-Options", "nosniff")
	_, _ = io.Copy(responseWriter, io.LimitReader(content, booklet.ByteSize))
}

func (handlers attemptHandlers) saveAnswer(responseWriter http.ResponseWriter, request *http.Request) {
	student, ok := requireStudent(responseWriter, request)
	if !ok {
		return
	}
	if !validCanonicalUUID(request.PathValue("attemptID")) {
		writeError(responseWriter, http.StatusNotFound, "attempt_not_found", "The requested attempt was not found.")
		return
	}
	questionNumber, err := strconv.Atoi(request.PathValue("questionNumber"))
	if err != nil || questionNumber <= 0 {
		writeError(responseWriter, http.StatusBadRequest, "invalid_answer", "The answer is invalid.")
		return
	}
	var body saveAnswerRequest
	if err := decodeJSON(request, &body); err != nil {
		writeError(responseWriter, http.StatusBadRequest, "invalid_request", "The request body is invalid.")
		return
	}
	if body.SelectedOption == nil || body.ExpectedRevision == nil {
		writeError(responseWriter, http.StatusBadRequest, "invalid_request", "The request body is invalid.")
		return
	}
	attempt, err := handlers.repository.SaveAnswer(
		request.Context(),
		student.ID,
		request.PathValue("attemptID"),
		questionNumber,
		*body.SelectedOption,
		*body.ExpectedRevision,
		requestMetadata(request),
	)
	if err != nil {
		writeAttemptError(responseWriter, err, "attempt")
		return
	}
	writeJSON(responseWriter, http.StatusOK, attempt)
}

func (handlers attemptHandlers) submit(responseWriter http.ResponseWriter, request *http.Request) {
	student, ok := requireStudent(responseWriter, request)
	if !ok {
		return
	}
	if !validCanonicalUUID(request.PathValue("attemptID")) {
		writeError(responseWriter, http.StatusNotFound, "attempt_not_found", "The requested attempt was not found.")
		return
	}
	revision, err := strconv.Atoi(request.URL.Query().Get("expected_revision"))
	if err != nil || revision < 0 {
		writeError(responseWriter, http.StatusBadRequest, "invalid_request", "A valid expected revision is required.")
		return
	}
	attempt, err := handlers.repository.Submit(
		request.Context(),
		student.ID,
		request.PathValue("attemptID"),
		requestMetadata(request),
		revision,
	)
	if err != nil {
		writeAttemptError(responseWriter, err, "attempt")
		return
	}
	writeJSON(responseWriter, http.StatusOK, attempt)
}

func requireStudent(responseWriter http.ResponseWriter, request *http.Request) (auth.Account, bool) {
	account, ok := currentAccount(request.Context())
	if !ok {
		writeError(responseWriter, http.StatusUnauthorized, "invalid_session", "Authentication is required.")
		return auth.Account{}, false
	}
	if account.Role != auth.RoleStudent {
		writeError(responseWriter, http.StatusForbidden, "access_denied", "Student access is required.")
		return auth.Account{}, false
	}
	return account, true
}

func writeAttemptError(responseWriter http.ResponseWriter, err error, subject string) {
	switch {
	case errors.Is(err, attempts.ErrNotFound), errors.Is(err, attempts.ErrAccessDenied):
		code := subject + "_not_found"
		message := "The requested " + subject + " was not found."
		writeError(responseWriter, http.StatusNotFound, code, message)
	case errors.Is(err, attempts.ErrNotOpen):
		writeError(responseWriter, http.StatusConflict, "exam_not_open", "The exam is not currently open.")
	case errors.Is(err, attempts.ErrUnsupportedExam):
		writeError(responseWriter, http.StatusConflict, "unsupported_exam", "This exam is not available in the current flow.")
	case errors.Is(err, attempts.ErrQuotaExceeded):
		writeError(responseWriter, http.StatusConflict, "participant_quota_exceeded", "The organizer participant quota has been reached.")
	case errors.Is(err, attempts.ErrInvalidAnswer):
		writeError(responseWriter, http.StatusBadRequest, "invalid_answer", "The answer is invalid.")
	case errors.Is(err, attempts.ErrStaleRevision):
		writeError(responseWriter, http.StatusConflict, "stale_revision", "The attempt changed in another session. Reload and try again.")
	case errors.Is(err, attempts.ErrDeadlinePassed), errors.Is(err, attempts.ErrNotWritable):
		writeError(responseWriter, http.StatusConflict, "attempt_closed", "The attempt can no longer be changed.")
	default:
		writeError(responseWriter, http.StatusInternalServerError, "internal_error", "An unexpected error occurred.")
	}
}

func validCanonicalUUID(value string) bool {
	identifier, err := uuid.Parse(value)
	return err == nil && identifier.String() == value
}

func validExamSlug(value string) bool {
	if len(value) < 16 || len(value) > 96 {
		return false
	}
	for _, character := range value {
		if (character < 'a' || character > 'z') &&
			(character < 'A' || character > 'Z') &&
			(character < '0' || character > '9') &&
			character != '_' && character != '-' {
			return false
		}
	}
	return true
}
