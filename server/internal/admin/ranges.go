package admin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// CrawlerRange is one etrade_crawl_ranges row as the admin UI sees it.
type CrawlerRange struct {
	ID         uuid.UUID `json:"id"`
	Name       string    `json:"name"`
	Status     string    `json:"status"`
	StartTIN   int64     `json:"start_tin"`
	EndTIN     int64     `json:"end_tin"`
	LastTIN    int64     `json:"last_tin"`
	Priority   int       `json:"priority"`
	ProbeCount int64     `json:"probe_count"`
	HitCount   int64     `json:"hit_count"`
}

// RangeInput describes a new manual range. Prefix and explicit bounds are
// mutually exclusive; MaxWidth comes from ETRADE_MAX_RANGE_WIDTH.
type RangeInput struct {
	Prefix   string
	StartTIN *int64
	EndTIN   *int64
	Name     string
	Priority *int
	MaxWidth int64
}

// RangePatch carries the editable fields of an existing range. Nil fields are
// left unchanged.
type RangePatch struct {
	Name     *string
	StartTIN *int64
	EndTIN   *int64
	Priority *int
	Status   *string
	MaxWidth int64
}

func scanRange(row pgx.Row) (CrawlerRange, error) {
	var item CrawlerRange
	err := row.Scan(&item.ID, &item.Name, &item.Status, &item.StartTIN, &item.EndTIN,
		&item.LastTIN, &item.Priority, &item.ProbeCount, &item.HitCount)
	return item, err
}

func isUniqueViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505"
}

const (
	defaultRangePriority = 10
	maxRangePriority     = 1000
	maxRangeNameLength   = 120
)

const rangeColumns = `id, name, status, start_tin, end_tin, last_tin, priority,
	probe_count, hit_count`

// CreateRange inserts one queued range and journals the change. Seeding is
// additive: a duplicate name is an error, never an overwrite.
func (s *Store) CreateRange(ctx context.Context, in RangeInput, actor string) (CrawlerRange, error) {
	spec, err := ParseRangeSpec(in.Prefix, in.StartTIN, in.EndTIN, in.MaxWidth)
	if err != nil {
		return CrawlerRange{}, err
	}

	name := strings.TrimSpace(in.Name)
	if name == "" {
		name = ManualRangeName(spec.StartTIN, spec.EndTIN)
	}
	if err := validateRangeName(name); err != nil {
		return CrawlerRange{}, err
	}

	priority := defaultRangePriority
	if in.Priority != nil {
		priority = *in.Priority
	}
	if err := validateRangePriority(priority); err != nil {
		return CrawlerRange{}, err
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return CrawlerRange{}, fmt.Errorf("admin: begin range create: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	item, err := scanRange(tx.QueryRow(ctx, `
		INSERT INTO etrade_crawl_ranges (name, start_tin, end_tin, last_tin, priority, status)
		SELECT $1, $2, $3, $2, $4, 'queued'
		WHERE NOT EXISTS (SELECT 1 FROM etrade_crawl_ranges WHERE name = $1)
		RETURNING `+rangeColumns,
		name, spec.StartTIN, spec.EndTIN, priority,
	))
	if errors.Is(err, pgx.ErrNoRows) || isUniqueViolation(err) {
		return CrawlerRange{}, ErrRangeExists
	}
	if err != nil {
		return CrawlerRange{}, fmt.Errorf("admin: insert range %q: %w", name, err)
	}

	if err := s.auditRange(ctx, tx, "range_add", actor, map[string]any{
		"name": item.Name, "start_tin": item.StartTIN, "end_tin": item.EndTIN,
		"priority": item.Priority,
	}); err != nil {
		return CrawlerRange{}, err
	}

	if err := tx.Commit(ctx); err != nil {
		return CrawlerRange{}, fmt.Errorf("admin: commit range create: %w", err)
	}
	return item, nil
}

// UpdateRange edits a range in place. The cursor is clamped into the new
// bounds, and the worker re-reads the row on its next TIN.
func (s *Store) UpdateRange(ctx context.Context, id uuid.UUID, patch RangePatch, actor string) (CrawlerRange, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return CrawlerRange{}, fmt.Errorf("admin: begin range update: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	item, err := scanRange(tx.QueryRow(ctx, `SELECT `+rangeColumns+`
		FROM etrade_crawl_ranges WHERE id = $1 FOR UPDATE`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return CrawlerRange{}, ErrNotFound
	}
	if err != nil {
		return CrawlerRange{}, fmt.Errorf("admin: load range %s: %w", id, err)
	}

	name := item.Name
	if patch.Name != nil {
		name = strings.TrimSpace(*patch.Name)
	}
	if err := validateRangeName(name); err != nil {
		return CrawlerRange{}, err
	}
	if name != item.Name {
		var exists bool
		if err := tx.QueryRow(ctx,
			`SELECT EXISTS (SELECT 1 FROM etrade_crawl_ranges WHERE name = $1 AND id <> $2)`,
			name, id).Scan(&exists); err != nil {
			return CrawlerRange{}, fmt.Errorf("admin: check range name: %w", err)
		}
		if exists {
			return CrawlerRange{}, ErrRangeExists
		}
	}

	status := item.Status
	if patch.Status != nil {
		status = strings.TrimSpace(*patch.Status)
		if status != "queued" && status != "paused" {
			return CrawlerRange{}, fmt.Errorf("%w: status must be queued or paused", ErrInvalidRange)
		}
	}

	priority := item.Priority
	if patch.Priority != nil {
		priority = *patch.Priority
	}
	if err := validateRangePriority(priority); err != nil {
		return CrawlerRange{}, err
	}

	start, end := item.StartTIN, item.EndTIN
	if patch.StartTIN != nil {
		start = *patch.StartTIN
	}
	if patch.EndTIN != nil {
		end = *patch.EndTIN
	}
	spec, err := ParseRangeSpec("", &start, &end, patch.MaxWidth)
	if err != nil {
		return CrawlerRange{}, err
	}
	last := ClampCursor(item.LastTIN, spec.StartTIN, spec.EndTIN)

	item, err = scanRange(tx.QueryRow(ctx, `
		UPDATE etrade_crawl_ranges
		SET name = $2, start_tin = $3, end_tin = $4, last_tin = $5,
		    priority = $6, status = $7, updated_at = NOW()
		WHERE id = $1
		RETURNING `+rangeColumns,
		id, name, spec.StartTIN, spec.EndTIN, last, priority, status,
	))
	if isUniqueViolation(err) {
		return CrawlerRange{}, ErrRangeExists
	}
	if err != nil {
		return CrawlerRange{}, fmt.Errorf("admin: update range %s: %w", id, err)
	}

	if err := s.auditRange(ctx, tx, "range_update", actor, map[string]any{
		"name": item.Name, "start_tin": item.StartTIN, "end_tin": item.EndTIN,
		"priority": item.Priority, "status": item.Status,
	}); err != nil {
		return CrawlerRange{}, err
	}

	if err := tx.Commit(ctx); err != nil {
		return CrawlerRange{}, fmt.Errorf("admin: commit range update: %w", err)
	}
	return item, nil
}

// DeleteRange removes a range row. Probe history and businesses are kept.
func (s *Store) DeleteRange(ctx context.Context, id uuid.UUID, actor string) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("admin: begin range delete: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var (
		name     string
		startTIN int64
		endTIN   int64
	)
	err = tx.QueryRow(ctx, `
		DELETE FROM etrade_crawl_ranges WHERE id = $1
		RETURNING name, start_tin, end_tin`, id).Scan(&name, &startTIN, &endTIN)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("admin: delete range %s: %w", id, err)
	}

	if err := s.auditRange(ctx, tx, "range_delete", actor, map[string]any{
		"name": name, "start_tin": startTIN, "end_tin": endTIN,
	}); err != nil {
		return err
	}

	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("admin: commit range delete: %w", err)
	}
	return nil
}

// auditRange writes an already-consumed command row so the Audit page shows
// who changed which range. Range rows are not worker work.
func (s *Store) auditRange(ctx context.Context, tx pgx.Tx, command, actor string, args map[string]any) error {
	summary := map[string]any{"action": strings.TrimPrefix(command, "range_")}
	for key, value := range args {
		summary[key] = value
	}
	payload, err := json.Marshal(summary)
	if err != nil {
		return fmt.Errorf("admin: encode range audit: %w", err)
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO crawl_commands
			(source, command, args, requested_by, consumed_at, consumed_by, result)
		VALUES ('etrade', $1, $2::jsonb, $3, NOW(), 'admin-api', $4)
	`, command, string(payload), actor, string(payload)); err != nil {
		return fmt.Errorf("admin: record range audit: %w", err)
	}
	return nil
}

func validateRangeName(name string) error {
	if name == "" {
		return fmt.Errorf("%w: name is required", ErrInvalidRange)
	}
	if len(name) > maxRangeNameLength {
		return fmt.Errorf("%w: name is longer than %d characters", ErrInvalidRange, maxRangeNameLength)
	}
	return nil
}

func validateRangePriority(priority int) error {
	if priority < 0 || priority > maxRangePriority {
		return fmt.Errorf("%w: priority must be between 0 and %d", ErrInvalidRange, maxRangePriority)
	}
	return nil
}
