package httpapi

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

type readinessStub struct {
	err error
}

func (stub readinessStub) Ping(context.Context) error {
	return stub.err
}

func TestHealthDoesNotRequireDatabase(t *testing.T) {
	router := NewRouter(Dependencies{
		Readiness:             readinessStub{err: errors.New("unavailable")},
		Logger:                slog.New(slog.NewTextHandler(io.Discard, nil)),
		RequestTimeout:        time.Second,
		MaxConcurrentRequests: 1,
	})

	request := httptest.NewRequest(http.MethodGet, "/healthz", nil)
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)

	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusOK)
	}
	if response.Header().Get("X-Request-ID") == "" {
		t.Fatal("missing X-Request-ID")
	}
}

func TestReadyFailsWhenDependencyFails(t *testing.T) {
	router := NewRouter(Dependencies{Readiness: readinessStub{err: errors.New("unavailable")}})
	request := httptest.NewRequest(http.MethodGet, "/readyz", nil)
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)

	if response.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusServiceUnavailable)
	}
}

func TestCORSRejectsUnknownOrigin(t *testing.T) {
	router := NewRouter(Dependencies{
		Readiness:      readinessStub{},
		AllowedOrigins: []string{"https://app.example.com"},
	})
	request := httptest.NewRequest(http.MethodGet, "/healthz", nil)
	request.Header.Set("Origin", "https://attacker.example.com")
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)

	if response.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusForbidden)
	}
}

func TestMetricsExposeRequestCounters(t *testing.T) {
	router := NewRouter(Dependencies{Readiness: readinessStub{}})
	for range 2 {
		request := httptest.NewRequest(http.MethodGet, "/healthz", nil)
		response := httptest.NewRecorder()
		router.ServeHTTP(response, request)
	}
	request := httptest.NewRequest(http.MethodGet, "/metrics", nil)
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("metrics status = %d, want %d", response.Code, http.StatusOK)
	}
	if response.Header().Get("Content-Type") != "text/plain; version=0.0.4; charset=utf-8" {
		t.Fatalf("metrics content type = %q", response.Header().Get("Content-Type"))
	}
	if !strings.Contains(response.Body.String(), "azmoonsaz_http_requests_total") {
		t.Fatalf("metrics body = %q", response.Body.String())
	}
}
