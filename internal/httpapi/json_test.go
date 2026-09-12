package httpapi

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type payload struct {
	Name string `json:"name"`
}

func TestDecodeJSONRejectsUnknownFields(t *testing.T) {
	request := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"name":"exam","unexpected":true}`))
	request.Header.Set("Content-Type", "application/json")
	var decoded payload
	if err := decodeJSON(request, &decoded); err == nil {
		t.Fatal("decodeJSON() error = nil, want unknown-field error")
	}
}

func TestDecodeJSONRejectsUnsupportedContentType(t *testing.T) {
	request := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"name":"exam"}`))
	request.Header.Set("Content-Type", "text/plain")
	var decoded payload
	if err := decodeJSON(request, &decoded); err == nil {
		t.Fatal("decodeJSON() error = nil, want content-type error")
	}
}
