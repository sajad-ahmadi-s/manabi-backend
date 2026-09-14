package httpapi

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"log/slog"
	"net"
	"net/http"
	"strconv"
	"sync"
	"time"
)

type contextKey string

const requestIDContextKey contextKey = "request-id"

// RequestID returns the request correlation identifier, if one is available.
func RequestID(ctx context.Context) string {
	value, _ := ctx.Value(requestIDContextKey).(string)
	return value
}

func chain(handler http.Handler, middlewares ...func(http.Handler) http.Handler) http.Handler {
	for index := len(middlewares) - 1; index >= 0; index-- {
		handler = middlewares[index](handler)
	}
	return handler
}

func requestID(next http.Handler) http.Handler {
	return http.HandlerFunc(func(responseWriter http.ResponseWriter, request *http.Request) {
		id := request.Header.Get("X-Request-ID")
		if !validRequestID(id) {
			id = newRequestID()
		}
		responseWriter.Header().Set("X-Request-ID", id)
		next.ServeHTTP(responseWriter, request.WithContext(context.WithValue(request.Context(), requestIDContextKey, id)))
	})
}

func validRequestID(value string) bool {
	if len(value) < 8 || len(value) > 128 {
		return false
	}
	for _, character := range value {
		if (character < 'a' || character > 'z') && (character < 'A' || character > 'Z') && (character < '0' || character > '9') && character != '-' && character != '_' {
			return false
		}
	}
	return true
}

func newRequestID() string {
	bytes := make([]byte, 16)
	if _, err := rand.Read(bytes); err == nil {
		return hex.EncodeToString(bytes)
	}
	return "request-" + time.Now().UTC().Format("20060102150405.000000000")
}

func recoverPanic(logger *slog.Logger, next http.Handler) http.Handler {
	return http.HandlerFunc(func(responseWriter http.ResponseWriter, request *http.Request) {
		defer func() {
			if recovered := recover(); recovered != nil {
				logger.Error("panic recovered", "request_id", RequestID(request.Context()), "panic", recovered)
				writeError(responseWriter, http.StatusInternalServerError, "internal_error", "An unexpected error occurred.")
			}
		}()
		next.ServeHTTP(responseWriter, request)
	})
}

func accessLog(logger *slog.Logger, next http.Handler) http.Handler {
	return http.HandlerFunc(func(responseWriter http.ResponseWriter, request *http.Request) {
		recorder := &statusRecorder{ResponseWriter: responseWriter}
		startedAt := time.Now()
		next.ServeHTTP(recorder, request)
		status := recorder.status
		if status == 0 {
			status = http.StatusOK
		}
		logger.Info("request completed",
			"request_id", RequestID(request.Context()),
			"method", request.Method,
			"path", request.URL.Path,
			"status", status,
			"bytes", recorder.bytes,
			"duration_ms", time.Since(startedAt).Milliseconds(),
		)
	})
}

type statusRecorder struct {
	http.ResponseWriter
	status int
	bytes  int
}

type requestMetrics struct {
	mu       sync.Mutex
	requests uint64
	byStatus map[int]uint64
}

func newRequestMetrics() *requestMetrics {
	return &requestMetrics{byStatus: make(map[int]uint64)}
}

func (metrics *requestMetrics) middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(responseWriter http.ResponseWriter, request *http.Request) {
		recorder := &statusRecorder{ResponseWriter: responseWriter}
		next.ServeHTTP(recorder, request)
		status := recorder.status
		if status == 0 {
			status = http.StatusOK
		}
		metrics.mu.Lock()
		metrics.requests++
		metrics.byStatus[status]++
		metrics.mu.Unlock()
	})
}

func (metrics *requestMetrics) write(responseWriter http.ResponseWriter, _ *http.Request) {
	metrics.mu.Lock()
	total := metrics.requests
	statuses := make(map[int]uint64, len(metrics.byStatus))
	for status, count := range metrics.byStatus {
		statuses[status] = count
	}
	metrics.mu.Unlock()
	responseWriter.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	_, _ = responseWriter.Write([]byte("# HELP azmoonsaz_http_requests_total Total HTTP requests handled.\n# TYPE azmoonsaz_http_requests_total counter\nazmoonsaz_http_requests_total " + strconv.FormatUint(total, 10) + "\n# HELP azmoonsaz_http_responses_total HTTP responses grouped by status.\n# TYPE azmoonsaz_http_responses_total counter\n"))
	for status, count := range statuses {
		line := "azmoonsaz_http_responses_total{status=\"" + strconv.Itoa(status) + "\"} " + strconv.FormatUint(count, 10) + "\n"
		_, _ = responseWriter.Write([]byte(line))
	}
}

func (recorder *statusRecorder) WriteHeader(status int) {
	if recorder.status == 0 {
		recorder.status = status
	}
	recorder.ResponseWriter.WriteHeader(status)
}

func (recorder *statusRecorder) Write(value []byte) (int, error) {
	if recorder.status == 0 {
		recorder.WriteHeader(http.StatusOK)
	}
	count, err := recorder.ResponseWriter.Write(value)
	recorder.bytes += count
	return count, err
}

func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(responseWriter http.ResponseWriter, request *http.Request) {
		responseWriter.Header().Set("Referrer-Policy", "no-referrer")
		responseWriter.Header().Set("X-Frame-Options", "DENY")
		responseWriter.Header().Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
		next.ServeHTTP(responseWriter, request)
	})
}

func cors(allowedOrigins []string, next http.Handler) http.Handler {
	allowed := make(map[string]struct{}, len(allowedOrigins))
	for _, origin := range allowedOrigins {
		allowed[origin] = struct{}{}
	}

	return http.HandlerFunc(func(responseWriter http.ResponseWriter, request *http.Request) {
		origin := request.Header.Get("Origin")
		if origin != "" {
			if _, isAllowed := allowed[origin]; !isAllowed {
				writeError(responseWriter, http.StatusForbidden, "origin_not_allowed", "The request origin is not allowed.")
				return
			}
			responseWriter.Header().Set("Access-Control-Allow-Origin", origin)
			responseWriter.Header().Set("Vary", "Origin")
			responseWriter.Header().Set("Access-Control-Allow-Credentials", "true")
		}
		if request.Method == http.MethodOptions {
			responseWriter.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, PATCH, DELETE, OPTIONS")
			responseWriter.Header().Set("Access-Control-Allow-Headers", "Authorization, Content-Type, Idempotency-Key, X-Request-ID")
			responseWriter.Header().Set("Access-Control-Max-Age", "600")
			responseWriter.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(responseWriter, request)
	})
}

func timeout(limit time.Duration, next http.Handler) http.Handler {
	return http.HandlerFunc(func(responseWriter http.ResponseWriter, request *http.Request) {
		contextWithTimeout, cancel := context.WithTimeout(request.Context(), limit)
		defer cancel()
		next.ServeHTTP(responseWriter, request.WithContext(contextWithTimeout))
	})
}

func concurrent(limit int, next http.Handler) http.Handler {
	requests := make(chan struct{}, limit)
	return http.HandlerFunc(func(responseWriter http.ResponseWriter, request *http.Request) {
		select {
		case requests <- struct{}{}:
			defer func() { <-requests }()
			next.ServeHTTP(responseWriter, request)
		default:
			writeError(responseWriter, http.StatusServiceUnavailable, "server_busy", "The server is busy. Please retry shortly.")
		}
	})
}

// RateLimit is a bounded, in-process fixed-window limiter. It protects a
// single API process; production deployments should also enforce limits at the
// edge. Expired entries are reclaimed during normal requests.
type RateLimit struct {
	mu      sync.Mutex
	entries map[string]rateLimitEntry
	limit   int
	window  time.Duration
}

type rateLimitEntry struct {
	startedAt time.Time
	count     int
}

// NewRateLimit creates an IP-keyed request limiter.
func NewRateLimit(limit int, window time.Duration) *RateLimit {
	return &RateLimit{entries: make(map[string]rateLimitEntry), limit: limit, window: window}
}

func (rateLimit *RateLimit) allow(key string, now time.Time) bool {
	rateLimit.mu.Lock()
	defer rateLimit.mu.Unlock()

	for candidate, entry := range rateLimit.entries {
		if now.Sub(entry.startedAt) >= rateLimit.window {
			delete(rateLimit.entries, candidate)
		}
	}
	entry := rateLimit.entries[key]
	if entry.startedAt.IsZero() || now.Sub(entry.startedAt) >= rateLimit.window {
		rateLimit.entries[key] = rateLimitEntry{startedAt: now, count: 1}
		return true
	}
	if entry.count >= rateLimit.limit {
		return false
	}
	entry.count++
	rateLimit.entries[key] = entry
	return true
}

func (rateLimit *RateLimit) middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(responseWriter http.ResponseWriter, request *http.Request) {
		if !rateLimit.allow(clientIP(request), time.Now()) {
			responseWriter.Header().Set("Retry-After", strconv.Itoa(int(rateLimit.window.Seconds())))
			writeError(responseWriter, http.StatusTooManyRequests, "rate_limited", "Too many requests. Please retry later.")
			return
		}
		next.ServeHTTP(responseWriter, request)
	})
}

func clientIP(request *http.Request) string {
	host, _, err := net.SplitHostPort(request.RemoteAddr)
	if err != nil || host == "" {
		return request.RemoteAddr
	}
	return host
}
