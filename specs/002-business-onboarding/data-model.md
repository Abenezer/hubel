# Data Model: Business Onboarding (Membership + Profile)

**Feature**: Business Onboarding (claim → profile wizard → completion → publish)  
**Branch**: `002-business-onboarding`  
**Spec**: [`specs/002-business-onboarding/spec.md`](specs/002-business-onboarding/spec.md)  
**Research**: [`specs/002-business-onboarding/research.md`](specs/002-business-onboarding/research.md)

This document defines the persistent entities needed to implement onboarding while keeping the existing registry data (`businesses`) as the source of registered records.

---

## Existing entity (Registry)

### `businesses` (existing)

Source: [`server/internal/database/migrations/001_create_businesses_table.sql`](server/internal/database/migrations/001_create_businesses_table.sql:1)

Purpose:

- Stores registered business records discoverable/searchable.
- Remains the canonical registry record; onboarding adds ownership + profile layers.

Key fields (subset):

- `id` (UUID PK)
- `tin` (unique where not deleted)
- `registered_name`, `address`, etc.

---

## New domain: Business Membership (claims/ownership)

Membership data is stored in dedicated tables in the same Postgres database.

### Entity: Claim (`membership_claims`)

Represents a user-initiated claim request for a registered business.

Fields:

- `id` UUID (PK)
- `business_id` UUID (FK → `businesses.id`)
- `requester_user_id` TEXT (TruAuth `UserID` string)
- `status` TEXT enum-like: `pending | approved | rejected | revoked`
- `requested_at` TIMESTAMPTZ (when user created the claim)
- `reviewed_at` TIMESTAMPTZ (admin action time; nullable)
- `reviewed_by_user_id` TEXT (admin identity; nullable)
- `rejection_reason` TEXT (nullable)
- `revoked_at` TIMESTAMPTZ (nullable)
- `created_at`, `updated_at`

Relationships:

- Many claims can exist over time for one business, but **only one active** claim at a time (enforced by unique index; see constraints).

Validation rules:

- `business_id` must reference an existing, non-deleted business.
- `requester_user_id` must be present.
- `status` transitions must follow state machine below.

State transitions:

- `pending → approved` (admin action)
- `pending → rejected` (admin action)
- `approved → revoked` (admin action or system action)
- `rejected` is terminal (unless product later supports re-appeal)

Concurrency rules:

- Claim creation must be concurrency-safe (FR-006). The DB enforces single active claim per business.

Proposed constraints & indexes (Postgres):

- `FOREIGN KEY (business_id) REFERENCES businesses(id)`
- **Unique active claim** (recommended):
  - partial unique index on `business_id` where `status IN ('pending','approved')`
- Index on `requester_user_id` for “my claims” queries

---

### Entity: Membership (`memberships`)

Represents an authorized relationship between a user and a business.

Fields:

- `id` UUID (PK)
- `business_id` UUID (FK → `businesses.id`)
- `user_id` TEXT (TruAuth `UserID` string)
- `role` TEXT enum-like: `owner | admin | editor | viewer`
- `created_at`

Relationships:

- A business has many memberships.
- A user can have memberships to many businesses.

Validation rules:

- `(business_id, user_id)` must be unique.
- Only an `owner` (or admin override) may publish a profile.

Operational rule:

- On claim approval, create membership (or elevate existing membership) for `(business_id, requester_user_id)` with role `owner`.

---

## New domain: Business Profile (wizard + completion + publish)

Profile data is stored in dedicated tables.

### Entity: Profile (`profiles`)

Represents the public-facing profile content for a business, including draft state and publish status.

Key design choice (simplicity):

- Use **a single row per business** with a `publish_status` flag.
- Updates are always written to the same record; if published, changes reflect immediately (matches “updates reflected without requiring re-publication”).

Fields (MVP-oriented):

- `business_id` UUID (PK, FK → `businesses.id`)
- `publish_status` TEXT: `draft | published`
- `published_at` TIMESTAMPTZ (nullable)

Profile content fields:

- `headline` TEXT (short tagline; optional)
- `description` TEXT (optional)
- `website_url` TEXT (optional)
- `public_phone` TEXT (optional)
- `public_email` TEXT (optional)
- `public_address` TEXT (optional; can differ from registry address)
- `service_categories` TEXT[] (optional)
- `opening_hours` JSONB (optional; structured later)

Completion snapshot fields:

- `completion_percent` INT (0–100)
- `completion_sections_completed` TEXT[] (section IDs)
- `completion_updated_at` TIMESTAMPTZ

Draft retention support:

- `updated_at` TIMESTAMPTZ tracks last save; ensures the system can demonstrate retention >= 30 days (FR-008).

Standard bookkeeping:

- `created_at`, `updated_at`

Relationships:

- 1:1 with `businesses` via `business_id`.

Validation rules:

- `publish_status = 'published'` requires:
  - user is verified owner (membership role check)
  - `completion_percent >= 50`

---

### Optional Entity: Media (`media_assets`) (Phase 1-ready, can ship later)

If profile images are required in MVP, store them normalized:

- `id` UUID (PK)
- `business_id` UUID (FK)
- `kind` TEXT (`logo | cover | gallery`)
- `url` TEXT
- `created_at`

Index on `(business_id, kind)`.

---

## Profile completion model (equal-weight sections)

Completion is computed server-side and stored in `profiles`.

Recommended sections (example; final list must match contracts):

1. `basics`: `headline` OR `description`
2. `contact`: at least one of `public_phone` or `public_email`
3. `location`: `public_address`
4. `services`: `service_categories` length >= 1
5. `hours`: `opening_hours` present and valid
6. `media`: at least one `media_assets` record (or logo)

Scoring:

- `completion_percent = floor( (completed_sections / total_sections) * 100 )`
- Publish allowed at `completion_percent >= 50` (>= 3 of 6 sections in this example)

Notes:

- Frontend can show real-time progress, but backend is authoritative.
- This is intentionally coarse-grained to avoid overwhelming users.

---

## Data contract notes (cross-cutting)

### User identity

Backend does not require a local `users` table for this feature.

- Store TruAuth `UserID` as TEXT in membership tables.
- Authorization checks use request context identity from [`server/internal/api/middleware/auth.go`](server/internal/api/middleware/auth.go:98).

### Auditability

- Claims store `reviewed_by_user_id` and timestamps.
- Profile retains `updated_at`/`published_at`.

---

## Implementation implications (for Phase 2 tasks)

- Add new migrations for `membership_claims`, `memberships`, `profiles` (and optional `media_assets`) tables.
- Add `sqlc` query files for claims/memberships/profiles.
- Add API endpoints for:
  - create claim request, list my claims
  - admin review claim
  - get/update profile draft
  - compute completion
  - publish profile
