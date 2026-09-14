// Package config loads and validates process configuration.
package config

import (
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

const developmentJWTSigningKey = "development-only-key-must-never-be-used-in-production"

// Config contains validated, process-wide settings.
type Config struct {
	Environment            string
	HTTPAddress            string
	DatabaseURL            string
	DatabaseConnectTimeout time.Duration
	RequestTimeout         time.Duration
	ShutdownTimeout        time.Duration
	MaxConcurrentRequests  int
	AllowedOrigins         []string
	JWTIssuer              string
	JWTSigningKey          []byte
	AccessTokenTTL         time.Duration
	RefreshTokenTTL        time.Duration
	FileStorageDirectory   string
	SecureCookies          bool
	RefreshCookieSameSite  string
	LogLevel               slog.Level
	PasswordResetTokenTTL  time.Duration
	PasswordResetBaseURL   string
	SMTPHost               string
	SMTPPort               string
	SMTPUsername           string
	SMTPPassword           string
	SMTPFrom               string
}

// Load reads configuration from environment variables. Development defaults are
// intentional; production requires explicit credentials and origins.
func Load() (Config, error) {
	environment := valueOrDefault("APP_ENV", "development")
	if environment != "development" && environment != "test" && environment != "production" {
		return Config{}, fmt.Errorf("APP_ENV must be development, test, or production")
	}

	databaseURL := strings.TrimSpace(os.Getenv("DATABASE_URL"))
	if databaseURL == "" && environment != "production" {
		databaseURL = "postgres://azmoon_saz:azmoon_saz@localhost:5432/azmoon_saz?sslmode=disable"
	}
	if databaseURL == "" {
		return Config{}, fmt.Errorf("DATABASE_URL is required outside development")
	}

	jwtSigningKey := strings.TrimSpace(os.Getenv("APP_JWT_SIGNING_KEY"))
	if jwtSigningKey == "" && environment != "production" {
		jwtSigningKey = developmentJWTSigningKey
	}
	if len(jwtSigningKey) < 32 {
		return Config{}, fmt.Errorf("APP_JWT_SIGNING_KEY must contain at least 32 bytes")
	}
	if environment == "production" && jwtSigningKey == developmentJWTSigningKey {
		return Config{}, fmt.Errorf("APP_JWT_SIGNING_KEY must not use the development value")
	}

	allowedOrigins, err := origins(valueOrDefault("APP_ALLOWED_ORIGINS", "http://localhost:3000,http://localhost:8080"))
	if err != nil {
		return Config{}, err
	}
	if environment == "production" && len(allowedOrigins) == 0 {
		return Config{}, fmt.Errorf("APP_ALLOWED_ORIGINS is required in production")
	}

	logLevel, err := parseLogLevel(valueOrDefault("APP_LOG_LEVEL", "info"))
	if err != nil {
		return Config{}, err
	}
	secureCookies, err := booleanOrDefault("APP_SECURE_COOKIES", environment == "production")
	if err != nil {
		return Config{}, err
	}
	cookieSameSite := strings.ToLower(valueOrDefault("APP_REFRESH_COOKIE_SAME_SITE", "lax"))
	if cookieSameSite != "lax" && cookieSameSite != "strict" && cookieSameSite != "none" {
		return Config{}, fmt.Errorf("APP_REFRESH_COOKIE_SAME_SITE must be lax, strict, or none")
	}
	if environment == "production" && !secureCookies {
		return Config{}, fmt.Errorf("APP_SECURE_COOKIES must be enabled in production")
	}
	if cookieSameSite == "none" && !secureCookies {
		return Config{}, fmt.Errorf("APP_REFRESH_COOKIE_SAME_SITE=none requires APP_SECURE_COOKIES=true")
	}
	fileStorageDirectory := valueOrDefault("APP_FILE_STORAGE_DIRECTORY", "/tmp/azmoon-saz-files")
	if !strings.HasPrefix(fileStorageDirectory, "/") {
		return Config{}, fmt.Errorf("APP_FILE_STORAGE_DIRECTORY must be an absolute path")
	}
	passwordResetBaseURL := strings.TrimRight(valueOrDefault("APP_PASSWORD_RESET_BASE_URL", "http://localhost:3000"), "/")
	smtpHost := strings.TrimSpace(os.Getenv("APP_SMTP_HOST"))
	smtpPort := valueOrDefault("APP_SMTP_PORT", "587")
	smtpUsername := strings.TrimSpace(os.Getenv("APP_SMTP_USERNAME"))
	smtpPassword := os.Getenv("APP_SMTP_PASSWORD")
	smtpFrom := strings.TrimSpace(os.Getenv("APP_SMTP_FROM"))
	if environment == "production" && (smtpHost == "" || smtpUsername == "" || smtpPassword == "" || smtpFrom == "") {
		return Config{}, fmt.Errorf("APP_SMTP_HOST, APP_SMTP_USERNAME, APP_SMTP_PASSWORD, and APP_SMTP_FROM are required in production")
	}

	return Config{
		Environment:            environment,
		HTTPAddress:            valueOrDefault("APP_HTTP_ADDRESS", ":8080"),
		DatabaseURL:            databaseURL,
		DatabaseConnectTimeout: durationOrDefault("APP_DATABASE_CONNECT_TIMEOUT", 5*time.Second),
		RequestTimeout:         durationOrDefault("APP_REQUEST_TIMEOUT", 15*time.Second),
		ShutdownTimeout:        durationOrDefault("APP_SHUTDOWN_TIMEOUT", 20*time.Second),
		MaxConcurrentRequests:  integerOrDefault("APP_MAX_CONCURRENT_REQUESTS", 256),
		AllowedOrigins:         allowedOrigins,
		JWTIssuer:              valueOrDefault("APP_JWT_ISSUER", "azmoon-saz-api"),
		JWTSigningKey:          []byte(jwtSigningKey),
		AccessTokenTTL:         durationOrDefault("APP_ACCESS_TOKEN_TTL", 15*time.Minute),
		RefreshTokenTTL:        durationOrDefault("APP_REFRESH_TOKEN_TTL", 30*24*time.Hour),
		FileStorageDirectory:   fileStorageDirectory,
		SecureCookies:          secureCookies,
		RefreshCookieSameSite:  cookieSameSite,
		LogLevel:               logLevel,
		PasswordResetTokenTTL:  durationOrDefault("APP_PASSWORD_RESET_TOKEN_TTL", time.Hour),
		PasswordResetBaseURL:   passwordResetBaseURL,
		SMTPHost:               smtpHost,
		SMTPPort:               smtpPort,
		SMTPUsername:           smtpUsername,
		SMTPPassword:           smtpPassword,
		SMTPFrom:               smtpFrom,
	}, nil
}

func valueOrDefault(key, fallback string) string {
	if value := strings.TrimSpace(os.Getenv(key)); value != "" {
		return value
	}
	return fallback
}

func durationOrDefault(key string, fallback time.Duration) time.Duration {
	value := strings.TrimSpace(os.Getenv(key))
	if value == "" {
		return fallback
	}
	duration, err := time.ParseDuration(value)
	if err != nil || duration <= 0 {
		return fallback
	}
	return duration
}

func integerOrDefault(key string, fallback int) int {
	value := strings.TrimSpace(os.Getenv(key))
	if value == "" {
		return fallback
	}
	integer, err := strconv.Atoi(value)
	if err != nil || integer <= 0 {
		return fallback
	}
	return integer
}

func booleanOrDefault(key string, fallback bool) (bool, error) {
	value := strings.TrimSpace(os.Getenv(key))
	if value == "" {
		return fallback, nil
	}
	parsed, err := strconv.ParseBool(value)
	if err != nil {
		return false, fmt.Errorf("%s must be true or false", key)
	}
	return parsed, nil
}

func origins(raw string) ([]string, error) {
	if strings.TrimSpace(raw) == "" {
		return nil, nil
	}

	seen := make(map[string]struct{})
	values := make([]string, 0)
	for _, part := range strings.Split(raw, ",") {
		origin := strings.TrimSpace(part)
		parsed, err := url.Parse(origin)
		if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" || parsed.Path != "" || parsed.RawQuery != "" || parsed.Fragment != "" {
			return nil, fmt.Errorf("APP_ALLOWED_ORIGINS contains invalid origin %q", origin)
		}
		if _, exists := seen[origin]; exists {
			continue
		}
		seen[origin] = struct{}{}
		values = append(values, origin)
	}
	return values, nil
}

func parseLogLevel(value string) (slog.Level, error) {
	var level slog.Level
	if err := level.UnmarshalText([]byte(value)); err != nil {
		return 0, fmt.Errorf("APP_LOG_LEVEL is invalid: %w", err)
	}
	return level, nil
}
