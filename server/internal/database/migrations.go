// Package database provides helpers for running embedded database migrations.
package database

import (
	"context"
	"embed"
	"fmt"
	"io/fs"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
	"github.com/pressly/goose/v3/lock"
)

//go:embed migrations/*.sql
var migrations embed.FS

// RunMigrations runs all pending migrations.
func RunMigrations(pool *pgxpool.Pool) error {
	root, err := fs.Sub(migrations, "migrations")
	if err != nil {
		return fmt.Errorf("locate embedded migrations: %w", err)
	}

	return runMigrations(pool, root)
}

// runMigrations applies the migrations rooted at fsys. A PostgreSQL session
// lock serializes concurrent callers, so booting several processes against the
// same database cannot execute the same DDL twice.
func runMigrations(pool *pgxpool.Pool, fsys fs.FS) error {
	config := pool.Config()
	sqlDB := stdlib.OpenDB(*config.ConnConfig)

	defer func() {
		_ = sqlDB.Close() // best-effort close
	}()

	locker, err := lock.NewPostgresSessionLocker()
	if err != nil {
		return fmt.Errorf("create migration session locker: %w", err)
	}

	provider, err := goose.NewProvider(
		goose.DialectPostgres,
		sqlDB,
		fsys,
		goose.WithSessionLocker(locker),
	)
	if err != nil {
		return fmt.Errorf("create migration provider: %w", err)
	}

	if _, err := provider.Up(context.Background()); err != nil {
		return fmt.Errorf("run migrations: %w", err)
	}

	return nil
}
