# Design: Ethyp (Ethiopia YP) page source

**Date:** 2026-12-01
**Status:** Approved
**Feature area:** Business acquisition, fifth page-crawler source
**Approach chosen:** A — register `ethyp` as data in the existing
`pageSourceSpecs` table, with a new adapter package and one migration.

---

## 1. Intent

Hubel should ingest the Ethiopia YP business directory at
`https://www.ethyp.com/browse-business-directory` as a fifth source. The
directory claims 19,560 companies across 272 populated categories — more than
any current directory source — and publishes addresses, phones, websites,
descriptions, and categories that AddisBiz and the job-board directories only
cover unevenly.

The operator's rule for a new source still applies: **each source must fill a
gap the others leave, in reach or in field quality.**

- **Reach:** ~19,560 companies, discovered through category pages. Overlap with
  AddisBiz, reporterjobs, and ethiojobs is unknown until the first run.
- **Field quality:** street-level addresses and city/region, multiple role-
  labelled phones, a website on a large share of profiles, and long
  descriptions. AddiBiz leaves addresses and descriptions thin.
- **What it does not add:** email addresses. The site publishes none publicly;
  the profile shows only a "Send Enquiry" link that requires sign-in. This
  source must never be valued for email.
- **What it cannot add:** TIN, registration date, legal form, or any government
  identifier. It is an employer/user-submitted directory row.

## 2. What the site actually publishes

`ethyp.com` is a server-rendered PHP directory (Woomar network) with no sitemap
in `robots.txt` and no `/sitemap.xml` or `/sitemap_index.xml`. Discovery is the
category browse tree:

| Level | URL | Content |
|---|---|---|
| Browse | `/browse-business-directory` | 15 top-level groups, 272 populated category links, each with a company count |
| Category | `/category/{Category}` and `/category/{Category}/{page}` | 20 companies per page, republished under `/category/{Category}/city:{City}` too |
| Detail | `/company/{id}/{slug}` | Full profile |

At the time of writing: 272 unique populated category slugs, 25,302 category
memberships, and 19,560 companies. The same company usually appears in several
categories; dedupe is by the numeric company id. A full pass is about 21,000
requests: 1 browse page + ~1,400 category pages + ~19,560 detail pages. At the
shared 10,000 request/day budget a full pass spans about two days.

`robots.txt` disallows `/admin/`, `/edit/*`, `/sign-in/*`, `/user/*`,
`/redir/*`, `/getsearch`, `*/get_table_results`, and related account paths. The
browse, category, and company pages are allowed. The website link on a profile
is `/redir/{id}?u={target}`; the target is read from the query string and never
fetched, so the disallowed redirect path is not requested.

### 2.1 Detail fields

| Field | Source | Notes |
|---|---|---|
| name | `#company_name`, `h1`, JSON-LD `name` | user-written display name |
| address | JSON-LD `address`, else `#company_address` | street, city, region, country |
| phones | `tel:` links in `.info` blocks with their label | Contact number, Mobile phone, Fax |
| website | JSON-LD `url`, else `.weblinks a[href*='/redir/']` query `u` | some profiles have none |
| description | `.info .text.desc` | HTML, may be empty |
| categories | `a.profile_category` (`/category/...`) | fine-grained site taxonomy |
| keywords | `a.profile_keyword` (`/companies/...`) | search tags, not categories |
| logo | `link[rel=preload][as=image]`, profile photo | default `/img/def/yp.webp` means no logo |
| contact person | `.extra_info .info` labelled "Contact Person" | free text |
| establishment year | labelled "Establishment year" | 4 digits |
| employees | labelled "Employees" | range string |
| verified | `.vvv_verified` | boolean display flag |
| years in business | `.vvv_business_age` | counter-like but stable |
| geo | JSON-LD `geo`, map marker | latitude, longitude |
| email | none | only a sign-in enquiry button |
| counters | reviews, photos, products, "last update" | excluded from the hashed payload |

The profile also emits a JSON-LD `LocalBusiness` block, so the adapter reads
that first and falls back to the rendered HTML when it is absent or incomplete.

## 3. Goals

1. Add `ethyp` as a page source covering every company the category tree
   publishes.
2. Capture name, address, role-labelled phones, website, description (text +
   HTML), categories, keywords, logo, contact person, establishment year,
   employee range, verified flag, geo, and years in business.
3. Keep the existing page-source registry contract: a new adapter package plus
   one row in `pageSourceSpecs`; no new per-source wiring in `cmd/crawler`.
4. Dedupe companies discovered through many categories by numeric company id.
5. Exclude volatile counters, review data, ads, and account-only pages from the
   hashed record.
6. Map the site's 15 top-level groups and 272 category slugs onto Hubel's 20
   canonical sectors, keeping the published category label and slug.

## 4. Non-goals

- Email capture. The site does not publish emails publicly.
- TIN, registration date, legal form, or operational status.
- Reviews, photos, products, enquiry submission, sign-in, edits, or any URL
  under a disallowed path.
- Following `/redir/*` to resolve a website. The redirect target is decoded
  from the query string.
- Measuring overlap in this design; the first run measures it (§10).

## 5. Anti-goals

- A sixth copy of publisher/indexer/deps wiring.
- Treating a missing email, description, or website as a source failure.
- Storing review counts or "last updated" timestamps that change without a
  company-data change and make every record hash differently.
- Assigning a sector the source did not publish. An unknown category loses its
  sector link and keeps its label as an attribute.
- Crawling city-filtered duplicates (`/category/{Category}/city:{City}`) as
  separate discovery paths.

## 6. Constraints

- Shared fetcher policy: robots.txt, 1 request/second, daily budget, kill
  switch, persisted crawl state, 8 MiB body cap.
- `businesses.chk_data_source` allows only registered source names.
- `publish.Config.Directory` blanks TIN and sets `unverified_directory` +
  `missing_tin`.
- `sectors` has 20 canonical rows; `sector_aliases` maps a source slug to one of
  them.
- `business_categories` is unique on
  `(business_id, source, sector_slug, category_slug)`.
- The pagecrawl driver dedupes work on `(source, kind, external_key)`.
- The HTML and JSON-LD shape is not a contract and may change; both paths are
  parsed tolerantly.

## 7. Approaches considered

**A — register `ethyp` in the existing page-source registry (chosen).** New
package `server/internal/ingest/sources/ethyp`, one row in `pageSourceSpecs`,
migration 014, config budget, authority entries, compose service, CI and runbook
rows, admin test expectations. Lowest risk, consistent with how ethiojobs was
added, and the registry was built precisely so a new source is data plus a
package.

**B — a bespoke crawler outside `pagecrawl`.** The category tree needs
multi-level discovery, but `PageSource.Next` already models that (browse →
category page → next category page → detail). A custom driver would duplicate
HTTP, locking, retry, budget, and publishing.

**C — discover through the site's search or RSS.** `/rss` is empty, the search
endpoints are disallowed by robots, and `/companies/{keyword}` is a keyword
landing page, not a complete index. The category tree is the only complete,
allowed discovery path.

## 8. Design

### 8.1 Source identity and registry

- Source name: `ethyp`; display name `Ethiopia YP`; kind `page`.
- Trust rank `45` — below AddisBiz (40), reporterjobs (35), and ethiojobs (38).
  The directory is large but user-/network-submitted and publishes no email;
  it starts conservative and is promoted only if the first run proves value.
- `crawl_control`: seeded `stopped`.
- `ETHYP_DAILY_REQUEST_BUDGET`, default `10000`.
- `RefreshOwnFields`: true. A later run must be able to correct an address,
  website, or name the source itself published earlier; without the flag the
  publisher would keep the old value and queue an equal-rank conflict forever.
- Migration `014_ethyp_source.sql` follows migration 013's refusing-`Down`
  pattern, extends `chk_data_source` with `ethyp`, inserts the registry and
  control rows, and seeds the 20 canonical sector aliases for `ethyp`.

### 8.2 Adapter package

`server/internal/ingest/sources/ethyp`:

```go
const (
    BaseURL = "https://www.ethyp.com"
    browsePath = "/browse-business-directory"

    KindBrowse   = "browse"
    KindCategory = "category"
    KindDetail   = "detail"
)
```

- `Seeds()` returns one `KindBrowse` item for `/browse-business-directory`.
- `Accepts`: browse and category are HTML; detail is HTML.
- `parseBrowse`: reads `h2.cath2 > a` for the top-level group and
  `ul.icats li a[href^='/category/']` with its `<span>` count. Categories with
  count 0 are skipped. The adapter is stateless across requests, so the group
  is not carried on the work item; the category-to-sector mapping is a static
  table (§8.4) resolved at detail time. The browse parse emits one
  `KindCategory` item per populated slug at depth 1. `Key = "cat:" + slug`.
- `parseCategory`: reads `a[href^='/company/']` inside `#listings .company` to
  emit `KindDetail` items keyed by numeric id, and reads pagination
  `.pages_container a[rel=next]` plus `a.pages_no` to emit further
  `KindCategory` items keyed by `cat:{slug}:{page}`. Only same-host
  `/category/{slug}/{n}` links are accepted; city-filter URLs are ignored.
- `parseDetail`: JSON-LD `LocalBusiness` first, rendered HTML fallback. A page
  without a usable name yields a record flagged `invalid_name`; the publisher
  decides what to do, as AddisBiz does.

Work keys:

| Kind | Key | Example |
|---|---|---|
| browse | `browse` | `browse` |
| category | `cat:{slug}` / `cat:{slug}:{page}` | `cat:Hotels`, `cat:Hotels:2` |
| detail | numeric company id | `365904` |

Depth is browse 0, category 1–2, detail 3, comfortably inside the default
`CRAWLER_MAX_DEPTH=6`.

### 8.3 Detail mapping

- `Name` = JSON-LD `name`, else `#company_name`, else `h1` with the trailing
  " - {city}, Ethiopia" removed.
- `Address` = JSON-LD `PostalAddress` (`streetAddress`, `addressLocality`,
  `addressRegion`, `addressCountry`); HTML fallback splits
  `#company_address` on commas, treating a trailing "Ethiopia" as country and
  the preceding part as city. Country code `ET`/`ETH` normalizes to `Ethiopia`
  so the JSON-LD and HTML paths agree with other sources. Region is left empty
  when the page does not publish it.
- `Phones` = every `tel:` link inside `#company_item` with its `.info .label`
  as the role, plus JSON-LD `telephone`. Labels map "Mobile phone" → `mobile`,
  "Contact number"/"Telephone" → `office`, "Fax" → `fax`; unknowns → `other`.
  Values are cleaned and deduped by `identity.NormalizePhone`, reusing the
  AddisBiz helpers.
- `Website` = JSON-LD `url`; else the decoded `u` query value from
  `.weblinks a[href*='/redir/']`; else a direct http(s) link. Scheme-less
  targets gain `https://`. Only absolute http(s) URLs survive.
- `Emails` is populated only if a profile (old or changed) contains a public
  `mailto:` link. It is expected to be empty.
- `Descriptions.Long`/`LongHTML` from `.info .text.desc`; whitespace collapsed
  for the text, HTML trimmed for provenance.
- `Categories`: every `a.profile_category`. The category slug from the href is
  the stable key; the label is the anchor text. `SectorSlug` is the canonical
  sector from the static mapping (§8.4); `CategorySlug` is a slugified label.
  Keywords (`/companies/...`) are attributes, never categories.
- Attributes: `business_name`, `source_profile_id`, `address`, `website`,
  `telephone`, `telephone_2…`, `contact_person`, `establishment_year`,
  `employees`, `logo_url`, `description_long`, `categories`, `keywords`,
  `verified`, `years_in_business`, `geo`, `links`, `capture_flags`.
- `Raw` is an explicit stable whitelist: name, address parts, phones, website,
  description text, category slugs and labels, keywords, contact person,
  establishment year, employees, logo, geo, verified, years in business. It
  excludes review/photo/product counts, ratings, ads, "last update"/"registered
  with us" timestamps, and the enquiry/sign-in URL.
- Capture flags are **attributes only** (`capture_flags`): `missing_description`,
  `missing_address`, `missing_website`, `sector_unmapped`, `no_categories`,
  `placeholder_logo`, `invalid_name`. They are never written to `Record.Flags`,
  because the publisher merges arbitrary record flags into `quality_flags` and
  never clears them once the gap is filled. Directory quality flags remain the
  publisher's `unverified_directory` and `missing_tin`.
- `source_profile_id` is the numeric company id, never the slug, which can
  change when a listing is renamed.

### 8.4 Sector mapping

The site publishes 15 top-level groups. A generated Go table
`categorySector` maps each of the 272 populated category slugs to one of the 20
canonical sector slugs, derived from its group:

| Site group | Canonical sector |
|---|---|
| Business Services | `business-professional-services` |
| Computers & Internet | `information-technology` |
| Entertainment & Media | `advertising-promotion` |
| Events & Conferences | `hospitality` |
| Finances & Insurance | `business-professional-services` |
| Food & Drink | `food-beverages` |
| Health & Beauty | `health` |
| Legal | `business-professional-services` |
| Manufacturing & Industry | `manufacturing-industry` |
| Shopping | `shopping` |
| Tourism & Accommodation | `hospitality` |
| Tradesmen & Construction | `construction` |
| Transport & Motoring | `transport` |
| Public & Social Services | mixed (below) |
| Property | `construction` |

`Public & Social Services` overrides: `Associations`, `Nonprofit
Organizations`, `Voluntary Organisations`, `Charity`, `Charity Services`,
`Unions` → `associations-ngos`; `Schools`, `Education`, `Universities`,
`Colleges`, `Tutoring`, `After School Programs`, `Business Education`,
`Child Daycare Services`, `Kindergartens` →
`education-university-school-training`; `Government`, `Government Offices`,
`Government Services`, `Ministries`, `Police Departments`, `Local Authorities`,
`Public transport` → `government-and-other-organizations`; everything else in
the group falls back to `government-and-other-organizations`.

A category absent from the table yields no category, keeps its published label
as the `industry` attribute, and sets `sector_unmapped`. The table is generated
from the live browse page during implementation and committed with a test that
every mapping target is one of the 20 canonical slugs.

Two slugs appear under more than one group: `Music` under Entertainment & Media
(4) and Shopping (82), and `Legal_services` under Finances & Insurance (135) and
Legal (13). The **first group occurrence in browse-page order wins**; this makes
the table deterministic, and for `Music` it matches the 4 companies the
`/category/Music` page actually reports. Both `Legal_services` groups map to the
same canonical sector, so only its label is affected.

### 8.5 Authority

`ethyp` goes last in every field list; it only fills empty canonical fields.
This avoids a new, large, user-submitted source overwriting established values
before its first-run measurement.

| Field | New order |
|---|---|
| `registered_name` | etrade, owner, manual, reporterjobs, ethiojobs, addisbiz, **ethyp** |
| `trade_name` | owner, reporterjobs, ethiojobs, addisbiz, etrade, manual, **ethyp** |
| `website` | owner, addisbiz, etrade, manual, reporterjobs, ethiojobs, **ethyp** |
| `contact_email` | unchanged — ethyp publishes no email |
| `address` | owner, etrade, manual, reporterjobs, addisbiz, **ethyp** |

`isDirectoryDataSource` gains `ethyp` so an ethyp-origin business carries
`unverified_directory` until eTrade links it.

### 8.6 Deployment

- `docker-compose.prod.yml`: `hubel-crawler-ethyp` with
  `ETHYP_DAILY_REQUEST_BUDGET` (default 10000).
- `.github/workflows/ci-cd.yml`: health loop includes the container.
- `docs/runbooks/deployment.md`: service row, ten-service list, log commands,
  first-run expectations, and the measurement query in §10.
- Admin tests change from four to five crawler sources; the UI itself is
  registry-driven and needs no code change.

### 8.7 Verification

- Adapter unit tests from committed fixtures: browse parsing (groups, counts,
  zero-count skip), category parsing (20 companies, pagination, city-filter
  rejection), detail JSON-LD path, HTML fallback, address split, phone roles,
  website redirect decoding, description, categories to canonical sectors,
  unmapped flag, missing-field flags, and stable raw payload.
- Payload stability: marshalling the same fixture twice produces the identical
  record, and a changed review/photo count on the page does not change it.
- Registry tests: every spec has a name, adapter, budget; `ethyp` builds its own
  deps; `cmdRun` rejects unknown sources; empty `CRAWLER_CONTACT_URL` is a usage
  error.
- Integration: migration 014 applies; every `pageSourceSpecs` name has a
  `source_registry` row; a dry run over an httptest site emits one record per
  company and follows browse → category → detail.
- Full `go test ./...`, `go vet`, `go build`, `gofmt`.

## 9. What is left to the builder

- Exact tolerant JSON-LD walk and the HTML fallback selectors, using committed
  fixtures.
- The generated category→sector table (272 rows) and its Public & Social
  Services overrides.
- Address text splitting for the few profiles whose JSON-LD is absent.
- Fixture capture (trimmed, no ads) under `testdata/`.
- Description HTML cleaning: keep paragraphs/lists, strip portal-injected
  blocks.

## 10. Measuring whether the source earned its place

After the first complete run, record in the runbook:

```sql
-- created vs linked
SELECT count(*) FILTER (WHERE publish_status = 'applied')             AS created,
       count(*) FILTER (WHERE publish_status IN ('linked','updated')) AS linked
FROM business_source_records WHERE source = 'ethyp';

-- canonical rows that now have an address only ethyp could supply
SELECT count(*) FROM businesses b
WHERE b.address IS NOT NULL AND b.address <> ''
  AND EXISTS (SELECT 1 FROM business_source_records r
              WHERE r.business_id = b.id AND r.source = 'ethyp')
  AND NOT EXISTS (SELECT 1 FROM business_source_records r
                  WHERE r.business_id = b.id
                    AND r.source IN ('owner','manual','etrade','addisbiz','reporterjobs','ethiojobs'));
```

If the created count is small, or address/website coverage adds little, the
source is demoted further or removed; it is never promoted on size alone.
