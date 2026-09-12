package config

import (
	"testing"
	"time"
)

func TestLoadDevelopmentDefaults(t *testing.T) {
	t.Setenv("APP_ENV", "development")
	t.Setenv("DATABASE_URL", "")
	t.Setenv("APP_JWT_SIGNING_KEY", "")
	t.Setenv("APP_ALLOWED_ORIGINS", "")
	t.Setenv("APP_LOG_LEVEL", "")

	loaded, err := Load()
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if loaded.DatabaseURL == "" || len(loaded.JWTSigningKey) < 32 {
		t.Fatalf("Load() returned unsafe development configuration: %#v", loaded)
	}
	if loaded.AccessTokenTTL != 15*time.Minute {
		t.Fatalf("AccessTokenTTL = %s, want 15m", loaded.AccessTokenTTL)
	}
}

func TestLoadRejectsUnsafeProductionConfiguration(t *testing.T) {
	t.Setenv("APP_ENV", "production")
	t.Setenv("DATABASE_URL", "postgres://example")
	t.Setenv("APP_JWT_SIGNING_KEY", "short")
	t.Setenv("APP_ALLOWED_ORIGINS", "https://app.example.com")

	if _, err := Load(); err == nil {
		t.Fatal("Load() error = nil, want unsafe signing-key error")
	}
}

func TestLoadRejectsMalformedOrigin(t *testing.T) {
	t.Setenv("APP_ENV", "development")
	t.Setenv("DATABASE_URL", "postgres://example")
	t.Setenv("APP_JWT_SIGNING_KEY", developmentJWTSigningKey)
	t.Setenv("APP_ALLOWED_ORIGINS", "https://app.example.com/path")

	if _, err := Load(); err == nil {
		t.Fatal("Load() error = nil, want invalid-origin error")
	}
}
