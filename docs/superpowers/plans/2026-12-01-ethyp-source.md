# Ethyp (Ethiopia YP) Source Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Add `ethyp` as the fifth page-crawler source, covering every company in the Ethiopia YP category tree and publishing names, addresses, phones, websites, descriptions, and categories.

**Architecture:** A new pure `PageSource` adapter under `server/internal/ingest/sources/ethyp` discovers companies through browse → category pages → detail pages. The existing `pagecrawl` driver owns HTTP, retries, locking, budget, and publishing; one `pageSourceSpecs` row plus migration 014 and config wire it in.

**Tech Stack:** Go 1.27, `goquery`, `encoding/json`, PostgreSQL migrations via goose, `httptest`.

**Spec:** `docs/superpowers/specs/2026-12-01-ethyp-source-design.md`

## Global Constraints

- Source name is `ethyp`; display name is `Ethiopia YP`; kind is `page`; trust rank is `45`.
- `ETHYP_DAILY_REQUEST_BUDGET` defaults to `10000`.
- Never fetch `/redir/*`, `/sign-in/*`, `/edit/*`, city-filter URLs, or any disallowed path.
- Never publish an email the page does not display; profiles have no public email.
- Never publish review/photo/product counters or "last updated"/"registered" timestamps in `Raw`.
- Sector slugs must be one of the 20 canonical slugs in `010_capture_complete.sql`.
- All new files use `gofmt`; run `go vet ./...`, `go build ./...`, and `go test ./...`.

## Review Focus

- A company appears in many categories: work dedupes on the numeric company id and publishes once.
- A website link is `/redir/{id}?u=encoded-host%2Fpath`: decode the target and do not request the redirect.
- A profile has no JSON-LD or an empty name: fall back to HTML, and flag `invalid_name` instead of dropping the page.
- A category has several pagination pages and a next arrow: follow pages exactly once without loops, and ignore city-filter links.
- A profile has no email, website, or description: still publish the record; missing fields are flags, not errors.

---

### Task 1: Adapter skeleton and browse discovery

**Files:**
- Create: `server/internal/ingest/sources/ethyp/adapter.go`
- Create: `server/internal/ingest/sources/ethyp/browse.go`
- Create: `server/internal/ingest/sources/ethyp/browse_test.go`
- Add: `server/internal/ingest/sources/ethyp/testdata/browse.html`

**Interfaces:**
- Consumes: `ingest.PageSource`, `ingest.WorkItem`, `ingest.Result`, `ingest.ErrPermanent`.
- Produces:
  - `const BaseURL = "https://www.ethyp.com"`, `browsePath = "/browse-business-directory"`
  - `const KindBrowse = "browse"`, `KindCategory = "category"`, `KindDetail = "detail"`
  - `func New() *Adapter`, `func NewWithBase(baseURL string) *Adapter`
  - `func (a *Adapter) Name() string`, `Seeds() []ingest.WorkItem`, `Accepts(kind, contentType string) bool`, `Parse(item ingest.WorkItem, body []byte) (ingest.Result, error)`
  - `func (a *Adapter) parseBrowse(item ingest.WorkItem, body []byte) (ingest.Result, error)`

- [ ] **Step 1: Write the failing test**

```go
func TestParseBrowseEmitsOneWorkPerPopulatedCategory(t *testing.T) {
	a := NewWithBase(BaseURL)
	res, err := a.Parse(ingest.WorkItem{Kind: KindBrowse, URL: BaseURL + browsePath, Key: "browse"}, readFixture(t, "browse.html"))
	require.NoError(t, err)

	byKey := map[string]ingest.WorkItem{}
	for _, item := range res.Next {
		require.Equal(t, KindCategory, item.Kind)
		byKey[item.Key] = item
	}
	assert.Len(t, byKey, 272)
	require.Contains(t, byKey, "cat:Hotels")
	assert.Equal(t, BaseURL+"/category/Hotels", byKey["cat:Hotels"].URL)
	assert.Equal(t, 1, byKey["cat:Hotels"].Depth)
	assert.NotContains(t, byKey, "cat:Churches", "zero-count categories are skipped")
	assert.NotContains(t, byKey, "cat:Legal_services/city:Addis_Ababa")
}

func TestParseRejectsUnknownKind(t *testing.T) {
	_, err := NewWithBase(BaseURL).Parse(ingest.WorkItem{Kind: "nope", URL: BaseURL}, nil)
	require.ErrorIs(t, err, ingest.ErrPermanent)
}
```

- [ ] **Step 2: Run test to verify it fails**

Run: `cd server && go test ./internal/ingest/sources/ethyp -run TestParseBrowse -v`
Expected: FAIL because the package does not exist.

- [ ] **Step 3: Implement the adapter and browse parser**

`adapter.go` declares the constants, `Adapter{baseURL string}`, constructor(s), `Name`, `Seeds` returning one `KindBrowse` item keyed `browse` at depth 0, `Accepts` accepting `text/html` for all three kinds (use `mime.ParseMediaType`), and `Parse` dispatching to `parseBrowse`, `parseCategory`, `parseDetail`, with an `ErrPermanent` error for unknown kinds.

`browse.go` parses with `goquery` and emits one `KindCategory` item for each `h2.cath2` group's `ul.icats li a[href^='/category/']` whose sibling `<span>` parses to a count greater than zero. Key is `"cat:" + slug`; URL is the absolute category URL; depth is 1. Dedupe by key with a local `workBuilder` (same shape as `reporterjobs.workBuilder`) and ignore query-bearing or deeper `/category/...` links.

- [ ] **Step 4: Run test to verify it passes**

Run: `cd server && go test ./internal/ingest/sources/ethyp -run 'TestParseBrowse|TestParseRejectsUnknownKind' -v`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add server/internal/ingest/sources/ethyp
git commit -m "feat: add ethyp adapter and browse discovery"
```

---

### Task 2: Category listing and pagination discovery

**Files:**
- Create: `server/internal/ingest/sources/ethyp/category.go`
- Create: `server/internal/ingest/sources/ethyp/category_test.go`
- Add: `server/internal/ingest/sources/ethyp/testdata/category_hotels.html`
- Add: `server/internal/ingest/sources/ethyp/testdata/category_hotels_page2.html`

**Interfaces:**
- Consumes: `KindCategory`, `KindDetail`, `workBuilder`, `BaseURL`.
- Produces: `func (a *Adapter) parseCategory(item ingest.WorkItem, body []byte) (ingest.Result, error)`.

- [ ] **Step 1: Write the failing test**

```go
func TestParseCategoryEmitsDetailsAndNextPages(t *testing.T) {
	a := NewWithBase(BaseURL)
	res, err := a.Parse(ingest.WorkItem{Kind: KindCategory, URL: BaseURL + "/category/Hotels", Key: "cat:Hotels"}, readFixture(t, "category_hotels.html"))
	require.NoError(t, err)

	details := 0
	keys := map[string]ingest.WorkItem{}
	for _, item := range res.Next {
		keys[item.Kind+":"+item.Key] = item
		if item.Kind == KindDetail {
			details++
			assert.Regexp(t, `^[0-9]+$`, item.Key)
		}
	}
	assert.Equal(t, 20, details)
	require.Contains(t, keys, "detail:365904")
	assert.Equal(t, BaseURL+"/company/365904/Kalema_Hotel", keys["detail:365904"].URL)
	assert.Equal(t, 3, keys["detail:365904"].Depth)
	require.Contains(t, keys, "category:cat:Hotels:2")
	assert.NotContains(t, keys, "category:cat:Hotels", "page 1 is not re-emitted")
	for key := range keys {
		assert.NotContains(t, key, "city:")
	}
}

func TestParseCategoryPageTwoContinuesPagination(t *testing.T) {
	a := NewWithBase(BaseURL)
	res, err := a.Parse(ingest.WorkItem{Kind: KindCategory, URL: BaseURL + "/category/Hotels/2", Key: "cat:Hotels:2"}, readFixture(t, "category_hotels_page2.html"))
	require.NoError(t, err)
	keys := map[string]bool{}
	for _, item := range res.Next {
		keys[item.Kind+":"+item.Key] = true
	}
	assert.True(t, keys["category:cat:Hotels:3"])
	assert.False(t, keys["category:cat:Hotels:2"])
}
```

- [ ] **Step 2: Run test to verify it fails**

Run: `cd server && go test ./internal/ingest/sources/ethyp -run TestParseCategory -v`
Expected: FAIL with `parseCategory` undefined.

- [ ] **Step 3: Implement `parseCategory`**

Read `#listings .company[data-cmpid]` and for each emit a `KindDetail` item whose Key is the `data-cmpid`, whose URL is the first same-host `/company/{id}/{slug}` href in that block, and whose depth is 3. Read `.pages_container a[rel=next]` and `.pages_container a.pages_no`; accept only same-host `/category/{slug}` or `/category/{slug}/{n}` URLs with no query. Derive the page number from the last path segment, default 1, skip the current page number, and emit `KindCategory` items keyed `cat:{slug}:{page}` at depth 2. Reject `city:` paths.

- [ ] **Step 4: Run test to verify it passes**

Run: `cd server && go test ./internal/ingest/sources/ethyp -run TestParseCategory -v`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add server/internal/ingest/sources/ethyp
git commit -m "feat: discover ethyp companies through category pages"
```

---

### Task 3: Category-to-sector table

**Files:**
- Create: `server/internal/ingest/sources/ethyp/sectors.go`
- Create: `server/internal/ingest/sources/ethyp/sectors_test.go`

**Interfaces:**
- Produces:
  - `var categorySector map[string]string` (site slug → canonical sector slug, 272 entries)
  - `func categoryFor(siteSlug string) (ingest.Category, bool)`
  - `func slugifyLabel(label string) string`

- [ ] **Step 1: Write the failing test**

```go
func TestCategoryForMapsSiteSlugsToCanonicalSectors(t *testing.T) {
	canonical := map[string]bool{
		"exporters": true, "tour-travel-car-rental": true, "importers": true,
		"construction": true, "foreign-suppliers-to-ethiopia": true,
		"government-and-other-organizations": true, "associations-ngos": true,
		"education-university-school-training": true, "automotive": true,
		"family-community": true, "information-technology": true,
		"advertising-promotion": true, "food-beverages": true,
		"business-professional-services": true, "agriculture": true,
		"transport": true, "hospitality": true, "shopping": true,
		"health": true, "manufacturing-industry": true,
	}
	assert.Len(t, categorySector, 272)
	for siteSlug, sectorSlug := range categorySector {
		assert.True(t, canonical[sectorSlug], "%s maps to unknown sector %s", siteSlug, sectorSlug)
	}
}

func TestCategoryForBuildsLabelAndSlug(t *testing.T) {
	hotels, ok := categoryFor("Hotels")
	require.True(t, ok)
	assert.Equal(t, "hospitality", hotels.SectorSlug)
	assert.Equal(t, "Hotels", hotels.SectorLabel)
	assert.Equal(t, "Hotels", hotels.CategoryLabel)
	assert.Equal(t, "hotels", hotels.CategorySlug)

	assoc, ok := categoryFor("Associations")
	require.True(t, ok)
	assert.Equal(t, "associations-ngos", assoc.SectorSlug)

	_, ok = categoryFor("Not_A_Real_Category")
	assert.False(t, ok)
}
```

- [ ] **Step 2: Run test to verify it fails**

Run: `cd server && go test ./internal/ingest/sources/ethyp -run TestCategoryFor -v`
Expected: FAIL because `categorySector` is undefined.

- [ ] **Step 3: Implement the table and lookup**

Generate `categorySector` from `testdata/browse.html`: 15 top-level groups map to the sectors in the spec; `Public & Social Services` gets the explicit overrides (associations, education, government) and defaults to `government-and-other-organizations`. Keep the generated 272 rows sorted by site slug. `categoryFor` returns an `ingest.Category` with `SectorLabel` derived from the canonical label map, `SectorSlug` canonical, `CategoryLabel` the site slug with underscores replaced by spaces, `CategorySlug = slugifyLabel(label)`, and a single-link `Path`.

- [ ] **Step 4: Run test to verify it passes**

Run: `cd server && go test ./internal/ingest/sources/ethyp -run TestCategoryFor -v`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add server/internal/ingest/sources/ethyp
git commit -m "feat: map ethyp categories to canonical sectors"
```

---

### Task 4: Detail parser (JSON-LD and HTML fallback)

**Files:**
- Create: `server/internal/ingest/sources/ethyp/detail.go`
- Create: `server/internal/ingest/sources/ethyp/normalize.go`
- Create: `server/internal/ingest/sources/ethyp/detail_test.go`
- Add: `server/internal/ingest/sources/ethyp/testdata/company_kalema.html`
- Add: `server/internal/ingest/sources/ethyp/testdata/company_hilton.html`
- Add: `server/internal/ingest/sources/ethyp/testdata/company_no_jsonld.html`
- Add: `server/internal/ingest/sources/ethyp/testdata/company_no_description.html`

**Interfaces:**
- Consumes: `categoryFor`, `identity.NormalizePhone`, `ingest.Record`, `ingest.Phone`, `ingest.Address`, `ingest.Category`, `ingest.Attribute`.
- Produces: `func (a *Adapter) parseDetail(item ingest.WorkItem, body []byte) (ingest.Result, error)` and helper functions private to the package.

- [ ] **Step 1: Write the failing tests**

```go
func TestParseDetailReadsJSONLDAndHTML(t *testing.T) {
	rec := parseFixture(t, "company_kalema.html", "365904")
	assert.Equal(t, "Kalema Hotel", rec.Name)
	assert.Equal(t, "Infront of Shire Bus Station", rec.Address.Street)
	assert.Equal(t, "Axum", rec.Address.City)
	assert.Equal(t, "Ethiopia", rec.Address.Country)
	assert.Empty(t, rec.Emails, "the site publishes no public email")
	assert.NotEmpty(t, rec.Phones)
	assert.Equal(t, "https://kalemahotel.com/", rec.Website)
	assert.Contains(t, rec.Descriptions.Long, "Kalema hotel located")
	require.Len(t, rec.Categories, 1)
	assert.Equal(t, "hotels", rec.Categories[0].CategorySlug)
	assert.Equal(t, "hospitality", rec.Categories[0].SectorSlug)
	assert.Equal(t, "365904", attributeValue(rec, "source_profile_id"))
	assert.Equal(t, "Mr Abrhaley Teklay", attributeValue(rec, "contact_person"))
	assert.Equal(t, "2007", attributeValue(rec, "establishment_year"))
	assert.Equal(t, "11-15", attributeValue(rec, "employees"))
	assert.False(t, hasFlag(rec, "missing_description"))
}

func TestParseDetailAddsRoleLabelledFaxAndDecodesRedir(t *testing.T) {
	rec := parseFixture(t, "company_hilton.html", "363900")
	require.True(t, hasPhoneKind(rec, "fax"))
	assert.Equal(t, "https://www.hilton.com/en/hotels/addhitw-hilton-addis-ababa/", rec.Website)
	assert.Equal(t, "Hilton Worldwide", attributeValue(rec, "contact_person"))
	assert.NotEmpty(t, attributeValue(rec, "working_hours"))
}

func TestParseDetailFallsBackToHTMLWithoutJSONLD(t *testing.T) {
	rec := parseFixture(t, "company_no_jsonld.html", "365904")
	assert.Equal(t, "Kalema Hotel", rec.Name)
	assert.Equal(t, "Axum", rec.Address.City)
	assert.True(t, hasPhoneKind(rec, "mobile"))
	assert.Equal(t, "https://kalemahotel.com/", rec.Website)
}

func TestParseDetailFlagsMissingDescriptionAndInvalidName(t *testing.T) {
	rec := parseFixture(t, "company_no_description.html", "365904")
	assert.True(t, hasFlag(rec, "missing_description"))

	doc := readFixture(t, "company_kalema.html")
	noName := bytes.ReplaceAll(doc, []byte(`id="company_name">Kalema Hotel<`), []byte(`id="company_name"><`))
	res, err := NewWithBase(BaseURL).Parse(ingest.WorkItem{Kind: KindDetail, URL: BaseURL + "/company/1/x", Key: "1"}, noName)
	require.NoError(t, err)
	assert.True(t, hasFlag(res.Record, "invalid_name"))
}

func TestParseDetailRawPayloadIsStableAndExcludesCounters(t *testing.T) {
	a := NewWithBase(BaseURL)
	item := ingest.WorkItem{Kind: KindDetail, URL: BaseURL + "/company/365904/Kalema_Hotel", Key: "365904"}
	first, err := a.Parse(item, readFixture(t, "company_kalema.html"))
	require.NoError(t, err)
	second, err := a.Parse(item, readFixture(t, "company_kalema.html"))
	require.NoError(t, err)
	assert.Equal(t, first.Record.Raw, second.Record.Raw)

	raw, err := json.Marshal(first.Record.Raw)
	require.NoError(t, err)
	for _, forbidden := range []string{"review", "photo", "product", "last_update", "registered_with"} {
		assert.NotContains(t, strings.ToLower(string(raw)), forbidden)
	}
}
```

- [ ] **Step 2: Run test to verify it fails**

Run: `cd server && go test ./internal/ingest/sources/ethyp -run TestParseDetail -v`
Expected: FAIL because `parseDetail` is undefined.

- [ ] **Step 3: Implement the detail parser and normalizers**

`detail.go`:

- Parse JSON-LD with `doc.Find('script[type="application/ld+json"]')`, accept `LocalBusiness`, and tolerate an `@graph` wrapper.
- Name: JSON-LD `name` → `#company_name` → `h1` with a trailing ` - {City}, Ethiopia` removed.
- Address: JSON-LD `PostalAddress` first; otherwise split `#company_address` text on commas, treat trailing `Ethiopia` as country and the preceding segment as city, everything before as street.
- Phones: every `a[href^='tel:']` inside `#company_item`, role from its `.info .label` (`Mobile phone` → mobile, `Contact number`/`Telephone` → office, `Fax` → fax, else other), plus JSON-LD `telephone` as `office`; dedupe with `identity.NormalizePhone`.
- Website: JSON-LD `url`; else `.weblinks a[href*='/redir/']` → query `u`; else a direct http(s) link. Percent-decode, add `https://` when scheme-less, reject non-http(s).
- Description: `.info .text.desc` text/HTML.
- Categories: every `a.profile_category`; use `categoryFor(siteSlug)`; skip unknown categories and set `sector_unmapped`. Keywords (`a.profile_keyword`) go to the `keywords` attribute.
- Attributes: `business_name`, `source_profile_id` (item key), `address`, `website`, `telephone`, `telephone_2…`, `contact_person`, `company_manager`, `working_hours`, `establishment_year`, `employees`, `logo_url`, `description_long`, `categories`, `keywords`, `verified`, `years_in_business`, `geo`, `links`, `capture_flags`.
- Flags: `missing_description`, `missing_address`, `missing_website`, `no_categories`, `sector_unmapped`, `placeholder_logo`, `invalid_name`.
- `Raw` whitelist exactly the stable fields listed in the spec; no counters or dates.

`normalize.go` holds address splitting, role normalization, website normalization, `slugifyLabel`, whitespace collapsing, and the logo-placeholder check (path contains `/img/def/`).

- [ ] **Step 4: Run test to verify it passes**

Run: `cd server && go test ./internal/ingest/sources/ethyp -run TestParseDetail -v`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add server/internal/ingest/sources/ethyp
git commit -m "feat: parse ethyp company profiles"
```

---

### Task 5: Runtime, config, and authority wiring

**Files:**
- Modify: `server/internal/config/config.go` (add budget field near the other source budgets)
- Modify: `server/cmd/crawler/sources.go` (import, spec row, adapter constructor)
- Modify: `server/internal/ingest/publish/authority.go` (field lists, `isDirectoryDataSource`)
- Modify: `server/cmd/crawler/main_test.go`
- Modify: `server/internal/admin/store_test.go`
- Modify: `server/internal/api/handlers/admin_test.go`
- Modify: `server/internal/ingest/publish/authority_test.go`

**Interfaces:**
- Consumes: `ethyp.New()`, `ethyp.Adapter.Name()`, config field.
- Produces: `EthypDailyRequestBudget int64` (`env:"ETHYP_DAILY_REQUEST_BUDGET" envDefault:"10000"`), `ethypAdapter() ingest.PageSource`, one `pageSourceSpec` with `Name: "ethyp"`, `Directory: true`, `RefreshOwnFields: true`.

- [ ] **Step 1: Write the failing tests**

Add `assert.True(t, seen["ethyp"])` to `TestPageSourceSpecsAreComplete`, and:

```go
func TestLoadConfigRequiresContactURLForEthyp(t *testing.T) {
	cfg := testConfig()
	cfg.CrawlerContactURL = ""
	deps, capture := testCLIDeps(t, cfg, &cliRuntime{})
	err := run([]string{"run", "--source", "ethyp"}, deps)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "CRAWLER_CONTACT_URL")
	assert.ErrorIs(t, err, errUsage)
	assert.Equal(t, 0, capture.calls)
}
```

In `authority_test.go`, add a test that an `ethyp` directory record sets `unverified_directory`, `missing_tin`, and does not replace a stronger existing `address` value. In admin tests change the expected crawler-source list to five names, with `ethyp` after `addisbiz` (trust rank 45) and before `unknown`.

- [ ] **Step 2: Run tests to verify they fail**

Run: `cd server && go test ./cmd/crawler ./internal/ingest/publish ./internal/admin ./internal/api/handlers -run 'Ethyp|PageSourceSpecs|CrawlerSources|Overview' -v`
Expected: FAIL with missing source/field.

- [ ] **Step 3: Implement the wiring**

Add the config field next to `EthioJobsDailyRequestBudget`. Import the package in `sources.go`, add the spec row after `ethiojobs`, and add `func ethypAdapter() ingest.PageSource { return ethyp.New() }`. Append `ethyp` last to `registered_name`, `trade_name`, `website`, and `address` authority lists; add it to `isDirectoryDataSource`. Leave `contact_email` unchanged.

- [ ] **Step 4: Run tests to verify they pass**

Run: `cd server && go test ./cmd/crawler ./internal/ingest/publish ./internal/admin ./internal/api/handlers`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add server
git commit -m "feat: register the ethyp crawler source"
```

---

### Task 6: Migration 014 and database expectations

**Files:**
- Create: `server/internal/database/migrations/014_ethyp_source.sql`
- Modify: `server/internal/database/migrations_shared_test.go`

**Interfaces:**
- Produces: `businesses.chk_data_source` includes `ethyp`; `source_registry` row `('ethyp', 'Ethiopia YP', 'page', 45, true, ..., true, true)`; `crawl_control` row seeded `stopped`; 20 `sector_aliases` rows for `ethyp`.

- [ ] **Step 1: Write the failing tests**

Add `TestEthypSourceSeed` mirroring `TestEthiojobsSourceSeed`: desired state `stopped`, alias count 20, insert a `data_source='ethyp'` business, and assert display name, kind, rank 45, and both capability flags. Update the registry seed list to include `{"ethyp", 45}`; update the accepted data-source loop with `ethyp`; update the post-Up/Down registry count to 8.

- [ ] **Step 2: Run test to verify it fails**

Run: `cd server && go test ./internal/database -run 'Ethyp|SharedMigrationsUpDown|SharedIngestionSchema' -v`
Expected: FAIL because migration 014 does not exist.

- [ ] **Step 3: Write migration 014**

Follow `013_ethiojobs_source.sql`: extend `chk_data_source`, insert the registry row with `supports_retry`/`supports_reindex` true, seed `crawl_control` `stopped`, seed canonical aliases with
`INSERT INTO sector_aliases (source, alias_slug, sector_id) SELECT 'ethyp', slug, id FROM sectors;`,
and use the same refusing-`Down` block that names every referring table and raises `cannot remove ethyp: ...`.

- [ ] **Step 4: Run test to verify it passes**

Run: `cd server && go test ./internal/database -run 'Ethyp|SharedMigrationsUpDown|SharedIngestionSchema' -v`
Expected: PASS (Docker required).

- [ ] **Step 5: Commit**

```bash
git add server/internal/database
git commit -m "feat: seed the ethyp source registry"
```

---

### Task 7: Dry-run crawl test, deployment, and runbook

**Files:**
- Create: `server/internal/ingest/sources/ethyp/crawl_test.go`
- Modify: `docker-compose.prod.yml`
- Modify: `.github/workflows/ci-cd.yml`
- Modify: `docs/runbooks/deployment.md`
- Modify: `README.md` (source list/adapter tree, if it names each source)
- Modify: `docs/superpowers/specs/2026-12-01-ethyp-source-design.md` only if an implementation discovery changes a decision.

**Interfaces:**
- Consumes: everything above.
- Produces: an `httptest` site that serves browse → category → detail, and production deployment rows.

- [ ] **Step 1: Write the failing dry-run test**

```go
func TestDryRunWalksBrowseCategoryAndDetail(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/browse-business-directory":
			io.WriteString(w, browsePageWithOneCategory)
		case "/category/Hotels":
			io.WriteString(w, categoryPageWithOneCompany)
		case "/company/101/Example_Hotel":
			io.WriteString(w, detailPage)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	src := pagecrawl.New(NewWithBase(srv.URL), nil, pagecrawl.Options{DryRun: true})
	require.NoError(t, src.Run(context.Background(), ingest.Deps{
		Fetch: fetch.New(...), Publish: allowAllPublisher{}, Store: nil,
		Config: ingest.Config{Source: "ethyp", MaxDepth: 6, MaxAttempts: 1},
		Log: zerolog.Nop(),
	}))
	// Assert one record named "Example Hotel" was written to the dry-run output.
}
```

Use the existing `reporterjobs/crawl_test.go` and `ethiojobs/crawl_test.go` helpers for the fetcher/publisher shape rather than inventing new ones.

- [ ] **Step 2: Run test to verify it fails**

Run: `cd server && go test ./internal/ingest/sources/ethyp -run TestDryRun -v`
Expected: FAIL until the httptest pages are wired.

- [ ] **Step 3: Implement the test server and deployment rows**

Complete the test with trimmed inline HTML from the fixtures. Add `hubel-crawler-ethyp` to `docker-compose.prod.yml` with `ETHYP_DAILY_REQUEST_BUDGET: ${ETHYP_DAILY_REQUEST_BUDGET:-10000}`, add it to the CI health service loop, and add the runbook service row, first-run expectation (~21,000 requests, ~2 days at 1 req/s), log command, and measurement queries from spec §10. Update the README's source list and adapter tree.

- [ ] **Step 4: Run the full verification**

```bash
cd server
gofmt -l . | tee /tmp/gofmt.out; test ! -s /tmp/gofmt.out
go vet ./...
go build ./...
go test ./...
```

Expected: `gofmt` prints nothing, vet/build clean, all tests pass (Docker-backed database tests included).

- [ ] **Step 5: Commit**

```bash
git add .
git commit -m "chore: deploy and document the ethyp crawler"
```

---

## Self-Review Notes

- Spec §8.1–8.6 map to Tasks 1–6; §8.7 verification maps to Tasks 1–7; §10 measurement is in Task 7's runbook edit.
- The source deliberately captures no email; `contact_email` authority is unchanged and the adapter leaves `Emails` empty unless a `mailto:` appears.
- Trust rank 45 and last-place authority are pinned in Tasks 5 and 6.
- All tests use committed fixtures; no test depends on the live site.
