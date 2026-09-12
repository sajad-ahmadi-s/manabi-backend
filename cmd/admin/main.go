package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"

	"github.com/sajad-ahmadi-s/azmoon-saz-backend/internal/admin"
	"github.com/sajad-ahmadi-s/azmoon-saz-backend/internal/config"
)

func main() {
	configuration, err := config.LoadAdmin()
	if err != nil {
		slog.Error("admin configuration is invalid", "error", err)
		os.Exit(1)
	}
	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: configuration.Application.LogLevel}))

	processContext, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	application, err := admin.New(processContext, configuration, logger)
	if err != nil {
		logger.Error("admin startup failed", "error", err)
		os.Exit(1)
	}
	defer func() {
		if err := application.Close(); err != nil {
			logger.Error("close admin database connection", "error", err)
		}
	}()

	serverErrors := make(chan error, 1)
	go func() {
		logger.Info("admin HTTP server starting", "address", configuration.HTTPAddress, "environment", configuration.Application.Environment)
		serverErrors <- application.Server.ListenAndServe()
	}()

	select {
	case err := <-serverErrors:
		if !errors.Is(err, http.ErrServerClosed) {
			logger.Error("admin HTTP server stopped unexpectedly", "error", err)
			os.Exit(1)
		}
	case <-processContext.Done():
		shutdownContext, cancel := context.WithTimeout(context.Background(), configuration.Application.ShutdownTimeout)
		defer cancel()
		if err := application.Server.Shutdown(shutdownContext); err != nil {
			logger.Error("graceful admin shutdown failed", "error", err)
			os.Exit(1)
		}
		logger.Info("admin HTTP server stopped")
	}
}
