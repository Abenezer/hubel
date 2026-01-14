// Package config provides configuration management for the application.
package config

import (
	"time"

	"github.com/caarlos0/env/v10"
	"github.com/joho/godotenv"
)

// Config holds all configuration for the application
type Config struct {
	// Server
	Port         int           `env:"PORT" envDefault:"3000"`
	ReadTimeout  time.Duration `env:"READ_TIMEOUT" envDefault:"10s"`
	WriteTimeout time.Duration `env:"WRITE_TIMEOUT" envDefault:"10s"`

	// Database
	DatabaseURL     string        `env:"DATABASE_URL" envDefault:""`
	MaxOpenConns    int           `env:"DB_MAX_OPEN_CONNS" envDefault:"25"`
	MaxIdleConns    int           `env:"DB_MAX_IDLE_CONNS" envDefault:"5"`
	ConnMaxLifetime time.Duration `env:"DB_CONN_MAX_LIFETIME" envDefault:"5m"`

	// Typesense
	TypesenseURL    string `env:"TYPESENSE_URL" envDefault:""`
	TypesenseAPIKey string `env:"TYPESENSE_API_KEY" envDefault:""`

	// TruAuth
	TruAuthURL      string        `env:"TRUAUTH_URL" envDefault:""`
	TruAuthCacheTTL time.Duration `env:"TRUAUTH_CACHE_TTL" envDefault:"5m"`

	// Performance
	BulkImportBatchSize int `env:"BULK_IMPORT_BATCH_SIZE" envDefault:"250"`
}

// Load loads configuration from environment variables
func Load() (*Config, error) {
	// Load .env.development file if it exists
	_ = godotenv.Load(".env.development")

	cfg := &Config{}
	if err := env.Parse(cfg); err != nil {
		return nil, err
	}
	return cfg, nil
}
