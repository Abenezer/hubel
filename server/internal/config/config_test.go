package config

import (
	"os"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var crawlerEnvVars = []string{
	"CRAWLER_CONTACT_URL",
	"CRAWLER_MIN_INTERVAL",
	"CRAWLER_MAX_CONCURRENCY",
	"CRAWLER_HTTP_TIMEOUT",
	"CRAWLER_MAX_ATTEMPTS",
	"CRAWLER_LEASE_TIMEOUT",
	"CRAWLER_MAX_DEPTH",
	"CRAWLER_DAILY_REQUEST_BUDGET",
	"CRAWLER_ENABLED",
	"CRAWLER_SEARCH_ENABLED",
	"MATCH_AUTO_LINK",
	"MATCH_REVIEW",
	"MATCH_REJECT_MEMORY_DAYS",
}

// clearCrawlerEnv removes ambient crawler settings so default assertions are
// deterministic on developer machines and CI.
func clearCrawlerEnv(t *testing.T) {
	t.Helper()
	for _, key := range crawlerEnvVars {
		key := key
		value, ok := os.LookupEnv(key)
		if !ok {
			continue
		}
		require.NoError(t, os.Unsetenv(key))
		t.Cleanup(func() {
			_ = os.Setenv(key, value)
		})
	}
}

func TestCrawlerDefaults(t *testing.T) {
	clearCrawlerEnv(t)

	cfg, err := Load()
	require.NoError(t, err)

	assert.Equal(t, "", cfg.CrawlerContactURL)
	assert.Equal(t, time.Second, cfg.CrawlerMinInterval)
	assert.Equal(t, 1, cfg.CrawlerMaxConcurrency)
	assert.Equal(t, 30*time.Second, cfg.CrawlerHTTPTimeout)
	assert.Equal(t, 3, cfg.CrawlerMaxAttempts)
	assert.Equal(t, 15*time.Minute, cfg.CrawlerLeaseTimeout)
	assert.Equal(t, 6, cfg.CrawlerMaxDepth)
	assert.Equal(t, int64(100000), cfg.CrawlerDailyRequestBudget)
	assert.True(t, cfg.CrawlerEnabled)
	assert.True(t, cfg.CrawlerSearchEnabled)
	assert.Equal(t, 0.90, cfg.MatchAutoLink)
	assert.Equal(t, 0.70, cfg.MatchReview)
	assert.Equal(t, 90, cfg.MatchRejectMemoryDays)
}

func TestCrawlerEnvOverrides(t *testing.T) {
	clearCrawlerEnv(t)

	t.Setenv("CRAWLER_CONTACT_URL", "https://hubel.example/bot")
	t.Setenv("CRAWLER_MIN_INTERVAL", "2s")
	t.Setenv("CRAWLER_MAX_CONCURRENCY", "3")
	t.Setenv("CRAWLER_HTTP_TIMEOUT", "45s")
	t.Setenv("CRAWLER_MAX_ATTEMPTS", "5")
	t.Setenv("CRAWLER_LEASE_TIMEOUT", "20m")
	t.Setenv("CRAWLER_MAX_DEPTH", "4")
	t.Setenv("CRAWLER_DAILY_REQUEST_BUDGET", "30000")
	t.Setenv("CRAWLER_ENABLED", "false")
	t.Setenv("CRAWLER_SEARCH_ENABLED", "false")
	t.Setenv("MATCH_AUTO_LINK", "0.95")
	t.Setenv("MATCH_REVIEW", "0.65")
	t.Setenv("MATCH_REJECT_MEMORY_DAYS", "30")

	cfg, err := Load()
	require.NoError(t, err)

	assert.Equal(t, "https://hubel.example/bot", cfg.CrawlerContactURL)
	assert.Equal(t, 2*time.Second, cfg.CrawlerMinInterval)
	assert.Equal(t, 3, cfg.CrawlerMaxConcurrency)
	assert.Equal(t, 45*time.Second, cfg.CrawlerHTTPTimeout)
	assert.Equal(t, 5, cfg.CrawlerMaxAttempts)
	assert.Equal(t, 20*time.Minute, cfg.CrawlerLeaseTimeout)
	assert.Equal(t, 4, cfg.CrawlerMaxDepth)
	assert.Equal(t, int64(30000), cfg.CrawlerDailyRequestBudget)
	assert.False(t, cfg.CrawlerEnabled)
	assert.False(t, cfg.CrawlerSearchEnabled)
	assert.Equal(t, 0.95, cfg.MatchAutoLink)
	assert.Equal(t, 0.65, cfg.MatchReview)
	assert.Equal(t, 30, cfg.MatchRejectMemoryDays)
}

func TestIngestionDefaults(t *testing.T) {
	clearCrawlerEnv(t)
	clearEtradeEnv(t)

	cfg, err := Load()
	require.NoError(t, err)

	assert.Equal(t, "https://etrade.gov.et", cfg.EtradeBaseURL)
	assert.Equal(t, time.Second, cfg.EtradeMinInterval)
	assert.Equal(t, int64(30000), cfg.EtradeDailyRequestBudget)
	assert.Equal(t, int64(100000), cfg.CrawlerDailyRequestBudget)
	assert.Equal(t, 3*time.Second, cfg.LookupWait)
	assert.Equal(t, 90, cfg.RecheckFetchedDays)
	assert.Equal(t, 180, cfg.RecheckAbsentDays)
	assert.Equal(t, 30, cfg.ClaimedRecheckDays)
	assert.Equal(t, 2*time.Minute, cfg.EtradeHeartbeatTTL)
	assert.Equal(t, 4000, cfg.EtradePriorityReserve)
	assert.Equal(t, 10000, cfg.EtradeStopAfterAbsent)
	assert.Equal(t, int64(1000000), cfg.EtradeMaxRangeWidth)
	assert.Equal(t, 100, cfg.SurveySamplesPerAnchor)
	assert.InDelta(t, 0.20, cfg.SurveyMinHitRate, 0.001)
	assert.False(t, cfg.EtradeInsecureSkipVerify)
}

var etradeEnvVars = []string{
	"ETRADE_BASE_URL",
	"ETRADE_USER_AGENT",
	"ETRADE_MIN_INTERVAL",
	"ETRADE_MAX_CONCURRENCY",
	"ETRADE_TIMEOUT",
	"ETRADE_CA_FILE",
	"ETRADE_INSECURE_SKIP_VERIFY",
	"ETRADE_DAILY_REQUEST_BUDGET",
	"ETRADE_PRIORITY_RESERVE",
	"ETRADE_HEARTBEAT_TTL",
	"ETRADE_STOP_AFTER_ABSENT",
	"ETRADE_MAX_RANGE_WIDTH",
	"LOOKUP_WAIT",
	"RECHECK_FETCHED_DAYS",
	"RECHECK_ABSENT_DAYS",
	"CLAIMED_RECHECK_DAYS",
	"SURVEY_SAMPLES_PER_ANCHOR",
	"SURVEY_MIN_HIT_RATE",
}

func clearEtradeEnv(t *testing.T) {
	t.Helper()
	for _, key := range etradeEnvVars {
		key := key
		value, ok := os.LookupEnv(key)
		if !ok {
			continue
		}
		require.NoError(t, os.Unsetenv(key))
		t.Cleanup(func() {
			_ = os.Setenv(key, value)
		})
	}
}
