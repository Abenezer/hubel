# Ethiojobs Job-Description Fallback Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** When an ethiojobs profile has no company description, fill it from the newest active job ad in the same payload, and record the company's last job-posting date as its activity signal.

**Architecture:** One helper in the existing pure adapter reads `active_jobs` from the decoded payload, selects by `date_published`, and sets the existing `Descriptions` fields plus provenance attributes. No new work items, requests, schema, or publisher changes.

**Tech Stack:** Go, `goquery`, `encoding/json`, testify.

**Spec:** `docs/superpowers/specs/2026-11-29-ethiojobs-job-description-fallback-design.md`

## Global Constraints

- No extra HTTP requests: `/companies/{slug}/jobs` and `/job/{slug}` are never fetched.
- Company description always wins when present; fallback text is verbatim.
- `active_jobs_count`, `job_view_count`, `applications_count`, `active_jobs` arrays, and encrypted ids stay out of the hashed record.
- `last_job_posted_at` is in the hashed record; RFC 3339 with `Z`.
- HTML fallback path is unchanged (it carries no jobs).

## Review Focus

1. A profile with an empty description **and** no jobs must not gain job attributes or lose `missing_description`. (Task 1)
2. A profile with a description and jobs must keep the company text and still record activity. (Task 1)
3. Changing only view/application counters must leave the record byte-identical. (Task 1, existing stability test)
4. Jobs whose `date_published` is missing or malformed must not crash selection; they sort last. (Task 1)

---

### Task 1: Description fallback and activity attributes

**Files:**
- Create: `server/internal/ingest/sources/ethiojobs/testdata/company_no_description.html`
- Modify: `server/internal/ingest/sources/ethiojobs/detail.go`
- Test: `server/internal/ingest/sources/ethiojobs/detail_test.go`

**Interfaces:**
- Produces: `activeJobs(company map[string]any) []map[string]any`, `latestJob(jobs []map[string]any) (map[string]any, bool)`, `jobTimestamp(job map[string]any) string`, `jobDate(job map[string]any) time.Time`.
- Produces attributes: `description_source`, `job_title`, `job_slug`, `job_published_at`, `last_job_posted_at`, `latest_job_title`.
- Produces flag: `description_from_job`.

- [ ] **Step 1: Capture the fixture**

Save `https://ethiojobs.net/companies/ghion-gas-plc` as `testdata/company_no_description.html`, trimmed to the three newest `active_jobs` (Gas filling operator, Store keeper, Sales person). Keep the company `description` empty, `contacts` as `["phone", ""]`, `email` `info@ghion.com.et`, and `industry` `Oil, Gas & Consumables` / `Energy`.

- [ ] **Step 2: Write the failing tests**

```go
func TestDescriptionFallsBackToLatestJob(t *testing.T) {
	body, err := os.ReadFile("testdata/company_no_description.html")
	require.NoError(t, err)
	res, err := New().Parse(detailItem("ghion-gas-plc"), body)
	require.NoError(t, err)
	rec := res.Record

	assert.Contains(t, rec.Descriptions.Long, "pioneer in the Ethiopian energy sector")
	assert.Contains(t, rec.Descriptions.LongHTML, "<p>")
	assert.True(t, hasFlag(t, rec, "description_from_job"))
	assert.False(t, hasFlag(t, rec, "missing_description"))

	assert.Equal(t, "job", attributeValue(t, rec, "description_source"))
	assert.Equal(t, "Gas filling operator", attributeValue(t, rec, "job_title"))
	assert.Equal(t, "aMjG7MSmkz-gas-filling-operator", attributeValue(t, rec, "job_slug"))
	assert.Equal(t, "2026-11-08T01:31:18Z", attributeValue(t, rec, "job_published_at"))
	assert.Equal(t, "2026-11-08T01:31:18Z", attributeValue(t, rec, "last_job_posted_at"))
	assert.Equal(t, "Gas filling operator", attributeValue(t, rec, "latest_job_title"))
}

func TestCompanyDescriptionWinsOverJob(t *testing.T) {
	rec := parseFixture(t) // RTI: has a description and one job
	assert.Contains(t, rec.Descriptions.Long, "research institutes")
	assert.Nil(t, attributeByKey(rec, "description_source"))
	assert.False(t, hasFlag(t, rec, "description_from_job"))
	assert.Equal(t, "2026-11-26T13:52:10Z", attributeValue(t, rec, "last_job_posted_at"))
}
```

Extend the existing `TestFlagsForEmptyProfile` with:

```go
	assert.Nil(t, attributeByKey(rec, "last_job_posted_at"))
	assert.False(t, hasFlag(t, rec, "description_from_job"))
```

Add the malformed-date case:

```go
func TestJobSelectionToleratesBadDates(t *testing.T) {
	body := withCompanyField(t, "description", `""`)
	body = withCompanyFieldOn(t, string(body), "active_jobs", `[
		{"title":"No date","description":"<p>no date text</p>","date_published":null},
		{"title":"Bad date","description":"<p>bad date text</p>","date_published":"not-a-date"},
		{"title":"Good date","description":"<p>good date text</p>","date_published":"2026-01-02T03:04:05.000000Z"}
	]`)
	res, err := New().Parse(detailItem("bad-dates"), body)
	require.NoError(t, err)
	assert.Equal(t, "job", attributeValue(t, res.Record, "description_source"))
	assert.Equal(t, "Good date", attributeValue(t, res.Record, "job_title"))
	assert.Equal(t, "2026-01-02T03:04:05Z", attributeValue(t, res.Record, "last_job_posted_at"))
}
```

- [ ] **Step 3: Run the tests to verify they fail**

Run: `cd server && go test ./internal/ingest/sources/ethiojobs -run 'TestDescriptionFallsBack|TestCompanyDescriptionWins' -count=1`
Expected: FAIL — missing attributes and flag.

- [ ] **Step 4: Implement selection and attributes in `detail.go`**

- `activeJobs` reads `company["active_jobs"]` as `[]any`, keeps only `map[string]any` entries.
- `jobDate` parses `date_published` with `time.RFC3339Nano`; unparseable or missing sorts last (zero time).
- `latestJob` returns the maximum by `jobDate`, first wins on ties.
- `jobTimestamp` formats `jobDate` as `time.RFC3339`, or `""` when zero.
- In `fillFromPayload`, after reading the company description: when `strings.TrimSpace(rec.Descriptions.Long) == ""`, take the max-by-date job among those whose `description` is non-empty and set `Descriptions.Long`/`LongHTML` from it with `readDescription`.
- Append attributes in this order when present: `description_source` (`job`, only for the fallback), `job_title`, `job_slug`, `job_published_at`, `last_job_posted_at`, `latest_job_title`.
- `captureFlags` adds `description_from_job` instead of `missing_description` when `description_source` is `job`.
- Add `description_source` and `last_job_posted_at` to the `buildRaw` whitelist when present.

- [ ] **Step 5: Run the tests to verify they pass**

Run: `cd server && gofmt -l internal/ingest/sources/ethiojobs && go test ./internal/ingest/sources/ethiojobs -count=1`
Expected: PASS, including `TestParseDetailPayloadIsStable`.

- [ ] **Step 6: Run the wider suites**

Run: `cd server && go vet ./... && go build ./... && go test -short ./...`
Expected: PASS.

- [ ] **Step 7: Commit**

```bash
git add server/internal/ingest/sources/ethiojobs docs/superpowers/specs/2026-11-29-ethiojobs-job-description-fallback-design.md docs/superpowers/plans/2026-11-29-ethiojobs-job-description-fallback.md
git commit -m "feat: fall back to a job description for ethiojobs profiles"
```
