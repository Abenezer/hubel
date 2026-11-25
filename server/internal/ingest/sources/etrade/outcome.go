package etrade

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"hubel/server/internal/database"
	"hubel/server/internal/ingest"
)

// CommitOutcome writes one TIN attempt in a single transaction: the shared
// publisher writes the canonical business, then etrade attaches licences,
// managers, licence provenance, the probe outcome, range cursor, budget, and
// job state. The publisher never indexes; the worker indexes after commit.
func (s *PostgresStore) CommitOutcome(ctx context.Context, out Outcome, pub ingest.Publisher) (uuid.UUID, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return uuid.Nil, fmt.Errorf("etrade: begin outcome for %s: %w", out.TIN, err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	q := s.q.WithTx(tx)
	status := out.Status
	businessID := uuid.Nil

	if out.Record != nil {
		result, err := pub.Publish(ctx, tx, out.Record)
		if err != nil {
			return uuid.Nil, fmt.Errorf("etrade: publish %s: %w", out.TIN, err)
		}

		switch result.Status {
		case "invalid", "skipped_deleted":
			// A deleted canonical row must not receive licences, and an invalid
			// record has no business to attach them to.
			status = ProbeSkipped
		default:
			businessID = result.BusinessID
			if businessID == uuid.Nil {
				status = ProbeSkipped
			}
		}

		if businessID != uuid.Nil {
			if err := s.writeLicences(ctx, q, businessID, out.Record); err != nil {
				return uuid.Nil, err
			}
			if err := s.writeManagers(ctx, q, businessID, out.Record); err != nil {
				return uuid.Nil, err
			}
		}
	}

	if err := s.writeProbe(ctx, q, out, status); err != nil {
		return uuid.Nil, err
	}
	if out.RangeID != uuid.Nil {
		if err := s.advanceRange(ctx, q, out, status); err != nil {
			return uuid.Nil, err
		}
	}
	if err := s.shared.AddUsage(ctx, tx, "etrade", time.Now().UTC(), out.HTTPRequests, map[string]int{
		"tin_lookups":     out.TinLookups,
		"license_lookups": out.LicenseLookups,
	}); err != nil {
		return uuid.Nil, fmt.Errorf("etrade: add usage for %s: %w", out.TIN, err)
	}
	if err := q.UpdateEtradeState(ctx, database.UpdateEtradeStateParams{
		Mode:       toPGText("run"),
		CurrentTin: toPGText(out.TIN),
	}); err != nil {
		return uuid.Nil, fmt.Errorf("etrade: update state for %s: %w", out.TIN, err)
	}
	if out.JobTIN != "" {
		jobStatus := "done"
		if status == ProbeFailed {
			jobStatus = "failed"
		}
		if err := q.FinishFetchJob(ctx, database.FinishFetchJobParams{
			Status:    jobStatus,
			LastError: toPGText(out.ErrText),
			Tin:       out.JobTIN,
		}); err != nil {
			return uuid.Nil, fmt.Errorf("etrade: finish job %s: %w", out.JobTIN, err)
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return uuid.Nil, fmt.Errorf("etrade: commit outcome for %s: %w", out.TIN, err)
	}
	return businessID, nil
}

func (s *PostgresStore) writeLicences(ctx context.Context, q *database.Queries, businessID uuid.UUID, rec *ingest.Record) error {
	licenses, _ := rec.Extras["licenses"].([]LicenseRecord)
	if len(licenses) == 0 {
		return nil
	}

	rawDetails, _ := rec.Raw["license_details"].(map[string]any)
	for _, license := range licenses {
		if license.LicenseNumber == "" {
			continue
		}

		var status pgtype.Int4
		if license.DetailFetchedAt != nil {
			status = pgtype.Int4{Int32: int32(license.Status), Valid: true}
		}
		groups, err := json.Marshal(license.ActivityGroups)
		if err != nil {
			return fmt.Errorf("etrade: encode activity groups for %s: %w", license.LicenseNumber, err)
		}

		var mainGUID pgtype.UUID
		if id, err := uuid.Parse(license.MainGUID); err == nil {
			mainGUID = toPGUUID(id)
		}

		if _, err := q.UpsertLicense(ctx, database.UpsertLicenseParams{
			BusinessID:        toPGUUID(businessID),
			MainGuid:          mainGUID,
			LicenseNumber:     toPGText(license.LicenseNumber),
			TradeName:         license.TradeName,
			Status:            status,
			StatusDescription: license.StatusDescription,
			Capital:           toPGNumeric(license.Capital),
			Region:            license.Region,
			Zone:              license.Zone,
			Woreda:            license.Woreda,
			Kebele:            license.Kebele,
			HouseNo:           license.HouseNo,
			MobilePhone:       license.MobilePhone,
			RegularPhone:      license.RegularPhone,
			RenewedFrom:       toPGDatePtr(license.RenewedFrom),
			RenewedTo:         toPGDatePtr(license.RenewedTo),
			CancellationDate:  toPGDatePtr(license.CancellationDate),
			ActivityGroups:    groups,
			DetailFetchedAt:   toPGTimestamptzPtr(license.DetailFetchedAt),
		}); err != nil {
			return fmt.Errorf("etrade: upsert licence %s: %w", license.LicenseNumber, err)
		}

		if err := s.writeLicenceSourceRecord(ctx, q, businessID, rec, license, rawDetails); err != nil {
			return err
		}
	}
	return nil
}

func (s *PostgresStore) writeLicenceSourceRecord(ctx context.Context, q *database.Queries, businessID uuid.UUID, rec *ingest.Record, license LicenseRecord, rawDetails map[string]any) error {
	payload := map[string]any{
		"license_number": license.LicenseNumber,
		"main_guid":      license.MainGUID,
		"trade_name":     license.TradeName,
		"status":         license.Status,
		"tin":            rec.TIN,
	}
	if detail, ok := rawDetails[license.LicenseNumber]; ok {
		payload["detail"] = detail
	}

	encoded, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("etrade: encode licence payload %s: %w", license.LicenseNumber, err)
	}
	sum := sha256.Sum256(encoded)

	if _, err := q.UpsertLicenseSourceRecord(ctx, database.UpsertLicenseSourceRecordParams{
		ExternalKey: license.LicenseNumber,
		Tin:         toPGText(rec.TIN),
		BusinessID:  toPGUUID(businessID),
		SourceUrl:   LicenseURL(license.LicenseNumber, rec.TIN),
		Payload:     encoded,
		PayloadHash: hex.EncodeToString(sum[:]),
	}); err != nil {
		return fmt.Errorf("etrade: upsert licence source record %s: %w", license.LicenseNumber, err)
	}
	return nil
}

func (s *PostgresStore) writeManagers(ctx context.Context, q *database.Queries, businessID uuid.UUID, rec *ingest.Record) error {
	managers, _ := rec.Extras["managers"].([]ManagerRecord)
	if len(managers) == 0 {
		// A partial payload that carries no manager names must not erase the
		// managers learned on an earlier successful fetch.
		return nil
	}
	if err := q.DeleteManagers(ctx, toPGUUID(businessID)); err != nil {
		return fmt.Errorf("etrade: delete managers for %s: %w", businessID, err)
	}
	for _, manager := range managers {
		if err := q.InsertManager(ctx, database.InsertManagerParams{
			BusinessID: toPGUUID(businessID),
			Position:   manager.Position,
			Name:       manager.Name,
			NameEn:     manager.NameEN,
		}); err != nil {
			return fmt.Errorf("etrade: insert manager for %s: %w", businessID, err)
		}
	}
	return nil
}

func (s *PostgresStore) writeProbe(ctx context.Context, q *database.Queries, out Outcome, status ProbeStatus) error {
	flags := map[string]bool{}
	if out.Record != nil {
		for _, flag := range out.Record.Flags {
			flags[flag] = true
		}
	}
	encodedFlags, err := json.Marshal(flags)
	if err != nil {
		return fmt.Errorf("etrade: encode probe flags for %s: %w", out.TIN, err)
	}

	if err := q.UpsertProbe(ctx, database.UpsertProbeParams{
		Tin:            out.TIN,
		Status:         string(status),
		LastHttpStatus: toPGInt4(out.HTTPStatus),
		LastError:      toPGText(out.ErrText),
		NextAttemptAt:  toPGTimestamptzPtr(nonZeroTime(out.NextAttemptAt)),
		QualityFlags:   encodedFlags,
	}); err != nil {
		return fmt.Errorf("etrade: upsert probe %s: %w", out.TIN, err)
	}
	return nil
}

func (s *PostgresStore) advanceRange(ctx context.Context, q *database.Queries, out Outcome, status ProbeStatus) error {
	rangeStatus := "active"
	if out.CompleteRange {
		rangeStatus = "done"
	}
	var hitIncrement int64
	if status == ProbeFetched || status == ProbePartial {
		hitIncrement = 1
	}

	if err := q.UpdateRange(ctx, database.UpdateRangeParams{
		LastTin:           out.NextTIN,
		ConsecutiveAbsent: int32(out.ConsecutiveAbsent),
		ProbeIncrement:    1,
		HitIncrement:      hitIncrement,
		Status:            rangeStatus,
		ID:                toPGUUID(out.RangeID),
	}); err != nil {
		return fmt.Errorf("etrade: advance range for %s: %w", out.TIN, err)
	}
	return nil
}

func nonZeroTime(value time.Time) *time.Time {
	if value.IsZero() {
		return nil
	}
	return &value
}
