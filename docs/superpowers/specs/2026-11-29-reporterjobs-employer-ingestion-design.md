# Design: Ethiopian Reporter Jobs Employer Ingestion (`reporterjobs`)

**Date:** 2026-11-29
**Correction:** the `trade_name` reorder described below was reverted while
adding the ethiojobs source. eTrade now ranks below the directories for
`trade_name` so a directory's legal-form suffix survives; see the ethiojobs
design §8.5.
**Status:** Draft for approval
**Feature area:** Business acquisition, third page source, contact capture
**Approach chosen:** A — sitemap-first `PageSource`, plus a small generic
non-HTML content-type capability in the page-crawl driver.

---

## 1. Intent

Hubel should add the companies published on
`https://www.ethiopianreporterjobs.com/companies/` to its business registry.
The site is an Ethiopian jobs portal, and its company profiles are
employer-maintained records: current address, website, email, phone, industry,
employee range, employer type, logo, and a long company description.

The main reason for this source is **more companies**. It also fills contact
gaps that AddisBiz and eTrade often leave: email addresses, websites, social
links, recent addresses, and full descriptions.

The full description matters beyond the public profile: it is raw knowledge-base
material. It must be stored whole, not truncated into a summary.

**Who this is for:** people discovering businesses on Hubel, businesses claiming
their profile, and downstream knowledge/outreach tooling that needs the
published company narrative.

---

## 2. What we measured (2026-11-29)

| Property | Finding |
|---|---|
| Platform | WordPress + WP JobSearch (Careerfy theme). |
| Company list | `/companies/`, 24 cards per page, 200 pagination links. Pagination is JavaScript/AJAX; `/companies/page/2/` serves page 1 again. |
| Complete URL list | `sitemap_index.xml` links 25 `employer-sitemap*.xml` files containing **4,832 published company URLs** (200 each, last one 32). |
| Employer accounts | The list page reports 7,055 employers, but only 4,832 have public sitemap profiles. Unpublished accounts are not reachable. |
| Detail URL | `https://www.ethiopianreporterjobs.com/company/{slug}/`. The slug may or may not begin with a numeric id (`130270-2000-habesha-cultural-restaurant`, `3my-dg-the-stardust-buzz`). |
| Detail rendering | Server-rendered HTML. No company JSON-LD. |
| Detail fields | `h1` name, logo image, address line, website, email, telephone, industry (one or more values), employee range, employer type, social links, and a long "Company Description". Posted-job and view counters also appear but are deliberately not captured (§8.1). |
| Missing data | no TIN, no registration date, no legal form, no structured city/region fields (one free-text address line). |
| Data dirt | sitemap includes obvious spam profiles (`jessicagonzalez...theindexer-click`) and non-Ethiopian employers (`cv-writing-services-uae`). Descriptions are often long AI-assisted prose with pasted HTML. |
| robots.txt | `User-agent: *` allows `/`; AI-training crawler names are disallowed, but `HubelBot` is not one of them. |
| Crawl cost | 1 sitemap index + 25 sitemap files + 4,832 details = **4,858 requests**, about **81 minutes** at the shared 1 request/second pace. |

**“All companies” means all 4,832 published profiles.** The remaining employer
accounts have no public profile URL and are out of scope.

---

## 3. Goals

1. Add a third crawler source, `reporterjobs`, without changing the AddisBiz or
   eTrade crawl contracts. The only authority changes are explicit insertions
   of `reporterjobs`, plus the `trade_name` reorder needed to satisfy the
   requested name ranking (§9.2).
2. Discover every published company through the employer sitemaps; do not
   emulate the site's AJAX pagination.
3. Capture the profile completely: name, logo, address, website, every email,
   every phone, social links, industry values, employee range, employer type,
   and the **whole** company description. Volatile counters are intentionally
   omitted so the payload stays stable.
4. Store the full description in a form a knowledge base can consume: plain
   text, cleaned HTML, and the raw payload.
5. Publish canonical name, address, website, phones, email, and categories
   through the existing publisher.
6. Rank `reporterjobs` **above AddisBiz and below eTrade for name**, with the
   address authority described in §9.2.
7. Store every captured field as a queryable `business_attributes` projection
   and keep the full record in `business_source_records.payload`.
8. Run resumably, politely, and unattended from the existing `crawler serve`
   control plane.
9. Keep the crawl idempotent: an unchanged profile causes no business write and
   no reindex. Volatile page counters are deliberately not part of the hashed
   record (§8.2).

## 4. Non-goals

- Crawling jobs, candidate profiles, CVs, or employer account pages.
- Inventing a TIN, registration date, legal form, or operational status.
- Publishing to owner profiles or merging claimed businesses.
- Mirroring logos; store URLs only.
- Cleaning or rewriting the source description. Capture it whole; downstream
  knowledge tooling decides how to chunk or summarize it.
- Mapping every possible future industry label. Known labels get a canonical
  sector alias; unknown labels keep the raw label and a null canonical link.
- Tracking deletions. A profile that disappears from the sitemap is not closed
  or deleted in Hubel in v1.
- Scheduling. The source is started and stopped from the admin control plane.

## 5. Anti-goals

- Emulating WP JobSearch AJAX pagination with cookies/nonces for 200 pages.
- Dropping a profile because it is spammy, foreign, or incomplete. Capture all
  published profiles and flag the gaps.
- Truncating the description to a short excerpt.
- Letting a directory row overwrite an owner, manual, or eTrade name.
- Re-fetching the whole sitemap tree on every restart.
- Writing an email that a source never published.
- Treating "Direct Employer" as a legal business type.

---

## 6. Approaches considered

### A. Sitemap-first `PageSource` (chosen)

Seed the sitemap index. Parse it to the 25 employer sitemaps, parse each to
company URLs, then parse each company page. The existing `pagecrawl` driver owns
fetching, retries, queuing, publishing, and resume.

- **Pros:** complete published URL list, 26 cheap discovery requests, resilient
  to layout/pagination changes, no cookies or nonces, resumable with the
  existing work queue.
- **Cost:** the driver currently accepts only `text/html`, so it needs a small
  source-declared content-type capability for sitemap XML.

### B. AJAX pagination adapter

Replay the site's `jobsearch_employer_pagenation_ajax` calls for pages 1–200.

- **Pros:** no driver change.
- **Cons:** requires the site's nonce/cookie/session behavior, returns HTML
  fragments rather than full pages, breaks when the plugin changes, and still
  discovers roughly the same 4,800 companies. Rejected.

### C. Custom source that fetches sitemaps itself

Write a source outside `pagecrawl` that fetches sitemap XML, then delegates
details to a second driver.

- **Pros:** no shared driver change.
- **Cons:** duplicates fetch pacing, retry, run/work persistence, and resume
  logic; two stores of truth for the same crawl. Rejected.

**Chosen: A.** It is the only approach that keeps one crawl loop and uses the
source's own stable discovery surface. The driver change is small, optional, and
reusable by any future sitemap-backed source.

---

## 7. Architecture and crawl flow

```
crawler serve --source reporterjobs
        │
        ▼
pagecrawl driver (unchanged queue/retry/publish/resume)
        │
        ▼
reporterjobs PageSource
  sitemap index ──► employer-sitemap1..25 ──► company detail pages
        │
        ▼
shared Fetcher ─► shared Publisher ─► businesses / phones / email /
                                     categories / attributes / provenance
```

Work items:

| Kind | URL | External key | Depth |
|---|---|---|---|
| `sitemap` | `https://www.ethiopianreporterjobs.com/sitemap_index.xml` | `index` | 0 |
| `sitemap` | each `employer-sitemapN.xml` | file name | 1 |
| `detail` | each `/company/{slug}/` | `{slug}` | 2 |

- The sitemap parser accepts both `<sitemapindex>` and `<urlset>`.
- From the index, keep only sitemap locations whose path contains
  `employer-sitemap`. Ignore post/job/page sitemaps.
- From an employer sitemap, keep only same-host `/company/{slug}/` URLs. Dedupe
  by slug.
- `detail` work is the only kind that publishes a record. Sitemap work only
  produces next items.
- Default `CRAWLER_MAX_DEPTH=6` already permits depth 2.

### 7.1 Driver content-type capability

Add an optional interface in `server/internal/ingest/source.go`:

```go
// ContentTypeAcceptor is an optional PageSource capability. A source that
// returns non-HTML work items declares which content types it accepts per
// work kind. Sources that do not implement it keep the HTML-only default.
type ContentTypeAcceptor interface {
    Accepts(kind, contentType string) bool
}
```

`pagecrawl` uses it in both the live loop and the dry run:

```go
func (c *crawler) accepts(kind, contentType string) bool {
    if acceptor, ok := c.driver.ps.(ingest.ContentTypeAcceptor); ok {
        return acceptor.Accepts(kind, contentType)
    }
    return isHTML(contentType)
}
```

`reporterjobs` accepts:

- `detail` → `text/html`
- `sitemap` → `text/xml`, `application/xml`, `application/xhtml+xml`

Everything else is rejected with the existing "unexpected content type" outcome.
This keeps the HTML-only behavior for AddisBiz and every future source that does
not opt in.

---

## 8. Data capture and canonical mapping

### 8.1 Record shape

Reuse `ingest.Record`. Add one field:

```go
// Appended last and omitted when empty so existing sources' JSON payloads, and
// therefore their stored payload hashes, stay byte-identical.
//
// Emails is every published company email, in source order. The canonical
// contact email is selected separately (§9.3).
Emails []string `json:"Emails,omitempty"`
```

Phones already support multiple values and kinds. Website and address already
exist. Everything else is an attribute plus raw payload.

**Payload-hash stability is a hard requirement.** `Publish` hashes the whole
`Record`. The adapter therefore includes only stable profile data. It does not
capture `Posted Jobs` or `Viewed` counters, page chrome, fetch timestamps, or
sitemap `lastmod` values. A profile whose company data did not change must
produce the same JSON bytes on every crawl. A regression test asserts that a
pre-existing `Record` payload is unchanged when `Emails` is nil.

### 8.2 Field map

| Source element | Record / canonical | Attribute key(s) | Notes |
|---|---|---|---|
| `h1` name | `Name` | `business_name` | Also canonical `registered_name` and `trade_name` via directory authority. |
| Logo `img[src]` | — | `logo_url` | Absolute URL. Default `bb-1.png` placeholder still stored, flagged `placeholder_logo`. |
| Address line | `Address.Street/City/Country` | `address_raw` | Full line preserved in `address_raw`. Parse city/country where confident; otherwise street is the full line. |
| Website link | `Website` | `website` | Absolute http(s) only. Also captured in `links`. |
| Email links/labels | `Emails` | `email`, `email_2`, … | Every valid company address, source order. Canonical `contact_email` = first non-placeholder. |
| Telephone text/`tel:` links | `Phones` | `telephone` | Every valid company number with kind. |
| Social links | — | `links` (`kind=social`) | Facebook, X/Twitter, LinkedIn, Instagram, YouTube, TikTok, Telegram. |
| Industry `<small>` values | `Categories` | `industry`, `industry_2`, … | One category per value; first also fills legacy `Sector`/`Category`. |
| Number of Employees | — | `employee_range` | Raw range, e.g. `51-100`. |
| Type of Employer | — | `employer_type` | Raw label. Not mapped to `business_type`. |
| Long description | `Descriptions.Long` + `LongHTML` | `description_long` | Whole text and cleaned HTML. No truncation. |
| Profile links | — | `links` | Internal, website, social, `mailto:`, `tel:` links inside the profile header and description only. |
| Capture gaps | — | `capture_flags` | JSON array of source-specific completeness flags: `missing_description`, `outside_ethiopia`, `placeholder_logo`, `industry_missing`. |
| Profile slug / numeric id | `SourceKey` | `source_profile_id` | Key is the full slug; numeric prefix stored separately when present. |

**Contact extraction scope is the company profile, not the portal.** Selectors
must stay inside `figure.jobsearch-jobdetail-list` and `.jobsearch-description`.
The global site header and footer publish the portal's own
`support@ethiopianreporterjobs.com`, `+251116616179`, and `+251116616185`; those
must never become a company contact. The `links` attribute is scoped the same
way, so page chrome and navigation do not bloat every payload or change its
hash.

`Posted Jobs` and `Viewed` are intentionally **not captured**: they change
independently of the company and would make every crawl look changed.

**Email canonical choice:** the profile-header email wins. If the header has
none, use the first valid email from the description's "Contact Information"
block. All valid emails are kept, even when the canonical one is a personal
address. Portal support addresses and known placeholders
(`no-reply@domain.com`, `email@example.com`) are excluded from the canonical
choice but remain in the attribute list.

### 8.3 Description for the knowledge base

The adapter stores the whole description three ways:

1. `Descriptions.Long` — whitespace-collapsed plain text.
2. `Descriptions.LongHTML` — HTML with `script`, `style`, and `noscript`
   removed, but structure preserved.
3. `business_attributes` row `description_long` — `value` is the plain text,
   `raw.html` is the cleaned HTML.

The complete normalized `Record` (including both description variants and all
attributes) is also in `business_source_records.payload`. A later knowledge-base
job can read either the attribute projection or the payload without another
crawl.

### 8.4 Address parsing

Source examples:

- `Addis Ababa, Ethiopia, Namibia Street Bole Atlas ET`
- `Addis Ababa, Ethiopia, Wello-Sefer Garad Building 3rd and 9th floor, ET`
- `Ethiopia`
- non-Ethiopian or empty

Rules:

1. Trim and drop a trailing standalone `ET`.
2. Find an `Ethiopia` segment case-insensitively; set `Country = Ethiopia`.
3. If the first remaining segment is a recognized Ethiopian city (Addis Ababa,
   Adama, Hawassa, Bahir Dar, Mekelle, Dire Dawa, Gondar, Jimma, Jigjiga,
   Dessie, Bishoftu, and similar), set `City` and use the rest as `Street`.
4. Otherwise set `Street` to the remaining segments joined with `, `.
5. Always keep the original line in `address_raw` and `Raw["address_raw"]`.

The canonical `address` field is `joinAddress(rec.Address)` in the existing
Street, City, Region, Country order. No address is invented.

### 8.5 Categories and industry aliases

Each published industry becomes one `ingest.Category` with the industry label as
both sector and category, a stable slug, and a one-link `Path`. A profile with
two industry values gets two categories.

`reporterjobs` gets `sector_aliases` rows mapping known industry slugs to the
canonical sectors from migration 010. Unknown or newly invented labels remain
stored with a null canonical link; the admin shows them as unmapped.

Known mappings:

| Source industry | Alias slug | Canonical sector |
|---|---|---|
| Advertising and Marketing | `advertising-and-marketing` | `advertising-promotion` |
| Agriculture, Fishing, Forestry | `agriculture-fishing-forestry` | `agriculture` |
| Automotive and Aviation | `automotive-and-aviation` | `automotive` |
| Banking, Microfinance, Insurance | `banking-microfinance-insurance` | `business-professional-services` |
| Construction | `construction` | `construction` |
| Creative Arts, Design & Entertainment | `creative-arts-design-and-entertainment` | `advertising-promotion` |
| Education, Academic | `education-academic` | `education-university-school-training` |
| Energy, Utilities, Environment | `energy-utilities-environment` | `manufacturing-industry` |
| Engineering, Architecture | `engineering-architecture` | `construction` |
| Finance and Economic | `finance-and-economic` | `business-professional-services` |
| Food and Beverage | `food-and-beverage` | `food-beverages` |
| Governmental | `governmental` | `government-and-other-organizations` |
| Health care, Medical | `health-care-medical` | `health` |
| Human resources, Talent Development, Recruiting | `human-resources-talent-development-recruiting` | `business-professional-services` |
| ICT AND Telecommunication | `ict-and-telecommunication` | `information-technology` |
| Legal Services | `legal-services` | `business-professional-services` |
| Manufacturing | `manufacturing` | `manufacturing-industry` |
| Media & Communications | `media-and-communications` | `advertising-promotion` |
| NGO / Non-Profit Associations / Humanitarian | `ngo-non-profit-associations-humanitarian` | `associations-ngos` |
| Pharmaceuticals | `pharmaceuticals` | `health` |
| Real Estate and Rental and Leasing | `real-estate-and-rental-and-leasing` | `construction` |
| Retail, wholesale, FMCG | `retail-wholesale-fmcg` | `shopping` |
| School / University | `school-university` | `education-university-school-training` |
| Security & Law Enforcement | `security-and-law-enforcement` | `government-and-other-organizations` |
| Shipping & Logistics | `shipping-and-logistics` | `transport` |
| Textiles, Clothing, Leather & Fashion | `textiles-clothing-leather-and-fashion` | `manufacturing-industry` |
| Transportation and Warehousing | `transportation-and-warehousing` | `transport` |
| Hospitality & Tourism | `hospitality-and-tourism` | `hospitality` |
| Events & Conferences | `events-and-conferences` | `hospitality` |

### 8.6 Contact completeness

The adapter captures **all** contact information on the profile:

- every phone number, with `mobile`/`office`/`fax`/`other` kind when the label
  tells us, normalized through `identity.NormalizePhone`;
- every valid email, in source order;
- the canonical website plus every external link;
- all social links;
- the full address line and parsed parts;
- the logo URL.

`business_phones` stores multiple rows per source. `business_attributes` stores
the full email and link lists. `contact_email` is the one canonical email.

---

## 9. Authority, trust, and matching

### 9.1 Registry rank

`source_registry.trust_rank = 35`.

- Above `addisbiz` (40), so its primary phone and directory rank win.
- Below `manual` (30) and `etrade` (20), so operator and government data stay
  stronger.
- `owner` (10) always wins in code regardless of the matrix.

### 9.2 Field authority matrix

Proposed additions (lower index wins; owner always wins in code):

| Field | New order |
|---|---|
| `registered_name` | `etrade, owner, manual, reporterjobs, addisbiz` |
| `trade_name` | `owner, etrade, manual, reporterjobs, addisbiz` |
| `address` | `owner, etrade, manual, reporterjobs, addisbiz` |
| `website` | `owner, addisbiz, etrade, manual, reporterjobs` |
| `contact_email` | `owner, manual, reporterjobs` (new field) |

- **Name:** over AddisBiz, under eTrade, as requested. Manual stays above
  directory data. `registered_name` is a pure insertion. `trade_name` needs an
  explicit reorder because the existing list put AddisBiz above eTrade; that
  reorder is the only change to an existing source's relative precedence, and
  it is required to satisfy the requested ranking. Existing authority tests
  must be updated for this one case.
- **Address:** insertion-only, so eTrade's registered address stays above the
  employer profile and only AddisBiz moves below it. This is the conservative
  read. If "recent" should beat eTrade too, the order becomes
  `owner, manual, reporterjobs, etrade, addisbiz` — see §14.
- **Website:** appended last, so reporterjobs fills an empty canonical website
  and never rewrites an existing AddisBiz/eTrade/manual URL. Contact links are
  still fully captured per source.
- **Email:** only `reporterjobs` currently publishes one, so it fills an empty
  canonical field and loses to manual/owner values.
- **Description and industry:** source-owned; stored per source, never
  overwritten by another source's description or category. This is why
  reporterjobs' more accurate industry remains queryable even when AddisBiz
  has a different label.

### 9.3 Publisher changes

1. Add `contact_email` to `fieldAuthority` and `fieldCandidates`.
2. Add `Emails` to `ingest.Record`; choose the first valid, non-placeholder
   address for `contact_email`.
3. Add `Directory bool` to `publish.Config`. Replace the three
   `cfg.Source == "addisbiz"` branches with `cfg.Directory`:
   - directory display-name candidate (`trade_name`),
   - `unverified_directory`/`missing_tin` quality flags,
   - `business_type='other'` / `operational_status='unknown'` seed provenance.
   Set it true for AddisBiz and reporterjobs. This is behavior-preserving for
   AddisBiz.
4. Set `RefreshOwnFields: true` for reporterjobs, so a later crawl can replace
   its own address/name with newer data without an equal-rank review dead end.
   A stronger eTrade/manual/owner value still wins.
5. Validate emails with `net/mail`; skip `no-reply@domain.com` and obvious
   example addresses for the canonical field, but keep them in attributes.
6. Fix the fourth hard-coded directory check in `refreshQualityFlags`:
   `state.DataSource == "addisbiz" && !hasEtrade` becomes
   `isDirectoryDataSource(state.DataSource) && !hasEtrade`, where the helper
   recognizes `addisbiz` and `reporterjobs`. A manual business merely linked by
   reporterjobs must not become `unverified_directory`.
7. Add `contact_email` to `GetBusinessQualityState` and derive
   `missing_email` from it, so a later publish that fills the email clears the
   flag. The adapter does not own the canonical `missing_email` flag.
8. Keep source-specific capture flags out of `businesses.quality_flags`.
   Canonical quality flags are only the ones the publisher can recompute:
   `unverified_directory`, `missing_tin`, `missing_phone`, `missing_address`,
   `missing_website`, `missing_email`. The rest go in the `capture_flags`
   attribute and the source payload, avoiding permanently stale flags.

### 9.4 Matching

No new identity rules. The record has name, address, website, and phones, so the
existing exact-phone, exact-domain, and trigram name matching apply. It has no
TIN, so TIN matching is inert. The `reporterjobs` source record is the identity
anchor after first publish.

---

## 10. Data quality and flags

All 4,832 profiles are published, including spam, foreign, and incomplete ones.
Flags make the dirt queryable rather than silently filtering it.

**Canonical `businesses.quality_flags`** are recomputed after every publish and
contain only gaps the publisher can derive from canonical state:

- `unverified_directory` — the business's origin is a directory source
  (`addisbiz` or `reporterjobs`) and it has no eTrade link
- `missing_tin`
- `missing_phone`
- `missing_address`
- `missing_website`
- `missing_email`

**Source-capture flags** are not canonical. They describe this profile at this
crawl and live in the `capture_flags` attribute plus the source payload:

- `missing_description`
- `outside_ethiopia` when an address exists and does not mention Ethiopia
- `placeholder_logo` when the logo is the site's default `bb-1.png`
- `industry_missing` when no industry value was published

This split matters: a later crawl that fills a description or industry must not
leave a stale canonical flag behind, and a flag about one source's capture must
not be presented as a fact about the business as a whole.

---

## 11. Persistence and migration

New migration: `server/internal/database/migrations/012_reporterjobs_source.sql`.

Up:

1. Extend `businesses.chk_data_source` with `reporterjobs`.
2. Insert `source_registry`:
   - `source = 'reporterjobs'`
   - `display_name = 'Ethiopian Reporter Jobs'`
   - `kind = 'page'`
   - `trust_rank = 35`
   - `enabled = true`
   - `notes = 'Public employer directory; employer-submitted profiles.'`
   - `supports_retry = true`, `supports_reindex = true`
3. Insert `crawl_control` row with `desired_state = 'stopped'` and a note that
   the operator starts the first run.
4. Insert `sector_aliases` rows for the 29 known industries from §8.5.
5. Do not seed `crawl_worker_state`; the worker writes it on its first run.

Down:

1. Refuse to run if any `reporterjobs` data exists. Check
   `business_source_records`, `business_sources`, `business_attributes`,
   `business_categories`, `business_phones`, `business_field_provenance`,
   `business_conflicts` (candidate/chosen source), `business_match_candidates`
   (left/right source), `crawl_runs`, `crawl_work`, `crawl_usage`,
   `crawl_commands`, `crawl_worker_state`, and `businesses.data_source`.
   A run leaves FKs in several of these tables even when no business was
   created, so checking only `businesses` is not enough.
2. If all checks are clean, delete `sector_aliases`, `crawl_control`, and
   `source_registry` rows for `reporterjobs`, then restore `chk_data_source` to
   the pre-migration list.
3. If any row exists, raise an exception with the table counts and point to a
   separate, explicit removal runbook. Provenance is not silently destroyed by
   a schema rollback. Production rollbacks use a forward fix, not this Down.

Migration tests to update:

- `migrations_shared_test.go` exact registry seed list gains
  `{"reporterjobs", 35}` between manual and addisbiz.
- The source loop gains `reporterjobs`.
- A new assertion checks the `chk_data_source` accepts `reporterjobs` and the
  alias rows exist.
- A Down test proves the migration refuses after a reporterjobs source record
  or crawl run exists.

---

## 12. Crawler wiring

### 12.1 Adapter package

`server/internal/ingest/sources/reporterjobs/`:

- `adapter.go` — `Name()`, `Seeds()`, `Parse()`, content-type acceptance.
- `sitemap.go` — sitemap index and employer sitemap parsing.
- `detail.go` — company profile extraction.
- `normalize.go` — address parsing, slugging, email/phone/link validation.
- `testdata/` — sitemap and detail HTML fixtures.

Constants:

```go
const (
    BaseURL = "https://www.ethiopianreporterjobs.com"
    KindSitemap = "sitemap"
    KindDetail  = "detail"
    recordKind  = "company"
)
```

### 12.2 Runtime

In `server/cmd/crawler/main.go`:

- Add `"reporterjobs": cfg.ReporterJobsDailyRequestBudget` to `rt.Budgets`.
- Build a `publish.Config{Source: "reporterjobs", Directory: true,
  RefreshOwnFields: true, ...}`.
- Build a reporterjobs indexer (`Source: "reporterjobs"`).
- Add `rt.DepsBySource["reporterjobs"]` with the reporterjobs source config,
  fetcher, publisher, store, indexer, and shared logger.
- Add `rt.Sources["reporterjobs"] = pagecrawl.New(reporterjobs.New(), store, opts)`.
- Require `CRAWLER_CONTACT_URL` for `reporterjobs` in `run`, like AddisBiz.
- Include reporterjobs in dry-run source resolution.

New config:

```go
ReporterJobsDailyRequestBudget int64 `env:"REPORTERJOBS_DAILY_REQUEST_BUDGET" envDefault:"10000"`
```

10,000 requests/day leaves room for a full 4,858-request pass plus retries, and
caps a misbehaving run well below the site's tolerance.

### 12.3 Admin control plane

No new API or UI code:

- `ListCrawlerSources` already includes every `page`/`api` source and joins
  `crawl_control`; the new row appears automatically.
- The generic start/pause/stop/retry/reindex commands work through the existing
  driver capabilities.
- The source detail page shows run history and today's budget.
- The Ranges panel stays empty for this source; it is eTrade-specific data.

---

## 13. Deployment and operations

### 13.1 Compose

Add to `docker-compose.prod.yml`:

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

Update the CI deployment health check service list and the deployment runbook.

### 13.2 First run

1. Deploy the migration, image, and service.
2. `reset` is not needed; `crawl_control` starts `stopped`.
3. Dry-run a sample: `crawler run --source reporterjobs --dry-run
   --max-details 5`.
4. From the admin UI, start `reporterjobs`.
5. Expect ~4,858 requests and ~81 minutes at 1 req/sec.
6. Verify counts: 4,832 detail work items attempted, records created/linked,
   attributes present, descriptions non-empty, contact data visible on a sample
   company in admin.

### 13.3 Reruns

`serve` uses `ModeAuto`, so it resumes an incomplete run and starts a fresh run
when none exists. `--new` abandons an incomplete run when an operator explicitly
wants a clean pass. The full pass is cheap enough that incremental sitemap
`lastmod` handling is deferred.

---

## 14. One call left for you

**Address authority.** I kept it conservative: `owner, etrade, manual,
reporterjobs, addisbiz`. eTrade's registered address stays above the profile,
and reporterjobs beats AddisBiz. If "recent" should also beat eTrade's
registered address, the order becomes `owner, manual, reporterjobs, etrade,
addisbiz` and existing eTrade-address businesses can get a newer canonical
address (with a conflict row). Say which you want.

Everything else is settled by your message: all profiles, contact-complete,
whole description, logo URL, industry captured as a category.

---

## 15. Testing

Unit tests (no network):

- Sitemap index parsing: keeps only `employer-sitemap*`, ignores job/post
  sitemaps, resolves absolute URLs.
- Employer sitemap parsing: keeps same-host `/company/` URLs, dedupes slugs,
  preserves relative URLs.
- Detail parsing:
  - normal profile with all fields;
  - multiple industry values;
  - multiple phones and emails;
  - address variants (city/country/street, country only, non-Ethiopian, empty);
  - missing description, logo placeholder, malformed HTML;
  - global header/footer contact details are excluded;
  - `h1` fallback and invalid-name record.
- Content-type acceptance: XML for sitemap, HTML for detail, rejection for
  others.
- Address parser and slugger table tests.
- Email validation, portal/placeholder exclusion, and canonical selection.
- Payload-hash stability: a pre-existing `Record` marshals identically when
  `Emails` is nil; volatile counters are absent from the payload.

Publisher tests:

- `reporterjobs` name beats AddisBiz and loses to eTrade/manual/owner; the
  `trade_name` reorder is covered.
- Address beats AddisBiz and loses to eTrade/manual/owner under the chosen
  order.
- `contact_email` fills an empty field, loses to manual, and `missing_email`
  clears when a later publish fills it.
- All emails/phones/links/description are stored in attributes and payload.
- Unchanged payload causes no business write, even after a counter changes on
  the source page.
- `Directory` refactor keeps AddisBiz behavior identical, including the
  `unverified_directory` check for a manual business linked by reporterjobs.
- Canonical quality flags contain only the publisher-derivable set; capture
  flags stay in `capture_flags`.

Driver tests:

- XML sitemap work is accepted when the source opts in.
- A source without the capability still rejects XML.

Migration and integration tests:

- `data_source` check accepts reporterjobs; registry/control/aliases exist.
- Down refuses when a reporterjobs source record, crawl run, or worker state
  exists.
- A full dry-run over a small httptest sitemap tree emits company records.
- A full publish over a fixture profile creates one business with the expected
  phones, email, categories, attributes, and flags.

---

## 16. Appendix: selectors and fixtures

| Element | Selector |
|---|---|
| Header | `figure.jobsearch-jobdetail-list` |
| Name | `figure.jobsearch-jobdetail-list h1` |
| Logo | `figure.jobsearch-jobdetail-list img[src]` |
| Address | `ul.jobsearch-jobdetail-options li:has(i.jobsearch-maps-and-flags)` |
| Website | `ul.jobsearch-jobdetail-options a[href]` inside the `i.jobsearch-internet` row |
| Email | `figure.jobsearch-jobdetail-list a[href^="mailto:"]` plus `a[href^="mailto:"]` under `.jobsearch-description` |
| Telephone | `ul.jobsearch-jobdetail-options li:has(i.jobsearch-technology)` plus `a[href^="tel:"]` under `.jobsearch-description` |
| Social links | `ul.jobsearch-jobdetail-media a[href]` |
| Services | `.jobsearch-services-text` (label from `span`, values from each `small`) |
| Description | `.jobsearch-description` |

Global header, footer, and navigation links are explicitly out of scope for
contact extraction. The portal's own support email and phone numbers must not
enter a company record.

Sample profiles for fixtures:

- `https://www.ethiopianreporterjobs.com/company/130270-2000-habesha-cultural-restaurant/`
- `https://www.ethiopianreporterjobs.com/company/68218-bunna-bank/`
- `https://www.ethiopianreporterjobs.com/company/110141-andinet-education-and-training-s-c/`
- `https://www.ethiopianreporterjobs.com/company/54309-st-marys-university/`
