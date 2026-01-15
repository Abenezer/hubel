# Research: Business Onboarding (Full-stack)

**Feature**: Business Onboarding (wizard + auto-save + publish gating)  
**Branch**: `002-business-onboarding`  
**Spec**: [`specs/002-business-onboarding/spec.md`](specs/002-business-onboarding/spec.md)

This document resolves the “NEEDS CLARIFICATION” items implied by the feature spec and turns them into explicit technical decisions.

---

## Decisions

### 1) Data store separation: membership vs profile vs registry

**Decision:** Use a **single Postgres database** with **separate table families**:

- Registry (existing): `businesses` (registered business records)
- Membership (new): `membership_claims`, `memberships` (claim/ownership, roles, verification)
- Profile (new): `profiles` (public profile draft state, completion, publish) and optional `media_assets`

**Rationale:**

- Meets the requirement for “separate data stores” while keeping operational complexity low.
- Keeps registry data immutable/stable (source of truth for registration), while allowing membership/profile to evolve independently.

**Alternatives considered:**

- Separate physical databases (rejected: more ops overhead, more complex migrations, unnecessary for current scale).
- Separate schemas (rejected for now: still fine, but table-prefix approach is simpler and consistent with existing migrations).

---

### 2) Frontend placement and framework

**Decision:** Create a new [`web/`](web/) workspace for the Next.js application, aligning with the Hubel constitution’s `/server` + `/web` split.

**Rationale:**

- Constitution explicitly mandates `/web` for frontend.
- Keeps backend and frontend manifests/test pipelines separable.

**Alternatives considered:**

- Put frontend under `server/` (rejected: violates constitution, mixes concerns).
- Create a separate repository (rejected: requirement says “same repository”).

---

### 3) Next.js baseline and routing model

**Decision:** Use **Next.js App Router** (modern Next.js layout) with:

- Route groups for onboarding flow (e.g., `/onboarding/...`)
- Shared layout components for wizard shell and progress indicator

**Rationale:**

- App Router provides server components + route handlers for BFF/proxy patterns.
- Fits “wizard experience” with nested routes and persistent layout.

**Alternatives considered:**

- Pages Router (rejected: legacy patterns, less ideal for modern server-side composition).

---

### 4) UI library + animation approach

**Decision:** UI stack:

- **HeroUI** as the primary component library
- **Motion animations** via a dedicated motion library (recommended: Framer Motion)

Animation principles:

- Prefer subtle transitions (step enter/exit, progress bar updates)
- Avoid constant motion; motion should reinforce navigation + completion feedback

**Rationale:**

- HeroUI accelerates building a polished, consistent UI.
- Framer Motion is mature and widely used for route-level and component transitions.

**Alternatives considered:**

- CSS-only animations (rejected: can work, but motion library simplifies shared wizard transitions and reduces custom CSS complexity).
- Lottie-heavy UI (rejected: likely to feel overwhelming and adds asset pipeline overhead).

---

### 5) Claim verification workflow (P1)

**Decision:** Claim is a **user-requested** action that creates a membership claim record in **pending** state; an admin approval API transitions it to **approved/verified**.

State model:

- `pending` → `approved` (admin action)
- `pending` → `rejected` (admin action)

**Rationale:**

- Matches spec: “For now: manual action from admins (just api).”
- Enables immediate user flow while deferring phone verification work.

**Alternatives considered:**

- Admin-only creation of “verified” claims (rejected: users cannot self-initiate onboarding).
- Phone verification now (rejected: explicitly deferred).

---

### 6) Concurrency-safe “single claimant” enforcement

**Decision:** Enforce single claimant at the database level using a uniqueness constraint and transactional insert semantics.

Preferred approach:

- `membership_claims.business_id` has a unique constraint for **active** claims (e.g., unique on `(business_id)` where `revoked_at IS NULL` and status in `('pending','approved')`).
- Claim request endpoint attempts insert in a transaction; on conflict, returns a “business already claimed or pending” error.

**Rationale:**

- Satisfies FR-006 (“prevent multiple users from claiming the same business simultaneously”) robustly.
- Pushes correctness to the DB (simpler than race-prone application locks).

**Alternatives considered:**

- Application-level mutex/lock (rejected: does not scale across instances).
- “Check then insert” without constraints (rejected: race conditions).

---

### 7) Auto-save strategy (frontend + backend)

**Decision:** Auto-save uses idempotent, incremental updates:

- Client edits are persisted via debounced `PATCH` calls (or “step save” actions) to profile draft endpoints.
- Server returns the authoritative profile draft and updated completion snapshot.

Implementation principles:

- Debounce (e.g., 500–1500ms) and cancel in-flight requests on new edits
- Optimistic UI where safe (show “Saved” state when server responds)
- Use ETag/version/`updated_at` for optimistic concurrency to avoid overwriting in multi-tab edits

**Rationale:**

- Minimizes I/O while still achieving “saved gradually” experience.

**Alternatives considered:**

- Save-on-navigation only (rejected: risk of data loss, weaker UX).
- Save on every keystroke (rejected: too chatty; risks backend load and rate limiting).

---

### 8) Profile completion scoring + publish gating

**Decision:** Completion is **equal-weight per section**, and publish allowed at **>= 50%**.

Scoring approach:

- Define a finite set of profile sections (e.g., basics, contact, location/address, services, hours, media/images)
- Each section is complete if required fields for that section pass validation
- Completion % = completed_sections / total_sections

Publish gating:

- Server enforces: verified owner AND completion >= 50%
- Frontend mirrors the rule for UX, but backend is the source of truth

**Rationale:**

- Matches product decision and keeps computation transparent.
- Easy to test and explain (“Complete 3 of 6 sections”).

**Alternatives considered:**

- Weighted scoring (rejected for MVP: harder to reason about and tune).
- Field-level scoring (rejected: too granular; may feel overwhelming).

---

### 9) Progress retention (FR-008)

**Decision:** Store draft profile state in Postgres with timestamps to support retention guarantees.

Operational model:

- `profile_drafts.updated_at` tracks last change
- Drafts are considered “retained” for **>= 30 days**; cleanup can be a later operational concern

**Rationale:**

- Guarantees the minimum retention period without prematurely deleting user data.

**Alternatives considered:**

- Hard TTL deletion at 30 days (rejected for MVP: requires scheduling infrastructure and may create surprise loss).

---

### 10) Frontend ↔ backend authentication pattern

**Decision:** Support **two distinct authentication modes** aligned to client type:

1) **Service-to-service / direct API access** (e.g., other applications performing business lookup by TIN or name)

- Use **API keys** supplied via `Authorization: Bearer <api-key>`.
- Validated by existing TruAuth API-key middleware (see [`AuthMiddleware()`](server/internal/api/middleware/auth.go:20)).

2) **Hubel web app (browser) access** (users manage their business profile)

- Use **session (cookie) authentication**.
- Every authenticated request is validated by calling `GET ${AUTH_API_URL}/api/auth/get-session`.
- The backend must forward the incoming request's `Cookie` header **exactly as-is** to TruAuth.

**Where to build it (recommended):** Implement session validation and member-linking in the **Go API server** as middleware, alongside the existing API-key middleware.

- The Go backend is the authorization boundary for business/profile operations; it should be able to independently authorize requests.
- Next.js may still act as a BFF for UX and routing convenience, but it should remain a **thin proxy** (no security-critical authorization decisions).

**Member-linking rule (session auth only):** After TruAuth returns the session identity, the backend resolves the local member as follows:

- If `truauth_user_id` exists in the local members store, proceed as authenticated.
- Else if `email` exists in the local members store, update `truauth_user_id` (link account) and proceed as authenticated.
- Else return `401 Unauthorized`.

**Rationale:**

- Avoids placing long-lived API keys in the browser.
- Keeps auth enforcement consistent across all backend endpoints regardless of frontend architecture.
- Supports both human (session) and programmatic (API key) access cleanly.

**Alternatives considered:**

- Session validation only in Next.js BFF (rejected for MVP: backend would depend on BFF correctness; complicates reuse for other clients calling backend directly).
- Browser directly calls Go API with API key (rejected: token/key exposure risk).

---

## Resulting “known unknowns” (explicitly deferred)

- Phone verification for claims (explicitly deferred by spec).
- Formal background jobs for profile draft cleanup (deferred; retention is satisfied by storage + timestamps).
