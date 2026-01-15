# Quickstart: Business Onboarding (Backend + Frontend)

**Branch**: `002-business-onboarding`  
**Spec**: [`specs/002-business-onboarding/spec.md`](specs/002-business-onboarding/spec.md)  
**Contracts**: [`specs/002-business-onboarding/contracts/openapi.yaml`](specs/002-business-onboarding/contracts/openapi.yaml)

This guide describes how to run the backend and the (planned) `web/` Next.js frontend locally and validate the onboarding happy path.

---

## Prerequisites

- Go 1.25+ (backend)
- Docker (for Postgres via compose)
- Node.js (frontend)

---

## 1) Backend: run API server

From repo root:

1. Start dependencies (Postgres):

```bash
cd server && docker compose up -d
```

2. Run migrations (Goose):

```bash
cd server && make migrate-up
```

3. Start the API server (dev):

```bash
cd server && make dev
```

4. Verify health endpoint:

```bash
curl http://localhost:3000/api/v1/health
```

Auth notes:

- Authenticated endpoints currently use `Authorization: Bearer <token>` and validate via TruAuth middleware (see [`server/internal/api/middleware/auth.go`](server/internal/api/middleware/auth.go:19)).
- For onboarding, the frontend should use a BFF/proxy pattern to avoid browser token exposure (see [`specs/002-business-onboarding/research.md`](specs/002-business-onboarding/research.md)).

---

## 2) Frontend: run Next.js web app (planned)

The frontend will be created under [`web/`](web/) (per constitution) and should provide:

- Wizard-style onboarding at `/onboarding/...`
- Auto-save using profile PATCH endpoint
- Completion indicator + publish button gating at >= 50%

Once `web/` exists:

```bash
cd web
npm install
npm run dev
```

---

## 3) Happy path: claim → approve → onboard → publish

This is the intended API-level flow. Exact endpoints and payloads are defined in [`specs/002-business-onboarding/contracts/openapi.yaml`](specs/002-business-onboarding/contracts/openapi.yaml).

### A) Find a business to claim

Use existing registry endpoints under `/api/v1/businesses/...` to locate a `businessId` (UUID). For example:

- Search by name: `GET /api/v1/businesses/search?query=...`
- Lookup by ID: `GET /api/v1/businesses/{id}`

### B) User requests claim

`POST /api/v1/businesses/{businessId}/claim`

- Response: `201` Claim with `status=pending`
- If already claimed/pending: `409`

### C) Admin approves claim

`POST /api/v1/admin/claims/{claimId}/review` with `{"decision":"approve"}`

- Response: `200` Claim with `status=approved`
- Side-effect: create membership with role `owner`

### D) User edits profile via auto-save

1. Get profile:

`GET /api/v1/businesses/{businessId}/profile`

2. Patch fields (auto-save):

`PATCH /api/v1/businesses/{businessId}/profile`

- Server returns updated profile with `completion.percent`.

### E) Publish at >= 50% completion

`POST /api/v1/businesses/{businessId}/profile/publish`

- Allowed only if:
  - user is verified owner (membership role)
  - profile completion >= 50%

---

## 4) Testing strategy (high-level)

- Backend:
  - Extend contract/integration tests under [`server/tests/`](server/tests/)
  - Add concurrency test ensuring only one active claim succeeds
- Frontend:
  - Add e2e smoke tests for wizard happy path (claim status → profile edits → publish gating)

