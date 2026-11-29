# Ethiopian Reporter Jobs (`reporterjobs`) Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Add a third page-crawler source that ingests all 4,832 published company profiles from ethiopianreporterjobs.com into the Hubel business registry, capturing complete contact data, the full description, industry, logo, and attributes.

**Architecture:** A new `reporterjobs` `PageSource` seeds the site's sitemap index, walks the 25 employer sitemaps, and parses company detail pages. The existing `pagecrawl` driver owns fetching, retries, resume, and publishing; a small optional `ContentTypeAcceptor` capability lets this source accept sitemap XML while every other source stays HTML-only. The shared publisher gains a `Directory` flag, canonical email support, and explicit authority entries for reporterjobs.

**Tech Stack:** Go 1.25.5, `pagecrawl`, `goquery`, `encoding/xml`, `net/mail`, pgx v5, goose migrations, sqlc, testify, testcontainers (integration tests only), Next.js admin (no changes).

**Spec:** `docs/superpowers/specs/2026-11-29-reporterjobs-employer-ingestion-design.md`

## Global Constraints

- Source registry name is exactly `reporterjobs`; display name `Ethiopian Reporter Jobs`; kind `page`; trust rank `35`.
- Daily request budget is `10000` (`REPORTERJOBS_DAILY_REQUEST_BUDGET`); shared pacing is 1 request/second.
- The complete published set is 4,832 company profiles across 25 employer sitemaps. Do not filter spam, foreign, or incomplete profiles.
- Never capture the portal's own global header/footer contacts: `support@ethiopianreporterjobs.com`, `+251116616179`, `+251116616185`.
- Do not capture `Posted Jobs` or `Viewed` counters; they would change the payload hash on every crawl.
- Store the whole description as plain text, cleaned HTML, and raw payload. Never truncate it.
- Capture every valid company email, every valid phone, the website, social links, the full address line, and the logo URL.
- No TIN, registration date, legal form, or operational-status inference from this source.
- Existing AddisBiz and eTrade crawl behavior must not change, except the explicit `trade_name` precedence reorder required to put reporterjobs above AddisBiz and below eTrade.
- Canonical quality flags are limited to `unverified_directory`, `missing_tin`, `missing_phone`, `missing_address`, `missing_website`, `missing_email`; source-specific gaps go in the `capture_flags` attribute.
- Run Go commands from `server/`. Integration tests require Docker; `-short` skips them.
- Commit after every task with the message shown in that task.

## Review Focus

1. A company record must never contain the portal's global support email or phone; tests pin extraction to the profile header and description.
2. A changed `Viewed` or `Posted Jobs` counter must not change the hashed record or trigger a republish; tests pin the stable payload and omitted counters.
3. Sitemap XML must be accepted only for the `sitemap` work kind, and only same-host `/company/{slug}/` URLs may become detail work.
4. Adding `Emails` must not change existing sources' JSON payload hashes, and the authority reorder must not silently change unrelated AddisBiz/eTrade fields.
5. Migration Down must refuse rather than delete provenance when reporterjobs data exists, and the `data_source` check must accept the new source.

---

### Task 1: Migration, registry, control row, and sector aliases

**Files:**
- Create: `server/internal/database/migrations/012_reporterjobs_source.sql`
- Modify: `server/internal/database/migrations_shared_test.go`
- Test: `server/internal/database/migrations_shared_test.go`

**Interfaces:**
- Produces: `source_registry` row `('reporterjobs', 'Ethiopian Reporter Jobs', 'page', 35, true, ...)`.
- Produces: `crawl_control` row `reporterjobs` with `desired_state='stopped'`.
- Produces: 29 `sector_aliases` rows for `reporterjobs`.
- Produces: `businesses.chk_data_source` accepts `reporterjobs`.

- [ ] **Step 1: Write the failing migration assertions**

In `TestSharedIngestionSchema`, extend the exact registry list to:

```go
assert.Equal(t, []registrySeed{
    {"owner", 10},
    {"etrade", 20},
    {"manual", 30},
    {"reporterjobs", 35},
    {"addisbiz", 40},
    {"unknown", 50},
}, got)
```

In `TestSharedIngestionBusinessRelaxations`, change the accepted source loop to:

```go
for _, source := range []string{"manual", "addisbiz", "etrade", "reporterjobs"} {
```

Add a new test `TestReporterjobsSourceSeed` that asserts:

```go
var desired string
require.NoError(t, pool.QueryRow(ctx,
    `SELECT desired_state FROM crawl_control WHERE source='reporterjobs'`).Scan(&desired))
assert.Equal(t, "stopped", desired)

var aliases int
require.NoError(t, pool.QueryRow(ctx,
    `SELECT count(*) FROM sector_aliases WHERE source='reporterjobs'`).Scan(&aliases))
assert.Equal(t, 29, aliases)

_, err = pool.Exec(ctx, `INSERT INTO businesses
    (registered_name, business_type, operational_status, data_source)
    VALUES ('Reporter Test', 'other', 'unknown', 'reporterjobs')`)
require.NoError(t, err)
```

- [ ] **Step 2: Run the migration tests to verify they fail**

Run: `go test ./internal/database -run 'TestSharedIngestionSchema|TestSharedIngestionBusinessRelaxations|TestReporterjobsSourceSeed' -v`

Expected: FAIL because the source, control row, aliases, and constraint value do not exist.

- [ ] **Step 3: Create migration `012_reporterjobs_source.sql`**

Up section:

```sql
-- +goose Up
ALTER TABLE businesses DROP CONSTRAINT IF EXISTS chk_data_source;
ALTER TABLE businesses ADD CONSTRAINT chk_data_source CHECK (
    data_source IN ('manual', 'addisbiz', 'etrade', 'reporterjobs')
);

INSERT INTO source_registry (
    source, display_name, kind, trust_rank, enabled, notes,
    supports_retry, supports_reindex
) VALUES (
    'reporterjobs', 'Ethiopian Reporter Jobs', 'page', 35, true,
    'Public employer directory; employer-submitted profiles.',
    true, true
);

INSERT INTO crawl_control (source, desired_state, note, updated_by)
VALUES (
    'reporterjobs', 'stopped',
    'Seeded by migration; start the first run from the admin UI.',
    'system'
);

INSERT INTO sector_aliases (source, alias_slug, sector_id)
SELECT 'reporterjobs', mapping.alias_slug, s.id
FROM (VALUES
    ('advertising-and-marketing', 'advertising-promotion'),
    ('agriculture-fishing-forestry', 'agriculture'),
    ('automotive-and-aviation', 'automotive'),
    ('banking-microfinance-insurance', 'business-professional-services'),
    ('construction', 'construction'),
    ('creative-arts-design-and-entertainment', 'advertising-promotion'),
    ('education-academic', 'education-university-school-training'),
    ('energy-utilities-environment', 'manufacturing-industry'),
    ('engineering-architecture', 'construction'),
    ('finance-and-economic', 'business-professional-services'),
    ('food-and-beverage', 'food-beverages'),
    ('governmental', 'government-and-other-organizations'),
    ('health-care-medical', 'health'),
    ('human-resources-talent-development-recruiting', 'business-professional-services'),
    ('ict-and-telecommunication', 'information-technology'),
    ('legal-services', 'business-professional-services'),
    ('manufacturing', 'manufacturing-industry'),
    ('media-and-communications', 'advertising-promotion'),
    ('ngo-non-profit-associations-humanitarian', 'associations-ngos'),
    ('pharmaceuticals', 'health'),
    ('real-estate-and-rental-and-leasing', 'construction'),
    ('retail-wholesale-fmcg', 'shopping'),
    ('school-university', 'education-university-school-training'),
    ('security-and-law-enforcement', 'government-and-other-organizations'),
    ('shipping-and-logistics', 'transport'),
    ('textiles-clothing-leather-and-fashion', 'manufacturing-industry'),
    ('transportation-and-warehousing', 'transport'),
    ('hospitality-and-tourism', 'hospitality'),
    ('events-and-conferences', 'hospitality')
) AS mapping(alias_slug, sector_slug)
JOIN sectors s ON s.slug = mapping.sector_slug;
```

Down section must refuse when any reporterjobs data exists. Use a `DO` block that sums counts across:
`business_source_records`, `business_sources`, `business_attributes`, `business_categories`, `business_phones`, `business_field_provenance`, `business_conflicts` (`candidate_source` or `chosen_source`), `business_match_candidates` (`left_source` or `right_source`), `crawl_runs`, `crawl_work`, `crawl_usage`, `crawl_commands`, `crawl_worker_state`, and `businesses.data_source`.

```sql
-- +goose StatementBegin
DO $$
DECLARE
    n bigint := 0;
BEGIN
    SELECT count(*) INTO n FROM business_source_records WHERE source='reporterjobs';
    IF n = 0 THEN SELECT count(*) INTO n FROM business_sources WHERE source='reporterjobs'; END IF;
    IF n = 0 THEN SELECT count(*) INTO n FROM business_attributes WHERE source='reporterjobs'; END IF;
    IF n = 0 THEN SELECT count(*) INTO n FROM business_categories WHERE source='reporterjobs'; END IF;
    IF n = 0 THEN SELECT count(*) INTO n FROM business_phones WHERE source='reporterjobs'; END IF;
    IF n = 0 THEN SELECT count(*) INTO n FROM business_field_provenance WHERE source='reporterjobs'; END IF;
    IF n = 0 THEN SELECT count(*) INTO n FROM business_conflicts
        WHERE candidate_source='reporterjobs' OR chosen_source='reporterjobs'; END IF;
    IF n = 0 THEN SELECT count(*) INTO n FROM business_match_candidates
        WHERE left_source='reporterjobs' OR right_source='reporterjobs'; END IF;
    IF n = 0 THEN SELECT count(*) INTO n FROM crawl_runs WHERE source='reporterjobs'; END IF;
    IF n = 0 THEN SELECT count(*) INTO n FROM crawl_work WHERE source='reporterjobs'; END IF;
    IF n = 0 THEN SELECT count(*) INTO n FROM crawl_usage WHERE source='reporterjobs'; END IF;
    IF n = 0 THEN SELECT count(*) INTO n FROM crawl_commands WHERE source='reporterjobs'; END IF;
    IF n = 0 THEN SELECT count(*) INTO n FROM crawl_worker_state WHERE source='reporterjobs'; END IF;
    IF n = 0 THEN SELECT count(*) INTO n FROM businesses WHERE data_source='reporterjobs'; END IF;
    IF n > 0 THEN
        RAISE EXCEPTION 'cannot remove reporterjobs: % rows still reference it; use the source-removal runbook', n;
    END IF;
END $$;
-- +goose StatementEnd

DELETE FROM sector_aliases WHERE source='reporterjobs';
DELETE FROM crawl_control WHERE source='reporterjobs';
DELETE FROM source_registry WHERE source='reporterjobs';

ALTER TABLE businesses DROP CONSTRAINT IF EXISTS chk_data_source;
ALTER TABLE businesses ADD CONSTRAINT chk_data_source CHECK (
    data_source IN ('manual', 'addisbiz', 'etrade')
);
```

- [ ] **Step 4: Run the migration tests to verify they pass**

Run: `go test ./internal/database -run 'TestSharedIngestionSchema|TestSharedIngestionBusinessRelaxations|TestReporterjobsSourceSeed|TestSharedMigrationsUpDown' -v`

Expected: PASS. `TestSharedMigrationsUpDown` exercises the clean Down path.

- [ ] **Step 5: Commit**

```bash
git add server/internal/database/migrations/012_reporterjobs_source.sql server/internal/database/migrations_shared_test.go
git commit -m "feat: register reporterjobs source"
```

---

### Task 2: Optional non-HTML content type for page sources

**Files:**
- Modify: `server/internal/ingest/source.go`
- Modify: `server/internal/ingest/pagecrawl/driver.go`
- Test: `server/internal/ingest/pagecrawl/driver_test.go`

**Interfaces:**
- Produces: `ingest.ContentTypeAcceptor` with `Accepts(kind, contentType string) bool`.
- Produces: `pagecrawl.acceptsContent(ps ingest.PageSource, kind, contentType string) bool` (unexported).
- Consumes: reporterjobs implements `Accepts` in Task 7.

- [ ] **Step 1: Write the failing driver test**

Add to `driver_test.go`:

```go
type acceptingSource struct {
    fakeSource
    kinds map[string]bool
}

func (s *acceptingSource) Accepts(kind, contentType string) bool {
    return s.kinds[kind] && strings.Contains(strings.ToLower(contentType), "xml")
}

func TestAcceptsContentUsesSourceCapability(t *testing.T) {
    xmlSource := &acceptingSource{kinds: map[string]bool{"sitemap": true}}
    assert.True(t, acceptsContent(xmlSource, "sitemap", "text/xml; charset=UTF-8"))
    assert.False(t, acceptsContent(xmlSource, "detail", "text/xml"))

    htmlOnly := &fakeSource{}
    assert.True(t, acceptsContent(htmlOnly, "detail", "text/html; charset=UTF-8"))
    assert.False(t, acceptsContent(htmlOnly, "sitemap", "text/xml"))
}
```

- [ ] **Step 2: Run the test to verify it fails**

Run: `go test ./internal/ingest/pagecrawl -run TestAcceptsContentUsesSourceCapability -v`

Expected: FAIL with `undefined: acceptsContent` and `acceptingSource` not implementing an interface.

- [ ] **Step 3: Add the interface and helper**

In `source.go`, after `PageSource`:

```go
// ContentTypeAcceptor is an optional PageSource capability. A source that
// returns non-HTML work items declares which content types it accepts per work
// kind. Sources that do not implement it keep the HTML-only default.
type ContentTypeAcceptor interface {
    Accepts(kind, contentType string) bool
}
```

In `driver.go`, add:

```go
func acceptsContent(ps ingest.PageSource, kind, contentType string) bool {
    if acceptor, ok := ps.(ingest.ContentTypeAcceptor); ok {
        return acceptor.Accepts(kind, contentType)
    }
    return isHTML(contentType)
}
```

Replace `if !isHTML(response.ContentType)` in `process` with `if !acceptsContent(c.driver.ps, work.Kind, response.ContentType)`. Replace the same check in `runDry` with `if !acceptsContent(d.ps, item.Kind, response.ContentType)`.

- [ ] **Step 4: Run the pagecrawl tests**

Run: `go test ./internal/ingest/pagecrawl -run 'TestAcceptsContentUsesSourceCapability|TestDryRun' -v`

Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add server/internal/ingest/source.go server/internal/ingest/pagecrawl/driver.go server/internal/ingest/pagecrawl/driver_test.go
git commit -m "feat: allow page sources to accept non-html content"
```

---

### Task 3: Shared email normalization helper

**Files:**
- Create: `server/internal/ingest/email.go`
- Test: `server/internal/ingest/email_test.go`

**Interfaces:**
- Produces: `ingest.NormalizeEmail(raw string) (string, bool)`.
- Produces: `ingest.IsPlaceholderEmail(email string) bool`.
- Consumed by: the reporterjobs adapter (Task 8) and publisher email selection (Task 6).

- [ ] **Step 1: Write the failing tests**

```go
func TestNormalizeEmail(t *testing.T) {
    cases := []struct {
        raw, want string
        ok        bool
    }{
        {"info@example.com", "info@example.com", true},
        {"mailto:info@example.com", "info@example.com", true},
        {"mailto:info@example.com?subject=Hello", "info@example.com", true},
        {"  info@example.com  ", "info@example.com", true},
        {"Info: info@example.com", "", false},
        {"not-an-email", "", false},
        {"info@localhost", "", false},
    }
    for _, c := range cases {
        got, ok := NormalizeEmail(c.raw)
        assert.Equal(t, c.ok, ok, c.raw)
        assert.Equal(t, c.want, got, c.raw)
    }
}

func TestIsPlaceholderEmail(t *testing.T) {
    assert.True(t, IsPlaceholderEmail("no-reply@domain.com"))
    assert.True(t, IsPlaceholderEmail("email@example.com"))
    assert.False(t, IsPlaceholderEmail("info@bunnabanksc.com"))
}
```

- [ ] **Step 2: Run tests to verify they fail**

Run: `go test ./internal/ingest -run 'TestNormalizeEmail|TestIsPlaceholderEmail' -v`

Expected: FAIL with `undefined: NormalizeEmail`.

- [ ] **Step 3: Implement `email.go`**

`NormalizeEmail` rules:
1. Trim space; strip a case-insensitive `mailto:` prefix; drop `?` query.
2. `mail.ParseAddress`; accept only a bare address (no display name).
3. Require an `@` and a domain containing a dot with a non-empty final label.
4. Return the parsed address unchanged.

`IsPlaceholderEmail` returns true for:
- local parts `no-reply`, `noreply`, `donotreply`, `do-not-reply`
- domains `example.com`, `example.org`, `domain.com`
- the literal `email@example.com`

- [ ] **Step 4: Run tests to verify they pass**

Run: `go test ./internal/ingest -run 'TestNormalizeEmail|TestIsPlaceholderEmail' -v`

Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add server/internal/ingest/email.go server/internal/ingest/email_test.go
git commit -m "feat: add shared email normalization"
```

---

### Task 4: Publisher `Directory` flag and unverified-directory fix

**Files:**
- Modify: `server/internal/ingest/publish/publish.go` (`Config`, `qualityFlags`, `createBusiness`)
- Modify: `server/internal/ingest/publish/authority.go` (`fieldCandidates`, `refreshQualityFlags`)
- Modify: `server/cmd/crawler/main.go` (AddisBiz publisher `Directory: true`)
- Modify: `server/internal/ingest/publish/publish_test.go` and `authority_test.go` test helpers
- Test: `server/internal/ingest/publish/authority_test.go`

**Interfaces:**
- Produces: `publish.Config.Directory bool`.
- Produces: `publish.isDirectoryDataSource(source string) bool` (returns true for `addisbiz`, `reporterjobs`).
- Consumes: the migration's `reporterjobs` registry row from Task 1.

- [ ] **Step 1: Update test helpers and write failing behavior tests**

In `setupPublisher` and `newTestPublisher`, set:

```go
cfg.Directory = source == "addisbiz" || source == "reporterjobs"
```

Add tests:

```go
func TestReporterjobsIsDirectory(t *testing.T) {
    p := setupPublisher(t, "reporterjobs")
    rec := directoryRecord("rj-1", "REPORTER CO")
    rec.Address = ingest.Address{City: "Addis Ababa", Country: "Ethiopia"}

    res := publishRecord(t, p, rec)
    require.True(t, res.Created)

    b := mustBusiness(t, res.BusinessID)
    assert.Equal(t, "reporterjobs", b.DataSource)
    assert.Equal(t, "other", b.BusinessType)
    assert.Equal(t, "unknown", b.OperationalStatus)
    assert.Equal(t, "reporterjobs", scalarString(t, `
        SELECT source FROM business_field_provenance
        WHERE business_id = $1 AND field = 'data_source'`, res.BusinessID))
    assert.Equal(t, true, jsonFlag(t, `SELECT quality_flags FROM businesses WHERE id = $1`,
        res.BusinessID, "unverified_directory"))
}

func TestManualBusinessLinkedByReporterjobsStaysVerified(t *testing.T) {
    pManual := setupPublisher(t, "manual")
    manual := directoryRecord("manual-1", "MANUAL CO")
    manual.Phones = []ingest.Phone{{Kind: "mobile", Number: "+251911234567"}}
    manual.Website = "https://manual.example"
    first := publishRecord(t, pManual, manual)
    require.True(t, first.Created)

    pReporter := newTestPublisher(t, "reporterjobs", Config{})
    reporter := directoryRecord("rj-1", "MANUAL CO")
    reporter.Phones = manual.Phones
    reporter.Website = manual.Website
    res := publishRecord(t, pReporter, reporter)
    require.True(t, res.Linked)

    assert.Equal(t, false, jsonFlag(t, `SELECT quality_flags FROM businesses WHERE id = $1`,
        first.BusinessID, "unverified_directory"),
        "a manual-origin business linked by reporterjobs is not a directory-origin business")
}
```

Add a `jsonFlag(t, sql, id, name)` helper near `scalarString` if one does not already exist.

- [ ] **Step 2: Run tests to verify they fail**

Run: `go test ./internal/ingest/publish -run 'TestReporterjobsIsDirectory|TestManualBusinessLinkedByReporterjobsStaysVerified' -v`

Expected: FAIL because `Config.Directory` does not exist and reporterjobs behavior is not wired.

- [ ] **Step 3: Implement the `Directory` flag**

In `publish.Config`, add:

```go
// Directory marks a source whose published name is a display/trade name and
// whose skeleton row carries directory defaults. It is true for AddisBiz and
// reporterjobs, false for eTrade.
Directory bool
```

In `publish.go`:
- `qualityFlags`: replace `if p.cfg.Source == "addisbiz"` with `if p.cfg.Directory`.
- `createBusiness`: replace `p.cfg.Source == "addisbiz"` in the `writeSeedProvenance` call with `p.cfg.Directory`.

In `authority.go`:
- `fieldCandidates`: replace `if p.cfg.Source == "addisbiz"` with `if p.cfg.Directory`.
- Add:

```go
func isDirectoryDataSource(source string) bool {
    return source == "addisbiz" || source == "reporterjobs"
}
```

- In `refreshQualityFlags`, replace:

```go
setQualityFlag(flags, "unverified_directory", state.DataSource == "addisbiz" && !hasEtrade)
```

with:

```go
setQualityFlag(flags, "unverified_directory", isDirectoryDataSource(state.DataSource) && !hasEtrade)
```

- Update `server/cmd/crawler/main.go` AddisBiz publisher to `Directory: true` now, so production behavior stays identical. (The reporterjobs publisher is added in Task 11.)

- [ ] **Step 4: Run the publisher tests**

Run: `go test ./internal/ingest/publish -run 'TestReporterjobsIsDirectory|TestManualBusinessLinkedByReporterjobsStaysVerified|TestEtradeRecordUpgradesDirectoryRow|TestDirectoryNeverSetsTIN' -v`

Expected: PASS. AddisBiz tests must still pass unchanged.

- [ ] **Step 5: Commit**

```bash
git add server/internal/ingest/publish server/cmd/crawler/main.go
git commit -m "refactor: mark directory publishers explicitly"
```

---

### Task 5: Name, address, and website authority for reporterjobs

**Files:**
- Modify: `server/internal/ingest/publish/authority.go`
- Test: `server/internal/ingest/publish/authority_test.go`

**Interfaces:**
- Consumes: `Directory` flag from Task 4.
- Produces: reporterjobs entries in `fieldAuthority` for `registered_name`, `trade_name`, `address`, `website`.

- [ ] **Step 1: Write failing authority tests**

```go
func TestReporterjobsNameRanksAboveAddisbizBelowEtrade(t *testing.T) {
    pAddis := setupPublisher(t, "addisbiz")
    addis := directoryRecord("ab-1", "OLD DIRECTORY NAME")
    addis.Phones = []ingest.Phone{{Kind: "mobile", Number: "+251911234567"}}
    addis.Website = "https://same.example"
    first := publishRecord(t, pAddis, addis)

    pReporter := newTestPublisher(t, "reporterjobs", Config{})
    reporter := directoryRecord("rj-1", "NEW REPORTER NAME")
    reporter.Phones = addis.Phones
    reporter.Website = addis.Website
    res := publishRecord(t, pReporter, reporter)
    require.True(t, res.Linked)

    b := mustBusiness(t, first.BusinessID)
    assert.Equal(t, "NEW REPORTER NAME", b.RegisteredName)
    require.True(t, b.TradeName.Valid)
    assert.Equal(t, "NEW REPORTER NAME", b.TradeName.String)
}

func TestEtradeNameStaysAboveReporterjobs(t *testing.T) {
    pEtrade := setupPublisher(t, "etrade")
    etrade := etradeRecord("et-1", "LEGAL NAME PLC")
    etrade.TIN = "0012345678"
    etrade.Phones = []ingest.Phone{{Kind: "mobile", Number: "+251911234567"}}
    etrade.Website = "https://same.example"
    first := publishRecord(t, pEtrade, etrade)

    pReporter := newTestPublisher(t, "reporterjobs", Config{})
    reporter := directoryRecord("rj-1", "DISPLAY NAME")
    reporter.Phones = etrade.Phones
    reporter.Website = etrade.Website
    res := publishRecord(t, pReporter, reporter)
    require.True(t, res.Linked)

    b := mustBusiness(t, first.BusinessID)
    assert.Equal(t, "LEGAL NAME PLC", b.RegisteredName)
    require.True(t, b.TradeName.Valid)
    assert.Equal(t, "DISPLAY NAME", b.TradeName.String)
}

func TestReporterjobsAddressBeatsAddisbiz(t *testing.T) {
    pAddis := setupPublisher(t, "addisbiz")
    addis := directoryRecord("ab-1", "SAME CO")
    addis.Phones = []ingest.Phone{{Kind: "mobile", Number: "+251911234567"}}
    addis.Website = "https://same.example"
    addis.Address = ingest.Address{Street: "OLD STREET", City: "Addis Ababa", Country: "Ethiopia"}
    first := publishRecord(t, pAddis, addis)

    pReporter := newTestPublisher(t, "reporterjobs", Config{})
    reporter := directoryRecord("rj-1", "SAME CO")
    reporter.Phones = addis.Phones
    reporter.Website = addis.Website
    reporter.Address = ingest.Address{Street: "NEW STREET", City: "Addis Ababa", Country: "Ethiopia"}
    res := publishRecord(t, pReporter, reporter)
    require.True(t, res.Linked)

    b := mustBusiness(t, first.BusinessID)
    assert.Contains(t, b.Address, "NEW STREET")
    assert.NotContains(t, b.Address, "OLD STREET")
}

func TestReporterjobsWebsiteOnlyFillsGaps(t *testing.T) {
    pAddis := setupPublisher(t, "addisbiz")
    addis := directoryRecord("ab-web-1", "WEB CO")
    addis.Phones = []ingest.Phone{{Kind: "mobile", Number: "+251911234567"}}
    addis.Website = "https://old.example"
    first := publishRecord(t, pAddis, addis)

    pReporter := newTestPublisher(t, "reporterjobs", Config{})
    reporter := directoryRecord("rj-web-1", "WEB CO")
    reporter.Phones = addis.Phones
    reporter.Website = "https://new.example"
    res := publishRecord(t, pReporter, reporter)
    require.True(t, res.Linked)

    b := mustBusiness(t, first.BusinessID)
    require.True(t, b.Website.Valid)
    assert.Equal(t, "https://old.example", b.Website.String,
        "reporterjobs is appended last for website and only fills an empty field")
}
```

- [ ] **Step 2: Run tests to verify they fail**

Run: `go test ./internal/ingest/publish -run 'TestReporterjobsName|TestEtradeNameStaysAboveReporterjobs|TestReporterjobsAddressBeatsAddisbiz' -v`

Expected: FAIL because reporterjobs is absent from the authority lists.

- [ ] **Step 3: Update `fieldAuthority` exactly**

```go
var fieldAuthority = map[string][]string{
    "tin":                {"owner", "etrade"},
    "registered_name":    {"etrade", "owner", "manual", "reporterjobs", "addisbiz"},
    "trade_name":         {"owner", "etrade", "manual", "reporterjobs", "addisbiz"},
    "registration_date":  {"etrade", "owner", "manual"},
    "operational_status": {"etrade", "owner", "manual"},
    "address":            {"owner", "etrade", "manual", "reporterjobs", "addisbiz"},
    "website":            {"owner", "addisbiz", "etrade", "manual", "reporterjobs"},
    "business_type":      {"etrade", "owner", "manual", "addisbiz"},
    "registered_name_am": {"etrade", "owner", "manual"},
    "source_reg_no":      {"etrade", "owner", "manual"},
    "paid_up_capital":    {"etrade", "owner", "manual"},
}
```

The only existing-precedence change is `trade_name`; note it in the commit body. `website` appends reporterjobs last so it only fills gaps.

- [ ] **Step 4: Run the authority tests**

Run: `go test ./internal/ingest/publish -run 'TestReporterjobs|TestEtrade|TestWeakerSource|TestEqualRank|TestOwnerVerified' -v`

Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add server/internal/ingest/publish/authority.go server/internal/ingest/publish/authority_test.go
git commit -m "feat: rank reporterjobs above addisbiz below etrade"
```

---

### Task 6: Canonical email and payload-hash stability

**Files:**
- Modify: `server/internal/ingest/source.go` (`Record.Emails`)
- Modify: `server/internal/ingest/publish/authority.go`
- Modify: `server/internal/database/queries/ingestion.sql` (`GetBusinessQualityState`)
- Regenerate: `server/internal/database/ingestion.sql.go` via `make sqlc`
- Test: `server/internal/ingest/publish/authority_test.go`, `server/internal/ingest/email_test.go`

**Interfaces:**
- Produces: `ingest.Record.Emails []string` as the last field, `json:"Emails,omitempty"`.
- Produces: `fieldAuthority["contact_email"] = {"owner", "manual", "reporterjobs"}`.
- Produces: `GetBusinessQualityState` row field `ContactEmail string`.
- Produces: canonical `missing_email` quality flag.

- [ ] **Step 1: Write failing tests**

```go
func TestRecordJSONOmitsNilEmails(t *testing.T) {
    payload, err := json.Marshal(&Record{SourceKey: "k", Kind: "company", Name: "N"})
    require.NoError(t, err)
    assert.NotContains(t, string(payload), "Emails")
}

func TestReporterjobsEmailFillsContactEmail(t *testing.T) {
    p := setupPublisher(t, "reporterjobs")
    rec := directoryRecord("rj-mail-1", "MAIL CO")
    rec.Emails = []string{"info@mailco.example"}
    res := publishRecord(t, p, rec)
    require.True(t, res.Created)

    b := mustBusiness(t, res.BusinessID)
    require.True(t, b.ContactEmail.Valid)
    assert.Equal(t, "info@mailco.example", b.ContactEmail.String)
    assert.Equal(t, false, jsonFlag(t, `SELECT quality_flags FROM businesses WHERE id = $1`,
        res.BusinessID, "missing_email"))
}

func TestManualEmailBeatsReporterjobs(t *testing.T) {
    pManual := setupPublisher(t, "manual")
    manual := directoryRecord("manual-mail-1", "MAIL CO")
    manual.Phones = []ingest.Phone{{Kind: "mobile", Number: "+251911234567"}}
    manual.Website = "https://mailco.example"
    manual.Emails = []string{"owner@mailco.example"}
    first := publishRecord(t, pManual, manual)

    pReporter := newTestPublisher(t, "reporterjobs", Config{})
    reporter := directoryRecord("rj-mail-1", "MAIL CO")
    reporter.Phones = manual.Phones
    reporter.Website = manual.Website
    reporter.Emails = []string{"info@mailco.example"}
    res := publishRecord(t, pReporter, reporter)
    require.True(t, res.Linked)

    b := mustBusiness(t, first.BusinessID)
    require.True(t, b.ContactEmail.Valid)
    assert.Equal(t, "owner@mailco.example", b.ContactEmail.String)
}

func TestPlaceholderEmailIsNotCanonical(t *testing.T) {
    p := setupPublisher(t, "reporterjobs")
    rec := directoryRecord("rj-placeholder-1", "PLACEHOLDER CO")
    rec.Emails = []string{"no-reply@domain.com", "info@real.example"}
    res := publishRecord(t, p, rec)

    b := mustBusiness(t, res.BusinessID)
    require.True(t, b.ContactEmail.Valid)
    assert.Equal(t, "info@real.example", b.ContactEmail.String)
}
```

- [ ] **Step 2: Run tests to verify they fail**

Run: `go test ./internal/ingest -run TestRecordJSONOmitsNilEmails -v`
Run: `go test ./internal/ingest/publish -run 'TestReporterjobsEmail|TestManualEmail|TestPlaceholderEmail' -v`

Expected: FAIL with `Record.Emails` undefined and no `contact_email` authority.

- [ ] **Step 3: Add the field and publisher support**

In `ingest.Record`, append after `Raw`:

```go
// Emails is every published company email, in source order. The first valid,
// non-placeholder address is the canonical contact email. Appended last and
// omitted when empty so existing sources' payload hashes stay byte-identical.
Emails []string `json:"Emails,omitempty"`
```

In `authority.go`:
- Add `"contact_email": {"owner", "manual", "reporterjobs"}` to `fieldAuthority`.
- In `fieldCandidates`, after the website candidate:

```go
if email := firstCanonicalEmail(rec.Emails); email != "" {
    out = append(out, fieldCandidate{
        field:  "contact_email",
        value:  email,
        assign: "contact_email = NULLIF($2, '')",
    })
}
```

- Add:

```go
func firstCanonicalEmail(emails []string) string {
    for _, raw := range emails {
        email, ok := ingest.NormalizeEmail(raw)
        if !ok || ingest.IsPlaceholderEmail(email) {
            continue
        }
        return email
    }
    return ""
}
```

In `queries/ingestion.sql`, change `GetBusinessQualityState` to:

```sql
SELECT tin,
       address,
       COALESCE(website, '')::text AS website,
       COALESCE(contact_email, '')::text AS contact_email,
       data_source,
       quality_flags
FROM businesses
WHERE id = @id;
```

Run `make sqlc` from `server/` and update the generated row struct to include `ContactEmail string`.

In `refreshQualityFlags`, add:

```go
setQualityFlag(flags, "missing_email", strings.TrimSpace(state.ContactEmail) == "")
```

- [ ] **Step 4: Run the tests**

Run: `go test ./internal/ingest -run TestRecordJSONOmitsNilEmails -v`
Run: `go test ./internal/ingest/publish -run 'TestReporterjobsEmail|TestManualEmail|TestPlaceholderEmail|TestUnchanged|TestReporterjobsIsDirectory' -v`

Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add server/internal/ingest/source.go server/internal/ingest/publish/authority.go \
  server/internal/database/queries/ingestion.sql server/internal/database/ingestion.sql.go
git commit -m "feat: store canonical company email from reporterjobs"
```

---

### Task 7: Reporterjobs adapter, seeds, sitemap discovery

**Files:**
- Create: `server/internal/ingest/sources/reporterjobs/adapter.go`
- Create: `server/internal/ingest/sources/reporterjobs/sitemap.go`
- Test: `server/internal/ingest/sources/reporterjobs/adapter_test.go`
- Test: `server/internal/ingest/sources/reporterjobs/sitemap_test.go`

**Interfaces:**
- Produces: `reporterjobs.New() *Adapter`, `reporterjobs.NewWithBase(baseURL string) *Adapter`, `(*Adapter).Name() string`, `Seeds() []ingest.WorkItem`, `Accepts(kind, contentType string) bool`, `Parse(item, body) (ingest.Result, error)`.
- Produces constants `BaseURL`, `SitemapIndexURL`, `KindSitemap = "sitemap"`, `KindDetail = "detail"`.
- Produces: sitemap work items with depth 0 and 1, detail work at depth 2, keyed by company slug.
- Consumes: `ingest.ContentTypeAcceptor` from Task 2.

- [ ] **Step 1: Write failing adapter and sitemap tests**

```go
func TestSeedsSitemapIndex(t *testing.T) {
    seeds := New().Seeds()
    require.Len(t, seeds, 1)
    assert.Equal(t, KindSitemap, seeds[0].Kind)
    assert.Equal(t, SitemapIndexURL, seeds[0].URL)
    assert.Equal(t, "index", seeds[0].Key)
    assert.Equal(t, 0, seeds[0].Depth)
}

func TestAcceptsSitemapXMLAndDetailHTML(t *testing.T) {
    a := New()
    assert.True(t, a.Accepts(KindSitemap, "text/xml; charset=UTF-8"))
    assert.True(t, a.Accepts(KindSitemap, "application/xml"))
    assert.True(t, a.Accepts(KindDetail, "text/html; charset=UTF-8"))
    assert.False(t, a.Accepts(KindDetail, "text/xml"))
    assert.False(t, a.Accepts(KindSitemap, "text/html"))
}

func TestSitemapIndexKeepsEmployerSitemaps(t *testing.T) {
    body := []byte(`<sitemapindex xmlns="http://www.sitemaps.org/schemas/sitemap/0.9">
      <sitemap><loc>https://www.ethiopianreporterjobs.com/employer-sitemap1.xml</loc></sitemap>
      <sitemap><loc>https://www.ethiopianreporterjobs.com/job-sitemap1.xml</loc></sitemap>
      <sitemap><loc>https://www.ethiopianreporterjobs.com/page-sitemap.xml</loc></sitemap>
    </sitemapindex>`)
    res, err := New().Parse(ingest.WorkItem{
        Kind: KindSitemap, URL: SitemapIndexURL, Key: "index", Depth: 0,
    }, body)
    require.NoError(t, err)
    require.Len(t, res.Next, 1)
    assert.Equal(t, "employer-sitemap1.xml", res.Next[0].Key)
    assert.Equal(t, KindSitemap, res.Next[0].Kind)
    assert.Equal(t, 1, res.Next[0].Depth)
}

func TestEmployerSitemapKeepsCompanyURLs(t *testing.T) {
    body := []byte(`<urlset xmlns="http://www.sitemaps.org/schemas/sitemap/0.9">
      <url><loc>https://www.ethiopianreporterjobs.com/company/130270-2000-habesha-cultural-restaurant/</loc></url>
      <url><loc>https://www.ethiopianreporterjobs.com/company/3my-dg-the-stardust-buzz/</loc></url>
      <url><loc>https://www.ethiopianreporterjobs.com/job/123/</loc></url>
      <url><loc>https://elsewhere.example/company/nope/</loc></url>
    </urlset>`)
    res, err := New().Parse(ingest.WorkItem{
        Kind: KindSitemap,
        URL:  BaseURL + "/employer-sitemap1.xml",
        Key:  "employer-sitemap1.xml",
        Depth: 1,
    }, body)
    require.NoError(t, err)
    require.Len(t, res.Next, 2)
    assert.Equal(t, []string{
        "130270-2000-habesha-cultural-restaurant",
        "3my-dg-the-stardust-buzz",
    }, workKeys(res.Next))
    assert.Equal(t, KindDetail, res.Next[0].Kind)
    assert.Equal(t, 2, res.Next[0].Depth)
}
```

- [ ] **Step 2: Run tests to verify they fail**

Run: `go test ./internal/ingest/sources/reporterjobs -v`

Expected: FAIL because the package does not exist.

- [ ] **Step 3: Implement `adapter.go` and `sitemap.go`**

`adapter.go`:

```go
package reporterjobs

const (
    BaseURL         = "https://www.ethiopianreporterjobs.com"
    SitemapIndexURL = BaseURL + "/sitemap_index.xml"
    KindSitemap     = "sitemap"
    KindDetail      = "detail"
    recordKind      = "company"
)

type Adapter struct {
    baseURL string
}

func New() *Adapter { return &Adapter{baseURL: BaseURL} }

// NewWithBase lets tests point the adapter at an httptest server. Production
// always uses New.
func NewWithBase(baseURL string) *Adapter {
    return &Adapter{baseURL: strings.TrimRight(baseURL, "/")}
}

func (a *Adapter) Name() string { return "reporterjobs" }
func (a *Adapter) Seeds() []ingest.WorkItem {
    return []ingest.WorkItem{{
        Kind: KindSitemap, URL: a.baseURL + "/sitemap_index.xml", Key: "index", Depth: 0,
    }}
}
func (a *Adapter) Accepts(kind, contentType string) bool {
    switch kind {
    case KindSitemap:
        return containsMediaType(contentType, "text/xml") ||
            containsMediaType(contentType, "application/xml") ||
            containsMediaType(contentType, "application/xhtml+xml")
    case KindDetail:
        return containsMediaType(contentType, "text/html")
    default:
        return false
    }
}
func (a *Adapter) Parse(item ingest.WorkItem, body []byte) (ingest.Result, error) {
    switch item.Kind {
    case KindSitemap:
        return a.parseSitemap(item, body)
    case KindDetail:
        return a.parseDetail(item, body)
    default:
        return ingest.Result{}, fmt.Errorf("reporterjobs: unknown work kind %q: %w",
            item.Kind, ingest.ErrPermanent)
    }
}
```

`containsMediaType` should use `mime.ParseMediaType` and compare the lowercased media type; tolerate a bare type. `sitemap.go` uses `encoding/xml` with a struct that accepts both `url` and `sitemap` elements. `(*Adapter).companySlug` must:
- parse the URL, require `http`/`https`
- compare the host to the adapter's `baseURL` host (`ethiopianreporterjobs.com` or `www.ethiopianreporterjobs.com` in production)
- require path prefix `/company/`
- require exactly one non-empty segment after `/company/`
- reject query/fragment
- return the segment as the key

Deduplicate next items with a builder keyed by `kind + "\x00" + key`, matching the AddisBiz pattern.

- [ ] **Step 4: Run the sitemap tests**

Run: `go test ./internal/ingest/sources/reporterjobs -v`

Expected: PASS for the tests added so far. Detail parsing tests come in Task 8; keep `parseDetail` as a stub returning a permanent error until then.

- [ ] **Step 5: Commit**

```bash
git add server/internal/ingest/sources/reporterjobs
git commit -m "feat: add reporterjobs sitemap discovery"
```

---

### Task 8: Company detail extraction

**Files:**
- Create: `server/internal/ingest/sources/reporterjobs/detail.go`
- Create: `server/internal/ingest/sources/reporterjobs/normalize.go`
- Test: `server/internal/ingest/sources/reporterjobs/detail_test.go`
- Test: `server/internal/ingest/sources/reporterjobs/normalize_test.go`

**Interfaces:**
- Produces: `(*Adapter).parseDetail(item ingest.WorkItem, body []byte) (ingest.Result, error)`.
- Produces: `normalizeAddress(raw string) ingest.Address`.
- Produces: `industrySlug(label string) string`.
- Produces: `Record` fields and attributes listed in spec §8.2.
- Consumes: `ingest.NormalizeEmail` from Task 3 and `ingest.NormalizePhone` from the identity package.

- [ ] **Step 1: Write failing detail tests**

Build an inline HTML fixture with a realistic profile and a global header that must be ignored:

```html
<header>
  <a href="mailto:support@ethiopianreporterjobs.com">support@ethiopianreporterjobs.com</a>
  <a href="tel:+251116616179">+251116616179</a>
</header>
<figure class="jobsearch-jobdetail-list">
  <img src="https://www.ethiopianreporterjobs.com/wp-content/uploads/bunna.png">
  <figcaption>
    <h1>Bunna Bank</h1>
    <ul class="jobsearch-jobdetail-options">
      <li><i class="jobsearch-icon jobsearch-maps-and-flags"></i>
        Addis Ababa, Ethiopia, Wello-Sefer Garad Building 3rd and 9th floor, ET</li>
      <li><i class="jobsearch-icon jobsearch-internet"></i>
        <a href="http://www.bunnabanksc.com">http://www.bunnabanksc.com</a></li>
      <li><i class="jobsearch-icon jobsearch-mail"></i>
        <a href="mailto:besufekadsharew97@gmail.com">Email: besufekadsharew97@gmail.com</a></li>
      <li><i class="jobsearch-icon jobsearch-technology"></i>
        Telephone: +251-116-147199</li>
    </ul>
    <ul class="jobsearch-jobdetail-media">
      <li><a href="https://facebook.com/BunnaBank">Facebook</a></li>
      <li><a href="https://linkedin.com/company/bunna-bank">LinkedIn</a></li>
    </ul>
  </figcaption>
</figure>
<div class="jobsearch-services-text"><span>Posted Jobs</span><small>0</small></div>
<div class="jobsearch-services-text"><span>Viewed</span><small>2585</small></div>
<div class="jobsearch-services-text"><span>Industry</span>
  <small>Education, Academic</small><small>School / University</small></div>
<div class="jobsearch-services-text"><span>Number of Employees</span><small>101-200</small></div>
<div class="jobsearch-services-text"><span>Type of Employer</span><small>Direct Employer</small></div>
<div class="jobsearch-description">
  <p>Bunna Bank is an Ethiopian bank.</p>
  <p>Contact Information: <a href="mailto:info@bunnabanksc.com">info@bunnabanksc.com</a></p>
</div>
```

Assertions:

```go
item := ingest.WorkItem{
    Kind:  KindDetail,
    URL:   BaseURL + "/company/68218-bunna-bank/",
    Key:   "68218-bunna-bank",
    Depth: 2,
}
res, err := New().Parse(item, []byte(fixture))
require.NoError(t, err)
require.NotNil(t, res.Record)
rec := res.Record

assert.Equal(t, "Bunna Bank", rec.Name)
assert.Equal(t, "68218-bunna-bank", rec.SourceKey)
assert.Equal(t, "company", rec.Kind)
assert.Equal(t, ingest.Address{
    Street: "Wello-Sefer Garad Building 3rd and 9th floor",
    City: "Addis Ababa",
    Country: "Ethiopia",
}, rec.Address)
assert.Equal(t, "http://www.bunnabanksc.com", rec.Website)
assert.Equal(t, []ingest.Phone{{Kind: "office", Number: "+251-116-147199"}}, rec.Phones)
assert.Equal(t, []string{"besufekadsharew97@gmail.com", "info@bunnabanksc.com"}, rec.Emails)
assert.Equal(t, "Education, Academic", rec.Sector)
assert.Equal(t, "Education, Academic", rec.Category)
assert.Equal(t, "education-academic", rec.SectorSlug)
assert.Equal(t, "education-academic", rec.CategorySlug)
require.Len(t, rec.Categories, 2)
assert.Equal(t, "School / University", rec.Categories[1].SectorLabel)
assert.Equal(t, "school-university", rec.Categories[1].CategorySlug)
assert.Contains(t, rec.Descriptions.Long, "Ethiopian bank")
assert.Contains(t, rec.Descriptions.LongHTML, "<p>")
assert.Empty(t, rec.Flags, "publisher owns canonical flags")
assert.NotContains(t, rec.Descriptions.Long, "support@ethiopianreporterjobs.com")
assert.NotContains(t, fmt.Sprint(rec.Phones), "251116616179")
assert.NotContains(t, fmt.Sprint(rec.Raw), "Viewed")
```

Add attribute assertions for `business_name`, `website`, `telephone`, `logo_url`, `employee_range`, `employer_type`, `description_long`, `email`, `email_2`, `links`, `capture_flags`, `address_raw`, and `source_profile_id`.

Add table tests for `normalizeAddress`:

```go
{"Addis Ababa, Ethiopia, Namibia Street Bole Atlas ET", "Namibia Street Bole Atlas", "Addis Ababa", "Ethiopia"},
{"Ethiopia", "", "", "Ethiopia"},
{"Dubai, United Arab Emirates, ET", "Dubai, United Arab Emirates", "", ""},
{"", "", "", ""},
```

Add table tests for `industrySlug` covering all 29 mappings in spec §8.5, including `ICT AND Telecommunication` → `ict-and-telecommunication` and `NGO / Non-Profit Associations / Humanitarian` → `ngo-non-profit-associations-humanitarian`.

Add a placeholder-logo test asserting `capture_flags` contains `placeholder_logo` for a `bb-1.png` logo.

- [ ] **Step 2: Run tests to verify they fail**

Run: `go test ./internal/ingest/sources/reporterjobs -run 'TestParseDetail|TestNormalizeAddress|TestIndustrySlug' -v`

Expected: FAIL because `parseDetail` is a stub and helpers do not exist.

- [ ] **Step 3: Implement detail extraction**

Parsing rules:
- Parse with `goquery.NewDocumentFromReader`; remove `script, style, noscript` before text extraction.
- Scope contact extraction to `figure.jobsearch-jobdetail-list` and `.jobsearch-description`; never `body`.
- Name: `figure.jobsearch-jobdetail-list h1`, collapsed whitespace.
- Header option rows: iterate `ul.jobsearch-jobdetail-options li`; classify by the `i` icon class:
  - `jobsearch-maps-and-flags` → address text
  - `jobsearch-internet` → website anchor
  - `jobsearch-mail` → email anchor
  - `jobsearch-technology` → telephone text
- Logo: header `img[src]`, resolved absolute; skip empty/data URLs.
- Social links: `ul.jobsearch-jobdetail-media a[href]`.
- Services: each `.jobsearch-services-text`; label is the first `span` text or leading text; values are every `small` text. Match labels case-insensitively:
  - `Industry` → categories and `industry` attributes
  - `Number of Employees` → `employee_range`
  - `Type of Employer` → `employer_type`
  - ignore `Posted Jobs` and `Viewed`
- Description: `.jobsearch-description` first; set `LongHTML` to inner HTML with scripts/styles removed and `Long` to collapsed text.
- Emails: valid `mailto:` links and visible labeled addresses inside the scoped header + description; use `ingest.NormalizeEmail`; dedupe preserving order; header first.
- Phones: header telephone text, `tel:` links and labeled `Telephone|Phone|Mobile|Fax` text inside the scoped header + description; validate with `identity.NormalizePhone`; dedupe by normalized number; kind from label (`mobile`, `fax`, `office`, `other`).
- Links: anchors inside the scoped header + description; classify `tel`, `mailto`, `social`, `website`, `internal`; skip same-host portal links. Store `[]map[string]string` with `kind`, `href`, `text`.
- Address: `normalizeAddress` as specified.
- Categories: one `ingest.Category` per industry value, with one-link `Path`; first fills legacy fields.
- Attributes: `business_name`, `website`, `telephone`, `logo_url`, `address_raw`, `email`/`email_2`, `industry`/`industry_2`, `employee_range`, `employer_type`, `description_long` (`Value` text, `Raw["html"]`), `links`, `capture_flags`, `source_profile_id`.
- `capture_flags`: JSON array string in `Value` and `[]string` in `Raw["flags"]`; include `missing_description`, `outside_ethiopia`, `placeholder_logo`, `industry_missing` when applicable.
- `Raw`: stable header/services/links/address values only. Never include page counters or timestamps.
- `SourceKey`: `item.Key`; `Kind`: `recordKind`; `SourceURL`: `item.URL`.
- `Flags`: leave empty.

`normalizeAddress` rules from spec §8.4, with a `knownCities` set including at least: Addis Ababa, Adama, Hawassa, Bahir Dar, Mekelle, Dire Dawa, Gondar, Jimma, Jigjiga, Dessie, Bishoftu, Shashemene, Arba Minch, Harar, Aksum, Sodo, Debre Birhan, Nekemte, Assosa, Gambella, Semera, Adigrat, Ambo, Wolkite, Hosaena, Dilla, Asella, Debre Markos.

- [ ] **Step 4: Run the detail tests**

Run: `go test ./internal/ingest/sources/reporterjobs -v`

Expected: PASS, including the portal-contact exclusion and counter-absence assertions.

- [ ] **Step 5: Commit**

```bash
git add server/internal/ingest/sources/reporterjobs
git commit -m "feat: capture reporterjobs company profiles"
```

---

### Task 9: Dry-run crawl integration

**Files:**
- Create: `server/internal/ingest/sources/reporterjobs/crawl_test.go`

**Interfaces:**
- Consumes: `NewWithBase`, `pagecrawl.New`, `fetch.New`, `ingest.Deps`.
- Produces: proof that sitemap XML is accepted and detail records are emitted in a real driver loop without a database.

- [ ] **Step 1: Write the failing integration test**

Use `httptest.NewServer` with:
- `/robots.txt` returning `User-agent: *\nAllow: /`.
- `/sitemap_index.xml` returning a sitemap index whose `<loc>` uses `server.URL` and names one `employer-sitemap1.xml`.
- `/employer-sitemap1.xml` returning two company URLs built from `server.URL`: `/company/a/` and `/company/b/`.
- `/company/a/` and `/company/b/` returning minimal valid profile HTML with distinct names.

Run:

```go
base := server.URL
fetcher := fetch.New(fetch.Config{
    UserAgent:   "HubelBot/test",
    MinInterval: time.Millisecond,
    MaxAttempts: 1,
})
var out bytes.Buffer
src := pagecrawl.New(NewWithBase(base), nil, pagecrawl.Options{
    DryRun:      true,
    MaxDetails:  10,
    MaxRequests: 10,
    Out:         &out,
})
deps := ingest.Deps{
    Fetch:  fetcher,
    Log:    zerolog.Nop(),
    Config: ingest.Config{MaxDepth: 5},
}
require.NoError(t, src.Run(context.Background(), deps))
```

`pagecrawl.New` currently writes dry-run records to `os.Stdout`. Add `Out io.Writer` to `pagecrawl.Options` and use it in `newDriver`:

```go
out := opts.Out
if out == nil {
    out = os.Stdout
}
return &driver{..., out: out}
```

Then this test passes `Out: &out` and reads the JSON lines without touching process stdout.

Assert two JSON lines, names `A` and `B`, and that the test server saw `/sitemap_index.xml`, `/employer-sitemap1.xml`, `/company/a/`, and `/company/b/`. Assert no database is needed.

- [ ] **Step 2: Run the test to verify it fails**

Run: `go test ./internal/ingest/sources/reporterjobs -run TestDryRunCrawlsSitemapToDetails -v`

Expected: FAIL because `Options.Out` or the full crawl path is not complete.

- [ ] **Step 3: Implement the testability option and finish the crawl path**

Add `Out io.Writer` to `pagecrawl.Options` and use it in `newDriver`. Ensure `runDry` uses `acceptsContent` and enqueues sitemap/detail work correctly. Ensure `reporterjobs.Parse` returns permanent errors for malformed pages so the dry run skips them instead of looping.

- [ ] **Step 4: Run the integration test**

Run: `go test ./internal/ingest/sources/reporterjobs -run TestDryRunCrawlsSitemapToDetails -v`

Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add server/internal/ingest/pagecrawl server/internal/ingest/sources/reporterjobs
git commit -m "test: crawler walks reporterjobs sitemap in dry run"
```

---

### Task 10: Runtime, config, and CLI wiring

**Files:**
- Modify: `server/internal/config/config.go`
- Modify: `server/cmd/crawler/main.go`
- Test: `server/cmd/crawler/main_test.go`
- Test: `server/cmd/crawler/runtime_integration_test.go`

**Interfaces:**
- Produces: `Config.ReporterJobsDailyRequestBudget int64` with env `REPORTERJOBS_DAILY_REQUEST_BUDGET`, default `10000`.
- Produces: `rt.Budgets["reporterjobs"]`.
- Produces: `rt.Sources["reporterjobs"]` and `rt.DepsBySource["reporterjobs"]`.
- Produces: `run --source reporterjobs` requires `CRAWLER_CONTACT_URL`.
- Consumes: adapter from Tasks 7–8, `Directory`/email publisher from Tasks 4–6.

- [ ] **Step 1: Write failing CLI tests**

Add to `main_test.go`:

```go
func TestLoadConfigRequiresContactURLForReporterjobs(t *testing.T) {
    cfg := testConfig()
    cfg.CrawlerContactURL = ""
    deps, capture := testCLIDeps(t, cfg, &cliRuntime{})

    err := run([]string{"run", "--source", "reporterjobs"}, deps)

    require.Error(t, err)
    assert.Contains(t, err.Error(), "CRAWLER_CONTACT_URL")
    assert.ErrorIs(t, err, errUsage)
    assert.Equal(t, 0, capture.calls)
}

func TestDryRunRuntimeIncludesReporterjobs(t *testing.T) {
    cfg := testConfig()
    cfg.ReporterJobsDailyRequestBudget = 1234
    rt, err := newRuntime(context.Background(), cfg, nil,
        pagecrawl.Options{DryRun: true}, dryRunNeeds)
    require.NoError(t, err)
    require.NotNil(t, rt.Sources["reporterjobs"])
    assert.Equal(t, int64(1234), rt.Budgets["reporterjobs"])
}
```

Add a new `TestRuntimeIncludesReporterjobs` in `runtime_integration_test.go`, using the same testcontainer setup as `TestDisabledSourceStillAllowsStatusButNotRun`: start Postgres, run migrations, then:

```go
rt, err := newRuntime(ctx, cfg, pool, pagecrawl.Options{}, serveNeeds)
require.NoError(t, err)
require.NotNil(t, rt.Sources["reporterjobs"])
require.NotNil(t, rt.DepsBySource["reporterjobs"].Publish)
assert.Equal(t, "reporterjobs", rt.DepsBySource["reporterjobs"].Config.Source)
assert.Equal(t, int64(cfg.ReporterJobsDailyRequestBudget), rt.Budgets["reporterjobs"])
```

- [ ] **Step 2: Run tests to verify they fail**

Run: `go test ./cmd/crawler -run 'TestLoadConfigRequiresContactURLForReporterjobs|TestDryRunRuntimeIncludesReporterjobs' -v`

Expected: FAIL because the config field and source wiring do not exist.

- [ ] **Step 3: Wire the runtime**

In `config.go`, near the eTrade fields:

```go
// ReporterJobs source.
ReporterJobsDailyRequestBudget int64 `env:"REPORTERJOBS_DAILY_REQUEST_BUDGET" envDefault:"10000"`
```

In `newRuntime`:
- Add `"reporterjobs": cfg.ReporterJobsDailyRequestBudget` to `rt.Budgets`.
- Build a reporterjobs publisher:

```go
p, err := publish.New(ctx, pool, publish.Config{
    Source:           "reporterjobs",
    Directory:        true,
    RefreshOwnFields: true,
    AutoLink:         cfg.MatchAutoLink,
    Review:           cfg.MatchReview,
    RejectMemoryDays: cfg.MatchRejectMemoryDays,
})
```

- Build a reporterjobs indexer with `Source: "reporterjobs"`.
- Add `rt.DepsBySource["reporterjobs"]` with `Fetch` (shared fetcher), `Publish`, `Store`, `Indexer`, `Log`, and `Config`:

```go
ingest.Config{
    Source:                "reporterjobs",
    ContactURL:            cfg.CrawlerContactURL,
    MinInterval:           cfg.CrawlerMinInterval,
    MaxConcurrency:        cfg.CrawlerMaxConcurrency,
    HTTPTimeout:           cfg.CrawlerHTTPTimeout,
    MaxAttempts:           cfg.CrawlerMaxAttempts,
    LeaseTimeout:          cfg.CrawlerLeaseTimeout,
    MaxDepth:              cfg.CrawlerMaxDepth,
    DailyRequestBudget:    cfg.ReporterJobsDailyRequestBudget,
    Enabled:               cfg.CrawlerEnabled,
    SearchEnabled:         cfg.CrawlerSearchEnabled,
    MatchAutoLink:         cfg.MatchAutoLink,
    MatchReview:           cfg.MatchReview,
    MatchRejectMemoryDays: cfg.MatchRejectMemoryDays,
}
```

- Add `rt.Sources["reporterjobs"] = pagecrawl.New(reporterjobs.New(), store, opts)`.
- In `cmdRun`, change the contact URL guard to:

```go
if (*source == "addisbiz" || *source == "reporterjobs") &&
    strings.TrimSpace(cfg.CrawlerContactURL) == "" {
    return usagef("run: CRAWLER_CONTACT_URL is required for %s", *source)
}
```

- Ensure the AddisBiz publisher config now sets `Directory: true` (Task 4).

- [ ] **Step 4: Run the CLI tests**

Run: `go test ./cmd/crawler -run 'TestLoadConfigRequiresContactURLForReporterjobs|TestDryRunRuntimeIncludesReporterjobs|TestDryRunRuntimeHasNoWritePath|TestRunDispatchesSourceRun' -v`
Run integration: `go test ./cmd/crawler -run TestRuntimeIncludesReporterjobs -v` (requires Docker)

Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add server/internal/config/config.go server/cmd/crawler
git commit -m "feat: wire reporterjobs into the crawler runtime"
```

---

### Task 11: Compose service, CI health check, and runbook

**Files:**
- Modify: `docker-compose.prod.yml`
- Modify: `.github/workflows/ci-cd.yml`
- Modify: `docs/runbooks/deployment.md`

**Interfaces:**
- Produces: `hubel-crawler-reporterjobs` service running `serve --source reporterjobs`.
- Produces: CI deploy verification includes the new container.
- Produces: operator runbook commands.

- [ ] **Step 1: Add the compose service**

After `hubel-crawler-etrade`:

```yaml
  hubel-crawler-reporterjobs:
    image: *server-image
    entrypoint: ["/crawler"]
    command: ["serve", "--source", "reporterjobs"]
    environment:
      <<: *crawler-env
      REPORTERJOBS_DAILY_REQUEST_BUDGET: ${REPORTERJOBS_DAILY_REQUEST_BUDGET:-10000}
    depends_on:
      hubel-postgres:
        condition: service_healthy
      hubel-typesense:
        condition: service_healthy
    restart: unless-stopped
    networks: [truwrk]
```

- [ ] **Step 2: Update CI and runbook**

In `.github/workflows/ci-cd.yml`, add `hubel-crawler-reporterjobs` to the deploy health-check loop:

```bash
for service in hubel-postgres hubel-typesense hubel-api hubel-admin hubel-web \
               hubel-crawler-addisbiz hubel-crawler-etrade hubel-crawler-reporterjobs; do
```

In `docs/runbooks/deployment.md`:
- Add `hubel-crawler-reporterjobs` to the container table.
- Add it to the `docker compose ps` and log command lists.
- Add a short note: first run starts from the admin UI because `crawl_control` seeds `stopped`; expected ~4,858 requests / ~81 minutes; verify 4,832 detail items.

- [ ] **Step 3: Verify compose and references**

Run: `docker compose -f docker-compose.prod.yml config >/dev/null`
Run: `grep -R "hubel-crawler-reporterjobs" docker-compose.prod.yml .github/workflows/ci-cd.yml docs/runbooks/deployment.md`

Expected: compose config exits 0; all three files reference the service.

- [ ] **Step 4: Commit**

```bash
git add docker-compose.prod.yml .github/workflows/ci-cd.yml docs/runbooks/deployment.md
git commit -m "chore: deploy reporterjobs crawler"
```

---

### Task 12: Full verification and handoff

**Files:**
- No new files unless a verification failure requires a fix.

- [ ] **Step 1: Format and static checks**

Run from `server/`:

```bash
gofmt -l . 
go vet ./...
go build ./...
```

Expected: `gofmt -l` prints nothing; vet and build exit 0.

- [ ] **Step 2: Run unit tests**

Run from `server/`:

```bash
go test -short ./...
```

Expected: PASS. Integration tests are skipped.

- [ ] **Step 3: Run integration tests with Docker**

Run from `server/`:

```bash
go test ./internal/database ./internal/ingest ./internal/ingest/publish ./internal/ingest/pagecrawl ./internal/ingest/sources/reporterjobs ./cmd/crawler -v
```

Expected: PASS. If a testcontainer cannot start, report the environment failure rather than marking the task complete.

- [ ] **Step 4: Verify the migration and source registration on a test database**

Run from `server/` with a test `DATABASE_URL`:

```bash
go run ./cmd/crawler status --source reporterjobs
```

Expected: source status resolves and reports `reporterjobs` with no run history. Do not start a live crawl in this task.

- [ ] **Step 5: Confirm no unintended production changes**

Run: `git status --short`

Expected: clean. Confirm the only authority precedence change is `trade_name`, and reporterjobs has not been started in production.

- [ ] **Step 6: Commit any verification fixes**

```bash
git add -A
git commit -m "test: verify reporterjobs source"
```

If there are no changes, skip the commit.

---

## Execution Handoff

Plan complete. Do not implement until the human partner asks. When implementation starts, use `superpowers:subagent-driven-development` (recommended: tasks touch shared publisher authority and crawler wiring, so independent review per task is worth it) or `superpowers:executing-plans` if they prefer a single session.
