# Ethiojobs Source and Page-Source Registry Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Add `ethiojobs` as a fourth ingestion source and replace the per-source crawler wiring with a single page-source registry table.

**Architecture:** A pure `ethiojobs` `PageSource` seeds the flat company sitemap and parses each profile from the page's `__NEXT_DATA__` JSON (with an HTML fallback). In `cmd/crawler`, a `pageSourceSpec` table derives budgets, publishers, indexers, deps, and the dry-run path for every page source; eTrade keeps its bespoke branch because it is job/range driven. The shared publisher gains `ethiojobs` authority and directory-flag entries.

**Tech Stack:** Go 1.25, `pagecrawl`, `goquery`, `encoding/json`/`encoding/xml`, pgx v5, goose, sqlc (unchanged queries), testcontainers.

**Spec:** `docs/superpowers/specs/2026-11-29-ethiojobs-source-and-registry-design.md`

## Global Constraints

- Source name is exactly `ethiojobs`; display name `Ethiojobs`; kind `page`; trust rank `38`.
- Daily budget env var `ETHIOJOBS_DAILY_REQUEST_BUDGET`, default `10000`.
- Discovery is `https://ethiojobs.net/sitemap-companies.xml` (one request, ~5,738 urls).
- Shared fetcher policy is untouched: 1 req/sec, robots.txt, budget, kill switch.
- `publish.Config.Directory` stays true for `ethiojobs`; TIN is never canonical for a directory source.
- The adapter never fetches, never writes, and never reads the database.
- Volatile payload fields (`active_jobs`, `active_jobs_count`, `job_view_count`, counters) and encrypted id blobs never enter the hashed `Record`.
- Every task ends with `gofmt`, the focused tests, and a commit.

## Review Focus

Each line is a failure mode the spec implies but no single task's happy-path test covers; the owning task adds the test.

1. A detail page whose `__NEXT_DATA__` is missing, wrapped differently, or unparseable must still yield a record from the rendered HTML, never a permanent-error loop. (Task 3)
2. Two fetches of the same profile with changed job counters must produce byte-identical records, or every run rewrites all 5,738 rows. (Task 2)
3. A profile with no industry, no phone, and no description must still create a business; missing fields are flags, not failures. (Tasks 3, 4)
4. `serve --source ethiojobs` must run with ethiojobs' own `Config.Source` and budget, never AddisBiz's deps. (Task 6)
5. Portal contacts (`0116198020`, `+251116198020`, the portal email domain) must never become a company's phone or canonical email. (Tasks 3, 8)

---

## File Structure

- `server/internal/ingest/sources/ethiojobs/adapter.go` — source constants, `Adapter`, `New`, `NewWithBase`, `Seeds`, `Accepts`, `Parse` dispatch.
- `server/internal/ingest/sources/ethiojobs/sitemap.go` — sitemap index/urlset parsing, `companySlug`, dedupe builder.
- `server/internal/ingest/sources/ethiojobs/detail.go` — `__NEXT_DATA__` decode and walk, HTML fallback, record assembly, attributes, raw whitelist.
- `server/internal/ingest/sources/ethiojobs/industries.go` — `industrySector`/`parentSector` maps and `industrySlug`.
- `server/internal/ingest/sources/ethiojobs/normalize.go` — phone/email/website cleanup and portal-contact exclusion.
- `server/internal/ingest/sources/ethiojobs/testdata/` — one real profile page, one page with `__NEXT_DATA__` stripped, one trimmed sitemap.
- `server/cmd/crawler/sources.go` — `pageSourceSpec`, `pageSourceSpecs`, `pageSpec`, `pageDeps`.
- `server/internal/database/migrations/013_ethiojobs_source.sql` — registry row, control row, aliases, check constraint, refusing Down.

---

### Task 1: Adapter skeleton, seeds, sitemap discovery

**Files:**
- Create: `server/internal/ingest/sources/ethiojobs/adapter.go`
- Create: `server/internal/ingest/sources/ethiojobs/sitemap.go`
- Create: `server/internal/ingest/sources/ethiojobs/detail.go` (stub returning a permanent error)
- Test: `server/internal/ingest/sources/ethiojobs/adapter_test.go`
- Test: `server/internal/ingest/sources/ethiojobs/sitemap_test.go`

**Interfaces:**
- Produces: `New() *Adapter`, `NewWithBase(baseURL string) *Adapter`, `(a *Adapter) Name() string`, `Seeds() []ingest.WorkItem`, `Accepts(kind, contentType string) bool`, `Parse(item ingest.WorkItem, body []byte) (ingest.Result, error)`, `companySlug(raw string) (string, bool)`.
- Produces: constants `BaseURL = "https://ethiojobs.net"`, `KindSitemap = "sitemap"`, `KindDetail = "detail"`, `recordKind = "company"`, `sitemapCompaniesPath = "/sitemap-companies.xml"`.

- [ ] **Step 1: Write the failing tests**

```go
func TestSeedsCompaniesSitemap(t *testing.T) {
	seeds := New().Seeds()
	require.Len(t, seeds, 1)
	assert.Equal(t, KindSitemap, seeds[0].Kind)
	assert.Equal(t, BaseURL+sitemapCompaniesPath, seeds[0].URL)
	assert.Equal(t, "index", seeds[0].Key)
	assert.Equal(t, 0, seeds[0].Depth)
}

func TestAcceptsSitemapXMLAndDetailHTML(t *testing.T) {
	a := New()
	assert.True(t, a.Accepts(KindSitemap, "application/xml; charset=UTF-8"))
	assert.True(t, a.Accepts(KindSitemap, "text/xml"))
	assert.True(t, a.Accepts(KindDetail, "text/html; charset=utf-8"))
	assert.False(t, a.Accepts(KindDetail, "application/xml"))
	assert.False(t, a.Accepts(KindSitemap, "text/html"))
}

func TestSitemapKeepsCompanyURLs(t *testing.T) {
	body := []byte(`<urlset xmlns="http://www.sitemaps.org/schemas/sitemap/0.9">
	  <url><loc>https://ethiojobs.net/companies/rti-international</loc></url>
	  <url><loc>https://ethiojobs.net/companies/zoa</loc></url>
	  <url><loc>https://ethiojobs.net/jobs/abc</loc></url>
	  <url><loc>https://elsewhere.example/companies/nope</loc></url>
	</urlset>`)
	res, err := New().Parse(ingest.WorkItem{Kind: KindSitemap, URL: BaseURL + sitemapCompaniesPath, Key: "index", Depth: 0}, body)
	require.NoError(t, err)
	require.Len(t, res.Next, 2)
	assert.Equal(t, []string{"rti-international", "zoa"}, keysOf(res.Next))
	assert.Equal(t, KindDetail, res.Next[0].Kind)
	assert.Equal(t, 1, res.Next[0].Depth)
	assert.Equal(t, "https://ethiojobs.net/companies/rti-international", res.Next[0].URL)
}

func TestSitemapIndexAlsoAccepted(t *testing.T) {
	// The site may split the flat urlset later; the parser must still work.
	body := []byte(`<sitemapindex xmlns="http://www.sitemaps.org/schemas/sitemap/0.9">
	  <sitemap><loc>https://ethiojobs.net/sitemap-companies-1.xml</loc></sitemap>
	</sitemapindex>`)
	res, err := New().Parse(ingest.WorkItem{Kind: KindSitemap, URL: BaseURL + sitemapCompaniesPath, Key: "index", Depth: 0}, body)
	require.NoError(t, err)
	require.Len(t, res.Next, 1)
	assert.Equal(t, KindSitemap, res.Next[0].Kind)
	assert.Equal(t, "sitemap-companies-1.xml", res.Next[0].Key)
	assert.Equal(t, 1, res.Next[0].Depth)
}

func TestCompanySlug(t *testing.T) {
	cases := []struct{ raw, want string; ok bool }{
		{"https://ethiojobs.net/companies/rti-international", "rti-international", true},
		{"https://ethiojobs.net/companies/zoa/", "zoa", true},
		{"https://www.ethiojobs.net/companies/zoa", "zoa", true},
		{"https://ethiojobs.net/companies/", "", false},
		{"https://ethiojobs.net/companies/a/b", "", false},
		{"https://ethiojobs.net/companies/a?page=2", "", false},
		{"https://ethiojobs.net/jobs/abc", "", false},
		{"https://elsewhere.example/companies/a", "", false},
		{"ftp://ethiojobs.net/companies/a", "", false},
	}
	for _, c := range cases {
		got, ok := New().companySlug(c.raw)
		assert.Equal(t, c.ok, ok, c.raw)
		assert.Equal(t, c.want, got, c.raw)
	}
}

func TestSitemapMalformedIsPermanent(t *testing.T) {
	_, err := New().Parse(ingest.WorkItem{Kind: KindSitemap, URL: BaseURL, Key: "index"}, []byte(`<urlset><url>`))
	require.Error(t, err)
	assert.ErrorIs(t, err, ingest.ErrPermanent)
}
```

- [ ] **Step 2: Run the tests to verify they fail**

Run: `cd server && go test ./internal/ingest/sources/ethiojobs -count=1`
Expected: build failure — `undefined: New`, `undefined: KindSitemap`.

- [ ] **Step 3: Implement the package skeleton and sitemap parser**

Mirror `server/internal/ingest/sources/reporterjobs/` for structure and comment style, with these differences. `keysOf` is a test helper in this file that maps work items to their keys.

- `Seeds()` returns one `KindSitemap` item at depth 0 pointing at `/sitemap-companies.xml`.
- `parseSitemap` handles both shapes: when the document has `<sitemap>` children, emit child sitemaps at depth 1 only for same-host paths containing `sitemap-companies`; otherwise emit `KindDetail` items at depth 1 for same-host `/companies/{slug}` URLs.
- `companySlug` follows reporterjobs' rules (http/https, same host, exact `/company/`-style presence, one segment, no query/fragment), applied to `/companies/`.
- Wrap XML errors as `fmt.Errorf("ethiojobs: parse sitemap %q: %w: %w", item.URL, err, ingest.ErrPermanent)`.
- Dedupe with a builder keyed by `kind + "\x00" + key`, preserving order.
- `detail.go` holds a temporary `parseDetail` returning `fmt.Errorf("ethiojobs: detail parsing not implemented: %w", ingest.ErrPermanent)`.

- [ ] **Step 4: Run the tests to verify they pass**

Run: `cd server && gofmt -l internal/ingest/sources/ethiojobs && go test ./internal/ingest/sources/ethiojobs -count=1`
Expected: PASS, no gofmt output.

- [ ] **Step 5: Commit**

```bash
git add server/internal/ingest/sources/ethiojobs
git commit -m "feat: add ethiojobs sitemap discovery"
```

---

### Task 2: Profile extraction from `__NEXT_DATA__`

**Files:**
- Modify: `server/internal/ingest/sources/ethiojobs/detail.go`
- Create: `server/internal/ingest/sources/ethiojobs/testdata/company.html`
- Test: `server/internal/ingest/sources/ethiojobs/detail_test.go`

**Interfaces:**
- Consumes: `ingest.NormalizeEmail`, `ingest.IsPlaceholderEmail`, `identity.NormalizePhone`.
- Produces: `parseDetail(item ingest.WorkItem, body []byte) (ingest.Result, error)` returning `Result{Record: *ingest.Record}` with `Attributes` and `Raw`.
- Produces attribute keys: `business_name`, `name_legal`, `website`, `email`, `email_2`, `telephone`, `logo_url`, `industry`, `industry_2`, `sector`, `description_long`, `links`, `capture_flags`, `source_profile_id`, `tin`.

- [ ] **Step 1: Capture the fixture**

Save one real page from `https://ethiojobs.net/companies/rti-international` as `testdata/company.html` (about 99 KB). Trim `active_jobs` to one entry so the file stays reviewable; keep `active_jobs_count`, `job_view_count`, `listings_id`, `name`, `name_legal`, `logo`, `description`, `phone`, `email`, `website`, `industry`, `social`.

- [ ] **Step 2: Write the failing tests**

```go
const wantName = "RTI International"

func parseFixture(t *testing.T) *ingest.Record {
	t.Helper()
	body, err := os.ReadFile("testdata/company.html")
	require.NoError(t, err)
	res, err := New().Parse(detailItem("rti-international"), body)
	require.NoError(t, err)
	require.NotNil(t, res.Record)
	return res.Record
}

func detailItem(slug string) ingest.WorkItem {
	return ingest.WorkItem{Kind: KindDetail, URL: BaseURL + "/companies/" + slug, Key: slug, Depth: 1}
}

func TestParseDetailCapturesStructuredProfile(t *testing.T) {
	rec := parseFixture(t)

	assert.Equal(t, wantName, rec.Name)
	assert.Equal(t, "rti-international", rec.SourceKey)
	assert.Equal(t, "company", rec.Kind)
	assert.Equal(t, BaseURL+"/companies/rti-international", rec.SourceURL)
	assert.Equal(t, "bteka@rti.org", rec.Emails[0])
	assert.Equal(t, "https://www.rti.org/idg", rec.Website)
	assert.Empty(t, rec.Phones)
	assert.Equal(t, "International Development", attributeValue(t, rec, "industry"))
	assert.Equal(t, "Development", attributeValue(t, rec, "sector"))
	assert.Contains(t, rec.Descriptions.Long, "research institutes")
	assert.Contains(t, rec.Descriptions.LongHTML, "<p>")
	assert.Empty(t, rec.Flags, "publisher owns canonical flags")
}

func TestParseDetailAttributesUseStableIDs(t *testing.T) {
	rec := parseFixture(t)
	assert.Equal(t, "3ae22eccbf", attributeValue(t, rec, "source_profile_id"))
	assert.Equal(t, "RTI International", attributeValue(t, rec, "name_legal"))
	assert.NotEmpty(t, attributeValue(t, rec, "logo_url"))
}

func TestParseDetailPayloadIsStable(t *testing.T) {
	first, err := json.Marshal(parseFixture(t))
	require.NoError(t, err)

	body, err := os.ReadFile("testdata/company.html")
	require.NoError(t, err)
	// Change every volatile value the page publishes.
	changed := strings.NewReplacer(
		`"active_jobs_count":3`, `"active_jobs_count":17`,
		`"job_view_count":1827`, `"job_view_count":90001`,
		`"applications_count":24`, `"applications_count":99`,
		`"id":"eyJpdiI6`, `"id":"eyJpdiI6X`,
	).Replace(string(body))
	res, err := New().Parse(detailItem("rti-international"), []byte(changed))
	require.NoError(t, err)
	second, err := json.Marshal(res.Record)
	require.NoError(t, err)

	assert.Equal(t, string(first), string(second),
		"counters and encrypted ids must not change the hashed record")
}

func TestParseDetailToleratesContactShapes(t *testing.T) {
	// contacts arrives as {phone,email}, as ["phone","..."], or as [].
	for _, shape := range []string{
		`{"phone":"251114668027","email":"info@example.org"}`,
		`["phone","251114668027"]`,
		`[]`,
	} {
		body := withCompanyField(t, "contacts", shape)
		res, err := New().Parse(detailItem("shape"), []byte(body))
		require.NoError(t, err, shape)
		require.NotNil(t, res.Record, shape)
	}
}
```

`withCompanyField`, `attributeValue`, `hasFlag`, `readFixture`, and `keysOf` are test helpers local to the package; implement them in the test file (`readFixture` returns the raw `testdata/company.html` bytes, `withCompanyField` rewrites one company key inside the `__NEXT_DATA__` JSON).

Also add the TIN rule test:

```go
func TestTinStaysAnAttribute(t *testing.T) {
	body := withCompanyField(t, "social", `{"tinNumber":"0001796424"}`)
	res, err := New().Parse(detailItem("tin"), []byte(body))
	require.NoError(t, err)
	assert.Empty(t, res.Record.TIN, "a directory TIN is never canonical")
	assert.Equal(t, "0001796424", attributeValue(t, res.Record, "tin"))
}
```

- [ ] **Step 3: Run the tests to verify they fail**

Run: `cd server && go test ./internal/ingest/sources/ethiojobs -run 'TestParseDetail' -count=1`
Expected: FAIL — the stub returns "detail parsing not implemented".

- [ ] **Step 4: Implement the JSON extraction path**

- Decode the `<script id="__NEXT_DATA__">` body with `json.Unmarshal` into `map[string]any`.
- Locate the company object with a recursive walk: the first map that has a string `name`, a `listings_id`, and any of `email`/`phone`/`website`/`industry`. Do not hard-code the path.
- Build the record:
  - `Name` from `name`; `name_legal` attribute.
  - `Website` from `website`, normalized by `normalizeWebsite` (Task 4 provides it; until then inline a local helper that trims and prefixes `https://` when the value has no scheme and contains a dot).
  - `Emails` from `email` plus `mailto:` links in the description, via `ingest.NormalizeEmail`, deduped case-insensitively, skipping placeholders.
  - `Phones` from `phone` and `contacts`, via `normalizePhones`.
  - `Descriptions.Long`/`LongHTML` from `description`; keep empty when absent.
  - `Logo` from `logo`, joined onto `https://pub-f30882b481294faa997a4d11ff77ce65.r2.dev/` when it is a bare path.
  - `Categories` from the industry (Task 4).
  - Attributes and `Raw` exactly as the spec's §8.3 whitelist. `Raw` must be built key by key — never by copying the decoded map.
- Return `ingest.Result{Record: rec}` even when `Name` is empty.

- [ ] **Step 5: Run the tests to verify they pass**

Run: `cd server && gofmt -l internal/ingest/sources/ethiojobs && go test ./internal/ingest/sources/ethiojobs -count=1`
Expected: PASS.

- [ ] **Step 6: Commit**

```bash
git add server/internal/ingest/sources/ethiojobs
git commit -m "feat: capture ethiojobs profiles from next data"
```

---

### Task 3: HTML fallback, portal exclusion, capture flags

**Files:**
- Modify: `server/internal/ingest/sources/ethiojobs/detail.go`
- Create: `server/internal/ingest/sources/ethiojobs/testdata/company_no_next_data.html`
- Test: `server/internal/ingest/sources/ethiojobs/detail_test.go`

**Interfaces:**
- Produces: `captureFlags(rec *ingest.Record, industry, logo string) []string` values `missing_description`, `industry_missing`, `industry_unmapped` (Task 4 supplies `industry_unmapped`), `placeholder_logo`.

- [ ] **Step 1: Write the failing tests**

```go
func TestParseDetailFallsBackToRenderedHTML(t *testing.T) {
	body, err := os.ReadFile("testdata/company_no_next_data.html")
	require.NoError(t, err)
	res, err := New().Parse(detailItem("rti-international"), body)
	require.NoError(t, err)
	require.NotNil(t, res.Record)

	assert.Equal(t, wantName, res.Record.Name)
	assert.Equal(t, "https://www.rti.org/idg", res.Record.Website)
	assert.NotEmpty(t, attributeValue(t, res.Record, "logo_url"))
	assert.Contains(t, res.Record.Descriptions.Long, "research institutes")
	assert.False(t, hasFlag(t, res.Record, "missing_description"))
}

func TestParseDetailGarbagePayloadStillYieldsRecord(t *testing.T) {
	body := strings.Replace(string(readFixture(t)), `<script id="__NEXT_DATA__"`, `<script id="__NEXT_DATA__" type="x"`, 1)
	body = strings.Replace(body, `</script>`, ``, 1) // unparseable
	res, err := New().Parse(detailItem("broken"), []byte(body))
	require.NoError(t, err)
	require.NotNil(t, res.Record)
	assert.Equal(t, "broken", res.Record.SourceKey)
}

func TestPortalContactsAreExcluded(t *testing.T) {
	body := readFixture(t)
	body = strings.Replace(body, `"phone":null`, `"phone":"0116198020"`, 1)
	res, err := New().Parse(detailItem("portal"), []byte(body))
	require.NoError(t, err)
	assert.NotContains(t, fmt.Sprint(res.Record.Phones), "0116198020")
	assert.NotContains(t, res.Record.Emails, "support@ethiojobs.net")
}

func TestFlagsForEmptyProfile(t *testing.T) {
	body := `<figure><h1 class="heading1">Bare Co</h1></figure>`
	body += `<script id="__NEXT_DATA__" type="application/json">{"props":{"pageProps":{"company":{"name":"Bare Co","listings_id":"abc","description":"","phone":null,"email":null,"website":null,"industry":null}}}}</script>`
	res, err := New().Parse(detailItem("bare"), []byte(body))
	require.NoError(t, err)
	rec := res.Record
	assert.Equal(t, "Bare Co", rec.Name)
	assert.True(t, hasFlag(t, rec, "missing_description"))
	assert.True(t, hasFlag(t, rec, "industry_missing"))
	assert.Empty(t, rec.Categories)
}
```

- [ ] **Step 2: Run the tests to verify they fail**

Run: `cd server && go test ./internal/ingest/sources/ethiojobs -run 'TestParseDetailFallsBack|TestParseDetailGarbage|TestPortalContacts|TestFlagsForEmpty' -count=1`
Expected: FAIL on the missing fallback/flags.

- [ ] **Step 3: Implement the fallback and exclusions**

- When the JSON script is absent, unparseable, or yields no company object, parse the DOM with `goquery`: `h1.heading1`, `div.company-tag` (industry), `img.company-detail-logo` (logo), `div.company-detail-text` (description HTML), `a[href^=mailto:]`, and `a[href]` in `div.company-detail-social` (links).
- Never return an error for a structurally valid HTML page; only an unreadable body is a permanent parse error.
- `portalPhones` is a package-level set containing `0116198020`, `251116198020`, `+251116198020`; drop matching numbers in `normalizePhones`.
- Portal email domains: `ethiojobs.net` (and subdomains) are dropped from `Emails` in `normalizeEmail`, while kept in `Raw` only if the page published them.
- Flags: `missing_description`, `industry_missing` (no industry), `placeholder_logo` (logo path contains `company_detail` or is empty), and Task 4's `industry_unmapped`. Store them as the `capture_flags` attribute (JSON array) and in `Raw["capture_flags"]`.

- [ ] **Step 4: Run the tests to verify they pass**

Run: `cd server && go test ./internal/ingest/sources/ethiojobs -count=1`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add server/internal/ingest/sources/ethiojobs
git commit -m "feat: add ethiojobs html fallback and portal exclusion"
```

---

### Task 4: Industry mapping and normalization

**Files:**
- Create: `server/internal/ingest/sources/ethiojobs/industries.go`
- Create: `server/internal/ingest/sources/ethiojobs/normalize.go`
- Test: `server/internal/ingest/sources/ethiojobs/industries_test.go`
- Test: `server/internal/ingest/sources/ethiojobs/normalize_test.go`

**Interfaces:**
- Produces: `industrySector map[string]string`, `parentSector map[string]string`, `industrySlug(label string) string`, `categoryFor(industry, parent string) (ingest.Category, bool)`, `normalizeWebsite(raw string) string`, `normalizePhones(values []string) []ingest.Phone`, `normalizeEmail(raw string) (string, bool)`.

- [ ] **Step 1: Write the failing tests**

```go
func TestCategoryForMapsIndustryFirst(t *testing.T) {
	cat, ok := categoryFor("International Development", "Development")
	require.True(t, ok)
	assert.Equal(t, "associations-ngos", cat.SectorSlug)
	assert.Equal(t, "Development", cat.SectorLabel)
	assert.Equal(t, "International Development", cat.CategoryLabel)
	assert.Equal(t, "international-development", cat.CategorySlug)

	cat, ok = categoryFor("Construction Materials", "Materials")
	require.True(t, ok)
	assert.Equal(t, "construction", cat.SectorSlug)
}

func TestCategoryForFallsBackToParent(t *testing.T) {
	cat, ok := categoryFor("Unseen Industry", "Information Technology")
	require.True(t, ok)
	assert.Equal(t, "information-technology", cat.SectorSlug)
}

func TestCategoryForUnknownIsEmpty(t *testing.T) {
	_, ok := categoryFor("", "")
	assert.False(t, ok)
	_, ok = categoryFor("Unseen Industry", "Unseen Sector")
	assert.False(t, ok)
}

func TestIndustrySlug(t *testing.T) {
	assert.Equal(t, "international-development", industrySlug("International Development"))
	assert.Equal(t, "trading-companies-and-distributors", industrySlug("Trading Companies & Distributors"))
	assert.Equal(t, "construction-engineering", industrySlug("Construction & Engineering"))
	assert.Equal(t, "diversified-consumer-services-education-services",
		industrySlug("Diversified Consumer Services (Education Services)"))
}

func TestNormalizePhones(t *testing.T) {
	got := normalizePhones([]string{"251114668027", "+251 911 432 784", "0116198020", "", "123"})
	assert.Equal(t, []ingest.Phone{
		{Kind: "office", Number: "+251114668027"},
		{Kind: "office", Number: "+251911432784"},
	}, got)
}

func TestNormalizeWebsite(t *testing.T) {
	cases := map[string]string{
		"www.rti.org/idg":        "https://www.rti.org/idg",
		"http://www.ecx.com.et/": "http://www.ecx.com.et/",
		"":                       "",
		"not a website":          "",
		"https://ethiojobs.net":  "",
	}
	for raw, want := range cases {
		assert.Equal(t, want, normalizeWebsite(raw), raw)
	}
}
```

- [ ] **Step 2: Run the tests to verify they fail**

Run: `cd server && go test ./internal/ingest/sources/ethiojobs -run 'TestCategoryFor|TestIndustrySlug|TestNormalize' -count=1`
Expected: build failure — undefined symbols.

- [ ] **Step 3: Implement the maps and helpers**

Start `industrySector` with the observed industry names, mapped to canonical sector slugs (extend as runbook output shows new ones):

| Industry | Sector slug |
|---|---|
| International Development | associations-ngos |
| Local Development | associations-ngos |
| Construction & Engineering | construction |
| Construction Materials | construction |
| Real Estate Management & Development | construction |
| Trading Companies & Distributors | importers |
| IT Services | information-technology |
| Pharmaceuticals, Biotechnology & Life Sciences | health |
| Diversified Consumer Services (Education Services) | education-university-school-training |
| Food & Staples Retailing | food-beverages |
| Commercial Services & Supplies | business-professional-services |
| Investment Companies (PE) | business-professional-services |
| Machinery | manufacturing-industry |
| Building Products | manufacturing-industry |
| Containers & Packaging | manufacturing-industry |
| Textiles, Apparel & Luxury Goods | manufacturing-industry |
| Personal Products | manufacturing-industry |
| Oil, Gas & Consumables | manufacturing-industry |
| Energy Equipment & Services | manufacturing-industry |

`parentSector`:

| Parent | Sector slug |
|---|---|
| Industrials | manufacturing-industry |
| Materials | manufacturing-industry |
| Energy | manufacturing-industry |
| Utilities | manufacturing-industry |
| Development | associations-ngos |
| Health Care | health |
| Financials | business-professional-services |
| Information Technology | information-technology |
| Consumer Discretionary | shopping |
| Consumer Staples | shopping |
| Real Estate | construction |
| Communication Services | advertising-promotion |
| Transportation | transport |

`categoryFor` returns `SectorLabel` as the published parent title; `SectorSlug` as the canonical slug; `CategoryLabel`/`CategorySlug` as the industry name/slug; `Path` with one link. It returns false only when neither industry nor parent is known.

`industrySlug` lowercases, replaces `&` with `and`, drops parentheses, and joins runs of other characters with `-` (same shape as reporterjobs).

`normalizePhones` uses `identity.NormalizePhone`: keep the e164 form when the raw value has no `+` prefix (ethiojobs publishes `251…`), keep the cleaned raw value when it does; drop values whose last nine digits are empty, drop duplicates by last9, and drop `portalPhones`.

`normalizeWebsite` accepts `http(s)` and schemeless values containing a dot, rejects anything else and any `ethiojobs.net` host.

- [ ] **Step 4: Wire categories and flags into `detail.go`**

Replace the Task 2 inline website helper with `normalizeWebsite`; replace email/phone handling with `normalizeEmail`/`normalizePhones`; when `categoryFor` returns false but an industry string exists, set `industry_unmapped`.

- [ ] **Step 5: Run the tests to verify they pass**

Run: `cd server && gofmt -l internal/ingest/sources/ethiojobs && go test ./internal/ingest/sources/ethiojobs -count=1`
Expected: PASS.

- [ ] **Step 6: Commit**

```bash
git add server/internal/ingest/sources/ethiojobs
git commit -m "feat: map ethiojobs industries to canonical sectors"
```

---

### Task 5: Migration 013

**Files:**
- Create: `server/internal/database/migrations/013_ethiojobs_source.sql`
- Modify: `server/internal/database/migrations_shared_test.go`

**Interfaces:**
- Produces: `source_registry` row `ethiojobs`, `crawl_control` row `stopped`, 20 `sector_aliases`, `chk_data_source` including `ethiojobs`.

- [ ] **Step 1: Write the failing tests**

Add to `migrations_shared_test.go`:

```go
func TestEthiojobsSourceSeed(t *testing.T) {
	pool := newMigratedSharedPool(t)
	ctx := context.Background()

	var desired string
	require.NoError(t, pool.QueryRow(ctx,
		`SELECT desired_state FROM crawl_control WHERE source='ethiojobs'`).Scan(&desired))
	assert.Equal(t, "stopped", desired)

	var aliases int
	require.NoError(t, pool.QueryRow(ctx,
		`SELECT count(*) FROM sector_aliases WHERE source='ethiojobs'`).Scan(&aliases))
	assert.Equal(t, 20, aliases)

	_, err := pool.Exec(ctx, `INSERT INTO businesses
		(registered_name, business_type, operational_status, data_source)
		VALUES ('Ethio Test', 'other', 'unknown', 'ethiojobs')`)
	require.NoError(t, err)

	var displayName, kind string
	var rank int
	var enabled bool
	require.NoError(t, pool.QueryRow(ctx, `
		SELECT display_name, kind, trust_rank, enabled
		FROM source_registry WHERE source='ethiojobs'`).
		Scan(&displayName, &kind, &rank, &enabled))
	assert.Equal(t, "Ethiojobs", displayName)
	assert.Equal(t, "page", kind)
	assert.Equal(t, 38, rank)
	assert.True(t, enabled)
}
```

In `TestSharedIngestionSchema`, add `{"ethiojobs", 38}` to the expected registry seeds between `reporterjobs` and `addisbiz`, and make the `chk_data_source` loop include `ethiojobs`.

- [ ] **Step 2: Run the tests to verify they fail**

Run: `cd server && go test ./internal/database -run 'TestEthiojobsSourceSeed|TestSharedIngestionSchema' -count=1`
Expected: FAIL — no rows / mismatched registry seeds.

- [ ] **Step 3: Write the migration**

Copy `012_reporterjobs_source.sql` and change:

- constraint list adds `ethiojobs`;
- registry row `('ethiojobs', 'Ethiojobs', 'page', 38, true, 'Public employer directory; profiles parsed from structured page data.', true, true)`;
- `crawl_control` note: "Seeded by migration; start the first run from the admin UI.";
- aliases:

```sql
INSERT INTO sector_aliases (source, alias_slug, sector_id)
SELECT 'ethiojobs', slug, id FROM sectors;
```

- the `Down` block checks the same 14 tables for `'ethiojobs'` and raises `cannot remove ethiojobs: % rows in % still reference it; use the source-removal runbook`.

- [ ] **Step 4: Run the migration tests**

Run: `cd server && go test ./internal/database -count=1`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add server/internal/database
git commit -m "feat: register ethiojobs source"
```

---

### Task 6: Config field and page-source registry

**Files:**
- Modify: `server/internal/config/config.go`
- Create: `server/cmd/crawler/sources.go`
- Modify: `server/cmd/crawler/main.go`
- Test: `server/cmd/crawler/main_test.go`
- Test: `server/cmd/crawler/runtime_integration_test.go`

**Interfaces:**
- Produces: `type pageSourceSpec struct { Name string; Adapter func() ingest.PageSource; Budget func(*config.Config) int64; RequiresContactURL bool; Directory bool; RefreshOwnFields bool }`, `var pageSourceSpecs []pageSourceSpec`, `func pageSpec(name string) (pageSourceSpec, bool)`, `func pageDeps(cfg *config.Config, spec pageSourceSpec, fetch ingest.Fetcher, pub ingest.Publisher, idx ingest.Indexer, store *ingeststore.Postgres, log zerolog.Logger) ingest.Deps`.
- Produces: `config.Config.EthioJobsDailyRequestBudget` (`ETHIOJOBS_DAILY_REQUEST_BUDGET`, default `10000`).

- [ ] **Step 1: Write the failing tests**

```go
func TestPageSourceSpecsAreComplete(t *testing.T) {
	seen := map[string]bool{}
	for _, spec := range pageSourceSpecs {
		assert.NotEmpty(t, spec.Name)
		assert.NotNil(t, spec.Adapter, spec.Name)
		assert.NotNil(t, spec.Budget, spec.Name)
		assert.False(t, seen[spec.Name], "duplicate spec %s", spec.Name)
		seen[spec.Name] = true
		assert.Greater(t, spec.Budget(testConfig()), int64(0), spec.Name)
	}
	assert.True(t, seen["addisbiz"])
	assert.True(t, seen["reporterjobs"])
	assert.True(t, seen["ethiojobs"])
}

func TestPageSpecUnknown(t *testing.T) {
	_, ok := pageSpec("etrade")
	assert.False(t, ok, "etrade is not a page source")
	_, ok = pageSpec("nope")
	assert.False(t, ok)
}

func TestLoadConfigRequiresContactURLForEthiojobs(t *testing.T) {
	cfg := testConfig()
	cfg.CrawlerContactURL = ""
	deps, capture := testCLIDeps(t, cfg, &cliRuntime{})

	err := run([]string{"run", "--source", "ethiojobs"}, deps)

	require.Error(t, err)
	assert.Contains(t, err.Error(), "CRAWLER_CONTACT_URL")
	assert.ErrorIs(t, err, errUsage)
	assert.Equal(t, 0, capture.calls)
}

func TestDryRunRuntimeGivesEveryPageSourceItsOwnDeps(t *testing.T) {
	cfg := testConfig()
	cfg.CrawlerDailyRequestBudget = 111
	cfg.ReporterJobsDailyRequestBudget = 222
	cfg.EthioJobsDailyRequestBudget = 333

	rt, err := newRuntime(context.Background(), cfg, nil, pagecrawl.Options{DryRun: true}, dryRunNeeds)
	require.NoError(t, err)

	for _, spec := range pageSourceSpecs {
		require.NotNil(t, rt.Sources[spec.Name], spec.Name)
		assert.Equal(t, spec.Name, rt.DepsBySource[spec.Name].Config.Source, spec.Name)
		assert.Equal(t, spec.Budget(cfg), rt.DepsBySource[spec.Name].Config.DailyRequestBudget, spec.Name)
		assert.Equal(t, spec.Budget(cfg), rt.Budgets[spec.Name], spec.Name)
	}
	assert.Equal(t, "addisbiz", rt.Deps.Config.Source, "rt.Deps stays the AddisBiz default")
}
```

Add to `runtime_integration_test.go`:

```go
func TestRuntimeIncludesEthiojobs(t *testing.T) {
	// same container bootstrap as TestRuntimeIncludesReporterjobs
	cfg.EthioJobsDailyRequestBudget = 4321
	rt, err := newRuntime(ctx, cfg, pool, pagecrawl.Options{}, serveNeeds)
	require.NoError(t, err)

	require.NotNil(t, rt.Sources["ethiojobs"])
	deps := rt.DepsBySource["ethiojobs"]
	require.NotNil(t, deps.Publish)
	assert.Equal(t, "ethiojobs", deps.Config.Source)
	assert.Equal(t, int64(4321), deps.Config.DailyRequestBudget)
	assert.NotNil(t, rt.DepsBySource["etrade"].Publish, "the etrade block must not replace the map")
	assert.NotNil(t, rt.DepsBySource["reporterjobs"].Publish)
}
```

- [ ] **Step 2: Run the tests to verify they fail**

Run: `cd server && go test ./cmd/crawler -run 'TestPageSource|TestLoadConfigRequiresContactURLForEthiojobs|TestDryRunRuntimeGivesEveryPageSource' -count=1`
Expected: build failure — undefined `pageSourceSpecs`, `EthioJobsDailyRequestBudget`.

- [ ] **Step 3: Add the config field**

In `config.go`, next to the reporterjobs field:

```go
// Ethiojobs source. Shared crawler defaults still apply; this is the
// per-source daily request cap.
EthioJobsDailyRequestBudget int64 `env:"ETHIOJOBS_DAILY_REQUEST_BUDGET" envDefault:"10000"`
```

- [ ] **Step 4: Write `sources.go`**

Implement the table exactly as the spec's §8.1 shows, with the three specs and:

```go
func pageSpec(name string) (pageSourceSpec, bool) {
	for _, spec := range pageSourceSpecs {
		if spec.Name == name {
			return spec, true
		}
	}
	return pageSourceSpec{}, false
}
```

`pageDeps` builds the same `ingest.Config` reporterjobs uses today, from the shared `Crawler*` values, with `Source: spec.Name` and `DailyRequestBudget: spec.Budget(cfg)`.

- [ ] **Step 5: Rewrite `newRuntime` around the table**

- Start `rt.Budgets` empty and fill it from `pageSourceSpecs`.
- Keep the store, fetcher, repository, searcher, reindexer setup as-is.
- Delete the standalone addisbiz publisher/indexer/`rt.Deps` block and the reporterjobs block; replace both with one loop over `pageSourceSpecs` that builds a publisher (when `needPublisher`), an indexer (when `needIndexer`), the deps via `pageDeps`, stores them in `rt.DepsBySource`, and registers `pagecrawl.New(spec.Adapter(), store, opts)` in `rt.Sources` when `needSources`.
- After the loop, set `rt.Deps = rt.DepsBySource["addisbiz"]`.
- In the eTrade block, change `rt.Budgets`/`rt.DepsBySource` assignments to inserts (`rt.Budgets["etrade"] = …`, `rt.DepsBySource["etrade"] = …`) and add a comment: `// eTrade is job/range driven, not a PageSource; it keeps its own branch.`
- Delete the now-unused addisbiz/reporterjobs publisher and indexer locals.

- [ ] **Step 6: Route `cmdRun` through the table**

Replace the hardcoded contact-URL condition with:

```go
if spec, ok := pageSpec(*source); ok && spec.RequiresContactURL &&
	strings.TrimSpace(cfg.CrawlerContactURL) == "" {
	return usagef("run: CRAWLER_CONTACT_URL is required for %s", *source)
}
```

- [ ] **Step 7: Run the tests**

Run: `cd server && gofmt -l cmd/crawler internal/config && go test ./cmd/crawler -count=1`
Then, with Docker: `go test ./cmd/crawler -run 'TestRuntimeIncludes|TestDisabledSource' -count=1`
Expected: PASS, including the existing source tests.

- [ ] **Step 8: Commit**

```bash
git add server/cmd/crawler server/internal/config
git commit -m "refactor: replace per-source wiring with a page-source registry"
```

---

### Task 7: End-to-end dry run

**Files:**
- Test: `server/internal/ingest/sources/ethiojobs/crawl_test.go`

**Interfaces:**
- Consumes: `pagecrawl.New`, `pagecrawl.Options.Out`, `fetch.New`, `NewWithBase`.

- [ ] **Step 1: Write the failing test**

Serve `robots.txt`, the sitemap, and two company pages (one JSON-only, one HTML-only) from `httptest`, run `pagecrawl.New(NewWithBase(server.URL), nil, pagecrawl.Options{DryRun: true, MaxDetails: 10, MaxRequests: 10, Out: &buf})`, and assert:

- `buf` holds exactly two JSON lines;
- both names are present;
- the sitemap and both detail paths were fetched at least once;
- neither record contains `job_view_count` or the portal phone.

Model it on `server/internal/ingest/sources/reporterjobs/crawl_test.go`.

- [ ] **Step 2: Run the test to verify it fails**

Run: `cd server && go test ./internal/ingest/sources/ethiojobs -run TestDryRunCrawlsSitemapToCompanies -count=1`
Expected: FAIL (no such test file assertion yet, or a record mismatch).

- [ ] **Step 3: Fix any adapter gaps the run exposes**

Expected gaps: the sitemap key is `index`, so detail keys must be slugs; the dry run must not require a `<lastmod>`; the HTML-only page must not error.

- [ ] **Step 4: Run the test to verify it passes**

Run: `cd server && go test ./internal/ingest/sources/ethiojobs -count=1`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add server/internal/ingest/sources/ethiojobs
git commit -m "test: crawler walks the ethiojobs sitemap in a dry run"
```

---

### Task 8: Authority and directory quality flags

**Files:**
- Modify: `server/internal/ingest/publish/authority.go`
- Test: `server/internal/ingest/publish/authority_test.go`

**Interfaces:**
- Consumes: `anchorSourceRecord`, `newTestPublisher`, `directoryRecord`, `jsonFlag` helpers already in the package's tests.

- [ ] **Step 1: Write the failing tests**

```go
func TestEthiojobsNameRanksBelowReporterjobsAboveAddisbiz(t *testing.T) {
	pAddis := setupPublisher(t, "addisbiz")
	addis := directoryRecord("ab-1", "OLD NAME")
	first := publishRecord(t, pAddis, addis)
	require.True(t, first.Created)

	pReporter := newTestPublisher(t, "reporterjobs", Config{})
	reporter := directoryRecord("rj-1", "REPORTER NAME")
	anchorSourceRecord(t, pReporter, reporter, first.BusinessID)
	publishRecord(t, pReporter, reporter)

	pEthio := newTestPublisher(t, "ethiojobs", Config{})
	ethio := directoryRecord("ej-1", "ETHIO NAME")
	anchorSourceRecord(t, pEthio, ethio, first.BusinessID)
	res := publishRecord(t, pEthio, ethio)
	require.Equal(t, "updated", res.Status)

	b := mustBusiness(t, first.BusinessID)
	assert.Equal(t, "REPORTER NAME", b.RegisteredName, "reporterjobs outranks ethiojobs")
	assert.Equal(t, "REPORTER NAME", b.TradeName.String)
}

func TestEthiojobsNameBeatsAddisbiz(t *testing.T) {
	pAddis := setupPublisher(t, "addisbiz")
	addis := directoryRecord("ab-2", "ADDIS NAME")
	first := publishRecord(t, pAddis, addis)

	pEthio := newTestPublisher(t, "ethiojobs", Config{})
	ethio := directoryRecord("ej-2", "ETHIO NAME")
	anchorSourceRecord(t, pEthio, ethio, first.BusinessID)
	require.Equal(t, "updated", publishRecord(t, pEthio, ethio).Status)

	b := mustBusiness(t, first.BusinessID)
	assert.Equal(t, "ETHIO NAME", b.RegisteredName)
}

func TestEthiojobsWebsiteOnlyFillsGaps(t *testing.T) {
	pAddis := setupPublisher(t, "addisbiz")
	addis := directoryRecord("ab-web", "WEB CO")
	addis.Website = "https://old.example"
	first := publishRecord(t, pAddis, addis)

	pEthio := newTestPublisher(t, "ethiojobs", Config{})
	ethio := directoryRecord("ej-web", "WEB CO")
	ethio.Website = "https://new.example"
	anchorSourceRecord(t, pEthio, ethio, first.BusinessID)
	require.Equal(t, "updated", publishRecord(t, pEthio, ethio).Status)

	assert.Equal(t, "https://old.example", mustBusiness(t, first.BusinessID).Website.String)
}

func TestEthiojobsEmailFillsButDoesNotOutrankReporterjobs(t *testing.T) {
	pReporter := setupPublisher(t, "reporterjobs")
	reporter := directoryRecord("rj-mail", "MAIL CO")
	reporter.Emails = []string{"info@mailco.example"}
	first := publishRecord(t, pReporter, reporter)

	pEthio := newTestPublisher(t, "ethiojobs", Config{})
	ethio := directoryRecord("ej-mail", "MAIL CO")
	ethio.Emails = []string{"person@mailco.example"}
	anchorSourceRecord(t, pEthio, ethio, first.BusinessID)
	require.Equal(t, "updated", publishRecord(t, pEthio, ethio).Status)

	assert.Equal(t, "info@mailco.example", mustBusiness(t, first.BusinessID).ContactEmail.String)
}

func TestEthiojobsIsDirectory(t *testing.T) {
	p := setupPublisher(t, "ethiojobs")
	res := publishRecord(t, p, directoryRecord("ej-dir", "DIRECTORY CO"))
	require.True(t, res.Created)

	assert.Equal(t, true, jsonFlag(t, `SELECT quality_flags FROM businesses WHERE id = $1`,
		res.BusinessID, "unverified_directory"),
		"ethiojobs rows keep the directory marker after their own publish")
}
```

- [ ] **Step 2: Run the tests to verify they fail**

Run: `cd server && go test ./internal/ingest/publish -run 'TestEthiojobs' -count=1`
Expected: FAIL — names not applied, `unverified_directory` missing.

- [ ] **Step 3: Update the authority matrix and directory predicate**

- `registered_name`: `{"etrade", "owner", "manual", "reporterjobs", "ethiojobs", "addisbiz"}`
- `trade_name`: `{"owner", "etrade", "manual", "reporterjobs", "ethiojobs", "addisbiz"}`
- `website`: `{"owner", "addisbiz", "etrade", "manual", "reporterjobs", "ethiojobs"}`
- `contact_email`: `{"owner", "manual", "reporterjobs", "ethiojobs"}`
- `isDirectoryDataSource`: `return source == "addisbiz" || source == "reporterjobs" || source == "ethiojobs"`
- Add the follow-up comment on `isDirectoryDataSource`: it is the last source-name list outside the registry; moving it to `source_registry.kind` is a separate change.

- [ ] **Step 4: Run the package tests**

Run: `cd server && go test ./internal/ingest/publish -count=1`
Expected: PASS, including the existing reporterjobs and eTrade authority tests.

- [ ] **Step 5: Commit**

```bash
git add server/internal/ingest/publish
git commit -m "feat: rank ethiojobs in the authority matrix"
```

---

### Task 9: Deployment, CI, and runbook

**Files:**
- Modify: `docker-compose.prod.yml`
- Modify: `.github/workflows/ci-cd.yml`
- Modify: `docs/runbooks/deployment.md`

- [ ] **Step 1: Add the compose service**

Copy `hubel-crawler-reporterjobs` and change name, `--source ethiojobs`, and `ETHIOJOBS_DAILY_REQUEST_BUDGET: ${ETHIOJOBS_DAILY_REQUEST_BUDGET:-10000}`.

- [ ] **Step 2: Add the CI health check**

The service list in `.github/workflows/ci-cd.yml` gains `hubel-crawler-ethiojobs`.

- [ ] **Step 3: Update the runbook**

- container table row: `hubel-crawler-ethiojobs` | same server image | none | Ethiojobs worker;
- "All eight services" → "All nine services" and the list gains `hubel-crawler-ethiojobs`;
- the seven→nine references in the deploy checklist and the failure list;
- log commands gain the new container;
- first-run expectations: 1 sitemap + 5,738 profiles ≈ 5,739 requests ≈ 96 minutes at 1 req/sec, started from the admin console;
- add the §10 measurement queries (created vs linked, ethiojobs-only emails, unmapped industries).

- [ ] **Step 4: Verify the configuration parses**

Run:
```bash
POSTGRES_PASSWORD=x TYPESENSE_API_KEY=x docker compose -f docker-compose.prod.yml config >/dev/null && echo compose-ok
python3 -c "import yaml; yaml.safe_load(open('.github/workflows/ci-cd.yml')); print('ci-ok')"
grep -c hubel-crawler-ethiojobs docker-compose.prod.yml .github/workflows/ci-cd.yml docs/runbooks/deployment.md
```
Expected: `compose-ok`, `ci-ok`, and a non-zero count in each file.

- [ ] **Step 5: Commit**

```bash
git add docker-compose.prod.yml .github/workflows/ci-cd.yml docs/runbooks/deployment.md
git commit -m "chore: deploy the ethiojobs crawler"
```

---

### Task 10: Full verification

- [ ] **Step 1: Static checks**

```bash
cd server && gofmt -l cmd internal | cat && go vet ./... && go build ./...
```

Expected: no gofmt output; vet and build clean.

- [ ] **Step 2: Unit suite**

```bash
cd server && go test -short ./...
```

Expected: PASS.

- [ ] **Step 3: Integration suites (Docker)**

```bash
cd server && go test ./internal/database ./internal/ingest ./internal/ingest/publish \
  ./internal/ingest/pagecrawl ./internal/ingest/sources/ethiojobs ./cmd/crawler -count=1
```

Expected: PASS.

- [ ] **Step 4: Registry-versus-migration guard**

```bash
cd server && go test ./cmd/crawler -run TestRuntimeIncludesEthiojobs -count=1
```

Expected: PASS. This is the test that catches "added a spec, forgot the migration row".

- [ ] **Step 5: Migration on a fresh database**

```bash
docker run -d --rm --name hubel-verify-ej -e POSTGRES_DB=hubel -e POSTGRES_USER=test \
  -e POSTGRES_PASSWORD=test -p 127.0.0.1:55433:5432 postgres:16-alpine
sleep 5
DATABASE_URL='postgres://test:test@127.0.0.1:55433/hubel?sslmode=disable' \
  goose -dir server/internal/database/migrations postgres "$DATABASE_URL" up
DATABASE_URL='postgres://test:test@127.0.0.1:55433/hubel?sslmode=disable' \
  go run ./cmd/crawler status --source ethiojobs
docker rm -f hubel-verify-ej
```

Expected: migrations reach version 13; status resolves `ethiojobs` with no run history.

- [ ] **Step 6: Commit any verification fixes**

```bash
git add -A && git commit -m "test: verify ethiojobs source"
```
