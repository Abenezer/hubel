package etrade

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"hubel/server/internal/business"
	"hubel/server/internal/database"
	"hubel/server/internal/ingest"
)

// ProbeStatus is the terminal answer for one TIN.
type ProbeStatus string

const (
	ProbeFetched ProbeStatus = "fetched"
	ProbePartial ProbeStatus = "partial"
	ProbeAbsent  ProbeStatus = "absent"
	ProbeFailed  ProbeStatus = "failed"
	ProbeSkipped ProbeStatus = "skipped"
)

// Probe is one etrade_tin_probes row. It is the business-owned registry probe
// type so the API layer does not depend on this package.
type Probe = business.RegistryProbe

// Job is one queued priority fetch.
type Job struct {
	TIN      string `json:"tin"`
	Priority int    `json:"priority"`
	Attempts int    `json:"attempts"`
}

// Range is one persisted crawl range and its cursor.
type Range struct {
	ID                uuid.UUID `json:"id"`
	Name              string    `json:"name"`
	Status            string    `json:"status"`
	StartTIN          int64     `json:"start_tin"`
	EndTIN            int64     `json:"end_tin"`
	LastTIN           int64     `json:"last_tin"`
	Priority          int       `json:"priority"`
	ConsecutiveAbsent int       `json:"consecutive_absent"`
	ProbeCount        int64     `json:"probe_count"`
	HitCount          int64     `json:"hit_count"`
}

// Usage is today's etrade budget row.
type Usage struct {
	Day            time.Time `json:"day"`
	TinLookups     int       `json:"tin_lookups"`
	LicenseLookups int       `json:"license_lookups"`
	HTTPRequests   int       `json:"http_requests"`
	Budget         int64     `json:"budget,omitempty"`
}

// State is the crawler heartbeat row.
type State struct {
	Mode       string    `json:"mode,omitempty"`
	LastSeen   time.Time `json:"last_seen,omitempty"`
	CurrentTIN *string   `json:"current_tin,omitempty"`
	Note       string    `json:"note,omitempty"`
}

// Queue is the admin queue view. Fetch jobs and due probes overlap after the
// worker's enqueue pass, so callers must not add them together.
type Queue struct {
	Queued    int64 `json:"queued"`
	Running   int64 `json:"running"`
	Failed    int64 `json:"failed"`
	Skipped   int64 `json:"skipped"`
	DueProbes int64 `json:"due_probes"`
}

// Status is the admin status payload.
type Status struct {
	Worker              State                 `json:"worker"`
	Today               Usage                 `json:"today"`
	Totals              map[ProbeStatus]int64 `json:"totals"`
	Ranges              []Range               `json:"ranges"`
	RecentErrors        []Probe               `json:"recent_errors"`
	Queue               Queue                 `json:"queue"`
	ThroughputPerSecond float64               `json:"throughput_per_second"`
}

// Outcome is everything one TIN attempt must commit atomically.
type Outcome struct {
	TIN               string
	Status            ProbeStatus
	HTTPStatus        int
	ErrText           string
	NextAttemptAt     time.Time
	Record            *ingest.Record
	RangeID           uuid.UUID
	NextTIN           int64
	ConsecutiveAbsent int
	CompleteRange     bool
	JobTIN            string
	TinLookups        int
	LicenseLookups    int
	HTTPRequests      int
}

// PostgresStore owns etrade source-local state. It delegates the advisory lock
// and the daily budget to the shared ingest store.
type PostgresStore struct {
	pool    *pgxpool.Pool
	q       *database.Queries
	shared  ingest.Store
	baseURL string
	budget  int64
}

func NewPostgresStore(pool *pgxpool.Pool, shared ingest.Store) *PostgresStore {
	return &PostgresStore{
		pool:    pool,
		q:       database.New(pool),
		shared:  shared,
		baseURL: defaultBaseURL,
	}
}

// SetBaseURL makes recorded provenance URLs match the portal the crawler
// actually used (staging or local instead of production).
func (s *PostgresStore) SetBaseURL(base string) {
	s.baseURL = normalizeBase(base)
}

// SetDailyBudget lets the status endpoint report the configured cap next to
// today's spend.
func (s *PostgresStore) SetDailyBudget(budget int64) {
	s.budget = budget
}

// TryLock delegates to the shared per-source advisory lock.
func (s *PostgresStore) TryLock(ctx context.Context) (release func(), ok bool, err error) {
	return s.shared.TryLock(ctx, "etrade")
}

// Usage delegates to the shared crawl_usage table.
func (s *PostgresStore) Usage(ctx context.Context, day time.Time) (int64, error) {
	return s.shared.Usage(ctx, "etrade", day)
}

func (s *PostgresStore) GetProbe(ctx context.Context, tin string) (*Probe, error) {
	row, err := s.q.GetProbe(ctx, tin)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("etrade: get probe %s: %w", tin, err)
	}
	return probeFromRow(row), nil
}

// EnqueueFetch queues a priority fetch and reports whether a queued job now
// exists. A job that is already done (or running) is left alone and reports
// false, so the API does not advertise a queue that will never run.
func (s *PostgresStore) EnqueueFetch(ctx context.Context, tin string) (bool, error) {
	n, err := s.q.EnqueueFetchJob(ctx, database.EnqueueFetchJobParams{Tin: tin, Priority: 100})
	if err != nil {
		return false, fmt.Errorf("etrade: enqueue fetch %s: %w", tin, err)
	}
	return n > 0, nil
}

// ReleaseJob returns a claimed job to the queue after a budget gate or a
// cancelled process, so the next lookup can retry it.
func (s *PostgresStore) ReleaseJob(ctx context.Context, tin string) error {
	if err := s.q.ReleaseFetchJob(ctx, tin); err != nil {
		return fmt.Errorf("etrade: release job %s: %w", tin, err)
	}
	return nil
}

// ReclaimStaleJobs requeues running jobs whose lease (started_at) is older than
// olderThan. A crashed worker cannot then orphan a requested TIN.
func (s *PostgresStore) ReclaimStaleJobs(ctx context.Context, olderThan time.Time) (int64, error) {
	n, err := s.q.ReclaimStaleJobs(ctx, pgtype.Timestamptz{Time: olderThan, Valid: true})
	if err != nil {
		return 0, fmt.Errorf("etrade: reclaim stale jobs: %w", err)
	}
	return n, nil
}

// SkipRangeTIN advances a range past a TIN that is not due yet, without
// counting another probe or touching the probe row.
func (s *PostgresStore) SkipRangeTIN(ctx context.Context, r *Range, nextTIN int64) error {
	if err := s.q.UpdateRange(ctx, database.UpdateRangeParams{
		LastTin:           nextTIN,
		ConsecutiveAbsent: int32(r.ConsecutiveAbsent),
		ProbeIncrement:    0,
		HitIncrement:      0,
		Status:            "active",
		ID:                toPGUUID(r.ID),
	}); err != nil {
		return fmt.Errorf("etrade: skip fresh TIN in %s: %w", r.Name, err)
	}
	return nil
}

// SurveyAnchorStats reads the samples already recorded for one anchor, so a
// re-run resumes instead of repeating portal traffic.
func (s *PostgresStore) AnchorStats(ctx context.Context, blockStart int64) (int, int, bool, error) {
	row, err := s.q.SurveyAnchorStats(ctx, blockStart)
	if err != nil {
		return 0, 0, false, fmt.Errorf("etrade: survey anchor stats %d: %w", blockStart, err)
	}
	return int(row.Samples), int(row.Hits), row.Samples > 0, nil
}

// AddUsage records survey requests against the shared daily budget.
func (s *PostgresStore) AddUsage(ctx context.Context, requests int) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("etrade: begin survey usage: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if err := s.shared.AddUsage(ctx, tx, "etrade", time.Now().UTC(), requests, nil); err != nil {
		return fmt.Errorf("etrade: add survey usage: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("etrade: commit survey usage: %w", err)
	}
	return nil
}

func (s *PostgresStore) EnqueueDueTINs(ctx context.Context) (int64, error) {
	n, err := s.q.EnqueueDueTINs(ctx)
	if err != nil {
		return 0, fmt.Errorf("etrade: enqueue due TINs: %w", err)
	}
	return n, nil
}

// WorkerHealthy reports a recent heartbeat from a worker that is allowed to
// fetch. A disabled worker is not available for cache-through.
func (s *PostgresStore) WorkerHealthy(ctx context.Context, ttl time.Duration) (bool, error) {
	state, err := s.state(ctx)
	if err != nil {
		return false, err
	}
	if state.Mode == "disabled" {
		return false, nil
	}
	if state.LastSeen.IsZero() {
		return false, nil
	}
	return time.Since(state.LastSeen) <= ttl, nil
}

func (s *PostgresStore) IsClaimed(ctx context.Context, tin string) (bool, error) {
	claimed, err := s.q.IsTINClaimed(ctx, toPGText(tin))
	if err != nil {
		return false, fmt.Errorf("etrade: claim state for %s: %w", tin, err)
	}
	return claimed, nil
}

func (s *PostgresStore) LegalConditions(ctx context.Context) (map[string]business.BusinessType, error) {
	rows, err := s.q.GetLegalConditions(ctx)
	if err != nil {
		return nil, fmt.Errorf("etrade: legal conditions: %w", err)
	}
	types := make(map[string]business.BusinessType, len(rows))
	for _, row := range rows {
		if !row.BusinessType.Valid || row.BusinessType.String == "" {
			continue
		}
		types[row.Code] = business.BusinessType(row.BusinessType.String)
	}
	return types, nil
}

// GetDetail reads the canonical business with etrade-only additions.
func (s *PostgresStore) GetDetail(ctx context.Context, tin string) (*business.Detail, error) {
	row, err := s.q.GetBusinessByTIN(ctx, toPGText(tin))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, business.ErrNotFound
		}
		return nil, fmt.Errorf("etrade: get business by TIN %s: %w", tin, err)
	}

	// A merge keeps the losing row as a redirect; serve the survivor.
	for hops := 0; row.MergedInto.Valid && hops < 5; hops++ {
		if fromPGUUID(row.MergedInto) == fromPGUUID(row.ID) {
			break
		}
		row, err = s.q.GetBusinessByID(ctx, row.MergedInto)
		if err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return nil, business.ErrNotFound
			}
			return nil, fmt.Errorf("etrade: follow merge for %s: %w", tin, err)
		}
	}

	model, err := business.FromDatabase(row)
	if err != nil {
		return nil, fmt.Errorf("etrade: convert business %s: %w", tin, err)
	}

	claim, err := s.q.GetBusinessClaimState(ctx, row.ID)
	if err != nil {
		return nil, fmt.Errorf("etrade: claim state %s: %w", tin, err)
	}
	claimState := business.ClaimUnclaimed
	switch {
	case claim.Published:
		claimState = business.ClaimPublished
	case claim.Claimed:
		claimState = business.ClaimClaimed
	}

	licenses, err := s.licensesFor(ctx, row.ID)
	if err != nil {
		return nil, err
	}
	managers, err := s.managersFor(ctx, row.ID)
	if err != nil {
		return nil, err
	}

	sources, err := s.q.ListBusinessSources(ctx, []pgtype.UUID{row.ID})
	if err != nil {
		return nil, fmt.Errorf("etrade: sources for %s: %w", tin, err)
	}
	model.Sources = make([]string, 0, len(sources))
	for _, source := range sources {
		model.Sources = append(model.Sources, source.Source)
	}
	if len(model.Sources) == 0 && model.DataSource != "" {
		model.Sources = []string{model.DataSource}
	}

	return &business.Detail{
		Business:   *model,
		ClaimState: claimState,
		Licenses:   licenses,
		Managers:   managers,
	}, nil
}

func (s *PostgresStore) licensesFor(ctx context.Context, businessID pgtype.UUID) ([]business.BusinessLicense, error) {
	rows, err := s.q.GetLicensesByBusiness(ctx, businessID)
	if err != nil {
		return nil, fmt.Errorf("etrade: licences: %w", err)
	}
	out := make([]business.BusinessLicense, 0, len(rows))
	for _, row := range rows {
		license := business.BusinessLicense{
			BusinessID:        fromPGUUID(row.BusinessID),
			MainGUID:          uuidPtr(row.MainGuid),
			LicenseNumber:     row.LicenseNumber.String,
			TradeName:         ptrFromPGText(row.TradeName),
			StatusDescription: ptrFromPGText(row.StatusDescription),
			Capital:           numericPtr(row.Capital),
			Region:            ptrFromPGText(row.Region),
			Zone:              ptrFromPGText(row.Zone),
			Woreda:            ptrFromPGText(row.Woreda),
			Kebele:            ptrFromPGText(row.Kebele),
			HouseNo:           ptrFromPGText(row.HouseNo),
			MobilePhone:       ptrFromPGText(row.MobilePhone),
			RegularPhone:      ptrFromPGText(row.RegularPhone),
			RenewedFrom:       dateString(row.RenewedFrom),
			RenewedTo:         dateString(row.RenewedTo),
			CancellationDate:  dateString(row.CancellationDate),
			DetailFetchedAt:   timePtr(row.DetailFetchedAt),
			CreatedAt:         row.CreatedAt.Time,
			UpdatedAt:         row.UpdatedAt.Time,
		}
		if row.ID.Valid {
			license.ID = fromPGUUID(row.ID)
		}
		if row.Status.Valid {
			license.Status = int(row.Status.Int32)
		}
		if len(row.ActivityGroups) > 0 {
			if err := json.Unmarshal(row.ActivityGroups, &license.ActivityGroups); err != nil {
				return nil, fmt.Errorf("etrade: decode activity groups: %w", err)
			}
		}
		out = append(out, license)
	}
	return out, nil
}

func (s *PostgresStore) managersFor(ctx context.Context, businessID pgtype.UUID) ([]business.Manager, error) {
	rows, err := s.q.GetManagersByBusiness(ctx, businessID)
	if err != nil {
		return nil, fmt.Errorf("etrade: managers: %w", err)
	}
	out := make([]business.Manager, 0, len(rows))
	for _, row := range rows {
		out = append(out, business.Manager{
			Position: ptrFromPGText(row.Position),
			Name:     ptrFromPGText(row.Name),
			NameEN:   ptrFromPGText(row.NameEn),
		})
	}
	return out, nil
}

// SourceRecords returns every raw source record for a TIN (registration and
// licence rows) for the admin provenance endpoint.
func (s *PostgresStore) SourceRecords(ctx context.Context, tin string) ([]SourceRecord, error) {
	rows, err := s.q.ListSourceRecordsByTIN(ctx, toPGText(tin))
	if err != nil {
		return nil, fmt.Errorf("etrade: source records for %s: %w", tin, err)
	}
	out := make([]SourceRecord, 0, len(rows))
	for _, row := range rows {
		record := SourceRecord{
			ID:            row.ID,
			Source:        row.Source,
			Kind:          row.Kind,
			ExternalKey:   row.ExternalKey,
			TIN:           ptrFromPGText(row.Tin),
			BusinessID:    uuidPtr(row.BusinessID),
			SourceURL:     row.SourceUrl,
			PayloadHash:   row.PayloadHash,
			PublishStatus: row.PublishStatus,
			ConflictNote:  ptrFromPGText(row.ConflictNote),
			FirstSeenAt:   timePtr(row.FirstSeenAt),
			LastSeenAt:    timePtr(row.LastSeenAt),
			AppliedAt:     timePtr(row.AppliedAt),
			IndexedAt:     timePtr(row.IndexedAt),
		}
		if len(row.Payload) > 0 {
			record.Payload = json.RawMessage(row.Payload)
		}
		out = append(out, record)
	}
	return out, nil
}

func (s *PostgresStore) ClaimJob(ctx context.Context) (*Job, error) {
	row, err := s.q.ClaimFetchJob(ctx)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil
		}
		return nil, fmt.Errorf("etrade: claim fetch job: %w", err)
	}
	return &Job{TIN: row.Tin, Priority: int(row.Priority), Attempts: int(row.Attempts)}, nil
}

func (s *PostgresStore) FinishJob(ctx context.Context, tin, status, errText string) error {
	if err := s.q.FinishFetchJob(ctx, database.FinishFetchJobParams{
		Status:    status,
		LastError: toPGText(errText),
		Tin:       tin,
	}); err != nil {
		return fmt.Errorf("etrade: finish fetch job %s: %w", tin, err)
	}
	return nil
}

// NextRange claims the active range first, then the next queued one.
func (s *PostgresStore) NextRange(ctx context.Context) (*Range, error) {
	row, err := s.q.NextRange(ctx)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil
		}
		return nil, fmt.Errorf("etrade: next range: %w", err)
	}
	return &Range{
		ID:                fromPGUUID(row.ID),
		Name:              row.Name,
		Status:            row.Status,
		StartTIN:          row.StartTin,
		EndTIN:            row.EndTin,
		LastTIN:           row.LastTin,
		ConsecutiveAbsent: int(row.ConsecutiveAbsent),
		ProbeCount:        row.ProbeCount,
		HitCount:          row.HitCount,
	}, nil
}

// CompleteRange marks a range done without consuming a probe (the cursor is
// past the range end or the TIN space overflowed).
func (s *PostgresStore) CompleteRange(ctx context.Context, r *Range) error {
	if err := s.q.UpdateRange(ctx, database.UpdateRangeParams{
		LastTin:           r.EndTIN,
		ConsecutiveAbsent: int32(r.ConsecutiveAbsent),
		ProbeIncrement:    0,
		HitIncrement:      0,
		Status:            "done",
		ID:                toPGUUID(r.ID),
	}); err != nil {
		return fmt.Errorf("etrade: complete range %s: %w", r.Name, err)
	}
	return nil
}

func (s *PostgresStore) Heartbeat(ctx context.Context, mode, currentTIN, note string) error {
	if err := s.q.UpdateEtradeState(ctx, database.UpdateEtradeStateParams{
		Mode:       toPGText(mode),
		CurrentTin: toPGText(currentTIN),
		Note:       toPGText(note),
	}); err != nil {
		return fmt.Errorf("etrade: heartbeat: %w", err)
	}
	return nil
}

func (s *PostgresStore) Status(ctx context.Context) (*Status, error) {
	totals := make(map[ProbeStatus]int64)
	rows, err := s.q.CountProbesByStatus(ctx)
	if err != nil {
		return nil, fmt.Errorf("etrade: probe totals: %w", err)
	}
	for _, row := range rows {
		totals[ProbeStatus(row.Status)] = row.Count
	}

	state, err := s.state(ctx)
	if err != nil {
		return nil, err
	}

	today := time.Now().UTC()
	usage, err := s.usage(ctx, today)
	if err != nil {
		return nil, err
	}

	ranges, err := s.ranges(ctx)
	if err != nil {
		return nil, err
	}

	recent := make([]Probe, 0, 20)
	errorRows, err := s.q.ListRecentProbeErrors(ctx, 20)
	if err != nil {
		return nil, fmt.Errorf("etrade: recent errors: %w", err)
	}
	for _, row := range errorRows {
		recent = append(recent, Probe{
			TIN:            row.Tin,
			Status:         row.Status,
			LastHTTPStatus: intPg4(row.LastHttpStatus),
			LastError:      row.LastError.String,
			NextAttemptAt:  timePtr(row.NextAttemptAt),
		})
	}

	queue, throughput, err := s.queueStatus(ctx, totals)
	if err != nil {
		return nil, err
	}

	return &Status{
		Worker:              state,
		Today:               usage,
		Totals:              totals,
		Ranges:              ranges,
		RecentErrors:        recent,
		Queue:               queue,
		ThroughputPerSecond: throughput,
	}, nil
}

// queueStatus derives the admin queue counters. Throughput is probes completed
// in the last hour divided by 3600; there is no meaningful global ETA for an
// open-ended range sweep.
func (s *PostgresStore) queueStatus(ctx context.Context, totals map[ProbeStatus]int64) (Queue, float64, error) {
	var queue Queue
	rows, err := s.q.CountFetchJobsByStatus(ctx)
	if err != nil {
		return Queue{}, 0, fmt.Errorf("etrade: fetch job counts: %w", err)
	}
	for _, row := range rows {
		switch row.Status {
		case "queued":
			queue.Queued = row.Count
		case "running":
			queue.Running = row.Count
		}
	}
	queue.Failed = totals[ProbeFailed]
	queue.Skipped = totals[ProbeSkipped]

	due, err := s.q.CountDueProbes(ctx)
	if err != nil {
		return Queue{}, 0, fmt.Errorf("etrade: due probes: %w", err)
	}
	queue.DueProbes = due

	completed, err := s.q.CountProbesCompletedSince(ctx, pgtype.Timestamptz{
		Time:  time.Now().UTC().Add(-time.Hour),
		Valid: true,
	})
	if err != nil {
		return Queue{}, 0, fmt.Errorf("etrade: recent throughput: %w", err)
	}
	return queue, float64(completed) / 3600, nil
}

func (s *PostgresStore) state(ctx context.Context) (State, error) {
	row, err := s.q.GetEtradeState(ctx)
	if err != nil {
		return State{}, fmt.Errorf("etrade: state: %w", err)
	}
	state := State{
		Mode: row.Mode.String,
		Note: row.Note.String,
	}
	if row.LastSeen.Valid {
		state.LastSeen = row.LastSeen.Time
	}
	state.CurrentTIN = ptrFromPGText(row.CurrentTin)
	return state, nil
}

func (s *PostgresStore) usage(ctx context.Context, day time.Time) (Usage, error) {
	requests, err := s.Usage(ctx, day)
	if err != nil {
		return Usage{}, err
	}
	usage := Usage{Day: day, HTTPRequests: int(requests), Budget: s.budget}

	details, err := s.q.GetUsageDetails(ctx, toPGDate(day))
	if err != nil {
		if !errors.Is(err, pgx.ErrNoRows) {
			return Usage{}, fmt.Errorf("etrade: usage details: %w", err)
		}
		return usage, nil
	}
	var parsed map[string]int64
	if len(details) > 0 {
		if err := json.Unmarshal(details, &parsed); err != nil {
			return Usage{}, fmt.Errorf("etrade: decode usage details: %w", err)
		}
	}
	usage.TinLookups = int(parsed["tin_lookups"])
	usage.LicenseLookups = int(parsed["license_lookups"])
	return usage, nil
}

func (s *PostgresStore) ranges(ctx context.Context) ([]Range, error) {
	rows, err := s.q.ListRanges(ctx)
	if err != nil {
		return nil, fmt.Errorf("etrade: ranges: %w", err)
	}
	out := make([]Range, 0, len(rows))
	for _, row := range rows {
		out = append(out, Range{
			ID:                fromPGUUID(row.ID),
			Name:              row.Name,
			Status:            row.Status,
			StartTIN:          row.StartTin,
			EndTIN:            row.EndTin,
			LastTIN:           row.LastTin,
			Priority:          int(row.Priority),
			ConsecutiveAbsent: int(row.ConsecutiveAbsent),
			ProbeCount:        row.ProbeCount,
			HitCount:          row.HitCount,
		})
	}
	return out, nil
}

func probeFromRow(row database.EtradeTinProbe) *Probe {
	probe := &Probe{
		TIN:            row.Tin,
		Status:         row.Status,
		Attempts:       int(row.Attempts),
		LastHTTPStatus: intPg4(row.LastHttpStatus),
		LastError:      row.LastError.String,
		NextAttemptAt:  timePtr(row.NextAttemptAt),
	}
	if len(row.QualityFlags) > 0 {
		probe.QualityFlags = json.RawMessage(row.QualityFlags)
	}
	return probe
}

func toPGUUID(id uuid.UUID) pgtype.UUID {
	return pgtype.UUID{Bytes: id, Valid: id != uuid.Nil}
}

func fromPGUUID(id pgtype.UUID) uuid.UUID {
	if !id.Valid {
		return uuid.Nil
	}
	return uuid.UUID(id.Bytes)
}

func uuidPtr(id pgtype.UUID) *uuid.UUID {
	if !id.Valid {
		return nil
	}
	value := uuid.UUID(id.Bytes)
	return &value
}

func toPGText(value string) pgtype.Text {
	if value == "" {
		return pgtype.Text{}
	}
	return pgtype.Text{String: value, Valid: true}
}

func ptrFromPGText(value pgtype.Text) *string {
	if !value.Valid {
		return nil
	}
	text := value.String
	return &text
}

func toPGInt4(value int) pgtype.Int4 {
	if value == 0 {
		return pgtype.Int4{}
	}
	return pgtype.Int4{Int32: int32(value), Valid: true}
}

func intPg4(value pgtype.Int4) int {
	if !value.Valid {
		return 0
	}
	return int(value.Int32)
}

func toPGDate(day time.Time) pgtype.Date {
	year, month, date := day.UTC().Date()
	return pgtype.Date{Time: time.Date(year, month, date, 0, 0, 0, 0, time.UTC), Valid: true}
}

func toPGDatePtr(value *time.Time) pgtype.Date {
	if value == nil {
		return pgtype.Date{}
	}
	return toPGDate(*value)
}

func dateString(value pgtype.Date) *string {
	if !value.Valid {
		return nil
	}
	formatted := value.Time.Format("2006-01-02")
	return &formatted
}

func toPGTimestamptzPtr(value *time.Time) pgtype.Timestamptz {
	if value == nil {
		return pgtype.Timestamptz{}
	}
	return pgtype.Timestamptz{Time: *value, Valid: true}
}

func timePtr(value pgtype.Timestamptz) *time.Time {
	if !value.Valid {
		return nil
	}
	t := value.Time
	return &t
}

func toPGNumeric(value *float64) pgtype.Numeric {
	if value == nil {
		return pgtype.Numeric{}
	}
	var numeric pgtype.Numeric
	if err := numeric.Scan(strconv.FormatFloat(*value, 'f', 2, 64)); err != nil {
		return pgtype.Numeric{}
	}
	return numeric
}

func numericPtr(value pgtype.Numeric) *float64 {
	if !value.Valid {
		return nil
	}
	float, err := value.Float64Value()
	if err != nil || !float.Valid {
		return nil
	}
	result := float.Float64
	return &result
}

// RecordSurveySample stores one probe result for the survey report.
func (s *PostgresStore) RecordSurveySample(ctx context.Context, blockStart int64, tin string, httpStatus int, hit bool) error {
	if err := s.q.RecordSurveySample(ctx, database.RecordSurveySampleParams{
		BlockStart: blockStart,
		Tin:        tin,
		HttpStatus: toPGInt4(httpStatus),
		Hit:        hit,
	}); err != nil {
		return fmt.Errorf("etrade: record survey sample %s: %w", tin, err)
	}
	return nil
}

// SeedRange inserts one recommended survey range as queued work.
func (s *PostgresStore) SeedRange(ctx context.Context, r SurveyRange) error {
	if err := s.q.SeedRange(ctx, database.SeedRangeParams{
		Name:     r.Name,
		StartTin: r.StartTIN,
		EndTin:   r.EndTIN,
		Priority: int32(r.Priority),
	}); err != nil {
		return fmt.Errorf("etrade: seed range %s: %w", r.Name, err)
	}
	return nil
}
