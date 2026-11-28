# Design: Capture-Complete AddisBiz Ingestion

**Date:** 2026-11-28  
**Status:** Draft for approval  
**Feature area:** AddisBiz detail extraction, category model, captured company attributes  
**Approach chosen:** Stable sector dimension (B), with a capture-first attribute layer; curation and canonical promotion deferred.

---

## 1. Summary

The AddisBiz detail page publishes far more company information than Hubel currently
keeps. We extract a name, phones, a city, a website, and one category pair from the
breadcrumb trail. Everything else — the full category list, both descriptions, the
company-details table, the logo, employee range, establishment year, legal name in
Amharic, and the street address — is visible on the page and thrown away.

This design makes AddisBiz ingestion **capture-complete**:

1. Every company field the page exposes is extracted and stored, even when we have no
   use for it yet and no canonical home for it.
2. All sector → subcategory pairs are stored, not just the breadcrumb's last two.
3. Categories attach to a small canonical sector dimension with stable IDs, so a future
   company graph can join on sectors without depending on scraped labels.
4. Captured fields are queryable through a generic `business_attributes` projection,
   while the full normalized record remains the source of truth.
5. Nothing is curated, merged, mapped, or promoted to a public profile in this version.
   Cleaning and taxonomy decisions happen later, against data we already hold.

The immediate use is operational: an admin can see everything a listing said. The
strategic use is a sector graph: shared sector suggests a relationship, complementary
sector suggests an outreach opportunity.

---

## 2. Status and intent

**Why now.** A crawl is expensive and is the only moment the source data is available.
Every field dropped today has to be re-crawled to recover later. The sector/category
model is also the join key for the planned inter-company graph, so it needs stable IDs
before graph work starts.

**Why capture-first.** The source is dirty: labels drift, sectors overlap, names are
uppercase, the same subcategory slug appears under different sectors, and free-text
fields mix Amharic and English. Deciding canonical meaning now would bake guesses into
the crawler. Storing the raw observation now lets later tooling (SQL, scripts, a
knowledge-graph pipeline, or an LLM pass) clean it without another crawl.

**What success looks like.**

- A re-crawled listing stores all of its category pairs, both descriptions, and every
  row of its company-details table.
- A business in Hospitality *and* Shopping has both pairs stored, linked to both
  canonical sectors.
- An operator can inspect every captured field for a company in the admin dashboard
  without opening the source payload JSON.
- An unmapped or newly invented sector does not lose the listing; the raw label and
  slug are kept and the canonical link is left null for later mapping.
- Existing identity matching, conflict handling, provenance, and crawl mechanics keep
  working; nothing is written twice on an unchanged payload.

---

## 3. Goals and non-goals

### Goals

1. **Complete detail capture.** Extract and persist all company information present on
   an AddisBiz detail page: categories, short and long descriptions, logo, the full
   details table, contact links, and social links.
2. **All categories.** Parse the full "listed in the following categories" block; keep
   every sector → subcategory pair, its path, labels, slugs, and hrefs.
3. **Stable sectors.** Add a canonical `sectors` dimension (20 rows) with source alias
   mapping, and link stored category rows to it.
4. **Queryable capture.** Add a generic `business_attributes` table holding every
   captured key/value, replaced per source on republish.
5. **Fix known losses.** Capture the street address that AddisBiz puts in
   `PostalAddress.description` and in the visible "Address" row.
6. **Admin visibility.** Show all categories and all captured attributes on the company
   detail page.
7. **Preserve provenance.** Keep the complete normalized record in
   `business_source_records.payload`; attributes are a projection, not the only copy.

### Non-goals (this version)

- Mapping the ~738 subcategories to a Hubel taxonomy.
- A public browse/filter surface, search facets, or Typesense schema changes.
- Promoting descriptions, logo, employees, year, or business type to canonical
  `businesses` columns or to `profiles`.
- Filling or publishing owner profiles with scraped content.
- Declared business interests ("sectors they might be interested in") — a separate
  future table keyed to `sectors.id`.
- Building graph edges, a graph database, or a recommendation surface.
- Mirroring images; we store URLs only.
- Archiving raw HTML. We store all company fields, not page chrome.
- Reclassifying listings (e.g. restaurants filed under Hotels).
- Merging duplicate sector labels across sources beyond the alias seed.

---

## 4. What the source publishes

Evidence from live detail pages (AARAN Hotel, Covenant Ethiopia Tours, Engocha
Technologies, REVAXADDIS Trading PLC):

| Page element | Today | Content |
|---|---|---|
| `script[type="application/ld+json"]` | stored in `Raw` | `LocalBusiness` name, telephone, fax, postal address (street sometimes in `address.description`) |
| `.shortdescription` | dropped | one-paragraph summary (paid listings) |
| `.longdescription` | dropped | multi-paragraph, may contain HTML headings/lists (paid listings) |
| `.listedin` | dropped (breadcrumb only) | `<ol>` of one `<li>` per category pair; each `<li>` holds sector link and subcategory link |
| breadcrumb | stored, last two used | current primary path only |
| `.businesslogo` / `og:image` | dropped | logo URL |
| `table.businessdetails` | dropped except phones | Trade Name, Business Name (English + Amharic), Business Type, Mobile 1..N, Telephone, Fax, Website, Address, Location, Number of Employees, General Manager, Establishment Year, Verified on |
| contact/company links | website only | tel:, mailto:, website, social links |

Examples of multi-category reality:

- REVAXADDIS: 8 pairs across Business & Professional Services, Construction,
  Importers, and more. `electro-mechanical-works` appears under two different sectors.
- Engocha Technologies: 5 pairs, all under Information Technology.
- Covenant Ethiopia Tours: 3 pairs under Tour / Travel / Car Rental.

The last example proves the current uniqueness assumption is wrong: one business +
one source + one `category_slug` is not unique.

---

## 5. Approaches

### 5.1 Category model

**A. Source labels only.** Store all pairs with raw labels/slugs; fix the unique key.
Cheap, but graph edges depend on mutable scraped strings, and the same slug under two
sectors is ambiguous.

**B. Stable sector dimension now (chosen).** A canonical `sectors` table holds the 20
top-level sectors with stable UUIDs; source category rows carry both the raw labels and
a nullable `sector_id`. Subcategories stay as source labels. Small mapping effort (20
rows), stable graph keys, and the raw observation survives.

**C. Full taxonomy now.** Map all sectors and subcategories into one Hubel taxonomy and
make owners choose from it. Cleanest long-term, but a large curation project with a
high error rate, and premature before onboarding exists.

### 5.2 Capture model

**A. Payload only.** Extend the normalized record and rely on
`business_source_records.payload` JSONB. Zero new tables, but every future consumer
must know the JSON shape, and cross-company queries are awkward.

**B. Payload + generic attributes projection (chosen).** Payload remains the complete
source of truth. A `business_attributes` table stores each captured key/value once per
source, queryable with ordinary SQL. This is the direct answer to "store everything and
clean it later": nothing is lost, and later tools get a flat, stable projection.

**C. Typed canonical columns now.** Add `description`, `logo_url`, `employee_range`,
etc. to `businesses` with authority rules. Good for a public profile, but forces
semantic decisions and only covers fields we thought of today.

### 5.3 Why not both A and C

The payload already guarantees completeness. Typed columns add curation without adding
capture, and every added column needs authority, conflict, provenance, API, and UI
decisions. We defer them until a screen actually needs them.

---

## 6. Design

### 6.1 Record shape

`ingest.Record` grows three capture fields:

```go
type Record struct {
    // existing fields kept, including Sector/Category/SectorSlug/CategorySlug
    Categories []Category // every pair, document order
    Attributes []Attribute
    Descriptions Descriptions
    // Raw stays map[string]any
}

type Category struct {
    SectorLabel   string
    CategoryLabel string
    SectorSlug    string
    CategorySlug  string
    Path          []CategoryLink // full path, even if deeper than two levels
}

type CategoryLink struct {
    Label string
    Slug  string
    URL   string
}

type Attribute struct {
    Key   string         // stable slug, e.g. "employee_range"
    Label string         // raw label, e.g. "Number of Employees"
    Value string         // display text
    Raw   map[string]any // hrefs, html, tel targets, etc.
}

type Descriptions struct {
    Short     string // plain text
    Long      string // plain text
    ShortHTML string
    LongHTML  string
}
```

The existing single `Sector`/`Category`/slugs remain populated with the **first**
category pair for backward compatibility with matching and search. They are derived,
never the only copy.

**Projection contract.** `Attributes` is the complete, flat projection of everything
captured, and every attribute becomes one `business_attributes` row. There is no
separate storage path for logo, descriptions, or links:

| Captured thing | Attribute key | `value` | `raw` |
|---|---|---|---|
| Short description | `description_short` | plain text | `{"html": "..."}` |
| Long description | `description_long` | plain text | `{"html": "..."}` |
| Logo | `logo_url` | URL | `{}` |
| Each details-table row | normalized key (see 6.2) | cell text | `{"href": "...", "label": "..."}` |
| All page links | `links` | empty | `{"items": [{"kind": "...", "href": "...", "text": "..."}]}` |

Details-table rows are projected even when they duplicate canonical data
(`mobile_1`, `telephone`, `website`, `street_address`, `location`). The duplication is
intentional: `business_attributes` is the "what the page said" record, and the typed
tables are the current interpretation. `Descriptions` exists for typed access in the
publisher and parser; it is not a second storage path.

### 6.2 Parser: detail page

Extraction order and fallbacks:

1. **Categories.** Parse every `li` inside the `.listedin` block, in document order.
   Each `li` yields the ordered anchors: sector link, subcategory link, and any deeper
   link. Slugs come from href path segments below `/business-directory/`; labels come
   from anchor text. Deduplicate identical `(sector_slug, category_slug)` pairs.
   Fallback when `.listedin` is absent: use the breadcrumb path. If only one path
   segment is present, store it as a sector-only pair (`category_slug = sector_slug`,
   `category_label = sector_label`) and flag the record `category_incomplete`.
2. **Descriptions.** `.shortdescription` and `.longdescription` inner HTML, plus their
   plain text after entity decoding and whitespace collapse. Empty is allowed. No
   sanitization at capture time; rendering sanitizes.
3. **Details table.** Every `<tr>` in `table.businessdetails`: first cell's text is the
   label, second cell's text is the value, and any `href`/`tel` is kept in `Raw`.
   Known labels map to stable keys:

   | Raw label | Key |
   |---|---|
   | Trade Name | `trade_name` |
   | Business Name | `business_name` |
   | Business Type | `business_type` |
   | Address | `street_address` |
   | Location | `location` |
   | Number of Employees | `employee_range` |
   | General Manager | `general_manager` |
   | Establishment Year | `establishment_year` |
   | Verified on | `verified_on` |
   | Website | `website` |
   | Mobile N / Telephone / Fax | `mobile_N` / `telephone` / `fax` |

   All of these rows are also emitted as attributes. Labels ending in a number
   (`Mobile 1:`, `Mobile 2:`) normalize to `mobile_1`, `mobile_2`, etc. Unknown labels
   are kept under `addisbiz.<slugified-label>` so new source fields survive
   automatically.
4. **Logo.** `.businesslogo[src]`, falling back to `og:image`, absolute-resolved and
   accepted only for `http(s)`.
5. **Links.** Every anchor in the detail article, classified: `tel`, `mailto`,
   `website`, `social`, `other`. Kept in `Raw["links"]` as
   `[{kind, href, text}]`. The canonical website behavior is unchanged.
6. **Street address.** Read `PostalAddress.description` from JSON-LD and the visible
   `Address` row, in that order, into `Address.Street`. `Location` still supplies
   city/region/country. `joinAddress` already puts street first.
7. **JSON-LD and visible phones.** Unchanged, still captured in `Raw`.

Everything is also copied into a single `Raw["page"]` object with the raw labels and
hrefs used, so the payload alone explains what was seen.

### 6.3 Schema

#### `sectors` (new)

| Column | Type | Notes |
|---|---|---|
| `id` | UUID PK | `gen_random_uuid()` |
| `slug` | TEXT NOT NULL UNIQUE | canonical slug |
| `label` | TEXT NOT NULL | canonical display label |
| `created_at` | TIMESTAMPTZ NOT NULL DEFAULT NOW() | |

#### `sector_aliases` (new)

| Column | Type | Notes |
|---|---|---|
| `source` | TEXT NOT NULL REFERENCES `source_registry(source)` | |
| `alias_slug` | TEXT NOT NULL | slug as the source publishes it |
| `sector_id` | UUID NOT NULL REFERENCES `sectors(id)` ON DELETE CASCADE | |
| PRIMARY KEY | `(source, alias_slug)` | |

The migration seeds the 20 current AddisBiz sectors and one alias per sector with
`source = 'addisbiz'` and `alias_slug = sectors.slug`. Canonical `slug` and `label` are
the source values verbatim (curated renaming can come later without changing the ID);
the alias exists to absorb future drift and other sources.

Seed list (slug — label):

| Slug | Label |
|---|---|
| `exporters` | Exporters |
| `tour-travel-car-rental` | Tour / Travel / Car Rental |
| `importers` | Importers |
| `construction` | Construction, Engineering & Real Estate |
| `foreign-suppliers-to-ethiopia` | Foreign Suppliers to Ethiopia |
| `government-and-other-organizations` | Government and Other Organizations |
| `associations-ngos` | Associations & NGOs |
| `education-university-school-training` | Education / University, School & Training |
| `automotive` | Automotive |
| `family-community` | Family, Recreation & Community |
| `information-technology` | Information Technology |
| `advertising-promotion` | Advertising, Promotion, Media & Entertainment |
| `food-beverages` | Food & Beverages |
| `business-professional-services` | Business & Professional Services |
| `agriculture` | Agriculture |
| `transport` | Transport |
| `hospitality` | Hospitality |
| `shopping` | Shopping |
| `health` | Health |
| `manufacturing-industry` | Manufacturing & Industry |

The migration backfills `business_categories.sector_id` for existing rows by joining
`sector_aliases` on `(source, sector_slug)`. Because every existing row is a single-
category AddisBiz row, this is complete for current data.

#### `business_categories` (altered)

- Add `sector_id UUID REFERENCES sectors(id)` (nullable).
- Drop `UNIQUE (business_id, source, category_slug)`.
- Add `UNIQUE (business_id, source, sector_slug, category_slug)`.
- Add index on `sector_id`.
- Existing rows are safe: v1 stored at most one pair per business/source.

#### `business_attributes` (new)

| Column | Type | Notes |
|---|---|---|
| `id` | UUID PK | |
| `business_id` | UUID NOT NULL REFERENCES `businesses(id)` ON DELETE CASCADE | |
| `source` | TEXT NOT NULL | |
| `key` | TEXT NOT NULL | stable key, e.g. `employee_range` |
| `label` | TEXT NOT NULL DEFAULT '' | raw source label |
| `value` | TEXT NOT NULL DEFAULT '' | display text |
| `raw` | JSONB NOT NULL DEFAULT '{}' | href, html, tel target, etc. |
| `source_record_id` | BIGINT REFERENCES `business_source_records(id) ON DELETE SET NULL` | |
| `created_at`, `updated_at` | TIMESTAMPTZ NOT NULL DEFAULT NOW() | |
| UNIQUE | `(business_id, source, key)` | |

Attributes are source-owned and replaced wholesale on each publish, exactly like
phones: `DELETE WHERE business_id = ? AND source = ?` then insert the record's list.

`business_merges` handling: when categories move to the survivor, attributes move the
same way, with `ON CONFLICT (business_id, source, key)` keeping the survivor's value
and its earliest `created_at`.

### 6.4 Publisher

- Load the sector alias map once in `publish.New` (`source → alias_slug → sector_id`).
  It is immutable for the process; a newly mapped sector takes effect on restart, which
  is acceptable for an operator-driven crawl.
- `replaceCategories` writes one row per record category. `sector_id` is resolved from
  the record's `(source, sector_slug)`; a miss stores `NULL` and logs a warning. The
  raw slugs/labels are always written.
- A NULL `sector_id` is recoverable without a re-crawl. When an operator adds an alias
  (or a sector is added to the seed), they run the documented re-resolution statement:

  ```sql
  UPDATE business_categories bc
  SET sector_id = sa.sector_id
  FROM sector_aliases sa
  WHERE bc.sector_id IS NULL
    AND sa.source = bc.source
    AND sa.alias_slug = bc.sector_slug;
  ```

  This is an operator SQL step in the runbook in v1; no admin action or automatic
  remap is added.
- The category `path` and per-link hrefs are payload-only. They stay in
  `Record.Categories[].Path` and therefore in `business_source_records.payload`; the
  `business_categories` projection stores only the pair, its labels, and slugs. No
  extra columns are added for paths or URLs.
- `replaceAttributes` writes every attribute, sets `source_record_id`, and runs in
  create, link, and republish paths alongside `replaceCategories`.
- Merge: `mergeCategories` gains `sector_id` and the new conflict target;
  `mergeAttributes` is added.
- Field authority, conflicts, quality flags, and provenance are unchanged, except that
  the address candidate can now include a street line.
- A new quality flag `category_incomplete` is added when no pair could be formed. It is
  record-level only and recomputed like other flags.

### 6.5 Identity matching

`same_category` currently checks one slug. With multiple categories it becomes "shares
any category slug with the record". Pass `text[]` instead of `text` in
`FindPhoneCandidates`, `FindDomainCandidates`, and `FindNameCandidates`, and use
`EXISTS (... = ANY(@category_slugs::text[]))`. When the record has no categories, the
array is empty and the signal contributes nothing, as today. Score weight is unchanged.

### 6.6 Admin

- Company detail: categories section already renders a list; add the sector label and
  mark rows whose `sector_id` is null as "unmapped".
- New "Captured attributes" section: key/label, value, source, and an expandable raw
  JSON. Descriptions render as pre-wrapped text, never as HTML.
- Source records section already shows the full payload; no change needed.
- `CompanyDetail` gains `Attributes []CompanyAttribute`.

### 6.7 Operations

The payload shape changes, so every AddisBiz record's hash changes. Existing records are
enriched only after they are fetched again. Enrichment therefore requires an explicit
**full re-crawl**: start a new AddisBiz run from the admin dashboard. There is no
backfill from old payloads because the old payloads never contained the missing fields.
Document this in the AddisBiz runbook.

---

## 7. Edge cases and data dirt

| Case | Handling |
|---|---|
| Same category slug under two sectors | Both rows stored; unique key includes sector slug; sector IDs differ. |
| Duplicate pairs in `.listedin` | Deduplicated by `(sector_slug, category_slug)` before insert. |
| Categories block missing | Breadcrumb fallback; one pair if possible; `category_incomplete` otherwise. |
| Sector not in the alias map | Category row stored with `sector_id = NULL`, raw labels kept, warning logged. No auto-creation. |
| Descriptions contain HTML | Stored as-is in payload/`raw`; plain text in `value`; sanitize at render. |
| Very long descriptions | No truncation. TEXT/JSONB handle them; payload size is acceptable for ~80k rows. |
| Details table missing | All other capture still runs; no error. |
| Duplicate labels in the table (rare) | `key` gets a numeric suffix; the raw label is preserved. |
| Amharic / mixed-script values | Stored as published, no transliteration. |
| General manager | Captured as an attribute, visible in admin; never exposed publicly in this version. |
| Logo hotlinking | URL stored only; no download/mirroring. |
| Listing removed after capture | Unchanged v1 behavior: no deletion tracking; the stored record remains. |

---

## 8. Constraints and consequences

- Requires a new migration (`010_capture_complete.sql`), sqlc regeneration, and updates
  to `migrations_shared_test.go`'s table list.
- Every AddisBiz record re-indexes in Typesense after a full re-crawl because its
  payload hash changes. This is expected, not drift.
- `business_attributes` adds roughly 10–20 rows per directory business (≈1–2M rows at
  full coverage). Indexed by `(business_id, source, key)`, this is small for Postgres.
- The crawler remains polite: no extra HTTP requests. Everything is extracted from the
  detail page already being fetched.
- The design deliberately leaves canonical meaning unsettled. Later cleaning work will
  read `business_attributes` and `business_source_records.payload`, not re-crawl.

---

## 9. What is left to the builder

- Exact goquery selectors and fallbacks per field, with fixtures for each variant.
- Attribute-key normalization details (slugging, numeric suffixes, HTML stripping) and
  which labels count as known.
- Whether to capture the `<title>`/meta description as attributes (recommended: no —
  they are derived).
- Admin layout for attributes and the raw-JSON disclosure.
- Transaction ordering and any sqlc query shapes consistent with existing patterns.
- Test coverage: parser fixtures, publisher integration, migration schema test, admin
  store test, and a live opt-in test asserting the four sampled listings.

---

## 10. Decisions made in this design (review these)

1. **Capture-complete over canonical.** Store every company field now; decide meaning
   later. Payload is the source of truth; attributes are a queryable projection.
2. **Stable sector IDs now (approach B).** Twenty canonical sectors with source
   aliases; subcategories remain source labels.
3. **All categories are equal.** The first pair also fills the legacy single-category
   fields; nothing is designated primary beyond document order.
4. **Declared interests are separate and deferred.** They will be a new table keyed to
   `sectors.id`, never mixed into operating categories.
5. **Generic attributes, not typed columns.** No new canonical business/profile fields
   in this version. Every captured item — including descriptions, logo, links, and
   duplicated contact rows — is projected into `business_attributes`.
6. **Unknown fields survive.** Unknown details-table labels are stored under a
   namespaced key instead of being dropped.
7. **Unmapped sectors never block a publish.** Store raw, leave `sector_id` null, warn;
   no automatic sector creation. The migration backfills current rows, and a documented
   operator SQL re-resolves nulls when an alias is added.
8. **Category paths and hrefs are payload-only.** The category table keeps the pair and
   its labels; the full path stays in the source record.
8. **Street address fix included.** It is a known loss with an existing canonical home.
9. **Matching uses any shared category.** A small correction required by multi-category
   data.
10. **Full re-crawl is the enrichment mechanism,** documented as an operator step.
11. **Raw HTML is still not archived.** "Everything about the company" is captured;
    page chrome is not.
12. **No public exposure yet.** Descriptions and attributes are admin-visible only.
13. **The attribute contract is fixed at capture time.** Keys are stable; unknown
    source labels become `addisbiz.*` keys, so new fields never require a schema change.
