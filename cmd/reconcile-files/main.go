package main

import (
	"context"
	"log/slog"
	"os"

	"github.com/sajad-ahmadi-s/azmoon-saz-backend/internal/config"
	"github.com/sajad-ahmadi-s/azmoon-saz-backend/internal/database"
	"github.com/sajad-ahmadi-s/azmoon-saz-backend/internal/files"
	"github.com/sajad-ahmadi-s/azmoon-saz-backend/internal/maintenance"
)

func main() {
	configuration, err := config.Load()
	if err != nil {
		slog.Error("configuration is invalid", "error", err)
		os.Exit(1)
	}
	pool, err := database.Open(context.Background(), configuration.DatabaseURL)
	if err != nil {
		slog.Error("database connection failed", "error", err)
		os.Exit(1)
	}
	defer pool.Close()
	store, err := files.NewLocalStore(configuration.FileStorageDirectory)
	if err != nil {
		slog.Error("storage initialization failed", "error", err)
		os.Exit(1)
	}
	removed, err := maintenance.ReconcileFiles(context.Background(), pool.Raw(), store, 500)
	if err != nil {
		slog.Error("file reconciliation failed", "error", err)
		os.Exit(1)
	}
	slog.Info("file reconciliation completed", "removed", removed)
}
