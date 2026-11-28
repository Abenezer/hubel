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
	Source        string     `json:"source"`
	SectorID      *uuid.UUID `json:"sector_id,omitempty"`
	SectorSlug    string     `json:"sector_slug"`
	SectorLabel   string     `json:"sector_label"`
	CategorySlug  string     `json:"category_slug"`
	CategoryLabel string     `json:"category_label"`
}

type CompanyAttribute struct {
	Source         string          `json:"source"`
	Key            string          `json:"key"`
	Label          string          `json:"label"`
	Value          string          `json:"value"`
	Raw            json.RawMessage `json:"raw"`
	SourceRecordID *int64          `json:"source_record_id,omitempty"`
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
	Business   Company            `json:"business"`
	Sources    []CompanySource    `json:"sources"`
	Claims     []CompanyClaim     `json:"claims"`
	Conflicts  []CompanyConflict  `json:"conflicts"`
	Phones     []CompanyPhone     `json:"phones"`
	Categories []CompanyCategory  `json:"categories"`
	Attributes []CompanyAttribute `json:"attributes"`
	Licenses   []CompanyLicense   `json:"licenses"`
	Managers   []CompanyManager   `json:"managers"`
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

	d := newCompanyDetail(b)
	if err := s.loadCompanyNested(ctx, d); err != nil {
		return nil, err
	}
	return d, nil
}

// newCompanyDetail returns a detail row whose collections are empty arrays
// rather than nil slices. A nil slice marshals as JSON null, which breaks
// clients that iterate every collection.
func newCompanyDetail(b Company) *CompanyDetail {
	return &CompanyDetail{
		Business:   b,
		Sources:    []CompanySource{},
		Claims:     []CompanyClaim{},
		Conflicts:  []CompanyConflict{},
		Phones:     []CompanyPhone{},
		Categories: []CompanyCategory{},
		Attributes: []CompanyAttribute{},
		Licenses:   []CompanyLicense{},
		Managers:   []CompanyManager{},
	}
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
		SELECT source, sector_id, sector_slug, sector_label, category_slug, category_label
		FROM business_categories
		WHERE business_id = $1
		ORDER BY sector_label, category_label
	`, id)
	if err != nil {
		return fmt.Errorf("admin: company categories: %w", err)
	}
	for catRows.Next() {
		var (
			item     CompanyCategory
			sectorID pgtype.UUID
		)
		if err := catRows.Scan(&item.Source, &sectorID, &item.SectorSlug, &item.SectorLabel,
			&item.CategorySlug, &item.CategoryLabel); err != nil {
			catRows.Close()
			return err
		}
		if sectorID.Valid {
			value := uuid.UUID(sectorID.Bytes)
			item.SectorID = &value
		}
		d.Categories = append(d.Categories, item)
	}
	catRows.Close()
	if err := catRows.Err(); err != nil {
		return err
	}

	attrRows, err := s.pool.Query(ctx, `
		SELECT source, key, label, value, raw, source_record_id
		FROM business_attributes
		WHERE business_id = $1
		ORDER BY key
	`, id)
	if err != nil {
		return fmt.Errorf("admin: company attributes: %w", err)
	}
	for attrRows.Next() {
		var (
			item     CompanyAttribute
			recordID pgtype.Int8
		)
		if err := attrRows.Scan(&item.Source, &item.Key, &item.Label, &item.Value,
			&item.Raw, &recordID); err != nil {
			attrRows.Close()
			return err
		}
		if recordID.Valid {
			value := recordID.Int64
			item.SourceRecordID = &value
		}
		d.Attributes = append(d.Attributes, item)
	}
	attrRows.Close()
	if err := attrRows.Err(); err != nil {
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

// --- claims -----------------------------------------------------------------

type ClaimListItem struct {
	ID               uuid.UUID  `json:"id"`
	BusinessID       uuid.UUID  `json:"business_id"`
	BusinessName     string     `json:"business_name"`
	TIN              string     `json:"tin"`
	RequesterUserID  string     `json:"requester_user_id"`
	Status           string     `json:"status"`
	RequestedAt      time.Time  `json:"requested_at"`
	ReviewedAt       *time.Time `json:"reviewed_at,omitempty"`
	ReviewedByUserID *string    `json:"reviewed_by_user_id,omitempty"`
	RejectionReason  *string    `json:"rejection_reason,omitempty"`
	PriorClaims      int64      `json:"prior_claims"`
}

// ListClaims returns a page of claims. Pending claims are oldest first; every
// other status is newest first.
func (s *Store) ListClaims(ctx context.Context, status string, page, perPage int) ([]ClaimListItem, int64, error) {
	page, perPage = clampPage(page, perPage)

	var total int64
	countQuery := `SELECT count(*) FROM membership_claims c`
	args := []any{}
	if status != "" {
		countQuery += ` WHERE c.status = $1`
		args = append(args, status)
	}
	if err := s.pool.QueryRow(ctx, countQuery, args...).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("admin: count claims: %w", err)
	}

	where := ""
	listArgs := []any{}
	if status != "" {
		where = " WHERE c.status = $1"
		listArgs = append(listArgs, status)
	}
	order := "c.requested_at DESC, c.id DESC"
	if status == "pending" {
		order = "c.requested_at ASC, c.id ASC"
	}
	listArgs = append(listArgs, perPage, (page-1)*perPage)

	rows, err := s.pool.Query(ctx, `
		SELECT c.id, c.business_id, b.registered_name, COALESCE(b.tin, ''),
		       c.requester_user_id, c.status, c.requested_at, c.reviewed_at,
		       c.reviewed_by_user_id, c.rejection_reason,
		       (SELECT count(*) FROM membership_claims prior
		        WHERE prior.business_id = c.business_id
		          AND prior.requested_at < c.requested_at) AS prior_claims
		FROM membership_claims c
		JOIN businesses b ON b.id = c.business_id`+where+`
		ORDER BY `+order+`
		LIMIT $`+fmt.Sprint(len(listArgs)-1)+` OFFSET $`+fmt.Sprint(len(listArgs)), listArgs...)
	if err != nil {
		return nil, 0, fmt.Errorf("admin: list claims: %w", err)
	}
	defer rows.Close()

	out := []ClaimListItem{}
	for rows.Next() {
		var item ClaimListItem
		if err := rows.Scan(&item.ID, &item.BusinessID, &item.BusinessName, &item.TIN,
			&item.RequesterUserID, &item.Status, &item.RequestedAt, &item.ReviewedAt,
			&item.ReviewedByUserID, &item.RejectionReason, &item.PriorClaims); err != nil {
			return nil, 0, err
		}
		out = append(out, item)
	}
	return out, total, rows.Err()
}

// --- conflicts --------------------------------------------------------------

type ConflictListItem struct {
	ID              int64           `json:"id"`
	BusinessID      uuid.UUID       `json:"business_id"`
	BusinessName    string          `json:"business_name"`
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

// ListConflicts returns a read-only page of field conflicts.
func (s *Store) ListConflicts(ctx context.Context, status, field, source string, page, perPage int) ([]ConflictListItem, int64, error) {
	page, perPage = clampPage(page, perPage)

	var (
		where []string
		args  []any
	)
	add := func(format string, value any) {
		args = append(args, value)
		where = append(where, fmt.Sprintf(format, len(args)))
	}
	if status != "" {
		add("c.status = $%d", status)
	}
	if field != "" {
		add("c.field = $%d", field)
	}
	if source != "" {
		args = append(args, source)
		n := len(args)
		where = append(where, fmt.Sprintf("(c.candidate_source = $%d OR c.chosen_source = $%d)", n, n))
	}
	whereSQL := ""
	if len(where) > 0 {
		whereSQL = " WHERE " + strings.Join(where, " AND ")
	}

	var total int64
	if err := s.pool.QueryRow(ctx,
		`SELECT count(*) FROM business_conflicts c`+whereSQL, args...).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("admin: count conflicts: %w", err)
	}

	listArgs := append(append([]any{}, args...), perPage, (page-1)*perPage)
	rows, err := s.pool.Query(ctx, `
		SELECT c.id, c.business_id, b.registered_name, c.field, c.candidate_value,
		       c.candidate_source, c.chosen_value, c.chosen_source, c.rule,
		       c.status, c.created_at, c.resolved_at
		FROM business_conflicts c
		JOIN businesses b ON b.id = c.business_id`+whereSQL+`
		ORDER BY c.created_at DESC NULLS LAST, c.id DESC
		LIMIT $`+fmt.Sprint(len(args)+1)+` OFFSET $`+fmt.Sprint(len(args)+2), listArgs...)
	if err != nil {
		return nil, 0, fmt.Errorf("admin: list conflicts: %w", err)
	}
	defer rows.Close()

	out := []ConflictListItem{}
	for rows.Next() {
		var item ConflictListItem
		if err := rows.Scan(&item.ID, &item.BusinessID, &item.BusinessName, &item.Field,
			&item.CandidateValue, &item.CandidateSource, &item.ChosenValue,
			&item.ChosenSource, &item.Rule, &item.Status, &item.CreatedAt,
			&item.ResolvedAt); err != nil {
			return nil, 0, err
		}
		out = append(out, item)
	}
	return out, total, rows.Err()
}

// --- crawler sources --------------------------------------------------------

type WorkerView struct {
	WorkerID     string     `json:"worker_id"`
	Mode         string     `json:"mode"`
	Online       bool       `json:"online"`
	EnvEnabled   bool       `json:"env_enabled"`
	DailyBudget  int64      `json:"daily_budget"`
	CurrentRunID *uuid.UUID `json:"current_run_id,omitempty"`
	CurrentItem  string     `json:"current_item"`
	LastSeen     *time.Time `json:"last_seen,omitempty"`
	Note         string     `json:"note"`
}

type CrawlerSource struct {
	Source            string      `json:"source"`
	DisplayName       string      `json:"display_name"`
	Kind              string      `json:"kind"`
	TrustRank         int         `json:"trust_rank"`
	Enabled           bool        `json:"enabled"`
	SupportsRetry     bool        `json:"supports_retry"`
	SupportsReindex   bool        `json:"supports_reindex"`
	DesiredState      string      `json:"desired_state"`
	ControlVersion    int64       `json:"control_version"`
	ControlNote       string      `json:"control_note"`
	ControlUpdatedBy  string      `json:"control_updated_by"`
	ControlUpdatedAt  time.Time   `json:"control_updated_at"`
	Worker            *WorkerView `json:"worker,omitempty"`
	TodayHTTPRequests int64       `json:"today_http_requests"`
	DailyBudget       int64       `json:"daily_budget"`
}

const crawlerSourceSelect = `
	SELECT r.source, r.display_name, r.kind, r.trust_rank, r.enabled,
	       r.supports_retry, r.supports_reindex,
	       c.desired_state, c.version, c.note, c.updated_by, c.updated_at,
	       w.worker_id, w.mode, w.env_enabled, w.daily_budget,
	       w.current_run_id, w.current_item, w.note, w.last_seen,
	       COALESCE(u.http_requests, 0)
	FROM source_registry r
	JOIN crawl_control c ON c.source = r.source
	LEFT JOIN crawl_worker_state w ON w.source = r.source
	LEFT JOIN crawl_usage u ON u.source = r.source
	                       AND u.day = (now() AT TIME ZONE 'UTC')::date
	WHERE r.kind IN ('page', 'api')`

// ListCrawlerSources returns crawl-capable sources only, so provenance labels
// never appear as fake crawlers.
func (s *Store) ListCrawlerSources(ctx context.Context) ([]CrawlerSource, error) {
	rows, err := s.pool.Query(ctx, crawlerSourceSelect+` ORDER BY r.trust_rank, r.source`)
	if err != nil {
		return nil, fmt.Errorf("admin: list crawler sources: %w", err)
	}
	defer rows.Close()

	out := []CrawlerSource{}
	for rows.Next() {
		item, err := scanCrawlerSource(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

// GetCrawlerSource reads one crawler source or reports why it is not one.
func (s *Store) GetCrawlerSource(ctx context.Context, source string) (*CrawlerSource, error) {
	item, err := scanCrawlerSource(s.pool.QueryRow(ctx, crawlerSourceSelect+` AND r.source = $1`, source))
	if errors.Is(err, pgx.ErrNoRows) {
		var kind string
		kerr := s.pool.QueryRow(ctx, `SELECT kind FROM source_registry WHERE source = $1`, source).Scan(&kind)
		if errors.Is(kerr, pgx.ErrNoRows) {
			return nil, ErrNotFound
		}
		if kerr != nil {
			return nil, kerr
		}
		return nil, ErrNotCrawler
	}
	if err != nil {
		return nil, fmt.Errorf("admin: crawler source %q: %w", source, err)
	}
	return &item, nil
}

func scanCrawlerSource(row rowScanner) (CrawlerSource, error) {
	var (
		item       CrawlerSource
		workerID   pgtype.Text
		mode       pgtype.Text
		envEnabled pgtype.Bool
		daily      pgtype.Int8
		runID      pgtype.UUID
		itemText   pgtype.Text
		workerNote pgtype.Text
		lastSeen   pgtype.Timestamptz
	)
	if err := row.Scan(&item.Source, &item.DisplayName, &item.Kind, &item.TrustRank,
		&item.Enabled, &item.SupportsRetry, &item.SupportsReindex,
		&item.DesiredState, &item.ControlVersion, &item.ControlNote,
		&item.ControlUpdatedBy, &item.ControlUpdatedAt,
		&workerID, &mode, &envEnabled, &daily, &runID, &itemText,
		&workerNote, &lastSeen, &item.TodayHTTPRequests); err != nil {
		return CrawlerSource{}, err
	}
	if workerID.Valid {
		w := &WorkerView{
			WorkerID:    workerID.String,
			Mode:        mode.String,
			EnvEnabled:  envEnabled.Bool,
			DailyBudget: daily.Int64,
			CurrentItem: itemText.String,
			Note:        workerNote.String,
		}
		if runID.Valid {
			id := uuid.UUID(runID.Bytes)
			w.CurrentRunID = &id
		}
		if lastSeen.Valid {
			t := lastSeen.Time
			w.LastSeen = &t
			w.Online = time.Since(t) < 60*time.Second
		}
		item.Worker = w
		item.DailyBudget = daily.Int64
	}
	return item, nil
}

// --- commands ---------------------------------------------------------------

type Command struct {
	ID          int64           `json:"id"`
	Source      string          `json:"source"`
	Command     string          `json:"command"`
	Args        json.RawMessage `json:"args"`
	RequestedBy string          `json:"requested_by"`
	RequestedAt time.Time       `json:"requested_at"`
	ConsumedAt  *time.Time      `json:"consumed_at,omitempty"`
	ConsumedBy  *string         `json:"consumed_by,omitempty"`
	Result      *string         `json:"result,omitempty"`
	Error       *string         `json:"error,omitempty"`
}

type CommandInput struct {
	Command     string
	Args        json.RawMessage
	RequestedBy string
	Note        string
}

var validCommands = map[string]bool{
	"start": true, "pause": true, "stop": true, "retry": true, "reindex": true,
	"range_add": true, "range_update": true, "range_delete": true, "survey": true,
}

// CreateCommand applies operator intent and records the audit row in one
// transaction. An identical unconsumed command is returned instead of inserting
// a duplicate, and does not bump the control version again.
func (s *Store) CreateCommand(ctx context.Context, source string, in CommandInput) (Command, CrawlerSource, error) {
	if !validCommands[in.Command] {
		return Command{}, CrawlerSource{}, fmt.Errorf("%w: unknown command %q", ErrUnsupportedCommand, in.Command)
	}
	if len(in.Args) == 0 {
		in.Args = json.RawMessage(`{}`)
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Command{}, CrawlerSource{}, fmt.Errorf("admin: begin command: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var (
		kind            string
		enabled         bool
		supportsRetry   bool
		supportsReindex bool
		desiredState    string
		version         int64
	)
	err = tx.QueryRow(ctx, `
		SELECT r.kind, r.enabled, r.supports_retry, r.supports_reindex,
		       c.desired_state, c.version
		FROM source_registry r
		JOIN crawl_control c ON c.source = r.source
		WHERE r.source = $1
		FOR UPDATE OF c
	`, source).Scan(&kind, &enabled, &supportsRetry, &supportsReindex, &desiredState, &version)
	if errors.Is(err, pgx.ErrNoRows) {
		var exists string
		kerr := tx.QueryRow(ctx, `SELECT source FROM source_registry WHERE source = $1`, source).Scan(&exists)
		if errors.Is(kerr, pgx.ErrNoRows) {
			return Command{}, CrawlerSource{}, ErrNotFound
		}
		return Command{}, CrawlerSource{}, ErrNotCrawler
	}
	if err != nil {
		return Command{}, CrawlerSource{}, fmt.Errorf("admin: command source %q: %w", source, err)
	}
	if in.Command == "retry" && !supportsRetry {
		return Command{}, CrawlerSource{}, fmt.Errorf("%w: retry", ErrUnsupportedCommand)
	}
	if in.Command == "reindex" && !supportsReindex {
		return Command{}, CrawlerSource{}, fmt.Errorf("%w: reindex", ErrUnsupportedCommand)
	}
	if in.Command == "survey" && kind != "api" {
		return Command{}, CrawlerSource{}, fmt.Errorf("%w: survey", ErrUnsupportedCommand)
	}
	if strings.HasPrefix(in.Command, "range_") {
		// Range mutations are audited by the range endpoints, never queued.
		return Command{}, CrawlerSource{}, fmt.Errorf("%w: %s", ErrUnsupportedCommand, in.Command)
	}
	if !enabled {
		return Command{}, CrawlerSource{}, fmt.Errorf("%w: source %q is disabled", ErrUnsupportedCommand, source)
	}

	existing, err := queryCommand(ctx, tx, `
		SELECT id, source, command, args, requested_by, requested_at,
		       consumed_at, consumed_by, result, error
		FROM crawl_commands
		WHERE source = $1 AND command = $2 AND args = $3::jsonb AND consumed_at IS NULL
		ORDER BY requested_at DESC, id DESC
		LIMIT 1
	`, source, in.Command, string(in.Args))
	hasExisting := err == nil
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return Command{}, CrawlerSource{}, err
	}

	target := map[string]string{
		"start": "running", "pause": "paused", "stop": "stopped",
	}[in.Command]
	isStateCommand := target != ""

	// Service commands are safely deduped while unconsumed. State commands
	// dedupe only when the desired state already matches: otherwise the queued
	// row is stale intent (e.g. Start, Stop, Start while the worker is offline)
	// and must not swallow the operator's latest action.
	if hasExisting {
		if !isStateCommand || desiredState == target {
			if err := tx.Commit(ctx); err != nil {
				return Command{}, CrawlerSource{}, fmt.Errorf("admin: commit command: %w", err)
			}
			item, gerr := s.GetCrawlerSource(ctx, source)
			if gerr != nil {
				return Command{}, CrawlerSource{}, gerr
			}
			return existing, *item, nil
		}
	}

	if isStateCommand && desiredState != target {
		// A redundant state command (target already current) is audit-only and
		// must not bump the version: a bump would suppress a run that is about
		// to complete.
		if _, err := tx.Exec(ctx, `
			UPDATE crawl_control
			SET desired_state = $2, version = version + 1, note = $3,
			    updated_by = $4, updated_at = NOW()
			WHERE source = $1
		`, source, target, in.Note, in.RequestedBy); err != nil {
			return Command{}, CrawlerSource{}, fmt.Errorf("admin: update control: %w", err)
		}
	}

	created, err := queryCommand(ctx, tx, `
		INSERT INTO crawl_commands (source, command, args, requested_by)
		VALUES ($1, $2, $3::jsonb, $4)
		RETURNING id, source, command, args, requested_by, requested_at,
		          consumed_at, consumed_by, result, error
	`, source, in.Command, string(in.Args), in.RequestedBy)
	if err != nil {
		return Command{}, CrawlerSource{}, fmt.Errorf("admin: insert command: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return Command{}, CrawlerSource{}, fmt.Errorf("admin: commit command: %w", err)
	}

	item, err := s.GetCrawlerSource(ctx, source)
	if err != nil {
		return Command{}, CrawlerSource{}, err
	}
	return created, *item, nil
}

// ListCommands pages the command journal.
func (s *Store) ListCommands(ctx context.Context, source, actor string, page, perPage int) ([]Command, int64, error) {
	page, perPage = clampPage(page, perPage)

	var (
		where []string
		args  []any
	)
	add := func(format string, value any) {
		args = append(args, value)
		where = append(where, fmt.Sprintf(format, len(args)))
	}
	if source != "" {
		add("source = $%d", source)
	}
	if actor != "" {
		add("requested_by = $%d", actor)
	}
	whereSQL := ""
	if len(where) > 0 {
		whereSQL = " WHERE " + strings.Join(where, " AND ")
	}

	var total int64
	if err := s.pool.QueryRow(ctx,
		`SELECT count(*) FROM crawl_commands`+whereSQL, args...).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("admin: count commands: %w", err)
	}

	listArgs := append(append([]any{}, args...), perPage, (page-1)*perPage)
	rows, err := s.pool.Query(ctx, `
		SELECT id, source, command, args, requested_by, requested_at,
		       consumed_at, consumed_by, result, error
		FROM crawl_commands`+whereSQL+`
		ORDER BY requested_at DESC, id DESC
		LIMIT $`+fmt.Sprint(len(args)+1)+` OFFSET $`+fmt.Sprint(len(args)+2), listArgs...)
	if err != nil {
		return nil, 0, fmt.Errorf("admin: list commands: %w", err)
	}
	defer rows.Close()

	out := []Command{}
	for rows.Next() {
		item, err := scanAdminCommand(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, item)
	}
	return out, total, rows.Err()
}

type queryRower interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}

func queryCommand(ctx context.Context, q queryRower, query string, args ...any) (Command, error) {
	return scanAdminCommand(q.QueryRow(ctx, query, args...))
}

func scanAdminCommand(row rowScanner) (Command, error) {
	var (
		item       Command
		consumedAt pgtype.Timestamptz
		consumedBy pgtype.Text
		result     pgtype.Text
		errText    pgtype.Text
	)
	if err := row.Scan(&item.ID, &item.Source, &item.Command, &item.Args,
		&item.RequestedBy, &item.RequestedAt, &consumedAt, &consumedBy,
		&result, &errText); err != nil {
		return Command{}, err
	}
	if consumedAt.Valid {
		t := consumedAt.Time
		item.ConsumedAt = &t
	}
	if consumedBy.Valid {
		v := consumedBy.String
		item.ConsumedBy = &v
	}
	if result.Valid {
		v := result.String
		item.Result = &v
	}
	if errText.Valid {
		v := errText.String
		item.Error = &v
	}
	return item, nil
}

func clampPage(page, perPage int) (int, int) {
	if page < 1 {
		page = 1
	}
	if perPage < 1 {
		perPage = 50
	}
	if perPage > 100 {
		perPage = 100
	}
	return page, perPage
}

type rowScanner interface {
	Scan(dest ...any) error
}
