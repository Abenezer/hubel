// Package database provides helpers for creating and managing database connections.
package database

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// Config holds database connection configuration
type Config struct {
	MaxOpenConns    int
	MaxIdleConns    int
	ConnMaxLifetime time.Duration
}

// NewDatabase creates a new database connection pool
func NewDatabase(dsn string, config Config) (*pgxpool.Pool, error) {
	poolConfig, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		return nil, err
	}

	// Apply connection pool settings.
	// The configuration values are expected to be within a safe range for int32.
	poolConfig.MaxConns = int32(config.MaxOpenConns) //nolint:gosec // configuration is bounded by application defaults
	poolConfig.MinConns = int32(config.MaxIdleConns) //nolint:gosec // configuration is bounded by application defaults
	poolConfig.MaxConnLifetime = config.ConnMaxLifetime
	poolConfig.MaxConnIdleTime = config.ConnMaxLifetime / 2

	// Create connection pool
	pool, err := pgxpool.NewWithConfig(context.Background(), poolConfig)
	if err != nil {
		return nil, err
	}

	// Test the connection
	if err := pool.Ping(context.Background()); err != nil {
		pool.Close()
		return nil, err
	}

	return pool, nil
}
