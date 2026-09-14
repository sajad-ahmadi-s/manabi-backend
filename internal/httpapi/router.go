// Package httpapi provides the versioned JSON HTTP transport.
package httpapi

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"github.com/sajad-ahmadi-s/azmoon-saz-backend/internal/attempts"
	"github.com/sajad-ahmadi-s/azmoon-saz-backend/internal/auth"
	"github.com/sajad-ahmadi-s/azmoon-saz-backend/internal/descriptive"
	"github.com/sajad-ahmadi-s/azmoon-saz-backend/internal/exams"
	"github.com/sajad-ahmadi-s/azmoon-saz-backend/internal/files"
	"github.com/sajad-ahmadi-s/azmoon-saz-backend/internal/results"
	"github.com/sajad-ahmadi-s/azmoon-saz-backend/internal/subscriptions"
)

// Readiness checks the dependencies needed to serve requests safely.
type Readiness interface {
	Ping(context.Context) error
}

// Dependencies are the explicitly injected transport dependencies.
type Dependencies struct {
	Readiness             Readiness
	Logger                *slog.Logger
	RequestTimeout        time.Duration
	MaxConcurrentRequests int
	AllowedOrigins        []string
	Authenticator         *auth.Authenticator
	SecureCookies         bool
	RefreshCookieSameSite string
	PasswordResetTokenTTL time.Duration
	Exams                 exams.Repository
	Attempts              attempts.Repository
	Results               results.Repository
	Descriptive           descriptive.Repository
	FileStore             files.Store
	Subscriptions         subscriptions.Repository
}

// NewRouter builds the complete HTTP handler tree.
func NewRouter(dependencies Dependencies) http.Handler {
	multiplexer := http.NewServeMux()
	metrics := newRequestMetrics()
	handlers := handlers{readiness: dependencies.Readiness}
	multiplexer.HandleFunc("GET /healthz", handlers.health)
	multiplexer.HandleFunc("GET /readyz", handlers.ready)
	multiplexer.HandleFunc("GET /metrics", metrics.write)
	if dependencies.Authenticator != nil {
		passwordResetTokenTTL := dependencies.PasswordResetTokenTTL
		if passwordResetTokenTTL <= 0 {
			passwordResetTokenTTL = time.Hour
		}
		authHandlers := authenticationHandlers{
			authenticator:         dependencies.Authenticator,
			secureCookies:         dependencies.SecureCookies,
			refreshCookieSameSite: dependencies.RefreshCookieSameSite,
			attemptRateLimit:      NewRateLimit(10, time.Minute),
			passwordResetTokenTTL: passwordResetTokenTTL,
		}
		multiplexer.HandleFunc("POST /v1/auth/register", authHandlers.register)
		multiplexer.HandleFunc("POST /v1/auth/login", authHandlers.login)
		multiplexer.HandleFunc("POST /v1/auth/password-reset/request", authHandlers.requestPasswordReset)
		multiplexer.HandleFunc("POST /v1/auth/password-reset/confirm", authHandlers.confirmPasswordReset)
		multiplexer.HandleFunc("POST /v1/auth/refresh", authHandlers.refresh)
		multiplexer.HandleFunc("POST /v1/auth/logout", authHandlers.logout)
		multiplexer.Handle("GET /v1/me", authenticate(dependencies.Authenticator, http.HandlerFunc(authHandlers.me)))
		multiplexer.Handle("PUT /v1/me/password", authenticate(dependencies.Authenticator, http.HandlerFunc(authHandlers.changePassword)))
		multiplexer.Handle("PATCH /v1/me", authenticate(dependencies.Authenticator, http.HandlerFunc(authHandlers.updateProfile)))
		multiplexer.Handle("POST /v1/me/sessions/revoke-all", authenticate(dependencies.Authenticator, http.HandlerFunc(authHandlers.revokeAllSessions)))
	}
	if dependencies.Exams != nil && dependencies.Authenticator != nil {
		examHandlers := examHandlers{repository: dependencies.Exams, fileStore: dependencies.FileStore}
		multiplexer.Handle("GET /v1/exams", authenticate(dependencies.Authenticator, http.HandlerFunc(examHandlers.list)))
		multiplexer.Handle("POST /v1/exams", authenticate(dependencies.Authenticator, http.HandlerFunc(examHandlers.create)))
		multiplexer.Handle("GET /v1/exams/{examID}", authenticate(dependencies.Authenticator, http.HandlerFunc(examHandlers.get)))
		multiplexer.Handle("PATCH /v1/exams/{examID}", authenticate(dependencies.Authenticator, http.HandlerFunc(examHandlers.update)))
		multiplexer.Handle("GET /v1/exams/{examID}/answer-key", authenticate(dependencies.Authenticator, http.HandlerFunc(examHandlers.readAnswerKey)))
		multiplexer.Handle("PUT /v1/exams/{examID}/answer-key", authenticate(dependencies.Authenticator, http.HandlerFunc(examHandlers.replaceAnswerKey)))
		multiplexer.Handle("POST /v1/exams/{examID}/publish", authenticate(dependencies.Authenticator, http.HandlerFunc(examHandlers.publish)))
		multiplexer.Handle("POST /v1/exams/{examID}/cancel", authenticate(dependencies.Authenticator, http.HandlerFunc(examHandlers.cancel)))
		multiplexer.Handle("POST /v1/exams/{examID}/archive", authenticate(dependencies.Authenticator, http.HandlerFunc(examHandlers.archive)))
		if dependencies.FileStore != nil {
			multiplexer.Handle("POST /v1/exams/{examID}/booklet", authenticate(dependencies.Authenticator, http.HandlerFunc(examHandlers.uploadBooklet)))
			multiplexer.Handle("GET /v1/exams/{examID}/booklet", authenticate(dependencies.Authenticator, http.HandlerFunc(examHandlers.booklet)))
		}
	}
	if dependencies.Subscriptions != nil && dependencies.Authenticator != nil {
		handlers := subscriptionHandlers{repository: dependencies.Subscriptions}
		multiplexer.Handle("GET /v1/me/subscription", authenticate(dependencies.Authenticator, http.HandlerFunc(handlers.read)))
	}
	if dependencies.Attempts != nil && dependencies.Authenticator != nil {
		attemptHandlers := attemptHandlers{repository: dependencies.Attempts, fileStore: dependencies.FileStore}
		multiplexer.Handle("GET /v1/me/attempts", authenticate(dependencies.Authenticator, http.HandlerFunc(attemptHandlers.listForStudent)))
		multiplexer.Handle("GET /v1/exam-links/{slug}", authenticate(dependencies.Authenticator, http.HandlerFunc(attemptHandlers.resolveExamLink)))
		multiplexer.Handle("POST /v1/exams/{examID}/attempts/main", authenticate(dependencies.Authenticator, http.HandlerFunc(attemptHandlers.startOrRestore)))
		multiplexer.Handle("GET /v1/attempts/{attemptID}", authenticate(dependencies.Authenticator, http.HandlerFunc(attemptHandlers.get)))
		multiplexer.Handle("GET /v1/attempts/{attemptID}/booklet", authenticate(dependencies.Authenticator, http.HandlerFunc(attemptHandlers.booklet)))
		multiplexer.Handle("PUT /v1/attempts/{attemptID}/answers/{questionNumber}", authenticate(dependencies.Authenticator, http.HandlerFunc(attemptHandlers.saveAnswer)))
		multiplexer.Handle("POST /v1/attempts/{attemptID}/submit", authenticate(dependencies.Authenticator, http.HandlerFunc(attemptHandlers.submit)))
	}
	if dependencies.Descriptive != nil && dependencies.Authenticator != nil && dependencies.FileStore != nil {
		descriptiveHandlers := descriptiveHandlers{repository: dependencies.Descriptive, fileStore: dependencies.FileStore}
		multiplexer.Handle("POST /v1/attempts/{attemptID}/images", authenticate(dependencies.Authenticator, http.HandlerFunc(descriptiveHandlers.uploadImage)))
		multiplexer.Handle("DELETE /v1/attempts/{attemptID}/images/{imageID}", authenticate(dependencies.Authenticator, http.HandlerFunc(descriptiveHandlers.removeImage)))
		multiplexer.Handle("POST /v1/attempts/{attemptID}/images/finalize", authenticate(dependencies.Authenticator, http.HandlerFunc(descriptiveHandlers.finalize)))
		multiplexer.Handle("GET /v1/exams/{examID}/descriptive-attempts", authenticate(dependencies.Authenticator, http.HandlerFunc(descriptiveHandlers.listForOrganizer)))
		multiplexer.Handle("GET /v1/attempts/{attemptID}/images/{imageID}", authenticate(dependencies.Authenticator, http.HandlerFunc(descriptiveHandlers.openImage)))
		multiplexer.Handle("GET /v1/attempts/{attemptID}/images", authenticate(dependencies.Authenticator, http.HandlerFunc(descriptiveHandlers.listForStudent)))
		multiplexer.Handle("PUT /v1/attempts/{attemptID}/mark", authenticate(dependencies.Authenticator, http.HandlerFunc(descriptiveHandlers.mark)))
	}
	if dependencies.Results != nil && dependencies.Authenticator != nil {
		resultHandlers := resultHandlers{repository: dependencies.Results}
		multiplexer.Handle("GET /v1/exams/{examID}/results", authenticate(dependencies.Authenticator, http.HandlerFunc(resultHandlers.listForOrganizer)))
		multiplexer.Handle("GET /v1/exams/{examID}/results/export", authenticate(dependencies.Authenticator, http.HandlerFunc(resultHandlers.exportCSV)))
		multiplexer.Handle("POST /v1/exams/{examID}/results/release", authenticate(dependencies.Authenticator, http.HandlerFunc(resultHandlers.release)))
		multiplexer.Handle("GET /v1/attempts/{attemptID}/result", authenticate(dependencies.Authenticator, http.HandlerFunc(resultHandlers.getForStudent)))
	}

	logger := dependencies.Logger
	if logger == nil {
		logger = slog.Default()
	}
	requestTimeout := dependencies.RequestTimeout
	if requestTimeout <= 0 {
		requestTimeout = 15 * time.Second
	}
	maximumConcurrentRequests := dependencies.MaxConcurrentRequests
	if maximumConcurrentRequests <= 0 {
		maximumConcurrentRequests = 256
	}
	requestRateLimit := NewRateLimit(120, time.Minute)

	return chain(
		multiplexer,
		metrics.middleware,
		requestID,
		func(next http.Handler) http.Handler { return recoverPanic(logger, next) },
		func(next http.Handler) http.Handler { return accessLog(logger, next) },
		securityHeaders,
		func(next http.Handler) http.Handler { return cors(dependencies.AllowedOrigins, next) },
		requestRateLimit.middleware,
		func(next http.Handler) http.Handler { return concurrent(maximumConcurrentRequests, next) },
		func(next http.Handler) http.Handler { return timeout(requestTimeout, next) },
	)
}

type handlers struct {
	readiness Readiness
}

func (handlers handlers) health(responseWriter http.ResponseWriter, _ *http.Request) {
	writeJSON(responseWriter, http.StatusOK, map[string]string{"status": "ok"})
}

func (handlers handlers) ready(responseWriter http.ResponseWriter, request *http.Request) {
	if handlers.readiness == nil || handlers.readiness.Ping(request.Context()) != nil {
		writeError(responseWriter, http.StatusServiceUnavailable, "dependency_unavailable", "A required dependency is unavailable.")
		return
	}
	writeJSON(responseWriter, http.StatusOK, map[string]string{"status": "ready"})
}
