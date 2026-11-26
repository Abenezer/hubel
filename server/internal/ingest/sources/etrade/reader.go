package etrade

import (
	"context"
	"encoding/json"
	"time"

	"github.com/google/uuid"

	"hubel/server/internal/business"
)

// SourceRecord is one business_source_records row returned to the admin API.
type SourceRecord struct {
	ID            int64           `json:"id"`
	Source        string          `json:"source"`
	Kind          string          `json:"kind"`
	ExternalKey   string          `json:"external_key"`
	TIN           *string         `json:"tin,omitempty"`
	BusinessID    *uuid.UUID      `json:"business_id,omitempty"`
	SourceURL     string          `json:"source_url"`
	Payload       json.RawMessage `json:"payload"`
	PayloadHash   string          `json:"payload_hash"`
	PublishStatus string          `json:"publish_status"`
	ConflictNote  *string         `json:"conflict_note,omitempty"`
	FirstSeenAt   *time.Time      `json:"first_seen_at,omitempty"`
	LastSeenAt    *time.Time      `json:"last_seen_at,omitempty"`
	AppliedAt     *time.Time      `json:"applied_at,omitempty"`
	IndexedAt     *time.Time      `json:"indexed_at,omitempty"`
}

// Reader is the full etrade surface used by the admin endpoints. The public
// TIN lookup depends on the narrower handlers.TINReader instead.
type Reader interface {
	GetDetail(ctx context.Context, tin string) (*business.Detail, error)
	GetProbe(ctx context.Context, tin string) (*Probe, error)
	EnqueueFetch(ctx context.Context, tin string) (bool, error)
	WorkerHealthy(ctx context.Context, ttl time.Duration) (bool, error)
	SourceRecords(ctx context.Context, tin string) ([]SourceRecord, error)
	Status(ctx context.Context) (*Status, error)
}

var _ Reader = (*PostgresStore)(nil)
