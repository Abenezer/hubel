// Package database provides helpers for running embedded database migrations.
package database

import (
	"embed"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
)

//go:embed migrations/*.sql
var migrations embed.FS

// RunMigrations runs all pending migrations
func RunMigrations(pool *pgxpool.Pool) error {
	// Convert pgx pool to sql.DB using the stdlib driver
	config := pool.Config()
	sqlDB := stdlib.OpenDB(*config.ConnConfig)

	defer func() {
		_ = sqlDB.Close() // best-effort close
	}()

	goose.SetBaseFS(migrations)

	if err := goose.SetDialect("postgres"); err != nil {
		return err
	}

	return goose.Up(sqlDB, "migrations")
}
