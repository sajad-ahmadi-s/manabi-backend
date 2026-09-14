package httpapi

import (
	"encoding/csv"
	"errors"
	"net/http"
	"strconv"

	"github.com/sajad-ahmadi-s/azmoon-saz-backend/internal/results"
)

type resultHandlers struct {
	repository results.Repository
}

func (handlers resultHandlers) listForOrganizer(responseWriter http.ResponseWriter, request *http.Request) {
	organizer, ok := requireOrganizer(responseWriter, request)
	if !ok {
		return
	}
	examID := request.PathValue("examID")
	if !validCanonicalUUID(examID) {
		writeError(responseWriter, http.StatusNotFound, "exam_not_found", "The requested exam was not found.")
		return
	}
	response, err := handlers.repository.ListForOrganizer(request.Context(), organizer.ID, examID)
	if err != nil {
		writeResultError(responseWriter, err, "exam")
		return
	}
	writeJSON(responseWriter, http.StatusOK, response)
}

func (handlers resultHandlers) release(responseWriter http.ResponseWriter, request *http.Request) {
	organizer, ok := requireOrganizer(responseWriter, request)
	if !ok {
		return
	}
	examID := request.PathValue("examID")
	if !validCanonicalUUID(examID) {
		writeError(responseWriter, http.StatusNotFound, "exam_not_found", "The requested exam was not found.")
		return
	}
	response, err := handlers.repository.Release(request.Context(), organizer.ID, examID, requestMetadata(request))
	if err != nil {
		writeResultError(responseWriter, err, "exam")
		return
	}
	writeJSON(responseWriter, http.StatusOK, response)
}

func (handlers resultHandlers) exportCSV(responseWriter http.ResponseWriter, request *http.Request) {
	organizer, ok := requireOrganizer(responseWriter, request)
	if !ok {
		return
	}
	examID := request.PathValue("examID")
	if !validCanonicalUUID(examID) {
		writeError(responseWriter, http.StatusNotFound, "exam_not_found", "The requested exam was not found.")
		return
	}
	result, err := handlers.repository.ListForOrganizer(request.Context(), organizer.ID, examID)
	if err != nil {
		writeResultError(responseWriter, err, "exam")
		return
	}
	format := request.URL.Query().Get("format")
	if format == "xlsx" {
		content, err := results.RenderXLSX(result)
		if err != nil {
			writeError(responseWriter, http.StatusInternalServerError, "export_failed", "The result export could not be generated.")
			return
		}
		responseWriter.Header().Set("Content-Type", "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet")
		responseWriter.Header().Set("Content-Disposition", `attachment; filename="exam-results.xlsx"`)
		responseWriter.Header().Set("Cache-Control", "private, no-store")
		_, _ = responseWriter.Write(content)
		return
	}
	if format == "pdf" {
		content, err := results.RenderPDF(result)
		if err != nil {
			writeError(responseWriter, http.StatusInternalServerError, "export_failed", "The result export could not be generated.")
			return
		}
		responseWriter.Header().Set("Content-Type", "application/pdf")
		responseWriter.Header().Set("Content-Disposition", `attachment; filename="exam-results.pdf"`)
		responseWriter.Header().Set("Cache-Control", "private, no-store")
		_, _ = responseWriter.Write(content)
		return
	}
	responseWriter.Header().Set("Content-Type", "text/csv; charset=utf-8")
	responseWriter.Header().Set("Content-Disposition", `attachment; filename="exam-results.csv"`)
	responseWriter.Header().Set("Cache-Control", "private, no-store")
	writer := csv.NewWriter(responseWriter)
	if err := writer.Write([]string{"student_id", "student_name", "score", "max_score", "percentage", "correct", "wrong", "unanswered", "rank"}); err != nil {
		return
	}
	for _, attempt := range result.Attempts {
		if err := writer.Write([]string{
			attempt.StudentID,
			attempt.StudentDisplayName,
			attempt.Score,
			attempt.MaxScore,
			attempt.Percentage,
			strconv.Itoa(attempt.CorrectCount),
			strconv.Itoa(attempt.WrongCount),
			strconv.Itoa(attempt.UnansweredCount),
			strconv.Itoa(attempt.Rank),
		}); err != nil {
			return
		}
	}
	writer.Flush()
}

func (handlers resultHandlers) getForStudent(responseWriter http.ResponseWriter, request *http.Request) {
	student, ok := requireStudent(responseWriter, request)
	if !ok {
		return
	}
	attemptID := request.PathValue("attemptID")
	if !validCanonicalUUID(attemptID) {
		writeError(responseWriter, http.StatusNotFound, "attempt_not_found", "The requested attempt was not found.")
		return
	}
	response, err := handlers.repository.GetForStudent(request.Context(), student.ID, attemptID)
	if err != nil {
		writeResultError(responseWriter, err, "attempt")
		return
	}
	writeJSON(responseWriter, http.StatusOK, response)
}

func writeResultError(responseWriter http.ResponseWriter, err error, subject string) {
	switch {
	case errors.Is(err, results.ErrNotFound):
		writeError(responseWriter, http.StatusNotFound, subject+"_not_found", "The requested "+subject+" was not found.")
	case errors.Is(err, results.ErrPending):
		writeError(responseWriter, http.StatusConflict, "results_pending", "The result has not been released yet.")
	case errors.Is(err, results.ErrUnsupportedExam):
		writeError(responseWriter, http.StatusConflict, "unsupported_exam", "This exam is not available in the current flow.")
	case errors.Is(err, results.ErrNotReady):
		writeError(responseWriter, http.StatusConflict, "results_not_ready", "The results are not ready for this action.")
	default:
		writeError(responseWriter, http.StatusInternalServerError, "internal_error", "An unexpected error occurred.")
	}
}
