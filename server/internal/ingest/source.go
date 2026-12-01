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

// Reporter is an optional Source capability: the source can describe one of
// its runs. The CLI returns a usage error rather than panicking when a source
// does not implement it.
type Reporter interface {
	Status(ctx context.Context, runID uuid.UUID) (any, error)
}

// SourceReporter is an optional capability for sources whose status is not a
// crawl_runs row. The CLI asks for it before resolving a run id.
type SourceReporter interface {
	SourceStatus(ctx context.Context) (any, error)
}

// SourceRetrier is an optional capability for requeueing source-local work
// without a crawl run. The CLI asks for it before resolving a run id.
type SourceRetrier interface {
	SourceRetry(ctx context.Context) (int64, error)
}

// Retryer is an optional Source capability: the source can requeue the failed
// work items of one of its runs. The CLI branches on this capability and never
// special-cases a source name.
type Retryer interface {
	Retry(ctx context.Context, runID uuid.UUID) (int64, error)
}

// PageSource is the pure adapter half of a page-based source. It never fetches
// and never writes: the driver owns HTTP and persistence.
type PageSource interface {
	Name() string
	Seeds() []WorkItem
	Parse(item WorkItem, body []byte) (Result, error)
}

// ContentTypeAcceptor is an optional PageSource capability. A source that
// returns non-HTML work items declares which content types it accepts per work
// kind. Sources that do not implement it keep the HTML-only default.
type ContentTypeAcceptor interface {
	Accepts(kind, contentType string) bool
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

// Request is one HTTP request a PageSource needs for a work item. A zero
// Method means GET, which keeps ordinary page sources unchanged.
type Request struct {
	Method      string
	URL         string
	ContentType string
	Body        []byte
}

// RequestSource is an optional PageSource capability for sources whose data is
// served by a JSON API instead of plain pages. The driver executes the
// returned request through the shared fetch policy, so robots, pacing, retries,
// and the daily budget still apply.
type RequestSource interface {
	Request(item WorkItem) (Request, error)
}

// Poster is an optional Fetcher capability. The page driver uses it only when a
// RequestSource asks for a POST; sources that fetch ordinary pages never need
// it.
type Poster interface {
	Post(ctx context.Context, url, contentType string, body []byte) (Response, error)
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
	Categories   []Category
	Attributes   []Attribute
	Descriptions Descriptions
	Extras       map[string]any
	Flags        []string
	Raw          map[string]any
	// Emails is every published company email, in source order. The first
	// valid, non-placeholder address is the canonical contact email. Appended
	// last and omitted when empty so existing sources' payload hashes stay
	// byte-identical.
	Emails []string `json:"Emails,omitempty"`
}

// Category is one sector -> subcategory pair as the source publishes it. A
// business may have many. Path preserves every link in the published trail.
type Category struct {
	SectorLabel   string
	CategoryLabel string
	SectorSlug    string
	CategorySlug  string
	Path          []CategoryLink
}

// CategoryLink is one link in a published category path.
type CategoryLink struct {
	Label string
	Slug  string
	URL   string
}

// Attribute is one captured company field the source publishes. Key is stable,
// Label is the raw source label, and Raw keeps hrefs, HTML, and similar values.
type Attribute struct {
	Key   string
	Label string
	Value string
	Raw   map[string]any
}

// Descriptions holds the published summaries. The HTML variants are kept for
// provenance; Value copies are plain text.
type Descriptions struct {
	Short     string
	Long      string
	ShortHTML string
	LongHTML  string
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

// Fetcher performs polite, retrying HTTP GETs. A source whose discovery runs
// through a JSON API uses the optional Poster capability as well.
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
	ID     uuid.UUID `json:"id"`
	Source string    `json:"source"`
	Status string    `json:"status"`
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
	IndexDone  int64 `json:"index_done"`
	DetailDone int64 `json:"detail_done"`
	New        int64 `json:"new"`
	Updated    int64 `json:"updated"`
	Skipped    int64 `json:"skipped"`
	Invalid    int64 `json:"invalid"`
	Requests   int64 `json:"requests"`
	Errors     int64 `json:"errors"`
}
