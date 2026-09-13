package httpapi

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"math/big"
	"mime"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/google/uuid"

	"github.com/sajad-ahmadi-s/azmoon-saz-backend/internal/auth"
	"github.com/sajad-ahmadi-s/azmoon-saz-backend/internal/descriptive"
	"github.com/sajad-ahmadi-s/azmoon-saz-backend/internal/files"
)

type descriptiveHandlers struct {
	repository descriptive.Repository
	fileStore  files.Store
}

func (handlers descriptiveHandlers) uploadImage(w http.ResponseWriter, r *http.Request) {
	student, ok := requireStudent(w, r)
	if !ok || !validCanonicalUUID(r.PathValue("attemptID")) {
		if ok {
			writeError(w, http.StatusNotFound, "attempt_not_found", "The requested attempt was not found.")
		}
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, descriptive.MaximumImageBytes+1)
	if err := r.ParseMultipartForm(1 << 20); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_image", "The answer image is invalid or too large.")
		return
	}
	file, header, err := r.FormFile("image")
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_image", "An answer image is required.")
		return
	}
	defer func() { _ = file.Close() }()
	content, err := io.ReadAll(io.LimitReader(file, descriptive.MaximumImageBytes+1))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_image", "The answer image could not be read.")
		return
	}
	mediaType := strings.ToLower(strings.TrimSpace(header.Header.Get("Content-Type")))
	if parsed, _, parseErr := mime.ParseMediaType(mediaType); parseErr == nil {
		mediaType = parsed
	}
	if err := descriptive.ValidateImage(content, mediaType, 0, 0); err != nil {
		writeDescriptiveError(w, err)
		return
	}
	originalName, err := safeImageName(header.Filename)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_image", "The answer image file name is invalid.")
		return
	}
	objectKey := "descriptive/" + r.PathValue("attemptID") + "/" + uuid.NewString() + filepath.Ext(originalName)
	checksum, byteSize, err := handlers.fileStore.Put(r.Context(), objectKey, bytes.NewReader(content), descriptive.MaximumImageBytes)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "upload_failed", "The answer image could not be stored.")
		return
	}
	attached := false
	defer func() {
		if !attached {
			_ = handlers.fileStore.Delete(r.Context(), objectKey)
		}
	}()
	image, err := handlers.repository.AddImage(r.Context(), student.ID, r.PathValue("attemptID"), descriptive.ImageInput{ObjectKey: objectKey, OriginalName: originalName, MediaType: mediaType, ByteSize: byteSize, Checksum: checksum}, requestMetadata(r))
	if err != nil {
		writeDescriptiveError(w, err)
		return
	}
	attached = true
	writeJSON(w, http.StatusCreated, image)
}

func (handlers descriptiveHandlers) removeImage(w http.ResponseWriter, r *http.Request) {
	student, ok := requireStudent(w, r)
	if !ok {
		return
	}
	if !validCanonicalUUID(r.PathValue("attemptID")) || !validCanonicalUUID(r.PathValue("imageID")) {
		writeError(w, http.StatusNotFound, "image_not_found", "The requested image was not found.")
		return
	}
	image, err := handlers.repository.RemoveImage(r.Context(), student.ID, r.PathValue("attemptID"), r.PathValue("imageID"), requestMetadata(r))
	if err != nil {
		writeDescriptiveError(w, err)
		return
	}
	if err := handlers.fileStore.Delete(r.Context(), image.ObjectKey); err != nil {
		writeError(w, http.StatusInternalServerError, "cleanup_failed", "The answer image was removed from the attempt but storage cleanup failed.")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (handlers descriptiveHandlers) finalize(w http.ResponseWriter, r *http.Request) {
	student, ok := requireStudent(w, r)
	if !ok {
		return
	}
	if !validCanonicalUUID(r.PathValue("attemptID")) {
		writeError(w, http.StatusNotFound, "attempt_not_found", "The requested attempt was not found.")
		return
	}
	attempt, err := handlers.repository.Finalize(r.Context(), student.ID, r.PathValue("attemptID"), requestMetadata(r))
	if err != nil {
		writeDescriptiveError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, attempt)
}

func (handlers descriptiveHandlers) listForOrganizer(w http.ResponseWriter, r *http.Request) {
	organizer, ok := requireOrganizer(w, r)
	if !ok {
		return
	}
	if !validCanonicalUUID(r.PathValue("examID")) {
		writeError(w, http.StatusNotFound, "exam_not_found", "The requested exam was not found.")
		return
	}
	items, err := handlers.repository.ListForOrganizer(r.Context(), organizer.ID, r.PathValue("examID"))
	if err != nil {
		writeDescriptiveError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (handlers descriptiveHandlers) openImage(w http.ResponseWriter, r *http.Request) {
	account, ok := currentAccount(r.Context())
	if !ok {
		writeError(w, http.StatusUnauthorized, "invalid_session", "Authentication is required.")
		return
	}
	if account.Role != auth.RoleStudent && account.Role != auth.RoleOrganizer {
		writeError(w, http.StatusForbidden, "access_denied", "Access is denied.")
		return
	}
	if !validCanonicalUUID(r.PathValue("attemptID")) || !validCanonicalUUID(r.PathValue("imageID")) {
		writeError(w, http.StatusNotFound, "image_not_found", "The requested image was not found.")
		return
	}
	image, err := handlers.repository.OpenImage(r.Context(), account.ID, account.Role, r.PathValue("attemptID"), r.PathValue("imageID"))
	if err != nil {
		writeDescriptiveError(w, err)
		return
	}
	content, err := handlers.fileStore.Open(r.Context(), image.ObjectKey)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "image_unavailable", "The answer image is currently unavailable.")
		return
	}
	defer func() { _ = content.Close() }()
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("Content-Type", image.MediaType)
	w.Header().Set("Content-Disposition", mime.FormatMediaType("inline", map[string]string{"filename": image.OriginalName}))
	w.Header().Set("Content-Length", strconv.FormatInt(image.ByteSize, 10))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	_, _ = io.Copy(w, io.LimitReader(content, image.ByteSize))
}

func (handlers descriptiveHandlers) listForStudent(w http.ResponseWriter, r *http.Request) {
	student, ok := requireStudent(w, r)
	if !ok {
		return
	}
	if !validCanonicalUUID(r.PathValue("attemptID")) {
		writeError(w, http.StatusNotFound, "attempt_not_found", "The requested attempt was not found.")
		return
	}
	items, err := handlers.repository.ListForStudent(r.Context(), student.ID, r.PathValue("attemptID"))
	if err != nil {
		writeDescriptiveError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

type descriptiveMarkRequest struct {
	Score    *json.Number `json:"score"`
	Feedback string       `json:"feedback"`
}

func (handlers descriptiveHandlers) mark(w http.ResponseWriter, r *http.Request) {
	organizer, ok := requireOrganizer(w, r)
	if !ok {
		return
	}
	if !validCanonicalUUID(r.PathValue("attemptID")) {
		writeError(w, http.StatusNotFound, "attempt_not_found", "The requested attempt was not found.")
		return
	}
	var body descriptiveMarkRequest
	if err := decodeJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", "The request body is invalid.")
		return
	}
	var score *big.Rat
	if body.Score != nil {
		parsed, ok := new(big.Rat).SetString(body.Score.String())
		if !ok {
			writeError(w, http.StatusBadRequest, "invalid_mark", "The mark is invalid.")
			return
		}
		score = parsed
	}
	attempt, err := handlers.repository.Mark(r.Context(), organizer.ID, r.PathValue("attemptID"), descriptive.MarkInput{Score: score, Feedback: body.Feedback}, requestMetadata(r))
	if err != nil {
		writeDescriptiveError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, attempt)
}

func safeImageName(name string) (string, error) {
	name = filepath.Base(strings.TrimSpace(name))
	if name == "." || name == "" || len([]rune(name)) > 255 || strings.ContainsAny(name, "\r\n\x00") {
		return "", errors.New("invalid image file name")
	}
	ext := strings.ToLower(filepath.Ext(name))
	if ext != ".jpg" && ext != ".jpeg" && ext != ".png" && ext != ".webp" {
		return "", errors.New("unsupported image extension")
	}
	return name, nil
}

func writeDescriptiveError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, descriptive.ErrNotFound), errors.Is(err, descriptive.ErrAccessDenied):
		writeError(w, http.StatusNotFound, "resource_not_found", "The requested resource was not found.")
	case errors.Is(err, descriptive.ErrUnsupported):
		writeError(w, http.StatusConflict, "unsupported_exam", "This exam is not descriptive.")
	case errors.Is(err, descriptive.ErrDeadlinePassed), errors.Is(err, descriptive.ErrNotWritable):
		writeError(w, http.StatusConflict, "attempt_closed", "The attempt can no longer be changed.")
	case errors.Is(err, descriptive.ErrNoImages):
		writeError(w, http.StatusBadRequest, "no_images", "At least one answer image is required.")
	case errors.Is(err, descriptive.ErrInvalidImage):
		writeError(w, http.StatusBadRequest, "invalid_image", "The answer image is invalid.")
	case errors.Is(err, descriptive.ErrInvalidMark):
		writeError(w, http.StatusBadRequest, "invalid_mark", "The mark is invalid.")
	case errors.Is(err, descriptive.ErrNotReady):
		writeError(w, http.StatusConflict, "results_not_ready", "All descriptive attempts must be marked before results can be released.")
	default:
		writeError(w, http.StatusInternalServerError, "internal_error", "An unexpected error occurred.")
	}
}
