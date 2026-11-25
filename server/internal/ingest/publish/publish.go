// Package publish is the single writer of canonical business rows for every
// ingestion source. A source adapter parses one record and hands it here; the
// publisher owns source records, identity resolution, create/link, phones, and
// categories, all inside the caller's transaction. It never indexes Typesense:
// indexing happens after commit, outside this package.
package publish

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"hubel/server/internal/database"
	"hubel/server/internal/ingest"
	"hubel/server/internal/ingest/identity"
)

// Config is the publisher's per-source configuration.
type Config struct {
	Source           string
	AutoLink         float64
	Review           float64
	RejectMemoryDays int
}

// Publisher writes one source object and its canonical business changes inside
// the caller's transaction.
type Publisher struct {
	pool    *pgxpool.Pool
	queries *database.Queries
	cfg     Config
	ranks   map[string]int
	store   store
}

// New loads the source registry and snapshots every source's trust rank. A
// publisher for a missing or disabled source is an error: an ingestion run must
// never write rows attributed to an unregistered source.
func New(ctx context.Context, pool *pgxpool.Pool, cfg Config) (*Publisher, error) {
	if pool == nil {
		return nil, errors.New("publish: nil pool")
	}
	if cfg.AutoLink <= 0 {
		cfg.AutoLink = identity.DefaultAutoLink
	}
	if cfg.Review <= 0 {
		cfg.Review = identity.DefaultReview
	}
	if cfg.RejectMemoryDays <= 0 {
		cfg.RejectMemoryDays = 90
	}

	queries := database.New(pool)
	rows, err := queries.ListSourceRegistry(ctx)
	if err != nil {
		return nil, fmt.Errorf("publish: load source registry: %w", err)
	}

	ranks := make(map[string]int, len(rows))
	found := false
	enabled := false
	for _, row := range rows {
		ranks[row.Source] = int(row.TrustRank)
		if row.Source == cfg.Source {
			found = true
			enabled = row.Enabled
		}
	}
	if !found {
		return nil, fmt.Errorf("publish: source %q is not registered", cfg.Source)
	}
	if !enabled {
		return nil, fmt.Errorf("publish: source %q is disabled", cfg.Source)
	}

	return &Publisher{
		pool:    pool,
		queries: queries,
		cfg:     cfg,
		ranks:   ranks,
		store:   store{source: cfg.Source},
	}, nil
}

// Publish processes one source record. Everything it writes happens in tx; it
// returns without writing business fields when the payload is unchanged, the
// record is invalid, or the linked business was soft-deleted.
func (p *Publisher) Publish(ctx context.Context, tx pgx.Tx, rec *ingest.Record) (ingest.PublishResult, error) {
	if err := validateRecord(rec); err != nil {
		return ingest.PublishResult{}, err
	}

	payload, err := json.Marshal(rec)
	if err != nil {
		return ingest.PublishResult{}, fmt.Errorf("publish: canonicalize record: %w", err)
	}
	payloadHash := sha256Hex(payload)

	q := p.queries.WithTx(tx)

	// An empty name can never be published. Keep any existing business link on
	// the source record (the identity anchor), but write no business fields,
	// phones, or categories.
	if strings.TrimSpace(rec.Name) == "" {
		if _, err := p.store.saveSourceRecord(ctx, q, rec, payload, payloadHash, pgtype.UUID{}, "invalid"); err != nil {
			return ingest.PublishResult{}, err
		}
		return ingest.PublishResult{Status: "invalid"}, nil
	}

	existing, found, err := p.store.getSourceRecord(ctx, q, rec)
	if err != nil {
		return ingest.PublishResult{}, err
	}

	// A source record is the identity anchor: once it has a business, every
	// later payload for that key belongs to the same business.
	if found && existing.BusinessID.Valid {
		biz, err := p.store.lockLiveBusiness(ctx, q, fromPgUUID(existing.BusinessID))
		if err != nil {
			return ingest.PublishResult{}, err
		}
		businessID := fromPgUUID(biz.ID)

		if biz.DeletedAt.Valid {
			if _, err := p.store.saveSourceRecord(ctx, q, rec, payload, payloadHash, biz.ID, "skipped_deleted"); err != nil {
				return ingest.PublishResult{}, err
			}
			return ingest.PublishResult{BusinessID: businessID, Status: "skipped_deleted"}, nil
		}

		if existing.PayloadHash == payloadHash && isAppliedStatus(existing.PublishStatus) {
			if err := p.store.touchSourceRecord(ctx, q, rec); err != nil {
				return ingest.PublishResult{}, err
			}
			return ingest.PublishResult{BusinessID: businessID, Status: "unchanged"}, nil
		}

		return p.republish(ctx, q, rec, payload, payloadHash, businessID)
	}

	// An exact TIN is the strongest identity signal. Look it up before any
	// blocking so a registry record links directly even when names differ.
	if tin := strings.TrimSpace(rec.TIN); tin != "" {
		row, err := p.store.findBusinessByTIN(ctx, q, tin)
		switch {
		case err == nil:
			biz, err := p.store.lockLiveBusiness(ctx, q, fromPgUUID(row.ID))
			if err != nil {
				return ingest.PublishResult{}, err
			}
			businessID := fromPgUUID(biz.ID)
			if biz.DeletedAt.Valid {
				if _, err := p.store.saveSourceRecord(ctx, q, rec, payload, payloadHash, biz.ID, "skipped_deleted"); err != nil {
					return ingest.PublishResult{}, err
				}
				return ingest.PublishResult{BusinessID: businessID, Status: "skipped_deleted"}, nil
			}
			return p.linkBusiness(ctx, q, rec, payload, payloadHash, businessID, "tin", 1.0)
		case errors.Is(err, pgx.ErrNoRows):
			// Fall through to blocking: the record may enrich a business that
			// does not carry the TIN yet.
		default:
			return ingest.PublishResult{}, fmt.Errorf("publish: find business by TIN: %w", err)
		}
	}

	scored, err := p.scoreCandidates(ctx, q, rec)
	if err != nil {
		return ingest.PublishResult{}, err
	}
	chosen := p.chooseCandidate(scored)

	var res ingest.PublishResult
	if chosen != nil {
		res, err = p.linkBusiness(ctx, q, rec, payload, payloadHash, fromPgUUID(chosen.row.ID), linkMethod(chosen.features), chosen.score)
	} else {
		res, err = p.createBusiness(ctx, q, rec, payload, payloadHash)
	}
	if err != nil {
		return ingest.PublishResult{}, err
	}

	pending, err := p.storeCandidates(ctx, q, rec, scored, chosen)
	if err != nil {
		return ingest.PublishResult{}, err
	}
	res.Conflicts = pending
	return res, nil
}

func (p *Publisher) createBusiness(ctx context.Context, q *database.Queries, rec *ingest.Record, payload []byte, payloadHash string) (ingest.PublishResult, error) {
	mapping := p.mapping(rec)
	businessID, err := p.store.insertBusiness(ctx, q, mapping)
	if err != nil {
		return ingest.PublishResult{}, err
	}

	recordID, err := p.store.saveSourceRecord(ctx, q, rec, payload, payloadHash, toPgUUID(businessID), "applied")
	if err != nil {
		return ingest.PublishResult{}, err
	}

	if err := p.store.upsertBusinessSource(ctx, q, businessID, p.ranks[p.cfg.Source], "manual", 1); err != nil {
		return ingest.PublishResult{}, err
	}
	if err := p.store.replaceCategories(ctx, q, businessID, rec); err != nil {
		return ingest.PublishResult{}, err
	}
	primary, err := p.store.replacePhones(ctx, q, businessID, rec.Phones)
	if err != nil {
		return ingest.PublishResult{}, err
	}
	if err := p.store.writeCreateProvenance(ctx, q, businessID, recordID, mapping, primary.number); err != nil {
		return ingest.PublishResult{}, err
	}

	return ingest.PublishResult{BusinessID: businessID, Created: true, Status: "applied"}, nil
}

// linkBusiness attaches the source record to an existing business. Task 6 does
// not choose canonical field values on this path: field authority arrives in
// Task 7. Phones and categories are source-owned collections, so they are
// replaced here, and contact_phone follows the recomputed primary.
func (p *Publisher) linkBusiness(ctx context.Context, q *database.Queries, rec *ingest.Record, payload []byte, payloadHash string, businessID uuid.UUID, method string, confidence float64) (ingest.PublishResult, error) {
	recordID, err := p.store.saveSourceRecord(ctx, q, rec, payload, payloadHash, toPgUUID(businessID), "linked")
	if err != nil {
		return ingest.PublishResult{}, err
	}
	if err := p.store.upsertBusinessSource(ctx, q, businessID, p.ranks[p.cfg.Source], method, confidence); err != nil {
		return ingest.PublishResult{}, err
	}
	if err := p.store.replaceCategories(ctx, q, businessID, rec); err != nil {
		return ingest.PublishResult{}, err
	}
	primary, err := p.store.replacePhones(ctx, q, businessID, rec.Phones)
	if err != nil {
		return ingest.PublishResult{}, err
	}
	if err := p.store.touchBusinessSync(ctx, q, businessID); err != nil {
		return ingest.PublishResult{}, err
	}
	if primary.source == p.cfg.Source && primary.number != "" {
		if err := p.store.upsertProvenance(ctx, q, businessID, "contact_phone", recordID, primary.number); err != nil {
			return ingest.PublishResult{}, err
		}
	}

	return ingest.PublishResult{BusinessID: businessID, Linked: true, Status: "linked"}, nil
}

// republish handles a changed payload for a source record already linked to a
// business. Identity is never recomputed: the source record is the anchor.
func (p *Publisher) republish(ctx context.Context, q *database.Queries, rec *ingest.Record, payload []byte, payloadHash string, businessID uuid.UUID) (ingest.PublishResult, error) {
	recordID, err := p.store.saveSourceRecord(ctx, q, rec, payload, payloadHash, toPgUUID(businessID), "updated")
	if err != nil {
		return ingest.PublishResult{}, err
	}
	if err := p.store.upsertBusinessSource(ctx, q, businessID, p.ranks[p.cfg.Source], "manual", 1); err != nil {
		return ingest.PublishResult{}, err
	}
	if err := p.store.replaceCategories(ctx, q, businessID, rec); err != nil {
		return ingest.PublishResult{}, err
	}
	primary, err := p.store.replacePhones(ctx, q, businessID, rec.Phones)
	if err != nil {
		return ingest.PublishResult{}, err
	}
	if err := p.store.touchBusinessSync(ctx, q, businessID); err != nil {
		return ingest.PublishResult{}, err
	}
	if primary.source == p.cfg.Source && primary.number != "" {
		if err := p.store.upsertProvenance(ctx, q, businessID, "contact_phone", recordID, primary.number); err != nil {
			return ingest.PublishResult{}, err
		}
	}

	return ingest.PublishResult{BusinessID: businessID, Status: "updated"}, nil
}

type scoredCandidate struct {
	row       database.FindMatchCandidatesRow
	features  identity.Features
	score     float64
	decision  identity.Decision
	strong    bool
	currentID int64 // existing business_match_candidates row, 0 when new
}

func (p *Publisher) scoreCandidates(ctx context.Context, q *database.Queries, rec *ingest.Record) ([]*scoredCandidate, error) {
	categorySlug := strings.TrimSpace(rec.CategorySlug)
	if categorySlug == "" {
		categorySlug = slugify(rec.Category)
	}

	rows, err := q.FindMatchCandidates(ctx, database.FindMatchCandidatesParams{
		Name:         identity.NormalizeName(rec.Name),
		Phones:       last9Phones(rec.Phones),
		Domain:       identity.NormalizeDomain(rec.Website),
		Source:       p.cfg.Source,
		CategorySlug: categorySlug,
		City:         strings.TrimSpace(rec.Address.City),
	})
	if err != nil {
		return nil, fmt.Errorf("publish: find match candidates: %w", err)
	}

	thresholds := identity.Thresholds{AutoLink: p.cfg.AutoLink, Review: p.cfg.Review}
	recTIN := strings.TrimSpace(rec.TIN)

	out := make([]*scoredCandidate, 0, len(rows))
	for _, row := range rows {
		existing, found, err := p.store.loadMatchCandidate(ctx, q, rec.SourceKey, row.AnchorSource, row.AnchorKey)
		if err != nil {
			return nil, err
		}
		if found && p.store.withinRejectMemory(existing, p.cfg.RejectMemoryDays) {
			// A rejected pair is not re-proposed inside the memory window.
			continue
		}

		candidateTIN := ""
		if row.Tin.Valid {
			candidateTIN = strings.TrimSpace(row.Tin.String)
		}
		features := identity.Features{
			TINMatch:       recTIN != "" && candidateTIN != "" && candidateTIN == recTIN,
			TINMismatch:    recTIN != "" && candidateTIN != "" && candidateTIN != recTIN,
			PhoneExact:     row.PhoneExact,
			DomainExact:    row.DomainExact.Bool,
			NameSimilarity: row.NameSimilarity,
			SameCity:       sameCity(row.Address, rec.Address.City),
			SameCategory:   row.SameCategory.Bool,
		}
		score, decision := identity.Score(features, thresholds)

		var currentID int64
		if found {
			currentID = existing.ID
		}
		out = append(out, &scoredCandidate{
			row:       row,
			features:  features,
			score:     score,
			decision:  decision,
			strong:    features.TINMatch || features.PhoneExact || features.DomainExact,
			currentID: currentID,
		})
	}
	return out, nil
}

// chooseCandidate returns the single candidate to auto-link, or nil when the
// record must get its own business. Only the best candidate matters: if it
// cannot be auto-linked, the record is not linked to a worse one.
func (p *Publisher) chooseCandidate(scored []*scoredCandidate) *scoredCandidate {
	sort.SliceStable(scored, func(i, j int) bool {
		if scored[i].score != scored[j].score {
			return scored[i].score > scored[j].score
		}
		if signalPriority(scored[i].features) != signalPriority(scored[j].features) {
			return signalPriority(scored[i].features) > signalPriority(scored[j].features)
		}
		return scored[i].row.ID.String() < scored[j].row.ID.String()
	})

	var best *scoredCandidate
	for _, c := range scored {
		if c.decision == identity.DecisionLink {
			best = c
			break
		}
	}
	if best == nil {
		return nil
	}
	if !best.strong {
		return nil
	}
	// Two government records are never auto-linked. The publisher owns this
	// rule because identity.Features deliberately carries no source kind.
	if p.cfg.Source == "etrade" && best.row.SameSource {
		return nil
	}
	return best
}

// storeCandidates persists the scored pairs. Hard rejects are remembered;
// review-band pairs are pending; the chosen pair is auto_linked. Pairs below
// the review threshold are not stored.
func (p *Publisher) storeCandidates(ctx context.Context, q *database.Queries, rec *ingest.Record, scored []*scoredCandidate, chosen *scoredCandidate) (int, error) {
	pending := 0
	for _, c := range scored {
		status := ""
		switch {
		case c.decision == identity.DecisionReject:
			status = "rejected"
		case c.score >= p.cfg.Review:
			if c == chosen {
				status = "auto_linked"
			} else {
				status = "pending"
				pending++
			}
		default:
			continue
		}

		features, err := json.Marshal(candidateFeatures{
			TINMatch:       c.features.TINMatch,
			TINMismatch:    c.features.TINMismatch,
			PhoneExact:     c.features.PhoneExact,
			DomainExact:    c.features.DomainExact,
			NameSimilarity: c.features.NameSimilarity,
			SameCity:       c.features.SameCity,
			SameCategory:   c.features.SameCategory,
			Decision:       c.decision.String(),
			Score:          c.score,
		})
		if err != nil {
			return 0, fmt.Errorf("publish: encode match features: %w", err)
		}
		if err := p.store.storeMatchCandidate(ctx, q, c, rec.SourceKey, features, status); err != nil {
			return 0, err
		}
	}
	return pending, nil
}

type candidateFeatures struct {
	TINMatch       bool    `json:"tin_match"`
	TINMismatch    bool    `json:"tin_mismatch"`
	PhoneExact     bool    `json:"phone_exact"`
	DomainExact    bool    `json:"domain_exact"`
	NameSimilarity float64 `json:"name_similarity"`
	SameCity       bool    `json:"same_city"`
	SameCategory   bool    `json:"same_category"`
	Decision       string  `json:"decision"`
	Score          float64 `json:"score"`
}

type businessMapping struct {
	Tin               string
	RegisteredName    string
	TradeName         string
	BusinessType      string
	OperationalStatus string
	RegistrationDate  pgtype.Date
	Address           string
	ContactPhone      string
	Website           string
	DataSource        string
	QualityFlags      []byte
	NormalizedName    string
}

func (p *Publisher) mapping(rec *ingest.Record) businessMapping {
	name := strings.TrimSpace(rec.Name)
	m := businessMapping{
		RegisteredName: name,
		Address:        joinAddress(rec.Address),
		ContactPhone:   primaryRecordPhone(rec.Phones),
		Website:        validWebsite(rec.Website),
		DataSource:     p.cfg.Source,
		NormalizedName: identity.NormalizeName(name),
	}

	if p.cfg.Source == "addisbiz" {
		// Design §10.8: a directory listing is a display name, not a legal
		// claim, and it carries no TIN, legal form, or registration date.
		m.TradeName = name
		m.BusinessType = "other"
		m.OperationalStatus = "unknown"
	} else {
		m.Tin = strings.TrimSpace(rec.TIN)
		m.TradeName = extraString(rec.Extras, "trade_name")
		m.BusinessType = allowedOr(extraString(rec.Extras, "business_type"), "other", validBusinessTypes)
		m.OperationalStatus = allowedOr(extraString(rec.Extras, "operational_status"), "unknown", validOperationalStatuses)
		m.RegistrationDate = extraDate(rec.Extras, "registration_date")
	}

	flags := make(map[string]bool, len(rec.Flags)+2)
	for _, flag := range rec.Flags {
		if flag = strings.TrimSpace(flag); flag != "" {
			flags[flag] = true
		}
	}
	if p.cfg.Source == "addisbiz" {
		flags["unverified_directory"] = true
		flags["missing_tin"] = true
	}
	m.QualityFlags, _ = json.Marshal(flags)

	return m
}

func (s store) writeCreateProvenance(ctx context.Context, q *database.Queries, businessID uuid.UUID, recordID int64, m businessMapping, contactPhone string) error {
	values := map[string]any{
		"registered_name":    m.RegisteredName,
		"normalized_name":    m.NormalizedName,
		"business_type":      m.BusinessType,
		"operational_status": m.OperationalStatus,
		"address":            m.Address,
		"data_source":        m.DataSource,
		"quality_flags":      json.RawMessage(m.QualityFlags),
	}
	if m.Tin != "" {
		values["tin"] = m.Tin
	}
	if m.TradeName != "" {
		values["trade_name"] = m.TradeName
	}
	if m.RegistrationDate.Valid {
		values["registration_date"] = m.RegistrationDate.Time.Format("2006-01-02")
	}
	if m.Website != "" {
		values["website"] = m.Website
	}
	if contactPhone != "" {
		values["contact_phone"] = contactPhone
	}

	for field, value := range values {
		if err := s.upsertProvenance(ctx, q, businessID, field, recordID, value); err != nil {
			return err
		}
	}
	return nil
}

func validateRecord(rec *ingest.Record) error {
	if rec == nil {
		return errors.New("publish: nil record")
	}
	if strings.TrimSpace(rec.SourceKey) == "" {
		return errors.New("publish: source key is empty")
	}
	if strings.TrimSpace(rec.Kind) == "" {
		return errors.New("publish: record kind is empty")
	}
	if strings.TrimSpace(rec.SourceURL) == "" {
		return errors.New("publish: source URL is empty")
	}
	return nil
}

func isAppliedStatus(status string) bool {
	switch status {
	case "applied", "linked", "updated":
		return true
	default:
		return false
	}
}

func last9Phones(phones []ingest.Phone) []string {
	out := make([]string, 0, len(phones))
	seen := make(map[string]bool, len(phones))
	for _, phone := range phones {
		_, last9 := identity.NormalizePhone(phone.Number)
		if last9 == "" || seen[last9] {
			continue
		}
		seen[last9] = true
		out = append(out, last9)
	}
	return out
}

func primaryRecordPhone(phones []ingest.Phone) string {
	for _, want := range []string{"mobile", "office", "fax", "other"} {
		for _, phone := range phones {
			if phoneKind(phone.Kind) != want {
				continue
			}
			e164, last9 := identity.NormalizePhone(phone.Number)
			if e164 == "" && last9 == "" {
				continue
			}
			if number := strings.TrimSpace(phone.Number); number != "" {
				return number
			}
			if e164 != "" {
				return e164
			}
			return last9
		}
	}
	return ""
}

func phoneKind(kind string) string {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "mobile", "office", "fax", "other":
		return strings.ToLower(strings.TrimSpace(kind))
	default:
		return "other"
	}
}

func sameCity(address, city string) bool {
	city = strings.TrimSpace(city)
	if city == "" {
		return false
	}
	return strings.Contains(strings.ToLower(address), strings.ToLower(city))
}

func signalPriority(f identity.Features) int {
	switch {
	case f.TINMatch:
		return 4
	case f.PhoneExact:
		return 3
	case f.DomainExact:
		return 2
	default:
		return 1
	}
}

func linkMethod(f identity.Features) string {
	switch {
	case f.TINMatch:
		return "tin"
	case f.PhoneExact:
		return "phone"
	case f.DomainExact:
		return "domain"
	default:
		return "name"
	}
}

func joinAddress(address ingest.Address) string {
	parts := make([]string, 0, 3)
	seen := make(map[string]bool, 3)
	// Design §10.8 maps the directory address from locality, region, and
	// country; duplicate values collapse to one part.
	for _, part := range []string{address.City, address.Region, address.Country} {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		key := strings.ToLower(part)
		if seen[key] {
			continue
		}
		seen[key] = true
		parts = append(parts, part)
	}
	return strings.Join(parts, ", ")
}

func validWebsite(raw string) string {
	raw = strings.TrimSpace(raw)
	lower := strings.ToLower(raw)
	if strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://") {
		return raw
	}
	return ""
}

func slugify(label string) string {
	return strings.ReplaceAll(identity.NormalizeName(label), " ", "-")
}

func extraString(extras map[string]any, key string) string {
	if extras == nil {
		return ""
	}
	if value, ok := extras[key].(string); ok {
		return strings.TrimSpace(value)
	}
	return ""
}

func extraDate(extras map[string]any, key string) pgtype.Date {
	if extras == nil {
		return pgtype.Date{}
	}
	switch value := extras[key].(type) {
	case time.Time:
		return dateOnly(value)
	case string:
		value = strings.TrimSpace(value)
		if value == "" {
			return pgtype.Date{}
		}
		if parsed, err := time.Parse("2006-01-02", value); err == nil {
			return pgtype.Date{Time: parsed.UTC(), Valid: true}
		}
		if parsed, err := time.Parse(time.RFC3339, value); err == nil {
			return dateOnly(parsed)
		}
	}
	return pgtype.Date{}
}

func dateOnly(t time.Time) pgtype.Date {
	year, month, day := t.UTC().Date()
	return pgtype.Date{Time: time.Date(year, month, day, 0, 0, 0, 0, time.UTC), Valid: true}
}

func allowedOr(value, fallback string, allowed map[string]bool) string {
	if allowed[value] {
		return value
	}
	return fallback
}

var validBusinessTypes = map[string]bool{
	"sole_proprietorship":     true,
	"partnership":             true,
	"private_limited_company": true,
	"cooperative":             true,
	"ngo":                     true,
	"government_entity":       true,
	"other":                   true,
}

var validOperationalStatuses = map[string]bool{
	"active":    true,
	"inactive":  true,
	"suspended": true,
	"closed":    true,
	"unknown":   true,
}

type phoneChoice struct {
	source string
	number string
}
