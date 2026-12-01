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
	BulkImportBatchSize int           `env:"BULK_IMPORT_BATCH_SIZE" envDefault:"250"`
	AdminQueryTimeout   time.Duration `env:"ADMIN_QUERY_TIMEOUT" envDefault:"5s"`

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
	CrawlerServePollInterval  time.Duration `env:"CRAWLER_SERVE_POLL_INTERVAL" envDefault:"3s"`
	CrawlerSearchEnabled      bool          `env:"CRAWLER_SEARCH_ENABLED" envDefault:"true"`

	// Identity matching thresholds (shared by every ingestion source)
	MatchAutoLink         float64 `env:"MATCH_AUTO_LINK" envDefault:"0.90"`
	MatchReview           float64 `env:"MATCH_REVIEW" envDefault:"0.70"`
	MatchRejectMemoryDays int     `env:"MATCH_REJECT_MEMORY_DAYS" envDefault:"90"`

	// Etrade source (design §14). Source overrides sit alongside the shared
	// crawler defaults; CRAWLER_DAILY_REQUEST_BUDGET stays the shared cap.
	EtradeBaseURL                string        `env:"ETRADE_BASE_URL" envDefault:"https://etrade.gov.et"`
	EtradeUserAgent              string        `env:"ETRADE_USER_AGENT" envDefault:"HubelBot/1.0 (+https://hubel.example/bot)"`
	EtradeMinInterval            time.Duration `env:"ETRADE_MIN_INTERVAL" envDefault:"1s"`
	EtradeMaxConcurrency         int           `env:"ETRADE_MAX_CONCURRENCY" envDefault:"1"`
	EtradeTimeout                time.Duration `env:"ETRADE_TIMEOUT" envDefault:"30s"`
	EtradeCAFile                 string        `env:"ETRADE_CA_FILE" envDefault:"deploy/certs/gsgccr3evtlsca2025.crt"`
	EtradeInsecureSkipVerify     bool          `env:"ETRADE_INSECURE_SKIP_VERIFY" envDefault:"false"`
	EtradeDailyRequestBudget     int64         `env:"ETRADE_DAILY_REQUEST_BUDGET" envDefault:"30000"`
	EtradePriorityReserve        int           `env:"ETRADE_PRIORITY_RESERVE" envDefault:"4000"`
	EtradeHeartbeatTTL           time.Duration `env:"ETRADE_HEARTBEAT_TTL" envDefault:"2m"`
	EtradeStopAfterAbsent        int           `env:"ETRADE_STOP_AFTER_ABSENT" envDefault:"10000"`
	EtradeMaxConsecutiveFailures int           `env:"ETRADE_MAX_CONSECUTIVE_FAILURES" envDefault:"10"`
	EtradeFailureBackoff         time.Duration `env:"ETRADE_FAILURE_BACKOFF" envDefault:"15m"`
	EtradeMaxRangeWidth          int64         `env:"ETRADE_MAX_RANGE_WIDTH" envDefault:"1000000"`

	// Ethiopian Reporter Jobs source. The shared crawler defaults still apply;
	// this is the per-source daily request cap.
	ReporterJobsDailyRequestBudget int64 `env:"REPORTERJOBS_DAILY_REQUEST_BUDGET" envDefault:"10000"`

	// Ethiojobs source. Shared crawler defaults still apply; this is the
	// per-source daily request cap.
	EthioJobsDailyRequestBudget int64 `env:"ETHIOJOBS_DAILY_REQUEST_BUDGET" envDefault:"10000"`

	// Ethyp (Ethiopia YP) source. Shared crawler defaults still apply; this is
	// the per-source daily request cap.
	EthypDailyRequestBudget int64 `env:"ETHYP_DAILY_REQUEST_BUDGET" envDefault:"10000"`

	// Hulunem source. Shared crawler defaults still apply; this is the
	// per-source daily request cap.
	HulunemDailyRequestBudget int64 `env:"HULUNEM_DAILY_REQUEST_BUDGET" envDefault:"10000"`

	// Sheger Gebeta source. Shared crawler defaults still apply; this is the
	// per-source daily request cap.
	ShegerGebetaDailyRequestBudget int64 `env:"SHEGERGEBETA_DAILY_REQUEST_BUDGET" envDefault:"10000"`

	// TIN lookup and recheck policy (design §13/§14)
	LookupWait         time.Duration `env:"LOOKUP_WAIT" envDefault:"3s"`
	RecheckFetchedDays int           `env:"RECHECK_FETCHED_DAYS" envDefault:"90"`
	RecheckAbsentDays  int           `env:"RECHECK_ABSENT_DAYS" envDefault:"180"`
	ClaimedRecheckDays int           `env:"CLAIMED_RECHECK_DAYS" envDefault:"30"`

	// Survey (design §11)
	SurveySamplesPerAnchor int     `env:"SURVEY_SAMPLES_PER_ANCHOR" envDefault:"100"`
	SurveyMinHitRate       float64 `env:"SURVEY_MIN_HIT_RATE" envDefault:"0.20"`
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
