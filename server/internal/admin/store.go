// Package admin contains data access for the internal admin dashboard. It never
// constructs an ingest.Source; command capability comes from source_registry.
package admin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
)

// ErrNotFound is returned when an admin resource does not exist.
var ErrNotFound = errors.New("admin: not found")

// ErrNotCrawler is returned when a command targets a provenance-only source.
var ErrNotCrawler = errors.New("admin: not a crawler source")

// ErrUnsupportedCommand is returned when a source lacks a capability.
var ErrUnsupportedCommand = errors.New("admin: unsupported command")

// Store is the read model for the admin app plus the transactional command
// writer. The worker-facing control store lives in internal/ingest/control.
type Store struct {
	pool *pgxpool.Pool
}

// NewStore creates an admin store over the shared pool.
func NewStore(pool *pgxpool.Pool) *Store {
	return &Store{pool: pool}
}

// --- overview ---------------------------------------------------------------

type Overview struct {
	Businesses BusinessCounts `json:"businesses"`
	Claims     ClaimCounts    `json:"claims"`
	Conflicts  ConflictCounts `json:"conflicts"`
	BySource   []SourceCount  `json:"by_source"`
	ByStatus   []StatusCount  `json:"by_operational_status"`
}

type BusinessCounts struct {
	Total      int64 `json:"total"`
	Claimed    int64 `json:"claimed"`
	Unclaimed  int64 `json:"unclaimed"`
	AddedToday int64 `json:"added_today"`
}

type ClaimCounts struct {
	Pending  int64 `json:"pending"`
	Approved int64 `json:"approved"`
	Rejected int64 `json:"rejected"`
	Revoked  int64 `json:"revoked"`
}

type ConflictCounts struct {
	Open          int64 `json:"open"`
	ResolvedLast7 int64 `json:"resolved_last_7d"`
}

type SourceCount struct {
	Source string `json:"source"`
	Count  int64  `json:"count"`
}

type StatusCount struct {
	Status string `json:"status"`
	Count  int64  `json:"count"`
}

// claimedPredicate is the single definition of "claimed" used by the whole
// admin app. Callers qualify businesses as b.
const claimedPredicate = `(EXISTS (
	SELECT 1 FROM memberships m WHERE m.business_id = b.id AND m.role = 'owner'
) OR EXISTS (
	SELECT 1 FROM membership_claims c WHERE c.business_id = b.id AND c.status = 'approved'
))`

// Overview returns coverage and moderation counters. It is a handful of
// indexed aggregate queries, never one query per business.
func (s *Store) Overview(ctx context.Context) (Overview, error) {
	var o Overview
	err := s.pool.QueryRow(ctx, `
		SELECT
			(SELECT count(*) FROM businesses b
			 WHERE b.deleted_at IS NULL AND b.merged_into IS NULL),
			(SELECT count(*) FROM businesses b
			 WHERE b.deleted_at IS NULL AND b.merged_into IS NULL AND `+claimedPredicate+`),
			(SELECT count(*) FROM membership_claims WHERE status = 'pending'),
			(SELECT count(*) FROM membership_claims WHERE status = 'approved'),
			(SELECT count(*) FROM membership_claims WHERE status = 'rejected'),
			(SELECT count(*) FROM membership_claims WHERE status = 'revoked'),
			(SELECT count(*) FROM business_conflicts WHERE status = 'open'),
			(SELECT count(*) FROM business_conflicts
			 WHERE status = 'resolved' AND resolved_at >= NOW() - INTERVAL '7 days'),
			(SELECT count(*) FROM businesses b
			 WHERE b.deleted_at IS NULL AND b.merged_into IS NULL
			   AND b.created_at >= (date_trunc('day', now() AT TIME ZONE 'UTC') AT TIME ZONE 'UTC'))
	`).Scan(
		&o.Businesses.Total,
		&o.Businesses.Claimed,
		&o.Claims.Pending,
		&o.Claims.Approved,
		&o.Claims.Rejected,
		&o.Claims.Revoked,
		&o.Conflicts.Open,
		&o.Conflicts.ResolvedLast7,
		&o.Businesses.AddedToday,
	)
	if err != nil {
		return Overview{}, fmt.Errorf("admin: overview: %w", err)
	}
	o.Businesses.Unclaimed = o.Businesses.Total - o.Businesses.Claimed

	o.BySource, err = s.countBy(ctx, `
		SELECT b.data_source, count(*)::bigint
		FROM businesses b
		WHERE b.deleted_at IS NULL AND b.merged_into IS NULL
		GROUP BY b.data_source
		ORDER BY count(*) DESC, b.data_source
	`)
	if err != nil {
		return Overview{}, err
	}
	o.ByStatus, err = s.statusCounts(ctx, `
		SELECT b.operational_status, count(*)::bigint
		FROM businesses b
		WHERE b.deleted_at IS NULL AND b.merged_into IS NULL
		GROUP BY b.operational_status
		ORDER BY count(*) DESC, b.operational_status
	`)
	if err != nil {
		return Overview{}, err
	}
	return o, nil
}

func (s *Store) countBy(ctx context.Context, query string) ([]SourceCount, error) {
	rows, err := s.pool.Query(ctx, query)
	if err != nil {
		return nil, fmt.Errorf("admin: overview source counts: %w", err)
	}
	defer rows.Close()
	out := []SourceCount{}
	for rows.Next() {
		var item SourceCount
		if err := rows.Scan(&item.Source, &item.Count); err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func (s *Store) statusCounts(ctx context.Context, query string) ([]StatusCount, error) {
	rows, err := s.pool.Query(ctx, query)
	if err != nil {
		return nil, fmt.Errorf("admin: overview status counts: %w", err)
	}
	defer rows.Close()
	out := []StatusCount{}
	for rows.Next() {
		var item StatusCount
		if err := rows.Scan(&item.Status, &item.Count); err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

// --- companies --------------------------------------------------------------

type CompanyFilter struct {
	Query          string
	Claimed        *bool
	Source         string
	Status         string
	OpenConflict   bool
	IncludeMerged  bool
	IncludeDeleted bool
	Page           int
	PerPage        int
	Sort           string
}

type CompanyListItem struct {
	ID                uuid.UUID `json:"id"`
	RegisteredName    string    `json:"registered_name"`
	TradeName         *string   `json:"trade_name,omitempty"`
	TIN               string    `json:"tin"`
	DataSource        string    `json:"data_source"`
	OperationalStatus string    `json:"operational_status"`
	Claimed           bool      `json:"claimed"`
	PendingClaim      bool      `json:"pending_claim"`
	OpenConflicts     int64     `json:"open_conflicts"`
	UpdatedAt         time.Time `json:"updated_at"`
}

// ListCompanies returns a page of companies and the total matching count.
func (s *Store) ListCompanies(ctx context.Context, f CompanyFilter) ([]CompanyListItem, int64, error) {
	if f.Page < 1 {
		f.Page = 1
	}
	if f.PerPage < 1 {
		f.PerPage = 50
	}
	if f.PerPage > 100 {
		f.PerPage = 100
	}

	var (
		where []string
		args  []any
	)
	add := func(format string, value any) {
		args = append(args, value)
		where = append(where, fmt.Sprintf(format, len(args)))
	}
	if !f.IncludeMerged {
		where = append(where, "b.merged_into IS NULL")
	}
	if !f.IncludeDeleted {
		where = append(where, "b.deleted_at IS NULL")
	}
	if q := strings.TrimSpace(f.Query); q != "" {
		args = append(args, q)
		n := len(args)
		where = append(where,
			fmt.Sprintf("(b.normalized_name ILIKE '%%' || $%d || '%%' OR b.tin = $%d)", n, n))
	}
	if f.Claimed != nil {
		if *f.Claimed {
			where = append(where, claimedPredicate)
		} else {
			where = append(where, "NOT "+claimedPredicate)
		}
	}
	if f.Source != "" {
		add("b.data_source = $%d", f.Source)
	}
	if f.Status != "" {
		add("b.operational_status = $%d", f.Status)
	}
	if f.OpenConflict {
		where = append(where,
			"EXISTS (SELECT 1 FROM business_conflicts c WHERE c.business_id = b.id AND c.status = 'open')")
	}

	whereSQL := ""
	if len(where) > 0 {
		whereSQL = " WHERE " + strings.Join(where, " AND ")
	}

	var total int64
	if err := s.pool.QueryRow(ctx, `SELECT count(*) FROM businesses b`+whereSQL, args...).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("admin: count companies: %w", err)
	}

	order := "b.updated_at DESC, b.id"
	switch f.Sort {
	case "created":
		order = "b.created_at DESC, b.id"
	case "name":
		order = "b.registered_name ASC, b.id"
	}

	listArgs := append(append([]any{}, args...), f.PerPage, (f.Page-1)*f.PerPage)
	query := `
		SELECT b.id,
		       b.registered_name,
		       b.trade_name,
		       COALESCE(b.tin, ''),
		       b.data_source,
		       b.operational_status,
		       ` + claimedPredicate + ` AS claimed,
		       EXISTS (SELECT 1 FROM membership_claims pc
		               WHERE pc.business_id = b.id AND pc.status = 'pending') AS pending_claim,
		       (SELECT count(*) FROM business_conflicts bc
		        WHERE bc.business_id = b.id AND bc.status = 'open') AS open_conflicts,
		       b.updated_at
		FROM businesses b` + whereSQL + `
		ORDER BY ` + order + `
		LIMIT $` + fmt.Sprint(len(args)+1) + ` OFFSET $` + fmt.Sprint(len(args)+2)

	rows, err := s.pool.Query(ctx, query, listArgs...)
	if err != nil {
		return nil, 0, fmt.Errorf("admin: list companies: %w", err)
	}
	defer rows.Close()

	out := []CompanyListItem{}
	for rows.Next() {
		var item CompanyListItem
		if err := rows.Scan(&item.ID, &item.RegisteredName, &item.TradeName, &item.TIN,
			&item.DataSource, &item.OperationalStatus, &item.Claimed, &item.PendingClaim,
			&item.OpenConflicts, &item.UpdatedAt); err != nil {
			return nil, 0, err
		}
		out = append(out, item)
	}
	return out, total, rows.Err()
}

type Company struct {
	ID                uuid.UUID  `json:"id"`
	TIN               string     `json:"tin"`
	RegisteredName    string     `json:"registered_name"`
	TradeName         *string    `json:"trade_name,omitempty"`
	RegisteredNameAm  *string    `json:"registered_name_am,omitempty"`
	BusinessType      string     `json:"business_type"`
	OperationalStatus string     `json:"operational_status"`
	RegistrationDate  *time.Time `json:"registration_date,omitempty"`
	Address           string     `json:"address"`
	ContactPhone      *string    `json:"contact_phone,omitempty"`
	ContactEmail      *string    `json:"contact_email,omitempty"`
	Website           *string    `json:"website,omitempty"`
	DataSource        string     `json:"data_source"`
	SourceSyncedAt    *time.Time `json:"source_synced_at,omitempty"`
	CreatedAt         time.Time  `json:"created_at"`
	UpdatedAt         time.Time  `json:"updated_at"`
	DeletedAt         *time.Time `json:"deleted_at,omitempty"`
	MergedInto        *uuid.UUID `json:"merged_into,omitempty"`
	Claimed           bool       `json:"claimed"`
	PendingClaim      bool       `json:"pending_claim"`
}

type CompanySource struct {
	Source       string     `json:"source"`
	DisplayName  string     `json:"display_name"`
	TrustRank    int        `json:"trust_rank"`
	Status       string     `json:"status"`
	LinkMethod   string     `json:"link_method"`
	Confidence   *float64   `json:"confidence,omitempty"`
	LastSyncedAt *time.Time `json:"last_synced_at,omitempty"`
}

type CompanyClaim struct {
	ID               uuid.UUID  `json:"id"`
	RequesterUserID  string     `json:"requester_user_id"`
	Status           string     `json:"status"`
	RequestedAt      time.Time  `json:"requested_at"`
	ReviewedAt       *time.Time `json:"reviewed_at,omitempty"`
	ReviewedByUserID *string    `json:"reviewed_by_user_id,omitempty"`
	RejectionReason  *string    `json:"rejection_reason,omitempty"`
}

type CompanyConflict struct {
	ID              int64           `json:"id"`
	Field           string          `json:"field"`
	CandidateValue  json.RawMessage `json:"candidate_value,omitempty"`
	CandidateSource string          `json:"candidate_source"`
	ChosenValue     json.RawMessage `json:"chosen_value,omitempty"`
	ChosenSource    string          `json:"chosen_source"`
	Rule            *string         `json:"rule,omitempty"`
	Status          string          `json:"status"`
	CreatedAt       *time.Time      `json:"created_at,omitempty"`
	ResolvedAt      *time.Time      `json:"resolved_at,omitempty"`
}

type CompanyPhone struct {
	Number    string  `json:"number"`
	Kind      *string `json:"kind,omitempty"`
	Source    string  `json:"source"`
	IsPrimary bool    `json:"is_primary"`
}

type CompanyCategory struct {
	Source        string `json:"source"`
	SectorSlug    string `json:"sector_slug"`
	SectorLabel   string `json:"sector_label"`
	CategorySlug  string `json:"category_slug"`
	CategoryLabel string `json:"category_label"`
}

type CompanyLicense struct {
	ID                uuid.UUID  `json:"id"`
	LicenseNumber     *string    `json:"license_number,omitempty"`
	TradeName         *string    `json:"trade_name,omitempty"`
	Status            *int       `json:"status,omitempty"`
	StatusDescription *string    `json:"status_description,omitempty"`
	Region            *string    `json:"region,omitempty"`
	RenewedTo         *time.Time `json:"renewed_to,omitempty"`
}

type CompanyManager struct {
	Position *string `json:"position,omitempty"`
	Name     *string `json:"name,omitempty"`
	NameEn   *string `json:"name_en,omitempty"`
}

type CompanyDetail struct {
	Business   Company           `json:"business"`
	Sources    []CompanySource   `json:"sources"`
	Claims     []CompanyClaim    `json:"claims"`
	Conflicts  []CompanyConflict `json:"conflicts"`
	Phones     []CompanyPhone    `json:"phones"`
	Categories []CompanyCategory `json:"categories"`
	Licenses   []CompanyLicense  `json:"licenses"`
	Managers   []CompanyManager  `json:"managers"`
}

// Company loads the canonical row and its bounded nested collections.
func (s *Store) Company(ctx context.Context, id uuid.UUID) (*CompanyDetail, error) {
	var (
		b        Company
		merged   pgtype.UUID
		deleted  pgtype.Timestamptz
		regDate  pgtype.Date
		syncedAt pgtype.Timestamptz
	)
	err := s.pool.QueryRow(ctx, `
		SELECT b.id, COALESCE(b.tin, ''), b.registered_name, b.trade_name,
		       b.registered_name_am, b.business_type, b.operational_status,
		       b.registration_date, b.address, b.contact_phone, b.contact_email,
		       b.website, b.data_source, b.source_synced_at, b.created_at,
		       b.updated_at, b.deleted_at, b.merged_into,
		       `+claimedPredicate+`,
		       EXISTS (SELECT 1 FROM membership_claims c
		               WHERE c.business_id = b.id AND c.status = 'pending')
		FROM businesses b
		WHERE b.id = $1
	`, id).Scan(
		&b.ID, &b.TIN, &b.RegisteredName, &b.TradeName, &b.RegisteredNameAm,
		&b.BusinessType, &b.OperationalStatus, &regDate, &b.Address,
		&b.ContactPhone, &b.ContactEmail, &b.Website, &b.DataSource, &syncedAt,
		&b.CreatedAt, &b.UpdatedAt, &deleted, &merged, &b.Claimed, &b.PendingClaim,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("admin: company %s: %w", id, err)
	}
	if regDate.Valid {
		t := regDate.Time
		b.RegistrationDate = &t
	}
	if syncedAt.Valid {
		t := syncedAt.Time
		b.SourceSyncedAt = &t
	}
	if deleted.Valid {
		t := deleted.Time
		b.DeletedAt = &t
	}
	if merged.Valid {
		m := uuid.UUID(merged.Bytes)
		b.MergedInto = &m
	}

	d := &CompanyDetail{Business: b}
	if err := s.loadCompanyNested(ctx, d); err != nil {
		return nil, err
	}
	return d, nil
}

func (s *Store) loadCompanyNested(ctx context.Context, d *CompanyDetail) error {
	id := d.Business.ID

	rows, err := s.pool.Query(ctx, `
		SELECT bs.source, sr.display_name, sr.trust_rank, bs.status, bs.link_method,
		       bs.confidence::float8, bs.last_synced_at
		FROM business_sources bs
		JOIN source_registry sr ON sr.source = bs.source
		WHERE bs.business_id = $1
		ORDER BY sr.trust_rank, bs.source
	`, id)
	if err != nil {
		return fmt.Errorf("admin: company sources: %w", err)
	}
	for rows.Next() {
		var item CompanySource
		if err := rows.Scan(&item.Source, &item.DisplayName, &item.TrustRank, &item.Status,
			&item.LinkMethod, &item.Confidence, &item.LastSyncedAt); err != nil {
			rows.Close()
			return err
		}
		d.Sources = append(d.Sources, item)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}

	claimRows, err := s.pool.Query(ctx, `
		SELECT id, requester_user_id, status, requested_at, reviewed_at,
		       reviewed_by_user_id, rejection_reason
		FROM membership_claims
		WHERE business_id = $1
		ORDER BY requested_at DESC
	`, id)
	if err != nil {
		return fmt.Errorf("admin: company claims: %w", err)
	}
	for claimRows.Next() {
		var item CompanyClaim
		if err := claimRows.Scan(&item.ID, &item.RequesterUserID, &item.Status,
			&item.RequestedAt, &item.ReviewedAt, &item.ReviewedByUserID,
			&item.RejectionReason); err != nil {
			claimRows.Close()
			return err
		}
		d.Claims = append(d.Claims, item)
	}
	claimRows.Close()
	if err := claimRows.Err(); err != nil {
		return err
	}

	d.Conflicts, err = s.conflictsForBusiness(ctx, id)
	if err != nil {
		return err
	}

	phoneRows, err := s.pool.Query(ctx, `
		SELECT number, kind, source, is_primary
		FROM business_phones
		WHERE business_id = $1
		ORDER BY is_primary DESC, number
	`, id)
	if err != nil {
		return fmt.Errorf("admin: company phones: %w", err)
	}
	for phoneRows.Next() {
		var item CompanyPhone
		if err := phoneRows.Scan(&item.Number, &item.Kind, &item.Source, &item.IsPrimary); err != nil {
			phoneRows.Close()
			return err
		}
		d.Phones = append(d.Phones, item)
	}
	phoneRows.Close()
	if err := phoneRows.Err(); err != nil {
		return err
	}

	catRows, err := s.pool.Query(ctx, `
		SELECT source, sector_slug, sector_label, category_slug, category_label
		FROM business_categories
		WHERE business_id = $1
		ORDER BY sector_label, category_label
	`, id)
	if err != nil {
		return fmt.Errorf("admin: company categories: %w", err)
	}
	for catRows.Next() {
		var item CompanyCategory
		if err := catRows.Scan(&item.Source, &item.SectorSlug, &item.SectorLabel,
			&item.CategorySlug, &item.CategoryLabel); err != nil {
			catRows.Close()
			return err
		}
		d.Categories = append(d.Categories, item)
	}
	catRows.Close()
	if err := catRows.Err(); err != nil {
		return err
	}

	licRows, err := s.pool.Query(ctx, `
		SELECT id, license_number, trade_name, status, status_description, region, renewed_to
		FROM business_licenses
		WHERE business_id = $1
		ORDER BY renewed_to DESC NULLS LAST, license_number
		LIMIT 50
	`, id)
	if err != nil {
		return fmt.Errorf("admin: company licenses: %w", err)
	}
	for licRows.Next() {
		var (
			item    CompanyLicense
			status  pgtype.Int4
			renewed pgtype.Date
		)
		if err := licRows.Scan(&item.ID, &item.LicenseNumber, &item.TradeName, &status,
			&item.StatusDescription, &item.Region, &renewed); err != nil {
			licRows.Close()
			return err
		}
		if status.Valid {
			v := int(status.Int32)
			item.Status = &v
		}
		if renewed.Valid {
			t := renewed.Time
			item.RenewedTo = &t
		}
		d.Licenses = append(d.Licenses, item)
	}
	licRows.Close()
	if err := licRows.Err(); err != nil {
		return err
	}

	mgrRows, err := s.pool.Query(ctx, `
		SELECT position, name, name_en
		FROM business_managers
		WHERE business_id = $1
		ORDER BY position, name_en NULLS LAST, name NULLS LAST
		LIMIT 50
	`, id)
	if err != nil {
		return fmt.Errorf("admin: company managers: %w", err)
	}
	for mgrRows.Next() {
		var item CompanyManager
		if err := mgrRows.Scan(&item.Position, &item.Name, &item.NameEn); err != nil {
			mgrRows.Close()
			return err
		}
		d.Managers = append(d.Managers, item)
	}
	mgrRows.Close()
	return mgrRows.Err()
}

func (s *Store) conflictsForBusiness(ctx context.Context, id uuid.UUID) ([]CompanyConflict, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT id, field, candidate_value, candidate_source, chosen_value,
		       chosen_source, rule, status, created_at, resolved_at
		FROM business_conflicts
		WHERE business_id = $1 AND status = 'open'
		ORDER BY created_at DESC NULLS LAST, id DESC
	`, id)
	if err != nil {
		return nil, fmt.Errorf("admin: company conflicts: %w", err)
	}
	defer rows.Close()

	out := []CompanyConflict{}
	for rows.Next() {
		var item CompanyConflict
		if err := rows.Scan(&item.ID, &item.Field, &item.CandidateValue, &item.CandidateSource,
			&item.ChosenValue, &item.ChosenSource, &item.Rule, &item.Status,
			&item.CreatedAt, &item.ResolvedAt); err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

type SourceRecord struct {
	ID            int64           `json:"id"`
	Source        string          `json:"source"`
	Kind          string          `json:"kind"`
	ExternalKey   string          `json:"external_key"`
	TIN           *string         `json:"tin,omitempty"`
	BusinessID    *uuid.UUID      `json:"business_id,omitempty"`
	SourceURL     string          `json:"source_url"`
	Payload       json.RawMessage `json:"payload"`
	PublishStatus string          `json:"publish_status"`
	FirstSeenAt   *time.Time      `json:"first_seen_at,omitempty"`
	LastSeenAt    *time.Time      `json:"last_seen_at,omitempty"`
}

// CompanySourceRecords pages the raw provenance for one company.
func (s *Store) CompanySourceRecords(ctx context.Context, id uuid.UUID, page, perPage int) ([]SourceRecord, int64, error) {
	if page < 1 {
		page = 1
	}
	if perPage < 1 {
		perPage = 50
	}
	if perPage > 100 {
		perPage = 100
	}

	var total int64
	if err := s.pool.QueryRow(ctx,
		`SELECT count(*) FROM business_source_records WHERE business_id = $1`, id).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("admin: count source records: %w", err)
	}

	rows, err := s.pool.Query(ctx, `
		SELECT id, source, kind, external_key, tin, business_id, source_url,
		       payload, publish_status, first_seen_at, last_seen_at
		FROM business_source_records
		WHERE business_id = $1
		ORDER BY first_seen_at DESC NULLS LAST, id DESC
		LIMIT $2 OFFSET $3
	`, id, perPage, (page-1)*perPage)
	if err != nil {
		return nil, 0, fmt.Errorf("admin: list source records: %w", err)
	}
	defer rows.Close()

	out := []SourceRecord{}
	for rows.Next() {
		var item SourceRecord
		if err := rows.Scan(&item.ID, &item.Source, &item.Kind, &item.ExternalKey, &item.TIN,
			&item.BusinessID, &item.SourceURL, &item.Payload, &item.PublishStatus,
			&item.FirstSeenAt, &item.LastSeenAt); err != nil {
			return nil, 0, err
		}
		out = append(out, item)
	}
	return out, total, rows.Err()
}
