# Capture-Complete AddisBiz Ingestion Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Store every company field an AddisBiz listing exposes, including all sector→category pairs, descriptions, and the company-details table, with stable sector IDs and a queryable attribute projection.

**Architecture:** The AddisBiz adapter extracts a complete record; the shared publisher writes all category pairs (linked to a seeded canonical sector) and a source-owned `business_attributes` projection, while `business_source_records.payload` remains the complete source of truth. Admin reads the new tables; no public API or search changes.

**Tech Stack:** Go 1.27, goquery, pgx/sqlc, goose migrations, PostgreSQL 16, Fiber admin API, Next.js admin app.

**Spec:** `docs/superpowers/specs/2026-11-28-addisbiz-capture-complete-design.md`

## Global Constraints

- Migration file is goose-formatted (`-- +goose Up` / `-- +goose Down`) and embedded by `database.RunMigrations`.
- Regenerate sqlc after changing `server/internal/database/queries/*.sql`: `cd server && make sqlc`.
- No new HTTP requests: all extraction comes from the detail page already fetched.
- No public API, profile, or Typesense schema changes.
- Preserve gofmt/lint cleanliness: `cd server && gofmt -l .` prints nothing and `make lint` passes.
- One commit per task, with the test file and implementation together.
- Directory listings must never fail to publish because a sector is unknown or a table row is unrecognized.

## Review Focus

- A listing whose subcategory appears under two different sectors must store two rows with two `sector_id` values.
- A listing with no `.listedin` block must fall back to breadcrumbs and still publish one pair.
- An unrecognized details-table label must survive as `addisbiz.<slug>`, never be dropped.
- A sector missing from `sector_aliases` must publish with `sector_id = NULL` and keep raw labels.
- Republishing with fewer attributes must delete the stale keys, not leave them behind.
- A description containing HTML remains text in `value` and HTML only in `raw`, and admin renders it as text.

---

### Task 1: Schema, sector seed, and backfill

**Files:**
- Create: `server/internal/database/migrations/010_capture_complete.sql`
- Modify: `server/internal/database/migrations_shared_test.go`
- Test: `server/internal/database/migrations_shared_test.go`

**Interfaces:**
- Produces: tables `sectors`, `sector_aliases`, `business_attributes`; `business_categories.sector_id`; unique key `business_categories_pair_key (business_id, source, sector_slug, category_slug)`.

- [ ] **Step 1: Write the failing schema test**

In `migrations_shared_test.go`, append `sectors`, `sector_aliases`, and `business_attributes` to the `tables` slice of `TestSharedIngestionSchema`. Add:

```go
func TestCaptureCompleteSchema(t *testing.T) {
	pool := newMigratedSharedPool(t)
	ctx := context.Background()

	var sectors, aliases int
	require.NoError(t, pool.QueryRow(ctx, `SELECT count(*) FROM sectors`).Scan(&sectors))
	require.NoError(t, pool.QueryRow(ctx, `SELECT count(*) FROM sector_aliases WHERE source = 'addisbiz'`).Scan(&aliases))
	assert.Equal(t, 20, sectors)
	assert.Equal(t, 20, aliases)

	var hasSectorID bool
	require.NoError(t, pool.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM information_schema.columns
			WHERE table_name = 'business_categories' AND column_name = 'sector_id'
		)`).Scan(&hasSectorID))
	assert.True(t, hasSectorID)

	var attrs int
	require.NoError(t, pool.QueryRow(ctx, `
		SELECT count(*) FROM information_schema.columns
		WHERE table_name = 'business_attributes'
		  AND column_name IN ('business_id','source','key','label','value','raw','source_record_id')
	`).Scan(&attrs))
	assert.Equal(t, 7, attrs)
}
```

- [ ] **Step 2: Run the schema test to verify it fails**

Run: `cd server && go test ./internal/database -run 'TestSharedIngestionSchema|TestCaptureCompleteSchema' -count=1`
Expected: FAIL — `sectors` does not exist.

- [ ] **Step 3: Create the migration**

`010_capture_complete.sql`:

```sql
-- +goose Up
CREATE TABLE sectors (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    slug TEXT NOT NULL UNIQUE,
    label TEXT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE sector_aliases (
    source TEXT NOT NULL REFERENCES source_registry(source),
    alias_slug TEXT NOT NULL,
    sector_id UUID NOT NULL REFERENCES sectors(id) ON DELETE CASCADE,
    PRIMARY KEY (source, alias_slug)
);

INSERT INTO sectors (slug, label) VALUES
    ('exporters', 'Exporters'),
    ('tour-travel-car-rental', 'Tour / Travel / Car Rental'),
    ('importers', 'Importers'),
    ('construction', 'Construction, Engineering & Real Estate'),
    ('foreign-suppliers-to-ethiopia', 'Foreign Suppliers to Ethiopia'),
    ('government-and-other-organizations', 'Government and Other Organizations'),
    ('associations-ngos', 'Associations & NGOs'),
    ('education-university-school-training', 'Education / University, School & Training'),
    ('automotive', 'Automotive'),
    ('family-community', 'Family, Recreation & Community'),
    ('information-technology', 'Information Technology'),
    ('advertising-promotion', 'Advertising, Promotion, Media & Entertainment'),
    ('food-beverages', 'Food & Beverages'),
    ('business-professional-services', 'Business & Professional Services'),
    ('agriculture', 'Agriculture'),
    ('transport', 'Transport'),
    ('hospitality', 'Hospitality'),
    ('shopping', 'Shopping'),
    ('health', 'Health'),
    ('manufacturing-industry', 'Manufacturing & Industry');

INSERT INTO sector_aliases (source, alias_slug, sector_id)
SELECT 'addisbiz', slug, id FROM sectors;

ALTER TABLE business_categories
    ADD COLUMN sector_id UUID REFERENCES sectors(id);

ALTER TABLE business_categories
    DROP CONSTRAINT IF EXISTS business_categories_business_id_source_category_slug_key;

ALTER TABLE business_categories
    ADD CONSTRAINT business_categories_pair_key
    UNIQUE (business_id, source, sector_slug, category_slug);

CREATE INDEX idx_business_categories_sector_id
    ON business_categories(sector_id);

UPDATE business_categories bc
SET sector_id = sa.sector_id
FROM sector_aliases sa
WHERE sa.source = bc.source AND sa.alias_slug = bc.sector_slug;

CREATE TABLE business_attributes (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    business_id UUID NOT NULL REFERENCES businesses(id) ON DELETE CASCADE,
    source TEXT NOT NULL,
    key TEXT NOT NULL,
    label TEXT NOT NULL DEFAULT '',
    value TEXT NOT NULL DEFAULT '',
    raw JSONB NOT NULL DEFAULT '{}',
    source_record_id BIGINT REFERENCES business_source_records(id) ON DELETE SET NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (business_id, source, key)
);

CREATE INDEX idx_business_attributes_business_id
    ON business_attributes(business_id);
CREATE INDEX idx_business_attributes_source_key
    ON business_attributes(source, key);

-- +goose Down
DROP TABLE IF EXISTS business_attributes;

DELETE FROM business_categories
WHERE id IN (
    SELECT id FROM (
        SELECT id, row_number() OVER (
            PARTITION BY business_id, source, sector_slug, category_slug
            ORDER BY created_at, id
        ) AS rn
        FROM business_categories
    ) ranked WHERE rn > 1
);

ALTER TABLE business_categories
    DROP CONSTRAINT IF EXISTS business_categories_pair_key;
ALTER TABLE business_categories
    ADD CONSTRAINT business_categories_business_id_source_category_slug_key
    UNIQUE (business_id, source, category_slug);
ALTER TABLE business_categories DROP COLUMN IF EXISTS sector_id;

DROP TABLE IF EXISTS sector_aliases;
DROP TABLE IF EXISTS sectors;
```

- [ ] **Step 4: Run the schema test to verify it passes**

Run: `cd server && go test ./internal/database -run 'TestSharedIngestionSchema|TestCaptureCompleteSchema' -count=1`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add server/internal/database/migrations/010_capture_complete.sql server/internal/database/migrations_shared_test.go
git commit -m "feat(db): add sectors, aliases, and captured attributes"
```

---

### Task 2: Capture types and all category pairs

**Files:**
- Modify: `server/internal/ingest/source.go:72-89`
- Modify: `server/internal/ingest/sources/addisbiz/detail.go:86-103, 409-424, 522-540`
- Create: `server/internal/ingest/sources/addisbiz/testdata/detail_multi_category.html`
- Test: `server/internal/ingest/sources/addisbiz/detail_test.go`

**Interfaces:**
- Consumes: `ingest.Record`, existing `directorySegments`, `resolveBreadcrumbHref`, `slugifyLabel`.
- Produces:
  - `type Category struct { SectorLabel, CategoryLabel, SectorSlug, CategorySlug string; Path []CategoryLink }`
  - `type CategoryLink struct { Label, Slug, URL string }`
  - `Record.Categories []Category`
  - `func readCategories(doc *goquery.Document, base *url.URL) []ingest.Category`
  - `func categoriesFromBreadcrumbs(crumbs []breadcrumbItem) []ingest.Category`
  - `func applyCategories(rec *ingest.Record, cats []ingest.Category) (incomplete bool)`
  - `recordFlags(rec, hasJSONLD, categoryIncomplete)` gains the third argument.

- [ ] **Step 1: Add the fixture**

Create `detail_multi_category.html` with a listing block that repeats one pair and contains a subcategory slug under two sectors:

```html
<!DOCTYPE html>
<html><body>
  <h1>REVAXADDIS TRADING PLC</h1>
  <div class="col-md-12 listedin">
    <strong>Revax Addis is listed in the following categories</strong>
    <ol>
      <li><a href="https://addisbiz.com/business-directory/business-professional-services">Business &amp; Professional Services</a> <i></i><a href="https://addisbiz.com/business-directory/business-professional-services/electro-mechanical-works">Electro-Mechanical Works</a></li>
      <li><a href="https://addisbiz.com/business-directory/construction">Construction, Engineering &amp; Real Estate</a> <i></i><a href="https://addisbiz.com/business-directory/construction/electro-mechanical-works">Electro-Mechanical Works</a></li>
      <li><a href="https://addisbiz.com/business-directory/importers">Importers</a> <i></i><a href="https://addisbiz.com/business-directory/importers/cooling-heating-machines">Cooling &amp; Heating Machines</a></li>
      <li><a href="https://addisbiz.com/business-directory/business-professional-services">Business &amp; Professional Services</a> <i></i><a href="https://addisbiz.com/business-directory/business-professional-services/electro-mechanical-works">Electro-Mechanical Works</a></li>
    </ol>
  </div>
  <div class="col-md-12 listedin">
    <ol>
      <li><a href="https://addisbiz.com/business-directory/construction">Construction, Engineering &amp; Real Estate</a> <i></i><a href="https://addisbiz.com/business-directory/construction/electro-mechanical-works">Electro-Mechanical Works</a></li>
    </ol>
  </div>
</body></html>
```

- [ ] **Step 2: Write the failing tests**

Append to `detail_test.go`:

```go
func TestDetailReadsAllCategoryPairs(t *testing.T) {
	res := parseFixture(t, New(), detailWork(), "detail_multi_category.html")
	rec := res.Record

	require.Len(t, rec.Categories, 3, "duplicates across both blocks collapse")
	assert.Equal(t, ingest.Category{
		SectorLabel: "Business & Professional Services", SectorSlug: "business-professional-services",
		CategoryLabel: "Electro-Mechanical Works", CategorySlug: "electro-mechanical-works",
		Path: []ingest.CategoryLink{
			{Label: "Business & Professional Services", Slug: "business-professional-services", URL: "https://addisbiz.com/business-directory/business-professional-services"},
			{Label: "Electro-Mechanical Works", Slug: "electro-mechanical-works", URL: "https://addisbiz.com/business-directory/business-professional-services/electro-mechanical-works"},
		},
	}, rec.Categories[0])
	assert.Equal(t, "construction", rec.Categories[1].SectorSlug)
	assert.Equal(t, "electro-mechanical-works", rec.Categories[1].CategorySlug,
		"the same subcategory under a second sector must survive")
	assert.Equal(t, "importers", rec.Categories[2].SectorSlug)

	assert.Equal(t, "Business & Professional Services", rec.Sector, "legacy fields use the first pair")
	assert.Equal(t, "Electro-Mechanical Works", rec.Category)
	assert.Equal(t, "business-professional-services", rec.SectorSlug)
	assert.Equal(t, "electro-mechanical-works", rec.CategorySlug)
	assert.NotContains(t, rec.Flags, "category_incomplete")
}

func TestDetailCategoryFallsBackToBreadcrumb(t *testing.T) {
	res := parseFixture(t, New(), detailWork(), "detail_normal.html")
	require.Len(t, res.Record.Categories, 1)
	assert.Equal(t, "hospitality", res.Record.Categories[0].SectorSlug)
	assert.Equal(t, "hotels", res.Record.Categories[0].CategorySlug)
}

func TestDetailFlagsIncompleteCategory(t *testing.T) {
	res := parseFixture(t, New(), detailWork(), "detail_malformed.html")
	assert.Contains(t, res.Record.Flags, "category_incomplete")
}
```

- [ ] **Step 3: Run the tests to verify they fail**

Run: `cd server && go test ./internal/ingest/sources/addisbiz -run 'TestDetailReadsAllCategoryPairs|TestDetailCategoryFallsBackToBreadcrumb|TestDetailFlagsIncompleteCategory' -count=1`
Expected: FAIL — `rec.Categories` undefined.

- [ ] **Step 4: Add the types**

In `source.go`, add the three types above and `Categories []Category`, `Attributes []Attribute`, `Descriptions Descriptions` to `Record`. Add:

```go
type Attribute struct {
	Key   string
	Label string
	Value string
	Raw   map[string]any
}

type Descriptions struct {
	Short     string
	Long      string
	ShortHTML string
	LongHTML  string
}
```

- [ ] **Step 5: Implement category extraction**

In `detail.go`, replace the `readBreadcrumbs`/`applyBreadcrumbs` call site with:

```go
crumbs := readBreadcrumbs(doc, base, detailPath(base), rec.Name)
cats := readCategories(doc, base)
if len(cats) == 0 {
	cats = categoriesFromBreadcrumbs(crumbs)
}
incomplete := applyCategories(rec, cats)
```

Implementation points:
- `readCategories`: find every element whose class contains `listedin`; within each, every direct `ol` child's `li`; collect ordered anchors. Resolve hrefs with `resolveBreadcrumbHref`; skip links whose resolved host is not `isSameHost`. Each link's `Slug` is the last `directorySegments` segment; `Label` is `publishedText(anchor.Text())`.
- A `li` with 2+ links yields sector = first link and category = last link, `Path` = all links. A `li` with 1 link yields `Sector*=Category*` from that link. Deduplicate on `sectorSlug+"\x00"+categorySlug`.
- `categoriesFromBreadcrumbs`: 2+ crumbs → first crumb is sector, last crumb is category, `Path` built from crumbs' segments; 1 crumb → sector-only pair. Existing `sectorSlug`/`categorySlug` helpers can be reused.
- `applyCategories`: if empty, return `true`. Set `rec.Categories`; set legacy `Sector`,`Category`,`SectorSlug`,`CategorySlug` from `cats[0]`; return `len(cats[0].Path) < 2`.
- Delete `applyBreadcrumbs` if it becomes unused; keep `breadcrumbLabels` for `Raw`.
- Pass `incomplete` into `recordFlags` and append `category_incomplete` when true.

- [ ] **Step 6: Run all adapter tests**

Run: `cd server && go test ./internal/ingest/sources/addisbiz -count=1`
Expected: PASS, including the pre-existing tests.

- [ ] **Step 7: Commit**

```bash
git add server/internal/ingest/source.go server/internal/ingest/sources/addisbiz
git commit -m "feat(addisbiz): capture every sector-category pair"
```

---

### Task 3: Descriptions, details table, logo, links, and street address

**Files:**
- Modify: `server/internal/ingest/sources/addisbiz/detail.go`
- Modify: `server/internal/ingest/sources/addisbiz/normalize.go` (only if a helper is shared)
- Create: `server/internal/ingest/sources/addisbiz/testdata/detail_rich.html`
- Test: `server/internal/ingest/sources/addisbiz/detail_test.go`

**Interfaces:**
- Consumes: `ingest.Attribute`, `ingest.Descriptions`, `publishedText`, `collapseWhitespace`, `slugifyLabel`, `postalAddress`.
- Produces:
  - `func readDescriptions(doc *goquery.Document) ingest.Descriptions`
  - `func readDetailsTable(doc *goquery.Document) []ingest.Attribute`
  - `func readLogo(doc *goquery.Document, base *url.URL) string`
  - `func readLinks(doc *goquery.Document, base *url.URL) []map[string]string`
  - `func attributeKey(label string) string`
  - `func appendAttribute(list []ingest.Attribute, a ingest.Attribute) []ingest.Attribute`

- [ ] **Step 1: Add the fixture**

Create `detail_rich.html` reproducing a paid REVAX-style page: `og:image`, `.shortdescription`, `.longdescription` with `<h3>`/`<p>`, `.businesslogo`, a `.businessdetails` table with Trade Name, Business Name, Business Type, Mobile 1..2, Telephone, Website, Address, Location, Number of Employees, General Manager, Establishment Year, Verified on, and one custom row `Service Area: Nationwide`. Include JSON-LD whose `PostalAddress` has `"description": "Bole Road, Tower 5"`, one website link, one Facebook link, and `mailto:sales@revax.example`.

- [ ] **Step 2: Write the failing tests**

```go
func TestDetailCapturesDescriptions(t *testing.T) {
	res := parseFixture(t, New(), detailWork(), "detail_rich.html")
	rec := res.Record

	assert.Equal(t, "Leading HVAC supplier in Ethiopia.", rec.Descriptions.Short)
	assert.Contains(t, rec.Descriptions.Long, "We deliver cooling and air conditioning")
	assert.Contains(t, rec.Descriptions.LongHTML, "<h3>")
	assert.Contains(t, rec.Descriptions.ShortHTML, "Leading HVAC")

	byKey := attributesByKey(rec.Attributes)
	assert.Equal(t, "Leading HVAC supplier in Ethiopia.", byKey["description_short"].Value)
	assert.Contains(t, byKey["description_short"].Raw["html"], "Leading HVAC")
	assert.Contains(t, byKey["description_long"].Value, "We deliver cooling")
}

func TestDetailCapturesDetailsTable(t *testing.T) {
	res := parseFixture(t, New(), detailWork(), "detail_rich.html")
	byKey := attributesByKey(res.Record.Attributes)

	assert.Equal(t, "REVAXADDIS TRADING PLC", byKey["business_name"].Value)
	assert.Equal(t, "Private Limited Company (PLC)", byKey["business_type"].Value)
	assert.Equal(t, "10-25", byKey["employee_range"].Value)
	assert.Equal(t, "2010", byKey["establishment_year"].Value)
	assert.Equal(t, "Samson Mesfin", byKey["general_manager"].Value)
	assert.Equal(t, "Jan 21, 2026", byKey["verified_on"].Value)
	assert.Equal(t, "+251955111117", byKey["mobile_1"].Value)
	assert.Equal(t, "Nationwide", byKey["addisbiz.service-area"].Value,
		"unknown labels survive under a namespaced key")
	assert.Equal(t, "Nationwide", byKey["addisbiz.service-area"].Label)
}

func TestDetailCapturesLogoAndLinks(t *testing.T) {
	res := parseFixture(t, New(), detailWork(), "detail_rich.html")
	byKey := attributesByKey(res.Record.Attributes)

	assert.Equal(t, "https://addisbiz.com/logo.png", byKey["logo_url"].Value)
	items, ok := byKey["links"].Raw["items"].([]map[string]string)
	require.True(t, ok)
	assert.Contains(t, items, map[string]string{"kind": "website", "href": "https://revax.example", "text": "Website"})
	assert.Contains(t, items, map[string]string{"kind": "social", "href": "https://facebook.com/revax", "text": "Facebook"})
	assert.Contains(t, items, map[string]string{"kind": "mailto", "href": "mailto:sales@revax.example", "text": "Email"})
}

func TestDetailCapturesStreetAddress(t *testing.T) {
	res := parseFixture(t, New(), detailWork(), "detail_rich.html")
	assert.Equal(t, "Bole Road, Tower 5", res.Record.Address.Street)
	assert.Equal(t, "Addis Ababa", res.Record.Address.City)
}

func TestDetailWithNoDetailsTableStillSucceeds(t *testing.T) {
	res := parseFixture(t, New(), detailWork(), "detail_entities.html")
	require.NotNil(t, res.Record)
	assert.NotContains(t, res.Record.Flags, "invalid")
}
```

Add the helper in `detail_test.go`:

```go
func attributesByKey(attrs []ingest.Attribute) map[string]ingest.Attribute {
	out := make(map[string]ingest.Attribute, len(attrs))
	for _, a := range attrs {
		out[a.Key] = a
	}
	return out
}
```

- [ ] **Step 3: Run the tests to verify they fail**

Run: `cd server && go test ./internal/ingest/sources/addisbiz -run 'TestDetailCaptures' -count=1`
Expected: FAIL — empty descriptions/attributes.

- [ ] **Step 4: Implement capture**

In `parseDetail`, after phones and categories:

```go
rec.Descriptions = readDescriptions(doc)
rec.Attributes = append(rec.Attributes,
    ingest.Attribute{Key: "description_short", Label: "Short description", Value: rec.Descriptions.Short,
        Raw: map[string]any{"html": rec.Descriptions.ShortHTML}},
    ingest.Attribute{Key: "description_long", Label: "Long description", Value: rec.Descriptions.Long,
        Raw: map[string]any{"html": rec.Descriptions.LongHTML}},
)
if logo := readLogo(doc, base); logo != "" {
    rec.Attributes = appendAttribute(rec.Attributes, ingest.Attribute{Key: "logo_url", Label: "Logo", Value: logo})
}
for _, a := range readDetailsTable(doc) {
    rec.Attributes = appendAttribute(rec.Attributes, a)
}
links := readLinks(doc, base)
if len(links) > 0 {
    rec.Attributes = appendAttribute(rec.Attributes, ingest.Attribute{Key: "links", Label: "Links",
        Raw: map[string]any{"items": links}})
}
```

Rules:
- `readDescriptions` uses `.shortdescription` and `.longdescription` first matches; `Text()` collapses to plain text, `Html()` keeps markup. Empty selections yield empty strings.
- `readDetailsTable` iterates `table.businessdetails tr`; label = `collapseWhitespace(first td text)` with a trailing `:` trimmed; value = `collapseWhitespace(second td text)`; `Raw["href"]` from the second cell's first `a[href]`; `Raw["label"]` is the raw label. Skip empty label or value. Key = `attributeKey(label)`.
- `attributeKey`: lowercase, trim `:`, collapse spaces to `-`; if the result is `mobile-N`/`telephone`/`fax`/known key, return it; otherwise `addisbiz.`+`slugifyLabel(label)`. Known map includes the design's table plus `website`.
- `appendAttribute`: if the key exists, append `_2`, `_3`, … before inserting.
- `readLogo`: `.businesslogo[src]` then `meta[property='og:image']`, resolved against `base`, only absolute `http(s)`.
- `readLinks`: anchors inside `article`; classify `tel:`→`tel`, `mailto:`→`mailto`, same host→`internal`, social hosts (`socialHosts`)→`social`, other `http(s)`→`website`; keep `{kind, href, text}` in document order; skip empty href/text duplicates.
- Street address: extend the JSON-LD `PostalAddress` read with `Street: publishedText(firstText(address["description"]))`; after the details table is built, if `rec.Address.Street == ""`, iterate `rec.Attributes` and copy the `street_address` value.
- Add `Raw["page"] = map[string]any{"details": rec.Attributes, "descriptions": rec.Descriptions}` so the payload is self-describing.
- Keep `recordFlags` behavior; add `missing_description` only when both descriptions are empty? No — do not add a new flag in this task.

- [ ] **Step 5: Run the adapter tests**

Run: `cd server && go test ./internal/ingest/sources/addisbiz -count=1`
Expected: PASS.

- [ ] **Step 6: Commit**

```bash
git add server/internal/ingest/sources/addisbiz
git commit -m "feat(addisbiz): capture descriptions, details, logo, links, street"
```

---

### Task 4: Publisher writes sector-linked categories and attributes

**Files:**
- Modify: `server/internal/database/queries/ingestion.sql`
- Modify (generated): `server/internal/database/ingestion.sql.go`, `models.go`, `querier.go` via `make sqlc`
- Modify: `server/internal/ingest/publish/publish.go:44-101, 282-284, 341-343, 375-377`
- Modify: `server/internal/ingest/publish/store.go:376-420`
- Modify: `server/internal/ingest/publish/merge.go:77-90, 340-355`
- Test: `server/internal/ingest/publish/publish_test.go`, `server/internal/ingest/publish/merge_test.go`

**Interfaces:**
- Consumes: `ingest.Record.Categories`, `ingest.Record.Attributes`, `ingest.Record.Descriptions`.
- Produces:
  - `Publisher.sectorIDs map[string]uuid.UUID`
  - `func (p *Publisher) sectorKey(source, slug string) string`
  - `store.replaceCategories(ctx, q, businessID, rec, sectorIDs)` (new parameter)
  - `store.replaceAttributes(ctx, q, businessID, recordID int64, attrs []ingest.Attribute) error`
  - `func mergeAttributes(ctx, tx, fromID, intoID uuid.UUID) error`
  - Query types `ListSectorAliasesRow`, `InsertBusinessCategoryParams.SectorID pgtype.UUID`, `InsertBusinessAttributeParams`.

- [ ] **Step 1: Write the failing publisher tests**

In `publish_test.go`:

```go
func TestPublishStoresEveryCategoryPair(t *testing.T) {
	p := setupPublisher(t, "addisbiz")
	rec := directoryRecord("2002", "REVAXADDIS TRADING PLC")
	rec.Categories = []ingest.Category{
		{SectorLabel: "Business & Professional Services", SectorSlug: "business-professional-services",
			CategoryLabel: "Electro-Mechanical Works", CategorySlug: "electro-mechanical-works"},
		{SectorLabel: "Construction, Engineering & Real Estate", SectorSlug: "construction",
			CategoryLabel: "Electro-Mechanical Works", CategorySlug: "electro-mechanical-works"},
	}
	res := publishRecord(t, p, rec)

	assert.Equal(t, 2, scalarInt(t, `SELECT count(*) FROM business_categories WHERE business_id = $1`, res.BusinessID))
	assert.Equal(t, 2, scalarInt(t, `SELECT count(*) FROM business_categories WHERE business_id = $1 AND sector_id IS NOT NULL`, res.BusinessID))
	assert.Equal(t, 1, scalarInt(t, `SELECT count(*) FROM business_categories bc JOIN sectors s ON s.id = bc.sector_id
		WHERE bc.business_id = $1 AND s.slug = 'construction'`, res.BusinessID))
}

func TestPublishLeavesUnmappedSectorNull(t *testing.T) {
	p := setupPublisher(t, "addisbiz")
	rec := directoryRecord("2003", "NEW SECTOR CO")
	rec.Categories = []ingest.Category{{SectorLabel: "Space Mining", SectorSlug: "space-mining",
		CategoryLabel: "Asteroids", CategorySlug: "asteroids"}}
	res := publishRecord(t, p, rec)

	assert.Equal(t, 1, scalarInt(t, `SELECT count(*) FROM business_categories
		WHERE business_id = $1 AND sector_slug = 'space-mining' AND sector_id IS NULL`, res.BusinessID))
}

func TestPublishReplacesCapturedAttributes(t *testing.T) {
	p := setupPublisher(t, "addisbiz")
	rec := directoryRecord("2004", "ATTRIBUTE CO")
	rec.Attributes = []ingest.Attribute{
		{Key: "employee_range", Label: "Number of Employees", Value: "10-25"},
		{Key: "addisbiz.service-area", Label: "Service Area", Value: "Nationwide"},
	}
	res := publishRecord(t, p, rec)
	assert.Equal(t, 2, scalarInt(t, `SELECT count(*) FROM business_attributes WHERE business_id = $1`, res.BusinessID))

	rec.Attributes = []ingest.Attribute{{Key: "employee_range", Label: "Number of Employees", Value: "25-50"}}
	publishRecord(t, p, rec)

	assert.Equal(t, 1, scalarInt(t, `SELECT count(*) FROM business_attributes WHERE business_id = $1`, res.BusinessID))
	var value string
	require.NoError(t, testPool.QueryRow(context.Background(),
		`SELECT value FROM business_attributes WHERE business_id = $1 AND key = 'employee_range'`,
		res.BusinessID).Scan(&value))
	assert.Equal(t, "25-50", value)
}
```

In `merge_test.go`, extend the merge fixture with one attribute per business and assert the survivor keeps its value and the loser's unique key moves:

```go
assert.Equal(t, 1, scalarInt(t, `SELECT count(*) FROM business_attributes WHERE business_id = $1 AND key = 'employee_range'`, survivor))
assert.Equal(t, "survivor", scalarString(t, `SELECT value FROM business_attributes WHERE business_id = $1 AND key = 'employee_range'`, survivor))
assert.Equal(t, 1, scalarInt(t, `SELECT count(*) FROM business_attributes WHERE business_id = $1 AND key = 'loser_only'`, survivor))
assert.Equal(t, 0, scalarInt(t, `SELECT count(*) FROM business_attributes WHERE business_id = $1`, loser))
```

Add `scalarString` next to `scalarInt` in `publish_test.go`.

- [ ] **Step 2: Run the tests to verify they fail**

Run: `cd server && go test ./internal/ingest/publish -run 'TestPublishStoresEveryCategoryPair|TestPublishLeavesUnmappedSectorNull|TestPublishReplacesCapturedAttributes|TestMerge' -count=1`
Expected: FAIL (compile: no `Categories` handling / missing tables).

- [ ] **Step 3: Update queries and regenerate**

In `queries/ingestion.sql`:

```sql
-- name: ListSectorAliases :many
SELECT source, alias_slug, sector_id FROM sector_aliases;

-- name: DeleteBusinessAttributesBySource :exec
DELETE FROM business_attributes
WHERE business_id = @business_id AND source = @source;

-- name: InsertBusinessAttribute :exec
INSERT INTO business_attributes (
    business_id, source, key, label, value, raw, source_record_id
) VALUES (
    @business_id, @source, @key, @label, @value, @raw::jsonb, @source_record_id
);
```

Change `InsertBusinessCategory` to include `sector_id`:

```sql
INSERT INTO business_categories (
    business_id, source, sector_id, sector_slug, category_slug, sector_label, category_label
) VALUES (
    @business_id, @source, @sector_id, @sector_slug, @category_slug, @sector_label, @category_label
);
```

Run `cd server && make sqlc`. Expected: exit 0 and regenerated files under `internal/database/`.

- [ ] **Step 4: Implement publishing**

- `publish.New`: call `queries.ListSectorAliases`, build `sectorIDs[key+"\x00"+alias] = fromPgUUID(row.SectorID)`. Add the field to `Publisher`.
- Add `func (p *Publisher) sectorKey(source, slug string) string` returning `source + "\x00" + slug` and `func (p *Publisher) sectorID(source, slug string) pgtype.UUID` returning `pgtype.UUID{Valid:true,Bytes:...}` or zero.
- `store.replaceCategories`: iterate `rec.Categories`; when empty, fall back to one pair from the legacy fields (so eTrade and older sources are unchanged). Deduplicate on `sector_slug+"\x00"+category_slug`. Call `InsertBusinessCategory` with `SectorID: p.sectorID(...)` — pass `sectorIDs` into the method and resolve there.
- `store.replaceAttributes`: `DeleteBusinessAttributesBySource`, then insert each attribute with `Raw` marshaled to JSON (empty map when nil) and `SourceRecordID: pgtype.Int8{Int64: recordID, Valid: recordID != 0}`.
- Call `replaceAttributes` after `replaceCategories` in `createBusiness`, `linkBusiness`, and `republish`.
- `mergeCategories`: include `sector_id` in the insert/select and change `ON CONFLICT (business_id, source, sector_slug, category_slug) DO UPDATE`.
- Add `mergeAttributes` and call it from `mergeBusiness` next to `mergeCategories`: insert the loser's rows with `ON CONFLICT (business_id, source, key) DO UPDATE SET updated_at = EXCLUDED.updated_at` (survivor value wins), then delete the loser's rows.

- [ ] **Step 5: Run the publisher tests**

Run: `cd server && go test ./internal/ingest/publish -count=1`
Expected: PASS. If Docker is unavailable, start it first; these tests use testcontainers.

- [ ] **Step 6: Commit**

```bash
git add server/internal/database server/internal/ingest/publish
git commit -m "feat(publish): store sector-linked categories and captured attributes"
```

---

### Task 5: Identity matching uses any shared category

**Files:**
- Modify: `server/internal/database/queries/ingestion.sql` (three candidate queries)
- Modify (generated): `server/internal/database/ingestion.sql.go` via `make sqlc`
- Modify: `server/internal/ingest/publish/publish.go:428-511`
- Test: `server/internal/ingest/publish/publish_test.go`

**Interfaces:**
- Consumes: `ingest.Record.Categories`.
- Produces: `func categorySlugs(rec *ingest.Record) []string`; candidate query params renamed to `CategorySlugs []string`.

- [ ] **Step 1: Write the failing test**

```go
func TestFindNameCandidatesMatchesAnyCategorySlug(t *testing.T) {
	p := setupPublisher(t, "addisbiz")
	first := directoryRecord("3001", "SHARED CATEGORY CO")
	first.Categories = []ingest.Category{
		{SectorLabel: "Hospitality", SectorSlug: "hospitality", CategoryLabel: "Hotels", CategorySlug: "hotels"},
		{SectorLabel: "Food & Beverages", SectorSlug: "food-beverages", CategoryLabel: "Restaurants", CategorySlug: "restaurants"},
	}
	res := publishRecord(t, p, first)

	rows, err := testQueries.FindNameCandidates(context.Background(), database.FindNameCandidatesParams{
		Name: "shared category co", Source: "addisbiz",
		CategorySlugs: []string{"restaurants"},
	})
	require.NoError(t, err)
	require.Len(t, rows, 1)
	assert.True(t, rows[0].SameCategory, "a secondary category must count")
	assert.Equal(t, res.BusinessID, fromPgUUID(rows[0].ID))
}
```

- [ ] **Step 2: Run it to verify it fails**

Run: `cd server && go test ./internal/ingest/publish -run TestFindNameCandidatesMatchesAnyCategorySlug -count=1`
Expected: FAIL — `CategorySlugs` undefined.

- [ ] **Step 3: Change the queries and regenerate**

In each of the three candidate queries replace:

```sql
(@category_slug::text <> '' AND EXISTS (
    SELECT 1 FROM business_categories bc
    WHERE bc.business_id = b.id AND bc.category_slug = @category_slug::text
))::boolean AS same_category
```

with:

```sql
(cardinality(@category_slugs::text[]) > 0 AND EXISTS (
    SELECT 1 FROM business_categories bc
    WHERE bc.business_id = b.id AND bc.category_slug = ANY(@category_slugs::text[])
))::boolean AS same_category
```

Run `cd server && make sqlc`.

- [ ] **Step 4: Update the caller**

Replace the single `categorySlug` computation in `findCandidates` with `categorySlugs(rec)` and pass it to all three query params. Implement:

```go
func categorySlugs(rec *ingest.Record) []string {
	seen := make(map[string]bool)
	out := make([]string, 0, len(rec.Categories)+1)
	for _, c := range rec.Categories {
		if c.CategorySlug != "" && !seen[c.CategorySlug] {
			seen[c.CategorySlug] = true
			out = append(out, c.CategorySlug)
		}
	}
	if rec.CategorySlug != "" && !seen[rec.CategorySlug] {
		out = append(out, rec.CategorySlug)
	}
	return out
}
```

- [ ] **Step 5: Run the publisher tests**

Run: `cd server && go test ./internal/ingest/publish -count=1`
Expected: PASS.

- [ ] **Step 6: Commit**

```bash
git add server/internal/database server/internal/ingest/publish
git commit -m "feat(publish): match on any shared category"
```

---

### Task 6: Admin shows attributes and unmapped sectors

**Files:**
- Modify: `server/internal/admin/store.go:377-410, 555-585`
- Modify: `server/internal/admin/store_test.go`
- Modify: `admin/src/lib/types.ts:145-160`
- Modify: `admin/src/app/(admin)/companies/[id]/page.tsx`

**Interfaces:**
- Consumes: `business_attributes`, `business_categories.sector_id`.
- Produces: `CompanyAttribute`, `CompanyCategory.SectorID *uuid.UUID`, `CompanyDetail.Attributes []CompanyAttribute`.

- [ ] **Step 1: Write the failing store test**

Add to `store_test.go`, using the existing `setupAdmin`/seed helpers:

```go
func TestStoreCompanyCapturedAttributes(t *testing.T) {
	store := setupAdmin(t)
	ctx := context.Background()
	businessID := seedAdminBusiness(t, "CAPTURE CO")

	_, err := testPool.Exec(ctx, `
		INSERT INTO business_attributes (business_id, source, key, label, value, raw)
		VALUES ($1, 'addisbiz', 'employee_range', 'Number of Employees', '10-25', '{"href":""}')`,
		businessID)
	require.NoError(t, err)
	_, err = testPool.Exec(ctx, `
		INSERT INTO business_attributes (business_id, source, key, label, value, raw)
		VALUES ($1, 'addisbiz', 'addisbiz.service-area', 'Service Area', 'Nationwide', '{}')`,
		businessID)
	require.NoError(t, err)
	_, err = testPool.Exec(ctx, `
		INSERT INTO business_categories (business_id, source, sector_slug, category_slug, sector_label, category_label)
		VALUES ($1, 'addisbiz', 'space-mining', 'asteroids', 'Space Mining', 'Asteroids')`,
		businessID)
	require.NoError(t, err)

	detail, err := store.Company(ctx, businessID)
	require.NoError(t, err)
	require.Len(t, detail.Attributes, 2)
	assert.Equal(t, "addisbiz.service-area", detail.Attributes[0].Key)
	assert.Equal(t, "Nationwide", detail.Attributes[0].Value)

	require.Len(t, detail.Categories, 1)
	assert.Nil(t, detail.Categories[0].SectorID, "unmapped categories expose a null sector")
}
```

Use the file's existing business-seeding helper; if none exists, insert the minimum `businesses` row used by other tests. Update `TestNewCompanyDetailMarshalsEmptyCollectionsAsArrays` to include `"attributes"`.

- [ ] **Step 2: Run it to verify it fails**

Run: `cd server && go test ./internal/admin -run TestStoreCompanyCapturedAttributes -count=1`
Expected: FAIL — `detail.Attributes` undefined.

- [ ] **Step 3: Implement the store changes**

- Add `CompanyAttribute{Source, Key, Label, Value string; Raw json.RawMessage; SourceRecordID *int64}` and `Attributes []CompanyAttribute` on `CompanyDetail`.
- Query:

```sql
SELECT source, key, label, value, raw, source_record_id
FROM business_attributes
WHERE business_id = $1
ORDER BY key
```

- Categories query gains `sector_id`; scan into `pgtype.UUID` and set `SectorID *uuid.UUID` only when valid.
- `newCompanyDetail` initializes `Attributes: []CompanyAttribute{}`.

- [ ] **Step 4: Run the admin store tests**

Run: `cd server && go test ./internal/admin -count=1`
Expected: PASS.

- [ ] **Step 5: Update the admin UI**

In `admin/src/lib/types.ts` add:

```ts
export type CompanyCategory = {
  source: string;
  sector_slug: string;
  sector_id?: string;
  sector_label: string;
  category_slug: string;
  category_label: string;
};

export type CompanyAttribute = {
  source: string;
  key: string;
  label: string;
  value: string;
  raw: Record<string, unknown>;
  source_record_id?: number;
};
```

Add `attributes: CompanyAttribute[]` to the company detail type. In the company page, add a `Section title="Captured attributes"` after Categories: render `label` (fallback `key`) and `value` in `<div className="whitespace-pre-wrap">`, plus a `<details>` with `JSON.stringify(attribute.raw, null, 2)`. In the Categories section, append ` · unmapped` when `sector_id` is absent and use `${source}-${sector_slug}-${category_slug}` as the key.

- [ ] **Step 6: Type-check the admin app**

Run: `cd admin && npm run lint` (or `npx tsc --noEmit` if no lint script)
Expected: exit 0.

- [ ] **Step 7: Commit**

```bash
git add server/internal/admin admin/src
git commit -m "feat(admin): show captured attributes and unmapped sectors"
```

---

### Task 7: Live test, docs, and full verification

**Files:**
- Modify: `server/tests/live/addisbiz_live_test.go`
- Modify: `README.md` (AddisBiz detail-data paragraph)
- Modify: `docs/runbooks/admin-dashboard.md` (or `docs/runbooks/deployment.md` if crawler operations live there)

**Interfaces:**
- Consumes: everything above.

- [ ] **Step 1: Extend the live test**

In `TestAddisBizLivePages`, after the existing REVAX/AARAN assertions, add for the multi-category sample:

```go
require.NotEmpty(t, rec.Categories, "a detail page must yield at least one category pair")
require.NotEmpty(t, rec.Attributes, "a detail page must yield captured attributes")
```

Use a listing known to be multi-category (e.g. `42239-revaxaddis-trading-plc`) and assert `len(rec.Categories) > 1`.

- [ ] **Step 2: Update the README**

Replace the sentence describing AddisBiz extraction with one that states: all category pairs, short/long descriptions, the company-details table (trade name, business type, employees, establishment year, manager, address, verified date, logo), and that they are stored in `business_attributes` with the payload as the source of truth. Mention the canonical `sectors` dimension and that unmapped sectors stay null.

- [ ] **Step 3: Update the runbook**

Add to the AddisBiz operations section:

- Enrichment requires a **full re-crawl**; existing records keep only the fields captured before this change until re-fetched.
- After adding a sector alias, run the re-resolution SQL from the design (`UPDATE business_categories ... FROM sector_aliases ... WHERE sector_id IS NULL`).

- [ ] **Step 4: Run the full verification**

```bash
cd server && gofmt -l .
cd server && go test ./... -count=1
cd server && make lint
cd admin && npm run lint
```

Expected: no gofmt output, all Go tests pass, lint clean.

- [ ] **Step 5: Commit**

```bash
git add server/tests/live README.md docs/runbooks
git commit -m "docs: document capture-complete ingestion and re-crawl"
```

---

## Self-Review Notes

- Spec §6.1 types → Task 2. §6.2 categories → Task 2; descriptions/details/logo/links/address → Task 3. §6.3 schema → Task 1. §6.4 publisher/merge → Task 4. §6.5 matching → Task 5. §6.6 admin → Task 6. §6.7 operations → Task 7.
- Non-goals requiring no task: no public API, no profile promotion, no taxonomy mapping, no image mirroring, no raw HTML archive.
- The `sector_incomplete` name in the spec is `category_incomplete` in the plan; the plan's name is authoritative.
