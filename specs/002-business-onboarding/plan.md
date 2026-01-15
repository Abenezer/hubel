# Implementation Plan: Business Onboarding (Full-stack)

**Branch**: `002-business-onboarding` | **Date**: 2026-01-15 | **Spec**: /media/DATA/DAMA/TRUWRK/Hubel/[`specs/002-business-onboarding/spec.md`](specs/002-business-onboarding/spec.md)
**Plan**: /media/DATA/DAMA/TRUWRK/Hubel/[`specs/002-business-onboarding/plan.md`](specs/002-business-onboarding/plan.md)
**Input**: Feature specification from /media/DATA/DAMA/TRUWRK/Hubel/[`specs/002-business-onboarding/spec.md`](specs/002-business-onboarding/spec.md)

**Note**: This template is filled in by the `/speckit.plan` command. See `.specify/templates/commands/plan.md` for the execution workflow.

## Summary

Deliver a wizard-style Business Onboarding experience where a logged-in user can:

- Claim an existing registered business record (request claim → pending → admin verifies)
- Incrementally complete a public-facing Business Profile with auto-save
- View profile completion feedback and publish once completion is **>= 50%**

Backend approach: extend existing Go/Fiber/Postgres server with **separate** Business Membership (claim/ownership) and Business Profile tables, keeping existing Business Registry (`businesses`) data as the source of registered records.

Frontend approach: add a new `web/` Next.js workspace (same repository) using HeroUI + motion animations to provide an engaging, non-overwhelming onboarding wizard.

## Technical Context

<!--
  ACTION REQUIRED: Replace the content in this section with the technical details
  for the project. The structure here is presented in advisory capacity to guide
  the iteration process.
-->

**Language/Version**: Go 1.25.5 (backend), Node.js (frontend)  
**Primary Dependencies**:

- Backend: Fiber v2, `pgx` (Postgres), `goose` (migrations), `sqlc` (queries), TruAuth client for auth (see [`server/internal/api/middleware/auth.go`](server/internal/api/middleware/auth.go:1))
- Frontend: Next.js (App Router), HeroUI, motion animation library (implementation choice to be finalized in research)

**Storage**: PostgreSQL (single DB) with separate table families:

- Registry (existing): `businesses`
- Membership (new): `membership_claims`, `memberships` (claim/ownership/roles)
- Profile (new): `profiles` (public profile draft state, completion, publish) and optional `media_assets`

**Testing**:

- Backend: Go `testing` + `testify`, integration/contract tests already present under [`server/tests/`](server/tests/)
- Frontend: Playwright (e2e) + React Testing Library (component/unit)

**Target Platform**: Linux server (backend), modern browsers (frontend)

**Project Type**: Full-stack monorepo with `/server` and `/web` workspaces

**Performance Goals**:

- Wizard UI remains responsive (target 60fps interactions; avoid jank during auto-save)
- Auto-save API calls should feel instant; aim for <200ms p95 for common write operations within LAN/dev and reasonable p95 in prod

**Constraints**:

- Prevent multiple users from successfully claiming the same business (server-side uniqueness + transactional locking)
- Retain partial profile progress across sessions for up to 30 days (per FR-008)
- Publish permitted only at completion >= 50% (per FR-009/FR-010)
- “Not overwhelming” UX: progressive disclosure, short steps, clear progress feedback

**Authentication constraints (refined)**:

- **Direct API access** (other applications calling Hubel endpoints): use **API key auth** via `Authorization: Bearer <api-key>` validated through TruAuth.
- **Hubel web app (browser)**: use **session (cookie) auth** validated by calling `GET ${AUTH_API_URL}/api/auth/get-session` and forwarding the browser `Cookie` header to TruAuth exactly as-is.
- **Local membership linking** (session auth only): resolve identity by TruAuth user id (`truauth_user_id`) first; if missing, link by email; otherwise reject.

**Auth placement recommendation**: Implement both auth modes in the Go API server as middleware (single authorization boundary). Next.js BFF remains a thin proxy and does not make security decisions.

**Scale/Scope**:

- Initially limited to business owners managing a small number of claimed businesses
- Data volume dominated by registry businesses; membership/profile tables expected to be smaller but must index for owner lookups and claim-state queries

## Constitution Check

*GATE: Must pass before Phase 0 research. Re-check after Phase 1 design.*

Verify compliance with the Hubel Constitution (`.specify/memory/constitution.md`):

- [x] **Clean Code First**: Separate domain modules: registry vs membership vs profile
- [x] **Performance by Design**: Use indexed queries, avoid chatty auto-save patterns, and design concurrency-safe claim flow
- [x] **Rapid Development Flow**: Phase delivery (claim → profile draft → completion → publish) with contract-first API
- [x] **Simplicity Over Complexity**: Single DB, straightforward REST endpoints, avoid premature workflow engines
- [x] **Repository Structure**: Implement frontend under `web/` per constitution; backend remains under `server/`
- [x] **Testing Standards**: Backend contract/integration tests extended; frontend e2e smoke tests for wizard happy path
- [x] **Code Quality**: Backend uses golangci-lint + standard formatting; frontend uses ESLint/Prettier (to be confirmed)

**Complexity Justification Required**: If any gates fail, document in Complexity Tracking section below

**Post-Phase 1 Re-check (Design & Contracts)**: PASS  
Artifacts used for re-check:

- /media/DATA/DAMA/TRUWRK/Hubel/[`specs/002-business-onboarding/research.md`](specs/002-business-onboarding/research.md)
- /media/DATA/DAMA/TRUWRK/Hubel/[`specs/002-business-onboarding/data-model.md`](specs/002-business-onboarding/data-model.md)
- /media/DATA/DAMA/TRUWRK/Hubel/[`specs/002-business-onboarding/contracts/openapi.yaml`](specs/002-business-onboarding/contracts/openapi.yaml)
- /media/DATA/DAMA/TRUWRK/Hubel/[`specs/002-business-onboarding/quickstart.md`](specs/002-business-onboarding/quickstart.md)

## Project Structure

### Documentation (this feature)

```text
specs/002-business-onboarding/
├── plan.md              # This file (/speckit.plan command output)
├── research.md          # Phase 0 output (/speckit.plan command)
├── data-model.md        # Phase 1 output (/speckit.plan command)
├── quickstart.md        # Phase 1 output (/speckit.plan command)
├── contracts/           # Phase 1 output (/speckit.plan command)
└── tasks.md             # Phase 2 output (/speckit.tasks command - NOT created by /speckit.plan)
```

### Source Code (repository root)
<!--
  ACTION REQUIRED: Replace the placeholder tree below with the concrete layout
  for this feature. Delete unused options and expand the chosen structure with
  real paths (e.g., apps/admin, packages/something). The delivered plan must
  not include Option labels.
-->

```text
# Hubel Repository Structure (concrete)

server/
├── cmd/
│   └── api/
│       └── main.go
├── internal/
│   ├── api/
│   │   ├── routes.go
│   │   ├── handlers/
│   │   └── middleware/
│   ├── business/                 # Registry domain (existing)
│   ├── membership/               # NEW: claim/ownership domain
│   ├── profile/                  # NEW: onboarding profile domain
│   └── database/
│       ├── migrations/
│       └── queries/
└── tests/
    ├── contract/
    ├── integration/
    └── benchmark/

web/                              # NEW: Next.js (HeroUI + motion) onboarding wizard
├── package.json
├── next.config.*
├── src/
│   ├── app/
│   │   └── (onboarding)/
│   │       ├── onboarding/
│   │       └── dashboard/
│   ├── components/
│   ├── lib/
│   └── services/
└── tests/
    └── e2e/
```

**Structure Decision**: Add a `web/` Next.js workspace (per constitution) and extend the backend under `server/internal/` with two new domains: membership and profile.

## Phase 0: Outline & Research (produce research.md)

Research topics required to finalize design and contracts:

- Next.js version and App Router conventions suitable for this repo
- HeroUI integration patterns with Next.js (server/client components boundaries)
- Motion/animation library selection and best practices for wizard UX
- Auto-save patterns (debounce/optimistic UI) and API idempotency approaches
- Concurrency-safe claim flow in Postgres (unique constraints, transactions, locking)
- “Profile completion” scoring model (equal-weight sections) and required vs optional fields
- Auth model for frontend → backend (TruAuth API key vs session/JWT; how user identity is represented)

Deliverable: [`specs/002-business-onboarding/research.md`](specs/002-business-onboarding/research.md)

## Phase 1: Design & Contracts (produce data-model.md, contracts/, quickstart.md)

Design outputs:

- Data model for membership + profile stores, including retention rules (30 days) and publish gating
- REST API contracts for claim, onboarding save, completion status, and publish
- Quickstart for running backend + frontend locally and executing the happy path

Deliverables:

- /media/DATA/DAMA/TRUWRK/Hubel/[`specs/002-business-onboarding/data-model.md`](specs/002-business-onboarding/data-model.md)
- /media/DATA/DAMA/TRUWRK/Hubel/[`specs/002-business-onboarding/contracts/`](specs/002-business-onboarding/contracts/)
- /media/DATA/DAMA/TRUWRK/Hubel/[`specs/002-business-onboarding/quickstart.md`](specs/002-business-onboarding/quickstart.md)

## Phase 2: Implementation Planning (STOP after this is planned)

Phase 2 is produced by the [`speckit.tasks`](specs/002-business-onboarding/tasks.md) handoff and will decompose this design into executable work items for backend and frontend.

## Complexity Tracking

> **Fill ONLY if Constitution Check has violations that must be justified**

| Violation | Why Needed | Simpler Alternative Rejected Because |
|-----------|------------|-------------------------------------|
| [e.g., 4th project] | [current need] | [why 3 projects insufficient] |
| [e.g., Repository pattern] | [specific problem] | [why direct DB access insufficient] |
