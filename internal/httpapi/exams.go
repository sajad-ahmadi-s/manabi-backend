package httpapi

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"mime"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/sajad-ahmadi-s/azmoon-saz-backend/internal/auth"
	"github.com/sajad-ahmadi-s/azmoon-saz-backend/internal/exams"
	"github.com/sajad-ahmadi-s/azmoon-saz-backend/internal/files"
)

type examHandlers struct {
	repository exams.Repository
	fileStore  files.Store
}

func (handlers examHandlers) uploadBooklet(responseWriter http.ResponseWriter, request *http.Request) {
	account, ok := requireOrganizer(responseWriter, request)
	if !ok {
		return
	}
	request.Body = http.MaxBytesReader(responseWriter, request.Body, files.MaximumPDFBytes+1<<20)
	if err := request.ParseMultipartForm(1 << 20); err != nil {
		writeError(responseWriter, http.StatusBadRequest, "invalid_upload", "The booklet upload is invalid or too large.")
		return
	}
	file, header, err := request.FormFile("booklet")
	if err != nil {
		writeError(responseWriter, http.StatusBadRequest, "invalid_upload", "A booklet file is required.")
		return
	}
	defer func() { _ = file.Close() }()
	content, err := io.ReadAll(io.LimitReader(file, files.MaximumPDFBytes+1))
	if err != nil {
		writeError(responseWriter, http.StatusBadRequest, "invalid_upload", "The booklet could not be read.")
		return
	}
	if err := files.ValidatePDF(content); err != nil {
		writeError(responseWriter, http.StatusBadRequest, "invalid_upload", "The booklet must be a PDF no larger than 25 MiB.")
		return
	}
	originalName, err := safePDFName(header.Filename)
	if err != nil {
		writeError(responseWriter, http.StatusBadRequest, "invalid_upload", "The booklet file name is invalid.")
		return
	}
	objectKey, err := newBookletObjectKey(request.PathValue("examID"))
	if err != nil {
		writeError(responseWriter, http.StatusInternalServerError, "internal_error", "An unexpected error occurred.")
		return
	}
	checksum, byteSize, err := handlers.fileStore.Put(request.Context(), objectKey, bytes.NewReader(content), files.MaximumPDFBytes)
	if err != nil {
		writeError(responseWriter, http.StatusInternalServerError, "upload_failed", "The booklet could not be stored.")
		return
	}
	attached := false
	defer func() {
		if !attached {
			_ = handlers.fileStore.Delete(request.Context(), objectKey)
		}
	}()
	fileID, err := handlers.repository.AttachBooklet(request.Context(), account.ID, request.PathValue("examID"), exams.BookletInput{ObjectKey: objectKey, OriginalName: originalName, ByteSize: byteSize, Checksum: checksum})
	if err != nil {
		writeExamError(responseWriter, err)
		return
	}
	attached = true
	writeJSON(responseWriter, http.StatusCreated, map[string]string{"file_id": fileID})
}

func safePDFName(name string) (string, error) {
	name = filepath.Base(strings.TrimSpace(name))
	if name == "." || name == "" || len([]rune(name)) > 255 || strings.ContainsAny(name, "\r\n\x00") || !strings.EqualFold(filepath.Ext(name), ".pdf") {
		return "", errors.New("invalid PDF file name")
	}
	return name, nil
}

func newBookletObjectKey(examID string) (string, error) {
	if examID == "" || strings.ContainsAny(examID, "/\\") {
		return "", errors.New("invalid exam ID")
	}
	random := make([]byte, 16)
	if _, err := rand.Read(random); err != nil {
		return "", err
	}
	return "booklets/" + examID + "/" + hex.EncodeToString(random) + ".pdf", nil
}

type createExamRequest struct {
	Title                   string     `json:"title"`
	Type                    exams.Type `json:"type"`
	QuestionCount           int        `json:"question_count"`
	OpensAt                 time.Time  `json:"opens_at"`
	ClosesAt                time.Time  `json:"closes_at"`
	DurationSeconds         int        `json:"duration_seconds"`
	NegativeMarkNumerator   int        `json:"negative_mark_numerator"`
	NegativeMarkDenominator int        `json:"negative_mark_denominator"`
	PracticeEnabled         bool       `json:"practice_enabled"`
	PracticeAttemptLimit    int        `json:"practice_attempt_limit"`
}

type answerKeyRequest struct {
	Answers map[string]int `json:"answers"`
}

func (handlers examHandlers) create(responseWriter http.ResponseWriter, request *http.Request) {
	account, ok := requireOrganizer(responseWriter, request)
	if !ok {
		return
	}
	var body createExamRequest
	if err := decodeJSON(request, &body); err != nil {
		writeError(responseWriter, http.StatusBadRequest, "invalid_request", "The request body is invalid.")
		return
	}
	exam, err := handlers.repository.CreateDraft(request.Context(), account.ID, exams.DraftInput{
		Title:                   body.Title,
		Type:                    body.Type,
		QuestionCount:           body.QuestionCount,
		OpensAt:                 body.OpensAt,
		ClosesAt:                body.ClosesAt,
		DurationSeconds:         body.DurationSeconds,
		NegativeMarkNumerator:   body.NegativeMarkNumerator,
		NegativeMarkDenominator: body.NegativeMarkDenominator,
		PracticeEnabled:         body.PracticeEnabled,
		PracticeAttemptLimit:    body.PracticeAttemptLimit,
	})
	if err != nil {
		writeExamError(responseWriter, err)
		return
	}
	writeJSON(responseWriter, http.StatusCreated, exam)
}

func (handlers examHandlers) list(responseWriter http.ResponseWriter, request *http.Request) {
	account, ok := requireOrganizer(responseWriter, request)
	if !ok {
		return
	}
	includeArchived := false
	if value := request.URL.Query().Get("include_archived"); value != "" {
		parsed, err := strconv.ParseBool(value)
		if err != nil {
			writeError(responseWriter, http.StatusBadRequest, "invalid_request", "The include_archived value is invalid.")
			return
		}
		includeArchived = parsed
	}
	items, err := handlers.repository.ListForOrganizer(request.Context(), account.ID, includeArchived)
	if err != nil {
		writeExamError(responseWriter, err)
		return
	}
	writeJSON(responseWriter, http.StatusOK, map[string]any{"items": items})
}

func (handlers examHandlers) get(responseWriter http.ResponseWriter, request *http.Request) {
	account, ok := requireOrganizer(responseWriter, request)
	if !ok {
		return
	}
	exam, err := handlers.repository.GetForOrganizer(request.Context(), account.ID, request.PathValue("examID"))
	if err != nil {
		writeExamError(responseWriter, err)
		return
	}
	writeJSON(responseWriter, http.StatusOK, exam)
}

func (handlers examHandlers) update(responseWriter http.ResponseWriter, request *http.Request) {
	account, ok := requireOrganizer(responseWriter, request)
	if !ok {
		return
	}
	var body createExamRequest
	if err := decodeJSON(request, &body); err != nil {
		writeError(responseWriter, http.StatusBadRequest, "invalid_request", "The request body is invalid.")
		return
	}
	exam, err := handlers.repository.UpdateDraft(request.Context(), account.ID, request.PathValue("examID"), draftInput(body))
	if err != nil {
		writeExamError(responseWriter, err)
		return
	}
	writeJSON(responseWriter, http.StatusOK, exam)
}

func (handlers examHandlers) replaceAnswerKey(responseWriter http.ResponseWriter, request *http.Request) {
	account, ok := requireOrganizer(responseWriter, request)
	if !ok {
		return
	}
	var body answerKeyRequest
	if err := decodeJSON(request, &body); err != nil {
		writeError(responseWriter, http.StatusBadRequest, "invalid_request", "The request body is invalid.")
		return
	}
	key := make(map[int]int, len(body.Answers))
	for question, option := range body.Answers {
		number, err := strconv.Atoi(question)
		if err != nil {
			writeError(responseWriter, http.StatusBadRequest, "invalid_request", "The answer key is invalid.")
			return
		}
		key[number] = option
	}
	if err := handlers.repository.ReplaceAnswerKey(request.Context(), account.ID, request.PathValue("examID"), key); err != nil {
		writeExamError(responseWriter, err)
		return
	}
	responseWriter.WriteHeader(http.StatusNoContent)
}

func (handlers examHandlers) readAnswerKey(responseWriter http.ResponseWriter, request *http.Request) {
	account, ok := requireOrganizer(responseWriter, request)
	if !ok {
		return
	}
	answers, err := handlers.repository.ReadAnswerKey(request.Context(), account.ID, request.PathValue("examID"))
	if err != nil {
		writeExamError(responseWriter, err)
		return
	}
	encoded := make(map[string]int, len(answers))
	for question, option := range answers {
		encoded[strconv.Itoa(question)] = option
	}
	writeJSON(responseWriter, http.StatusOK, map[string]map[string]int{"answers": encoded})
}

func (handlers examHandlers) booklet(responseWriter http.ResponseWriter, request *http.Request) {
	account, ok := requireOrganizer(responseWriter, request)
	if !ok {
		return
	}
	if handlers.fileStore == nil {
		writeError(responseWriter, http.StatusServiceUnavailable, "dependency_unavailable", "A required dependency is unavailable.")
		return
	}
	booklet, err := handlers.repository.OpenBooklet(request.Context(), account.ID, request.PathValue("examID"))
	if err != nil {
		writeExamError(responseWriter, err)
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

func (handlers examHandlers) publish(responseWriter http.ResponseWriter, request *http.Request) {
	account, ok := requireOrganizer(responseWriter, request)
	if !ok {
		return
	}
	exam, err := handlers.repository.Publish(request.Context(), account.ID, request.PathValue("examID"))
	if err != nil {
		writeExamError(responseWriter, err)
		return
	}
	writeJSON(responseWriter, http.StatusOK, exam)
}

func (handlers examHandlers) cancel(responseWriter http.ResponseWriter, request *http.Request) {
	account, ok := requireOrganizer(responseWriter, request)
	if !ok {
		return
	}
	if err := handlers.repository.Cancel(request.Context(), account.ID, request.PathValue("examID")); err != nil {
		writeExamError(responseWriter, err)
		return
	}
	responseWriter.WriteHeader(http.StatusNoContent)
}

func (handlers examHandlers) archive(responseWriter http.ResponseWriter, request *http.Request) {
	account, ok := requireOrganizer(responseWriter, request)
	if !ok {
		return
	}
	if err := handlers.repository.Archive(request.Context(), account.ID, request.PathValue("examID")); err != nil {
		writeExamError(responseWriter, err)
		return
	}
	responseWriter.WriteHeader(http.StatusNoContent)
}

func draftInput(body createExamRequest) exams.DraftInput {
	return exams.DraftInput{Title: strings.TrimSpace(body.Title), Type: body.Type, QuestionCount: body.QuestionCount, OpensAt: body.OpensAt, ClosesAt: body.ClosesAt, DurationSeconds: body.DurationSeconds, NegativeMarkNumerator: body.NegativeMarkNumerator, NegativeMarkDenominator: body.NegativeMarkDenominator, PracticeEnabled: body.PracticeEnabled, PracticeAttemptLimit: body.PracticeAttemptLimit}
}

func requireOrganizer(responseWriter http.ResponseWriter, request *http.Request) (auth.Account, bool) {
	account, ok := currentAccount(request.Context())
	if !ok {
		writeError(responseWriter, http.StatusUnauthorized, "invalid_session", "Authentication is required.")
		return auth.Account{}, false
	}
	if account.Role != auth.RoleOrganizer {
		writeError(responseWriter, http.StatusForbidden, "access_denied", "Organizer access is required.")
		return auth.Account{}, false
	}
	return account, true
}

func writeExamError(responseWriter http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, exams.ErrInvalidExam):
		writeError(responseWriter, http.StatusBadRequest, "invalid_exam", "The exam details are invalid.")
	case errors.Is(err, exams.ErrAccessDenied), errors.Is(err, exams.ErrNotFound):
		writeError(responseWriter, http.StatusNotFound, "exam_not_found", "The requested exam was not found.")
	case errors.Is(err, exams.ErrQuotaExceeded):
		writeError(responseWriter, http.StatusConflict, "quota_exceeded", "The organizer quota does not permit this action.")
	case errors.Is(err, exams.ErrNotReady), errors.Is(err, exams.ErrInvalidTransition), errors.Is(err, exams.ErrExamFrozen):
		writeError(responseWriter, http.StatusConflict, "invalid_exam_state", "The exam is not in a valid state for this action.")
	default:
		writeError(responseWriter, http.StatusInternalServerError, "internal_error", "An unexpected error occurred.")
	}
}
