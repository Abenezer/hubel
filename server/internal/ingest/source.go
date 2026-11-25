// Package ingest defines the contracts shared by every ingestion source: the
// fetch client, the publisher, the persistent store, and the crawler drivers.
package ingest

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/rs/zerolog"
)

// Source is a long-running ingestion job. Etrade implements it directly; the
// AddisBiz page crawler is implemented by the pagecrawl driver around a
// PageSource.
type Source interface {
	Name() string
	Run(ctx context.Context, deps Deps) error
}

// PageSource is the pure adapter half of a page-based source. It never fetches
// and never writes: the driver owns HTTP and persistence.
type PageSource interface {
	Name() string
	Seeds() []WorkItem
	Parse(item WorkItem, body []byte) (Result, error)
}

// WorkItem is one queued URL. Key is the source-specific identity used to
// dedupe work rows; for AddisBiz details it is the numeric business id.
type WorkItem struct {
	Kind     string
	URL      string
	Key      string
	Depth    int
	Priority int
}

// Result is what a PageSource extracts from one page.
type Result struct {
	Next   []WorkItem
	Record *Record
}

// Record is the normalized source object handed to the publisher.
type Record struct {
	SourceKey    string
	Kind         string
	SourceURL    string
	TIN          string
	Name         string
	Phones       []Phone
	Website      string
	Address      Address
	Sector       string
	Category     string
	SectorSlug   string // path slug, e.g. "hospitality"
	CategorySlug string // path slug, e.g. "hotels"
	Extras       map[string]any
	Flags        []string
	Raw          map[string]any
}

// Phone is one phone number with its role.
type Phone struct {
	Kind   string // mobile | office | fax | other
	Number string
}

// Address is the postal-style address the directory publishes.
type Address struct {
	Street  string
	City    string
	Region  string
	Country string
}

// Response is a successful HTTP response. Attempts counts every HTTP call the
// fetcher made, including retries, so the daily budget reflects real traffic.
type Response struct {
	StatusCode  int
	Body        []byte
	ContentType string
	FinalURL    string
	Attempts    int // total HTTP attempts, including retries; used for the day budget
}

// Fetcher performs polite, retrying HTTP GETs.
type Fetcher interface {
	Get(ctx context.Context, url string) (Response, error)
}

// Publisher writes one source record and its canonical business changes inside
// the caller's transaction.
type Publisher interface {
	Publish(ctx context.Context, tx pgx.Tx, rec *Record) (PublishResult, error)
}

// PublishResult reports what the publisher did.
type PublishResult struct {
	BusinessID uuid.UUID
	Created    bool
	Linked     bool
	Conflicts  int
	Status     string // applied, updated, unchanged, linked, skipped_*, invalid
}

// SourceInfo is the registry row for a source.
type SourceInfo struct {
	Source      string
	DisplayName string
	TrustRank   int
	Enabled     bool
}

// Store is the shared persistence contract used by drivers and sources.
type Store interface {
	ResolveSource(ctx context.Context, source string) (SourceInfo, error)
	TryLock(ctx context.Context, source string) (release func(), ok bool, err error)
	Usage(ctx context.Context, source string, day time.Time) (int64, error)
	AddUsage(ctx context.Context, tx pgx.Tx, source string, day time.Time, requests int, details map[string]int) error
}

// Indexer updates the derived search index after a successful publish.
type Indexer interface {
	IndexBusiness(ctx context.Context, businessID uuid.UUID) error
}

// Deps is everything a Source or page driver needs.
type Deps struct {
	Fetch   Fetcher
	Publish Publisher
	Store   Store
	Indexer Indexer // optional; nil disables indexing
	Log     zerolog.Logger
	Config  Config
}

// Config is the runtime configuration for one source run.
type Config struct {
	Source                string
	ContactURL            string
	MinInterval           time.Duration
	MaxConcurrency        int
	HTTPTimeout           time.Duration
	MaxAttempts           int
	LeaseTimeout          time.Duration
	MaxDepth              int
	DailyRequestBudget    int64
	Enabled               bool
	SearchEnabled         bool
	MatchAutoLink         float64
	MatchReview           float64
	MatchRejectMemoryDays int
}

// Run is one crawl_runs row.
type Run struct {
	ID     uuid.UUID
	Source string
	Status string
}

// Work is one claimed crawl_work row.
type Work struct {
	ID       int64
	RunID    uuid.UUID
	Kind     string
	URL      string
	Key      string
	Depth    int
	Priority int
	Attempts int
	Status   string
}

// WorkOutcome is the terminal (or retry) result of one work item.
type WorkOutcome struct {
	Status        string // queued, done, failed, skipped
	HTTPStatus    int
	ErrText       string
	NextAttemptAt time.Time
	Next          []WorkItem
	Requests      int
	Published     *PublishResult
	Invalid       bool
}

// RunCounters is the aggregate progress of a run.
type RunCounters struct {
	IndexDone  int64
	DetailDone int64
	New        int64
	Updated    int64
	Skipped    int64
	Invalid    int64
	Requests   int64
	Errors     int64
}
