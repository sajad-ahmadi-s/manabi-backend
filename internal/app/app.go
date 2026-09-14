// Package app wires configuration, infrastructure, and HTTP transport.
package app

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"github.com/sajad-ahmadi-s/azmoon-saz-backend/internal/attempts"
	"github.com/sajad-ahmadi-s/azmoon-saz-backend/internal/auth"
	"github.com/sajad-ahmadi-s/azmoon-saz-backend/internal/config"
	"github.com/sajad-ahmadi-s/azmoon-saz-backend/internal/database"
	"github.com/sajad-ahmadi-s/azmoon-saz-backend/internal/descriptive"
	"github.com/sajad-ahmadi-s/azmoon-saz-backend/internal/exams"
	"github.com/sajad-ahmadi-s/azmoon-saz-backend/internal/files"
	"github.com/sajad-ahmadi-s/azmoon-saz-backend/internal/httpapi"
	"github.com/sajad-ahmadi-s/azmoon-saz-backend/internal/results"
	"github.com/sajad-ahmadi-s/azmoon-saz-backend/internal/subscriptions"
)

// Application owns process-lifetime resources.
type Application struct {
	Server *http.Server
	pool   *database.Pool
}

// New establishes infrastructure dependencies before exposing the HTTP server.
func New(ctx context.Context, configuration config.Config, logger *slog.Logger) (*Application, error) {
	connectionContext, cancel := context.WithTimeout(ctx, configuration.DatabaseConnectTimeout)
	defer cancel()

	pool, err := database.Open(connectionContext, configuration.DatabaseURL)
	if err != nil {
		return nil, fmt.Errorf("initialize database: %w", err)
	}
	fileStore, err := files.NewLocalStore(configuration.FileStorageDirectory)
	if err != nil {
		pool.Close()
		return nil, fmt.Errorf("initialize file storage: %w", err)
	}
	authenticator := auth.NewAuthenticator(
		auth.NewPostgresRepository(pool.Raw()),
		auth.NewTokens(
			configuration.JWTIssuer,
			configuration.JWTSigningKey,
			configuration.AccessTokenTTL,
			configuration.RefreshTokenTTL,
		),
	)
	if configuration.SMTPHost != "" {
		authenticator.SetPasswordResetSender(auth.SMTPPasswordResetSender{
			Host: configuration.SMTPHost, Port: configuration.SMTPPort,
			Username: configuration.SMTPUsername, Password: configuration.SMTPPassword,
			From: configuration.SMTPFrom, BaseURL: configuration.PasswordResetBaseURL,
		})
	} else {
		authenticator.SetPasswordResetSender(auth.LoggingPasswordResetSender{Logger: logger})
	}

	router := httpapi.NewRouter(httpapi.Dependencies{
		Readiness:             pool,
		Logger:                logger,
		RequestTimeout:        configuration.RequestTimeout,
		MaxConcurrentRequests: configuration.MaxConcurrentRequests,
		AllowedOrigins:        configuration.AllowedOrigins,
		Authenticator:         authenticator,
		SecureCookies:         configuration.SecureCookies,
		RefreshCookieSameSite: configuration.RefreshCookieSameSite,
		PasswordResetTokenTTL: configuration.PasswordResetTokenTTL,
		Exams:                 exams.NewPostgresRepository(pool.Raw()),
		Attempts:              attempts.NewPostgresRepository(pool.Raw()),
		Results:               results.NewPostgresRepository(pool.Raw()),
		Descriptive:           descriptive.NewPostgresRepository(pool.Raw()),
		FileStore:             fileStore,
		Subscriptions:         subscriptions.NewPostgresRepository(pool.Raw()),
	})
	return &Application{
		Server: &http.Server{
			Addr:              configuration.HTTPAddress,
			Handler:           router,
			ReadHeaderTimeout: configuration.RequestTimeout,
			ReadTimeout:       configuration.RequestTimeout,
			WriteTimeout:      configuration.RequestTimeout + configuration.RequestTimeout/2,
			IdleTimeout:       60 * time.Second,
			MaxHeaderBytes:    1 << 20,
		},
		pool: pool,
	}, nil
}

// Close releases resources after the HTTP server stops accepting work.
func (application *Application) Close() {
	if application != nil {
		application.pool.Close()
	}
}
