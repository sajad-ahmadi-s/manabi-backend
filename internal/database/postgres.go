// Package database owns the PostgreSQL connection pool lifecycle.
package database

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// Pool exposes the narrow database operations used by the application shell.
type Pool struct {
	pool *pgxpool.Pool
}

// Open connects to PostgreSQL and verifies that the server is reachable.
func Open(ctx context.Context, connectionURL string) (*Pool, error) {
	configuration, err := pgxpool.ParseConfig(connectionURL)
	if err != nil {
		return nil, fmt.Errorf("parse PostgreSQL connection URL: %w", err)
	}
	configuration.MaxConnLifetime = 30 * time.Minute
	configuration.MaxConnIdleTime = 5 * time.Minute
	configuration.HealthCheckPeriod = time.Minute

	pool, err := pgxpool.NewWithConfig(ctx, configuration)
	if err != nil {
		return nil, fmt.Errorf("open PostgreSQL connection pool: %w", err)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("ping PostgreSQL: %w", err)
	}
	return &Pool{pool: pool}, nil
}

// Ping verifies that PostgreSQL can serve new work.
func (pool *Pool) Ping(ctx context.Context) error {
	if pool == nil || pool.pool == nil {
		return fmt.Errorf("PostgreSQL pool is not initialized")
	}
	return pool.pool.Ping(ctx)
}

// Close releases all database connections.
func (pool *Pool) Close() {
	if pool != nil && pool.pool != nil {
		pool.pool.Close()
	}
}

// Raw returns the pgx pool for feature repositories. It is intentionally kept
// inside internal/database so database access cannot escape the backend.
func (pool *Pool) Raw() *pgxpool.Pool {
	return pool.pool
}
