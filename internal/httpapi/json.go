package httpapi

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"strings"
)

const maximumJSONBodyBytes = 1 << 20

func writeJSON(responseWriter http.ResponseWriter, status int, value any) {
	responseWriter.Header().Set("Content-Type", "application/json; charset=utf-8")
	responseWriter.Header().Set("X-Content-Type-Options", "nosniff")
	responseWriter.WriteHeader(status)
	if err := json.NewEncoder(responseWriter).Encode(value); err != nil {
		return
	}
}

func decodeJSON(request *http.Request, destination any) error {
	mediaType, _, err := mime.ParseMediaType(request.Header.Get("Content-Type"))
	if err != nil || mediaType != "application/json" {
		return fmt.Errorf("request content type must be application/json")
	}

	request.Body = http.MaxBytesReader(nil, request.Body, maximumJSONBodyBytes)
	decoder := json.NewDecoder(request.Body)
	decoder.DisallowUnknownFields()
	decoder.UseNumber()
	if err := decoder.Decode(destination); err != nil {
		return decodeError(err)
	}
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		if err == nil {
			return fmt.Errorf("request body must contain exactly one JSON value")
		}
		return decodeError(err)
	}
	return nil
}

func decodeError(err error) error {
	var syntaxError *json.SyntaxError
	var typeError *json.UnmarshalTypeError
	switch {
	case errors.As(err, &syntaxError):
		return fmt.Errorf("request body contains malformed JSON")
	case errors.As(err, &typeError):
		return fmt.Errorf("request body field %q has an invalid value", typeError.Field)
	case errors.Is(err, io.ErrUnexpectedEOF):
		return fmt.Errorf("request body contains malformed JSON")
	case errors.Is(err, io.EOF):
		return fmt.Errorf("request body must not be empty")
	case strings.Contains(err.Error(), "http: request body too large"):
		return fmt.Errorf("request body exceeds the maximum allowed size")
	default:
		return fmt.Errorf("request body is invalid")
	}
}
