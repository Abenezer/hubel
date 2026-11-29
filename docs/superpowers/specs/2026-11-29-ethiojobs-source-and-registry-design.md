# Design: Ethiojobs source and a page-source registry

**Date:** 2026-11-29
**Status:** Draft for approval
**Feature area:** Business acquisition, fourth source, crawler wiring
**Approach chosen:** B — extract a page-source registry first, then add
`ethiojobs` as data.

---

## 1. Intent

Hubel should ingest the employer directory at
`https://ethiojobs.net/companies` (5,738 companies) as a fourth source, and
the crawler should stop charging every new source the same copy-paste in
`cmd/crawler/main.go`.

The reason for the source is the rule the operator stated: **each source
must fill a gap the others leave, in reach or in field quality.**

- **Reach:** 5,738 companies against reporterjobs' 4,832 and AddisBiz's
  directory size; the overlap is unknown until the first run.
- **Field quality:** a work email on effectively every profile, a phone on
  roughly half, and a two-level GICS-style industry taxonomy. AddisBiz and
  reporterjobs leave industry thin; ethiojobs fills it.
- **What it does not add:** addresses, websites (mostly absent), TINs, and
  descriptions (empty on roughly 4 of 5 profiles). It must not be valued
  for those.

The reason for the registry is that this is the second source added
back-to-back with the same wiring copy-paste, and the operator expects
more. A new page source should be a package plus one table row.

## 2. What the site actually publishes

`ethiojobs.net` is a Next.js application. The server-rendered page shows
only a fragment of the company; the full record ships inside the page's
`__NEXT_DATA__` JSON:

| Field | Coverage (61 sampled) | Notes |
|---|---|---|
| `name`, `name_legal` | 61/61 | identical in every sample |
| `email` | 61/61 | often a person's work address |
| `phone` | ~54% | no `+` prefix; 10–12 digits |
| `website` | ~8% | some hidden in `social.companyUrl` |
| `industry.name` + `industry.parent_attribute.title` | 45/61 | GICS-style two levels |
| `description` | ~20% | HTML, up to ~1.3 KB |
| `social` | rare | Facebook/Twitter/LinkedIn/companyUrl |
| `total_employees`, `local_employees`, `locations`, `offices` | 0/61 | fields exist, empty |
| `social.tinNumber` | rare | 10 digits, seen once |
| `active_jobs` | ~5% | volatile |

Discovery is easier than reporterjobs: `sitemap-companies.xml` is a flat
`<urlset>` of every company (461 KB), so one sitemap request plus 5,738
detail requests, about 96 minutes at the shared 1 req/sec pace.
`robots.txt` allows `/companies` and disallows `/api/*` (which this design
does not use).

The payload's `contacts` and `social` members change shape between
records — sometimes an object, sometimes a pair-array, sometimes empty —
so decoding must be tolerant.

## 3. Goals

1. Add `ethiojobs` as a page source covering all 5,738 companies.
2. Capture name, legal name, logo, work email(s), phone(s), website,
   social links, industry plus parent sector, description (text + HTML +
   raw), and optional TIN-as-attribute.
3. Make a new page source a package plus one entry in a Go table, with
   one migration row; no further wiring.
4. Keep every existing source's behaviour and deps byte-for-byte.
5. Exclude portal contacts, volatile job data, and counters from the
   hashed record.

## 4. Non-goals

- Job listings, job applications, employer accounts, and anything under
  `/api/*`.
- Inventing addresses, websites, or legal names that the payload does not
  publish.
- Promoting `social.tinNumber` to canonical `tin`: directory sources blank
  TIN by policy (`Directory`), and a scraped TIN must not become a
  trusted key. It is stored as an attribute.
- Measuring overlap in this design; the first run measures it (§10).

## 5. Anti-goals

- A third and fourth copy of the publisher/indexer/deps block.
- Parsing only the rendered HTML and losing phone, email, and industry.
- Treating an empty description or missing phone as a source error.
- A registry that also swallows eTrade and hides its genuinely different
  worker behind conditionals.

## 6. Constraints

- Shared fetcher policy: 1 req/sec, robots.txt, daily budget, kill switch,
  persisted crawl state.
- `businesses.chk_data_source` allows only registered source names.
- `publish.Config.Directory` blanks TIN for directory sources.
- `sectors` has 20 canonical rows; `sector_aliases` maps a source's slug to
  one of them.
- Page bodies are capped at 8 MiB; the sitemap is 461 KB.
- The `__NEXT_DATA__` shape is not a contract and may change; the rendered
  HTML is the fallback.

## 7. Approaches considered

**A — mirror reporterjobs exactly.** New package, copy the seven wiring
sites, migration, deploy. Fastest, lowest risk, but cements the
copy-paste the operator is asking about and makes source #5 and #6 worse.

**B — registry first, then the source (chosen).** Introduce a
`pageSourceSpec` table in `cmd/crawler` describing each page source, and
derive budgets, publishers, indexers, deps, and the dry-run path from it.
eTrade keeps its bespoke branch because it is job/range driven, not a
`PageSource`. Cost: one refactor of working code, covered by the existing
test suite plus new registry tests.

**C — registry only when a fifth source appears.** Defers the cost, but
pays the copy-paste once more now and leaves the operator's question
unanswered.

## 8. Design

### 8.1 Page-source registry (`server/cmd/crawler/sources.go`)

```go
// pageSourceSpec is everything the runtime needs to build one page-crawl
// source. eTrade is not here: it is job/range driven and keeps its own
// branch in newRuntime.
type pageSourceSpec struct {
    Name string

    // Adapter constructs the pure PageSource.
    Adapter func() ingest.PageSource

    // Budget reads the source's daily HTTP budget from config.
    Budget func(*config.Config) int64

    // RequiresContactURL marks sources whose robots policy needs a contact.
    RequiresContactURL bool

    // Directory marks employer-submitted display data: quality flags and
    // TIN suppression.
    Directory bool
    // RefreshOwnFields lets a newer profile replace its own values.
    RefreshOwnFields bool
}

var pageSourceSpecs = []pageSourceSpec{
    {Name: "addisbiz", Adapter: func() ingest.PageSource { return addisbiz.New() },
        Budget: func(c *config.Config) int64 { return c.CrawlerDailyRequestBudget },
        RequiresContactURL: true, Directory: true},
    {Name: "reporterjobs", Adapter: func() ingest.PageSource { return reporterjobs.New() },
        Budget: func(c *config.Config) int64 { return c.ReporterJobsDailyRequestBudget },
        RequiresContactURL: true, Directory: true, RefreshOwnFields: true},
    {Name: "ethiojobs", Adapter: func() ingest.PageSource { return ethiojobs.New() },
        Budget: func(c *config.Config) int64 { return c.EthioJobsDailyRequestBudget },
        RequiresContactURL: true, Directory: true, RefreshOwnFields: true},
}
```

`newRuntime` then does, once:

- `rt.Budgets[name] = spec.Budget(cfg)` for every spec;
- when `needPublisher`: `publish.New(ctx, pool, publish.Config{Source: name,
  Directory: spec.Directory, RefreshOwnFields: spec.RefreshOwnFields,
  AutoLink/Review/RejectMemoryDays from cfg})`;
- when `needIndexer`: `&Indexer{Source: name, Repo, Searcher, Store}`;
- `deps := pageDeps(cfg, spec, fetcher, publisher, indexer, store, logger)`
  using the shared `Crawler*` values plus `spec.Name` and `spec.Budget`;
- `rt.DepsBySource[name] = deps`; `rt.Sources[name] = pagecrawl.New(spec.Adapter(), store, opts)`
  when `needSources`;
- `rt.Deps` is set to the resolved `addisbiz` deps, preserving today's
  default for `serve`/`status`.

`cmdRun` asks the table instead of listing names:
`spec, ok := pageSpec(*source)`; a page source with
`RequiresContactURL` and an empty `CRAWLER_CONTACT_URL` is a usage error.
Sources not in the table and not `etrade` remain unknown.

`eTrade` stays exactly as it is today, with a comment naming it the
exception and why.

### 8.2 Source name, registry row, and budget

- Source name: `ethiojobs`; display name `Ethiojobs`; kind `page`;
  trust rank `38` (etrade 20, manual 30, reporterjobs 35, addisbiz 40).
- `crawl_control`: seeded `stopped`, same as reporterjobs; first run starts
  from the admin console.
- `ETHIOJOBS_DAILY_REQUEST_BUDGET`, default `10000`.
- `businesses.chk_data_source` extended; migration `013_ethiojobs_source.sql`
  follows migration 012's refusing-`Down` pattern, including the
  table-naming exception message.

### 8.3 Adapter (`server/internal/ingest/sources/ethiojobs`)

- `Seeds()` returns one `sitemap` item for
  `https://ethiojobs.net/sitemap-companies.xml`.
- `parseSitemap` accepts both `<urlset>` and `<sitemapindex>` (in case the
  site splits later). Same-host check; `/companies/{slug}` only; dedupe by
  slug; ignore everything else.
- `parseDetail` reads `__NEXT_DATA__`. It walks the decoded document for the
  company object (name + industry + contact fields) rather than hard-coding
  a deep path, so a wrapper change does not break it. If the script tag is
  absent or the object is not found, it falls back to the rendered HTML:
  `h1.heading1`, `div.company-tag`, `img.company-detail-logo`,
  `div.company-detail-text`, `a[href^=mailto:]`.
- Record mapping:
  - `Name` = `name`; `name_legal` becomes an attribute.
  - `Website` = `website`, normalized to an absolute `http(s)` URL; if
    empty, `social.companyUrl`.
  - `Emails` = `email` plus any mailto in the description, normalized and
    deduped, portal address excluded.
  - `Phones` = `phone` plus any `tel:`/labeled number in the page,
    normalized; portal numbers excluded.
  - `Descriptions.Long`/`LongHTML` from `description` (HTML kept cleaned,
    text collapsed); empty is allowed and flagged.
  - `Categories`: the adapter maps the published industry to one of the 20
    canonical `sectors` slugs using a static Go table (industry name first,
    parent sector as fallback). `SectorSlug` is that canonical slug, so
    `sector_id` resolves; `CategoryLabel`/`CategorySlug` keep the
    fine-grained industry name/slug. When neither the industry nor its
    parent is known, no category is emitted, the industry stays an
    attribute, and `industry_unmapped` is set.
  - Attributes: `business_name`, `name_legal`, `website`, `email`,
    `email_2…`, `telephone`, `logo_url`, `industry`, `industry_2…`,
    `sector`, `description_long`, `links`, `capture_flags`,
    `source_profile_id`, and `tin` when `social.tinNumber` is present.
  - `source_profile_id` is `listings_id` (stable 10-hex), falling back to
    the URL slug. It is never the encrypted `id`.
  - `Raw`: an explicit whitelist of stable fields. Excluded: `active_jobs`,
    `active_jobs_count`, `job_view_count`, every counter, and **every
    encrypted id blob** — `id`, `industry.id`, `industry.parent_id`,
    `industry.parent_attribute.id` and their siblings. Those are
    Laravel-style ciphertexts that differ on every request (verified by
    fetching one page twice), so copying any of them would make every
    record hash differently on every run and defeat the unchanged-payload
    path.
- Capture flags (attributes, not quality flags): `missing_description`,
  `industry_missing`, `industry_unmapped`, `placeholder_logo`.
- `Accepts` is not implemented: everything is HTML or XML sitemap, which
  the default HTML check plus the sitemap work kind already cover.
  The sitemap work kind needs the same `ContentTypeAcceptor` treatment
  reporterjobs added, so `ethiojobs` implements it for XML/HTML only.

### 8.4 Industry mapping

The published taxonomy is GICS-style and open-ended, so it is mapped in
Go, not in a migration:

- `industrySector` maps an industry name (`International Development`,
  `Construction Materials`, …) to a canonical sector slug.
- `parentSector` is the fallback for an industry name we have not seen yet,
  keyed by the GICS parent (`Industrials`, `Development`, `Materials`,
  `Health Care`, `Energy`, `Financials`, `Consumer Discretionary`,
  `Consumer Staples`, `Real Estate`, `Information Technology`, …).

The migration therefore seeds only the 20 canonical slugs for `ethiojobs`:

```sql
INSERT INTO sector_aliases (source, alias_slug, sector_id)
SELECT 'ethiojobs', slug, id FROM sectors;
```

The raw industry name is always kept as an attribute and as
`category_slug`, so an unmapped industry loses its sector link but never
its label. `industry_unmapped` tells the operator to extend the table.

### 8.5 Authority

Add `ethiojobs` where it has data, below reporterjobs but above AddisBiz
for names, because the profile is employer-maintained while AddisBiz is
scraped. Website is the exception: ethiojobs publishes one for under a
tenth of profiles, so it sits last and only fills an empty field.

| Field | New order |
|---|---|
| `registered_name` | etrade, owner, manual, reporterjobs, **ethiojobs**, addisbiz |
| `trade_name` | owner, reporterjobs, **ethiojobs**, addisbiz, etrade, manual |
| `website` | owner, addisbiz, etrade, manual, reporterjobs, **ethiojobs** |
| `contact_email` | owner, manual, reporterjobs, **ethiojobs** |
| `address` | unchanged — ethiojobs publishes no address |

reporterjobs stays above ethiojobs for `contact_email` because it tends to
publish durable shared inboxes, while ethiojobs often publishes a named
person's address.

`trade_name` keeps eTrade below the directories: eTrade's licence trade name is
the legal name without the legal-form suffix, so letting it win replaced a
directory's "… PLC" with "…". The registry still outranks eTrade for
`registered_name`, where the legal name belongs.

### 8.6 Registry integration details

Three existing spots must change or the registry silently misfires:

- The eTrade block currently **replaces** both maps
  (`rt.DepsBySource = map[string]ingest.Deps{...}`, and the `Budgets`
  literal includes `etrade`). It must **insert** into the maps the
  registry already populated, and still contribute its own budget and
  deps. eTrade's behaviour is otherwise unchanged.
- `isDirectoryDataSource` in `authority.go` still lists
  `addisbiz`/`reporterjobs` and would delete `unverified_directory` from
  an `ethiojobs` row on the same publish. It gains `ethiojobs`. This list
  is the one remaining source-name list outside the registry; moving it to
  `source_registry.kind` is a follow-up, not part of this change.
- `rt.Deps` must keep resolving to the AddisBiz deps, because `serve` and
  `status` fall back to it when a source has no entry.

### 8.7 Deployment

- `docker-compose.prod.yml`: `hubel-crawler-ethiojobs`, same pattern as
  reporterjobs.
- `.github/workflows/ci-cd.yml`: health check includes the container.
- `docs/runbooks/deployment.md`: table row, nine-service list, log
  commands, first-run expectations, and the measurement query in §10.

### 8.8 Verification

- Adapter unit tests from captured fixtures: JSON path, HTML fallback,
  tolerant `contacts`/`social` shapes, portal exclusion, counter stability,
  industry/sector pair, missing description flag.
- **Payload stability:** two fetches of the same fixture at different
  times produce the identical marshalled record; a changed
  `active_jobs_count` or `job_view_count` does not.
- Registry tests: every spec has a name, adapter, and budget; every spec's
  built deps carry its own `Config.Source` and budget; `cmdRun` rejects
  unknown sources; a page source with an empty contact URL is a usage
  error.
- Integration: migrations apply, `crawler status --source ethiojobs`
  resolves, every `pageSourceSpecs` name has a `source_registry` row, and a
  dry run over an httptest site emits one record per company.
- Full `go test ./...`, `go vet`, `go build`, `gofmt`.

## 9. What is left to the builder

- Exact `__NEXT_DATA__` struct for the tolerant decode, and the walk
  predicate.
- The industry/parent rows of `industrySector` and `parentSector`; the
  builder starts from the observed lists in §2 and adds the GICS parents.
- Phone/email cleaning rules where the payload is messy (prefix `+251`,
  `00`, or `0`), reusing `identity.NormalizePhone` for blocking keys.
- Fixture capture for tests (committed under `testdata/`).
- Extraction of the description's cleaned HTML (strip portal-injected
  blocks, keep paragraphs and lists).

## 10. Measuring whether the source earned its place

After the first complete run, record in the runbook:

```sql
-- created vs linked
SELECT count(*) FILTER (WHERE action = 'created') AS created,
       count(*) FILTER (WHERE action = 'linked')  AS linked
FROM business_source_records WHERE source = 'ethiojobs';

-- how many canonical rows now have an email only ethiojobs could supply
SELECT count(*) FROM businesses b
WHERE b.contact_email IS NOT NULL
  AND NOT EXISTS (SELECT 1 FROM business_source_records r
                  WHERE r.business_id = b.id AND r.source IN ('owner','manual','reporterjobs'));

-- industries with no canonical sector (expected zero after migration 013)
SELECT DISTINCT category_slug
FROM business_categories
WHERE source = 'ethiojobs' AND sector_id IS NULL
ORDER BY 1;
```

If the created count is small and contact coverage adds little, the source
is demoted in the authority matrix rather than removed.
