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

	// Crawler (shared by every ingestion source; see design §12.2)
	CrawlerContactURL         string        `env:"CRAWLER_CONTACT_URL" envDefault:""`
	CrawlerMinInterval        time.Duration `env:"CRAWLER_MIN_INTERVAL" envDefault:"1s"`
	CrawlerMaxConcurrency     int           `env:"CRAWLER_MAX_CONCURRENCY" envDefault:"1"`
	CrawlerHTTPTimeout        time.Duration `env:"CRAWLER_HTTP_TIMEOUT" envDefault:"30s"`
	CrawlerMaxAttempts        int           `env:"CRAWLER_MAX_ATTEMPTS" envDefault:"3"`
	CrawlerLeaseTimeout       time.Duration `env:"CRAWLER_LEASE_TIMEOUT" envDefault:"15m"`
	CrawlerMaxDepth           int           `env:"CRAWLER_MAX_DEPTH" envDefault:"6"`
	CrawlerDailyRequestBudget int64         `env:"CRAWLER_DAILY_REQUEST_BUDGET" envDefault:"100000"`
	CrawlerEnabled            bool          `env:"CRAWLER_ENABLED" envDefault:"true"`
	CrawlerSearchEnabled      bool          `env:"CRAWLER_SEARCH_ENABLED" envDefault:"true"`

	// Identity matching thresholds (shared by every ingestion source)
	MatchAutoLink         float64 `env:"MATCH_AUTO_LINK" envDefault:"0.90"`
	MatchReview           float64 `env:"MATCH_REVIEW" envDefault:"0.70"`
	MatchRejectMemoryDays int     `env:"MATCH_REJECT_MEMORY_DAYS" envDefault:"90"`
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
