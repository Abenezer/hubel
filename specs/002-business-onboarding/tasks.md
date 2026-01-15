---

description: "Actionable, dependency-ordered task list for Business Onboarding (full-stack)"
---

# Tasks: Business Onboarding (Full-stack)

**Input**: Design documents in [`specs/002-business-onboarding/`](specs/002-business-onboarding/)

Required:

- [`specs/002-business-onboarding/plan.md`](specs/002-business-onboarding/plan.md)
- [`specs/002-business-onboarding/spec.md`](specs/002-business-onboarding/spec.md)

Available supporting docs (from `.specify/scripts/bash/check-prerequisites.sh --json`):

- [`specs/002-business-onboarding/research.md`](specs/002-business-onboarding/research.md)
- [`specs/002-business-onboarding/data-model.md`](specs/002-business-onboarding/data-model.md)
- [`specs/002-business-onboarding/contracts/openapi.yaml`](specs/002-business-onboarding/contracts/openapi.yaml)
- [`specs/002-business-onboarding/quickstart.md`](specs/002-business-onboarding/quickstart.md)

**Tests**: INCLUDED (explicitly requested by [`specs/002-business-onboarding/spec.md`](specs/002-business-onboarding/spec.md) “User Scenarios & Testing *(mandatory)*” and elaborated in [`specs/002-business-onboarding/quickstart.md`](specs/002-business-onboarding/quickstart.md))

**Organization**: Tasks are grouped by user story to enable independent implementation and testing.

## Checklist Format (strict)

Every task MUST follow:

```text
- [ ] T### [P?] [US?] Description with file path
```

- **[P]** = parallelizable (different files and no dependency on incomplete tasks)
- **[US#]** = user story label (required only within user story phases)

---

## Phase 1: Setup (Shared Infrastructure)

**Purpose**: Establish `/web` workspace, confirm repo tooling, and create skeleton backend domains per [`specs/002-business-onboarding/plan.md`](specs/002-business-onboarding/plan.md).

- [X] T001 Create Next.js workspace skeleton under `web/` (App Router) in `web/package.json`
- [X] T002 Configure TypeScript + Next.js baseline config in `web/tsconfig.json`
- [X] T003 [P] Add frontend lint/format tooling in `web/.eslintrc.*` and `web/.prettierrc*`
- [X] T004 [P] Add `web/` environment samples and local docs in `web/.env.example` and `web/README.md`
- [X] T005 [P] Add HeroUI dependencies and baseline provider setup in `web/src/app/layout.tsx`
- [X] T006 [P] Add motion/animation dependency (Framer Motion per research) in `web/package.json`
- [X] T007 Create onboarding route group skeleton in `web/src/app/(onboarding)/onboarding/page.tsx`
- [X] T008 Create dashboard route skeleton in `web/src/app/(onboarding)/dashboard/page.tsx`

- [X] T009 Create backend domain packages for membership + profile in `server/internal/membership/doc.go` and `server/internal/profile/doc.go`
- [X] T010 [P] Add a backend development note for new domains in `server/README.md`

---

## Phase 2: Foundational (Blocking Prerequisites)

**Purpose**: Core backend storage + auth + shared utilities that MUST be complete before ANY user story endpoints/UI can be implemented.

**⚠️ CRITICAL**: No user story work can begin until this phase is complete.

### Contracts & consistency gates (must be resolved before implementation)

- [x] T011 Verify contracts cover acceptance needs; document/patch gaps in `specs/002-business-onboarding/contracts/openapi.yaml`
- [x] T012 [P] Define canonical profile completion sections (IDs + required fields) in `server/internal/profile/completion.go`

### Database & SQLC foundations

- [x] T013 Add Postgres migrations for membership tables in `server/internal/database/migrations/002_create_membership_claims_table.sql` and `server/internal/database/migrations/003_create_memberships_table.sql`
- [x] T014 Add Postgres migration for profiles table in `server/internal/database/migrations/004_create_profiles_table.sql`
- [x] T015 [P] Add SQLC queries for claims in `server/internal/database/queries/membership_claims.sql`
- [x] T016 [P] Add SQLC queries for memberships in `server/internal/database/queries/memberships.sql`
- [x] T017 [P] Add SQLC queries for profiles in `server/internal/database/queries/profiles.sql`
- [x] T018 Regenerate SQLC outputs and verify compilation in generated files under `server/internal/database/*.sql.go`
- [x] T019 Ensure migration + sqlc commands are discoverable/consistent in `server/Makefile`

### Backend auth + authorization boundary (dual-mode)

- [x] T020 Implement session-cookie auth middleware (TruAuth get-session) in `server/internal/api/middleware/session_auth.go`
- [x] T021 Implement identity resolution/linking (truauth_user_id then email) for session auth in `server/internal/api/middleware/session_auth.go`
- [x] T022 Integrate dual auth modes (API key + session) into request context in [`AuthMiddleware()`](server/internal/api/middleware/auth.go:20)
- [x] T023 Add membership authorization helpers (isOwner / canEditProfile / canPublish) in `server/internal/membership/authorize.go`

### Shared API wiring

	- [x] T024 Add route registrations for new onboarding endpoints in `server/internal/api/routes.go`
	- [x] T025 Standardize error mapping for claim/profile domains in `server/internal/api/error_handler.go`

### Frontend shared foundation (thin proxy + typed client)

	- [x] T026 Create backend API base client wrapper in `web/src/services/hubelClient.ts`
	- [x] T027 [P] Add BFF proxy conventions + env wiring in `web/src/lib/env.ts`

**Checkpoint**: Foundation ready — user story implementation can now begin in parallel.

---

## Phase 3: User Story 1 — Claim Registered Business (Priority: P1) 🎯 MVP

**Goal**: A logged-in user can request a claim for a registry business; admins can approve/reject; the system prevents multiple active claims on the same business.

**Independent Test** (from spec): Verify a logged-in user can claim a business and see the claim status reflected for their account, while a second user is blocked when the business already has an active claim.

### Tests for User Story 1 (backend)

- [ ] T028 [P] [US1] Add contract tests for claim endpoints in `server/tests/contract/business_claim_test.go`
- [ ] T029 [P] [US1] Add contract tests for my-claims listing in `server/tests/contract/claims_me_test.go`
- [ ] T030 [P] [US1] Add contract tests for admin review endpoint in `server/tests/contract/admin_claim_review_test.go`
- [ ] T031 [P] [US1] Add integration test for concurrent claim attempts (single winner) in `server/tests/integration/claim_concurrency_test.go`

### Implementation for User Story 1 (backend)

- [ ] T032 [P] [US1] Implement claims repository (SQLC wrapper) in `server/internal/membership/claims_repository.go`
- [ ] T033 [P] [US1] Implement memberships repository (SQLC wrapper) in `server/internal/membership/memberships_repository.go`
- [ ] T034 [US1] Implement claim service (create claim with DB-enforced uniqueness; map conflicts to 409) in `server/internal/membership/claim_service.go`
- [ ] T035 [US1] Implement admin review service (approve/reject; create owner membership on approval) in `server/internal/membership/claim_review_service.go`

- [ ] T036 [US1] Implement handler `POST /businesses/{businessId}/claim` in `server/internal/api/handlers/claims.go`
- [ ] T037 [US1] Implement handler `GET /claims/me` in `server/internal/api/handlers/claims.go`
- [ ] T038 [US1] Implement handler `POST /admin/claims/{claimId}/review` in `server/internal/api/handlers/admin_claims.go`

### Implementation for User Story 1 (frontend)

- [ ] T039 [P] [US1] Create BFF route for claim request in `web/src/app/api/businesses/[businessId]/claim/route.ts`
- [ ] T040 [P] [US1] Create BFF route for listing my claims in `web/src/app/api/claims/me/route.ts`
- [ ] T041 [US1] Implement claim UI page (search/select → claim) in `web/src/app/(onboarding)/onboarding/claim/page.tsx`
- [ ] T042 [US1] Implement dashboard “My claims” list in `web/src/app/(onboarding)/dashboard/page.tsx`

**Checkpoint**: User Story 1 is functional and independently testable (API + minimal UI).

---

## Phase 4: User Story 2 — Step-by-Step Profile Setup (Priority: P1)

**Goal**: Verified owner can complete a guided wizard that auto-saves profile edits step-by-step and persists across sessions.

**Independent Test** (from spec): Complete one section, navigate away, return later, and verify data persists; proceed through steps without losing progress.

### Tests for User Story 2 (backend + frontend)

- [ ] T043 [P] [US2] Add contract tests for profile GET/PATCH in `server/tests/contract/profile_get_patch_test.go`
- [ ] T044 [P] [US2] Add integration test for profile persistence across sessions in `server/tests/integration/profile_persistence_test.go`
- [ ] T045 [P] [US2] Add Playwright e2e smoke test for wizard auto-save happy path in `web/tests/e2e/onboarding_autosave.spec.ts`

### Implementation for User Story 2 (backend)

- [ ] T046 [P] [US2] Implement profiles repository (SQLC wrapper) in `server/internal/profile/profiles_repository.go`
- [ ] T047 [US2] Implement profile upsert/get logic (create draft row if missing) in `server/internal/profile/profile_service.go`
- [ ] T048 [US2] Implement profile PATCH validation + optimistic concurrency (ETag/If-Match) in `server/internal/profile/profile_service.go`

- [ ] T049 [US2] Implement handler `GET /businesses/{businessId}/profile` in `server/internal/api/handlers/profile.go`
- [ ] T050 [US2] Implement handler `PATCH /businesses/{businessId}/profile` in `server/internal/api/handlers/profile.go`

### Implementation for User Story 2 (frontend)

- [ ] T051 [P] [US2] Create BFF route for profile GET/PATCH in `web/src/app/api/businesses/[businessId]/profile/route.ts`
- [ ] T052 [P] [US2] Implement debounce + cancelable auto-save utility in `web/src/lib/autosave.ts`
- [ ] T053 [US2] Implement wizard shell layout (stepper + transitions) in `web/src/app/(onboarding)/onboarding/[businessId]/layout.tsx`
- [ ] T054 [P] [US2] Implement “Basics” step UI in `web/src/app/(onboarding)/onboarding/[businessId]/basics/page.tsx`
- [ ] T055 [P] [US2] Implement “Contact” step UI in `web/src/app/(onboarding)/onboarding/[businessId]/contact/page.tsx`
- [ ] T056 [P] [US2] Implement “Location” step UI in `web/src/app/(onboarding)/onboarding/[businessId]/location/page.tsx`
- [ ] T057 [P] [US2] Implement “Services” step UI in `web/src/app/(onboarding)/onboarding/[businessId]/services/page.tsx`
- [ ] T058 [P] [US2] Implement “Hours” step UI in `web/src/app/(onboarding)/onboarding/[businessId]/hours/page.tsx`

**Checkpoint**: User Story 2 works independently for an approved owner (wizard + auto-save persistence).

---

## Phase 5: User Story 3 — Profile Completion Tracking (Priority: P2)

**Goal**: Owner can see completion % and completed vs remaining sections; completion updates as profile fields are saved.

**Independent Test** (from spec): Update different profile sections and observe completion indicator changes in the UI; confirm backend returns expected completion snapshot.

### Tests for User Story 3

- [ ] T059 [P] [US3] Add contract tests for completion endpoint in `server/tests/contract/profile_completion_get_test.go`
- [ ] T060 [P] [US3] Add integration test for completion recomputation on PATCH in `server/tests/integration/profile_completion_update_test.go`

### Implementation for User Story 3 (backend)

- [ ] T061 [US3] Implement completion computation + persistence in `server/internal/profile/completion.go`
- [ ] T062 [US3] Wire completion recompute into profile PATCH flow in `server/internal/profile/profile_service.go`
- [ ] T063 [US3] Implement handler `GET /businesses/{businessId}/profile/completion` in `server/internal/api/handlers/profile_completion.go`

### Implementation for User Story 3 (frontend)

- [ ] T064 [P] [US3] Create BFF route for completion snapshot in `web/src/app/api/businesses/[businessId]/profile/completion/route.ts`
- [ ] T065 [P] [US3] Implement reusable completion indicator component in `web/src/components/onboarding/CompletionIndicator.tsx`
- [ ] T066 [US3] Integrate completion indicator into wizard shell in `web/src/app/(onboarding)/onboarding/[businessId]/layout.tsx`
- [ ] T067 [US3] Integrate completion indicator into dashboard in `web/src/app/(onboarding)/dashboard/page.tsx`

**Checkpoint**: Completion tracking works and is independently verifiable.

---

## Phase 6: User Story 4 — Publish Business Profile (Priority: P2)

**Goal**: Verified owner can publish a profile only if completion >= 50%; after publish, subsequent edits reflect publicly without re-publish.

**Independent Test** (from spec): Attempt publish below 50% (blocked), complete enough sections to reach >= 50% (allowed), verify publish status + public visibility behavior.

### Tests for User Story 4

- [ ] T068 [P] [US4] Add contract tests for publish endpoint (allowed/blocked) in `server/tests/contract/profile_publish_test.go`
- [ ] T069 [P] [US4] Add integration test for “published edits reflect without re-publish” in `server/tests/integration/profile_published_update_test.go`
- [ ] T070 [P] [US4] Add Playwright e2e test for publish gating in `web/tests/e2e/onboarding_publish.spec.ts`

### Implementation for User Story 4 (backend)

- [ ] T071 [US4] Implement publish gating (verified owner AND completion >= 50) in `server/internal/profile/publish_service.go`
- [ ] T072 [US4] Implement handler `POST /businesses/{businessId}/profile/publish` in `server/internal/api/handlers/profile_publish.go`

### Implementation for User Story 4 (frontend)

- [ ] T073 [P] [US4] Create BFF route for publish action in `web/src/app/api/businesses/[businessId]/profile/publish/route.ts`
- [ ] T074 [US4] Add publish CTA with gating UX in `web/src/app/(onboarding)/onboarding/[businessId]/review/page.tsx`
- [ ] T075 [US4] Display publish status and public link indicator in `web/src/app/(onboarding)/dashboard/page.tsx`

**Checkpoint**: Publish flow works end-to-end with correct authorization and gating.

---

## Final Phase: Polish & Cross-Cutting Concerns

**Purpose**: Hardening, performance, security, and documentation across all user stories.

- [ ] T076 [P] Add end-to-end quickstart validation steps and troubleshooting notes in `specs/002-business-onboarding/quickstart.md`
- [ ] T077 [P] Add API docs alignment notes (session vs API key auth) in `specs/002-business-onboarding/contracts/openapi.yaml`
- [ ] T078 Add backend logging for claim/profile operations in `server/internal/api/middleware/logging.go`
- [ ] T079 Add rate-limiting / abuse prevention for auto-save endpoints in `server/internal/api/middleware/rate_limit.go`
- [ ] T080 [P] Run and fix backend linting configuration issues in `server/.golangci.yml`
- [ ] T081 [P] Run and fix frontend linting configuration issues in `web/.eslintrc.*`
- [ ] T082 Validate DB index strategy for owner lookups + claim uniqueness in `server/internal/database/migrations/002_create_membership_claims_table.sql`

---

## Dependencies & Execution Order

### Phase Dependencies

- **Phase 1 (Setup)**: No dependencies; start immediately.
- **Phase 2 (Foundational)**: Depends on Phase 1; **blocks all user stories**.
- **Phase 3–6 (User Stories)**: All depend on Phase 2.
- **Final Phase (Polish)**: Depends on completion of the desired user stories.

### User Story Dependencies (dependency graph)

```text
Phase 1 (Setup)
  ↓
Phase 2 (Foundational)
  ↓
US1 (Claim) ──┬──→ US2 (Profile Wizard)
              ├──→ US3 (Completion Tracking)
              └──→ US4 (Publish)

Notes:
- US2/US3/US4 require verified ownership established in US1.
- US3 is tightly coupled to US2’s profile data shape but can be implemented after the completion section model is fixed in Phase 2.
```

### Within Each User Story

- Tests first (contract/integration/e2e as defined for the story)
- Data/repositories before services
- Services before HTTP handlers
- Backend endpoint usable before frontend UI consumes it

---

## Parallel Execution Examples (by story)

### Parallel Example: US1 (Claim)

```text
In parallel:
- T028 [US1] server/tests/contract/business_claim_test.go
- T029 [US1] server/tests/contract/claims_me_test.go
- T030 [US1] server/tests/contract/admin_claim_review_test.go
- T032 [US1] server/internal/membership/claims_repository.go
- T033 [US1] server/internal/membership/memberships_repository.go
```

### Parallel Example: US2 (Profile Wizard)

```text
In parallel:
- T054–T058 [US2] Step pages under web/src/app/(onboarding)/onboarding/[businessId]/...
- T051 [US2] web/src/app/api/businesses/[businessId]/profile/route.ts
- T052 [US2] web/src/lib/autosave.ts
```

### Parallel Example: US3 (Completion Tracking)

```text
In parallel:
- T059 [US3] server/tests/contract/profile_completion_get_test.go
- T065 [US3] web/src/components/onboarding/CompletionIndicator.tsx
- T064 [US3] web/src/app/api/businesses/[businessId]/profile/completion/route.ts
```

### Parallel Example: US4 (Publish)

```text
In parallel:
- T068 [US4] server/tests/contract/profile_publish_test.go
- T073 [US4] web/src/app/api/businesses/[businessId]/profile/publish/route.ts
- T074 [US4] web/src/app/(onboarding)/onboarding/[businessId]/review/page.tsx
```

---

## Implementation Strategy

### MVP First (User Story 1 Only)

1. Complete Phase 1: Setup
2. Complete Phase 2: Foundational (blocks everything else)
3. Complete Phase 3: US1 (Claim)
4. STOP and validate independently using US1 tests + minimal UI paths in `web/src/app/(onboarding)/onboarding/claim/page.tsx`

### Incremental Delivery

1. Deliver US1 → validate
2. Deliver US2 → validate
3. Deliver US3 → validate
4. Deliver US4 → validate
5. Finish with Polish & cross-cutting concerns
