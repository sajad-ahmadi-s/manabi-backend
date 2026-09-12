package httpapi

import "net/http"

// Error is the stable, client-safe error envelope.
type Error struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

type errorResponse struct {
	Error Error `json:"error"`
}

func writeError(responseWriter http.ResponseWriter, status int, code, message string) {
	writeJSON(responseWriter, status, errorResponse{
		Error: Error{Code: code, Message: message},
	})
}
