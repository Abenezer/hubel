# Design: Ethiojobs job-description fallback and last-activity date

**Date:** 2026-11-29
**Status:** Draft for approval
**Feature area:** `ethiojobs` adapter — description coverage and activity signal
**Approach chosen:** A — fill the canonical description from the most recent
active job, tagged with its provenance.

## Intent

Four of five ethiojobs profiles publish no company description. Many of those
employers do publish job ads, and the company page already ships each active
job — title, full description, and `date_published` — inside the same
`__NEXT_DATA__` payload. Using that text costs no extra requests.

Example: `/companies/ghion-gas-plc` has an empty description but seven active
jobs with 987–1,037 characters each, the newest posted 2026-11-08.

The job date also answers "when was this company last active?", which Hubel has
no signal for today.

## Behavior

When the profile payload is read (the JSON path only — the HTML fallback does
not carry jobs):

1. **Company description present** — unchanged. Still record activity (step 3).
2. **Company description empty** — pick the active job with a non-empty
   description and the latest `date_published`; set
   `Descriptions.Long` to its collapsed text and `Descriptions.LongHTML` to its
   HTML, exactly as published (no prefix, no rewriting).
3. **Activity, whenever active jobs exist** — add attributes
   `last_job_posted_at` (max `date_published`, RFC 3339) and `latest_job_title`.
   When the description came from a job, also add `description_source` = `job`,
   `job_title`, `job_slug`, and `job_published_at`.

Capture flags: `description_from_job` replaces `missing_description` in the
fallback case, so an operator can see the text is a job ad. Missing jobs leave
every existing flag unchanged.

## Deliberate exclusions

- **No extra fetches.** `/companies/{slug}/jobs` and `/job/{slug}` are not
  crawled. The payload already has what is needed, and per-job pages would add
  ~11k requests to a source whose value is company coverage.
- **No job records.** Jobs are not ingested as their own entities, and job
  titles/descriptions are not stored per job; one representative description
  and the activity date are enough for now.
- **No `active_jobs_count` in the record.** It changes with every posting and
  would rewrite the row for no informational gain. `last_job_posted_at` is the
  stable activity signal.
- **No synthesized text.** Nothing is written that the employer did not publish.

## Hash stability

`last_job_posted_at` is part of the hashed record on purpose: a new job posting
is real activity and should refresh the row. Job counters, `job_view_count`,
`applications_count`, `active_jobs` arrays, and encrypted ids stay out, so a
view-count change still produces no write.

## Known limitation

The payload only carries **active** jobs. When the newest ad expires, both the
fallback description and `last_job_posted_at` regress to the next-oldest active
ad — the description can change to an older ad, and the activity date can move
backwards. A new posting restores both. Making the date monotonic needs
publisher-side state (keep the greater attribute value) or expired-job data the
payload does not publish; that is a separate change. Accepted here because the
source's value is company coverage, and any record is better than an empty
profile.

## What is left to the builder

- Exact selection helper name and the date format used in the attribute.
- Whether to read the latest job by `date_published` or array order (prefer the
  date; array order is not guaranteed).
- Test fixtures for a profile with an empty description and jobs, and for one
  with a description and jobs.
