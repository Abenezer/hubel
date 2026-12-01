package etrade

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

// BackfillReport summarizes one category backfill run.
type BackfillReport struct {
	Businesses int `json:"businesses"`
	Categories int `json:"categories"`
	Skipped    int `json:"skipped"`
}

// licenseGroups is one business's activity groups across all of its licences.
type licenseGroups struct {
	businessID uuid.UUID
	groups     []ActivityGroup
}

// BackfillCategories rebuilds every etrade category row from the activity
// groups already stored in business_licenses. It never calls the portal and
// only replaces rows owned by the etrade source. Chunking bounds each
// transaction, so a crash leaves earlier chunks applied and a rerun finishes
// the rest.
func BackfillCategories(ctx context.Context, pool *pgxpool.Pool, chunkSize int) (BackfillReport, error) {
	var report BackfillReport
	if pool == nil {
		return report, fmt.Errorf("etrade: nil database pool")
	}
	if chunkSize <= 0 {
		chunkSize = 500
	}

	rows, err := pool.Query(ctx, `
		SELECT business_id, activity_groups
		FROM business_licenses
		ORDER BY business_id`)
	if err != nil {
		return report, fmt.Errorf("etrade: read licence activity groups: %w", err)
	}
	defer rows.Close()

	entries := make([]licenseGroups, 0, 64)
	index := -1
	for rows.Next() {
		var businessID uuid.UUID
		var raw []byte
		if err := rows.Scan(&businessID, &raw); err != nil {
			return report, fmt.Errorf("etrade: scan licence activity groups: %w", err)
		}
		if index < 0 || entries[index].businessID != businessID {
			entries = append(entries, licenseGroups{businessID: businessID})
			index = len(entries) - 1
		}
		if len(raw) == 0 {
			continue
		}
		var groups []ActivityGroup
		if err := json.Unmarshal(raw, &groups); err != nil {
			return report, fmt.Errorf("etrade: decode activity groups for %s: %w", businessID, err)
		}
		entries[index].groups = append(entries[index].groups, groups...)
	}
	if err := rows.Err(); err != nil {
		return report, fmt.Errorf("etrade: read licence activity groups: %w", err)
	}
	// Release the read connection before borrowing connections for the write
	// transactions.
	rows.Close()

	for start := 0; start < len(entries); start += chunkSize {
		end := start + chunkSize
		if end > len(entries) {
			end = len(entries)
		}
		chunk := entries[start:end]
		if err := replaceCategoryChunk(ctx, pool, chunk); err != nil {
			return report, err
		}
		for _, entry := range chunk {
			categories := categoriesFromActivityGroups(entry.groups)
			report.Businesses++
			report.Categories += len(categories)
			if len(categories) == 0 {
				report.Skipped++
			}
		}
	}
	return report, nil
}

// replaceCategoryChunk swaps the etrade category rows for one group of
// businesses in a single transaction.
func replaceCategoryChunk(ctx context.Context, pool *pgxpool.Pool, entries []licenseGroups) error {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("etrade: begin category backfill: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	ids := make([]uuid.UUID, len(entries))
	for i, entry := range entries {
		ids[i] = entry.businessID
	}
	if _, err := tx.Exec(ctx, `
		DELETE FROM business_categories
		WHERE source = 'etrade' AND business_id = ANY($1)`, ids); err != nil {
		return fmt.Errorf("etrade: delete categories: %w", err)
	}

	for _, entry := range entries {
		for _, category := range categoriesFromActivityGroups(entry.groups) {
			if _, err := tx.Exec(ctx, `
				INSERT INTO business_categories (
					business_id, source, sector_id, sector_slug, category_slug,
					sector_label, category_label
				) VALUES ($1, 'etrade', NULL, $2, $3, $4, $5)`,
				entry.businessID, category.SectorSlug, category.CategorySlug,
				category.SectorLabel, category.CategoryLabel); err != nil {
				return fmt.Errorf("etrade: insert category for %s: %w", entry.businessID, err)
			}
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("etrade: commit category backfill: %w", err)
	}
	return nil
}
