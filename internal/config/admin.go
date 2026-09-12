package config

import (
	"fmt"
	"net/mail"
	"os"
	"strings"
)

const developmentAdminSessionSecret = "development-only-admin-session-secret-must-never-be-used-in-production"

// AdminConfig contains the validated settings for the internal admin process.
// It deliberately has its own browser-session secret and listener.
type AdminConfig struct {
	Application       Config
	HTTPAddress       string
	SessionSigningKey []byte
	BootstrapEmail    string
	BootstrapPassword string
}

// LoadAdmin loads the shared application configuration plus settings that are
// only needed by cmd/admin. The bootstrap pair may be omitted after the first
// super-admin has been created.
func LoadAdmin() (AdminConfig, error) {
	application, err := Load()
	if err != nil {
		return AdminConfig{}, err
	}

	sessionSecret := strings.TrimSpace(os.Getenv("APP_ADMIN_SESSION_SECRET"))
	if sessionSecret == "" && application.Environment != "production" {
		sessionSecret = developmentAdminSessionSecret
	}
	if len(sessionSecret) < 32 {
		return AdminConfig{}, fmt.Errorf("APP_ADMIN_SESSION_SECRET must contain at least 32 bytes")
	}
	if application.Environment == "production" && sessionSecret == developmentAdminSessionSecret {
		return AdminConfig{}, fmt.Errorf("APP_ADMIN_SESSION_SECRET must not use the development value")
	}

	bootstrapEmail := strings.ToLower(strings.TrimSpace(os.Getenv("APP_ADMIN_BOOTSTRAP_EMAIL")))
	bootstrapPassword := os.Getenv("APP_ADMIN_BOOTSTRAP_PASSWORD")
	if (bootstrapEmail == "") != (bootstrapPassword == "") {
		return AdminConfig{}, fmt.Errorf("APP_ADMIN_BOOTSTRAP_EMAIL and APP_ADMIN_BOOTSTRAP_PASSWORD must be set together")
	}
	if bootstrapEmail != "" {
		parsedEmail, err := mail.ParseAddress(bootstrapEmail)
		if err != nil || parsedEmail.Address != bootstrapEmail {
			return AdminConfig{}, fmt.Errorf("APP_ADMIN_BOOTSTRAP_EMAIL must be a valid email address")
		}
		if len(bootstrapPassword) < 12 {
			return AdminConfig{}, fmt.Errorf("APP_ADMIN_BOOTSTRAP_PASSWORD must contain at least 12 bytes")
		}
	}

	return AdminConfig{
		Application:       application,
		HTTPAddress:       valueOrDefault("APP_ADMIN_HTTP_ADDRESS", ":8081"),
		SessionSigningKey: []byte(sessionSecret),
		BootstrapEmail:    bootstrapEmail,
		BootstrapPassword: bootstrapPassword,
	}, nil
}
