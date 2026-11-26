# Hubel CI/CD and Production Deployment Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Ship Hubel to the arm64 VPS through GitHub Actions, GHCR, and a production Docker Compose stack, with a minimal browser-facing BFF and safe concurrent migrations.

**Architecture:** Pull requests run Go/admin/web checks; `main` builds arm64 images, pushes them to GHCR tagged with the commit SHA, copies a production Compose file to `/opt/hubel`, and SSHes in for `docker compose pull && up -d`. All services join the shared `truwrk` network under `hubel-` names. The web app exposes an allowlisted `/api` BFF so browsers never call the Go API directly.

**Tech Stack:** Go 1.25, Fiber, goose, pgx, Next.js 16, React 19, Node 22, Docker Compose v2, GitHub Actions, GHCR, Caddy, arm64 Ubuntu.

**Spec:** `docs/superpowers/specs/2026-11-26-deployment-pipeline-design.md`

## Global Constraints

- VPS is `linux/arm64`; every built image must be `linux/arm64`.
- GHCR image paths are lowercase: `ghcr.io/abenezer/hubel/{server,admin,web}:<full-sha>`.
- Do not push a `latest` tag from CI.
- All Hubel services use `hubel-` prefixes and join the external `truwrk` network.
- Host ports are loopback-only: web `3200`, admin `3201`, API `3202`, overridable by env.
- `HUBEL_API_URL=http://hubel-api:3000` for both Next apps.
- `TRUAUTH_URL=https://iam.truwrk.com`.
- `TRUAUTH_LOGIN_URL=https://iam.truwrk.com/auth/signin`.
- `ADMIN_BASE_URL=https://hubco.truwrk.com`.
- Public URLs: web `https://hubel.truwrk.com`, admin `https://hubco.truwrk.com`, Go API `https://apis.truwrk.com/hubel`.
- Canonical secrets live in GitHub Secrets; no `/opt/hubel/.env`.
- `POSTGRES_PASSWORD` must be a hex string (`openssl rand -hex 24`) so it is safe inside `DATABASE_URL`.
- The BFF is an explicit allowlist; no catch-all proxy.
- Admin is public behind TruAuth for v1; no IP allowlist or VPN.
- Deploy is automatic on `main`; rollback is `workflow_dispatch` with `deploy_tag`.
- Deploy must fail if any of the seven services is not running.

## Review Focus

1. Three `RunMigrations` calls against one empty database at the same time — all must finish without a goose/DDL error. Pinned in Task 1.
2. BFF mutations from a foreign origin must be `403`; missing sessions must pass through `401`; disallowed paths must be `404`. Pinned in Task 3.
3. An arm64 image must actually start on the arm64 VPS, not fail with `exec format error`. Pinned in Tasks 4 and 8.
4. A deploy where one service is crash-looping must fail the job, not report green. Pinned in Task 6.
5. The TruAuth session cookie must be sent to `hubco.truwrk.com`; if it is host-only, the admin subdomain cannot work without app changes. Pinned in Task 7.
6. A password with URL-special characters must not break the database URL; use hex and verify `docker compose config`. Pinned in Task 5.

---

## File Structure

- `server/internal/database/migrations.go` — one migration entry point, now with a Postgres session lock.
- `server/internal/database/migrations_concurrency_test.go` — proves concurrent migration runs serialize.
- `server/internal/api/routes.go` — registers the already-implemented `GET /claims/me`.
- `server/internal/api/routes_test.go` — route-level auth test for `/claims/me`.
- `web/src/lib/bff.ts` — shared proxy, same-origin, and response helpers.
- `web/src/app/api/**/route.ts` — allowlisted BFF handlers.
- `web/Dockerfile` — standalone Next.js runtime on port 3000.
- `web/next.config.ts` — adds `output: "standalone"`.
- `server/.dockerignore`, `admin/.dockerignore`, `web/.dockerignore` — keep build contexts small.
- `docker-compose.prod.yml` — seven-service production stack.
- `.github/workflows/ci-cd.yml` — CI, image build/push, deploy, rollback.
- `docs/runbooks/deployment.md` — first rollout, Caddy, verification, rollback.

---

### Task 1: Serialize concurrent migrations

**Files:**
- Modify: `server/internal/database/migrations.go`
- Test: `server/internal/database/migrations_concurrency_test.go`

**Interfaces:**
- Consumes: `newSharedTestPool(t *testing.T) *pgxpool.Pool` from `server/internal/database/migrations_shared_test.go`.
- Produces: unchanged `RunMigrations(pool *pgxpool.Pool) error`; new internal `runMigrations(pool *pgxpool.Pool, fsys fs.FS) error` used by the test.

- [ ] **Step 1: Write the failing concurrency test**

Create `server/internal/database/migrations_concurrency_test.go` in package `database`. Use `testing/fstest` with one slow migration so three goroutines overlap:

```go
func TestRunMigrationsConcurrent(t *testing.T) {
	pool := newSharedTestPool(t)
	fsys := fstest.MapFS{
		"00001_slow.sql": &fstest.MapFile{Data: []byte(`-- +goose Up
SELECT pg_sleep(0.2);
CREATE TABLE slow_test (id integer);
-- +goose Down
DROP TABLE slow_test;
`)},
	}

	const workers = 3
	start := make(chan struct{})
	errs := make(chan error, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			errs <- runMigrations(pool, fsys)
		}()
	}
	close(start)
	wg.Wait()
	close(errs)

	for err := range errs {
		require.NoError(t, err)
	}

	var table *string
	require.NoError(t, pool.QueryRow(context.Background(),
		`SELECT to_regclass('public.slow_test')::text`).Scan(&table))
	require.NotNil(t, table, "slow_test should exist exactly once")
}
```

- [ ] **Step 2: Run it to verify it fails**

Run: `cd server && go test ./internal/database -run TestRunMigrationsConcurrent -count=1`
Expected: compile failure, `undefined: runMigrations`.

- [ ] **Step 3: Implement the session-locked provider**

In `server/internal/database/migrations.go`:

- Keep `RunMigrations(pool *pgxpool.Pool) error` as the public entry point.
- Add `runMigrations(pool *pgxpool.Pool, fsys fs.FS) error`.
- Inside `runMigrations`, open the `sql.DB` from `pool.Config().ConnConfig` as today.
- Create the locker with `lock.NewPostgresSessionLocker()` from `github.com/pressly/goose/v3/lock`.
- Create `goose.NewProvider(goose.DialectPostgres, sqlDB, fsys, goose.WithSessionLocker(locker))`.
- Call `provider.Up(context.Background())`.
- In `RunMigrations`, pass `fs.Sub(migrations, "migrations")` to `runMigrations` (the embed root contains a `migrations` directory).
- Remove the package-level `goose.SetBaseFS` / `goose.SetDialect` calls from this function; the provider owns dialect and FS.

The test passes its `fstest.MapFS` directly, so `runMigrations` must treat `fsys` as the migration directory root.

- [ ] **Step 4: Run the concurrency test to verify it passes**

Run: `cd server && go test ./internal/database -run TestRunMigrationsConcurrent -count=1`
Expected: PASS.

- [ ] **Step 5: Run the database package and the short suite**

Run:
```bash
cd server
go test ./internal/database -count=1
go test ./... -short
```
Expected: both PASS. The full `./...` suite is run in Task 8.

- [ ] **Step 6: Commit**

```bash
git add server/internal/database/migrations.go server/internal/database/migrations_concurrency_test.go
git commit -m "fix(db): serialize concurrent migrations with a session lock"
```

---

### Task 2: Register `GET /claims/me`

**Files:**
- Modify: `server/internal/api/routes.go`
- Test: `server/internal/api/routes_test.go`

**Interfaces:**
- Consumes: `claimsHandler` from `NewClaimsHandler(...)` and `middleware.AuthMiddleware(truAuthClient)`.
- Produces: `GET /api/v1/claims/me` guarded by `AuthMiddleware`, calling `ClaimsHandler.ListMyClaims`.

- [ ] **Step 1: Write the failing route test**

Append to `server/internal/api/routes_test.go`:

```go
func TestClaimsMeRouteRequiresAuth(t *testing.T) {
	app := adminApp(t)

	resp := doAdminRequest(t, app, "/api/v1/claims/me", "")
	assert.Equal(t, http.StatusUnauthorized, resp.StatusCode)
}
```

- [ ] **Step 2: Run it to verify it fails**

Run: `cd server && go test ./internal/api -run TestClaimsMeRouteRequiresAuth -count=1`
Expected: FAIL with `404` instead of `401`.

- [ ] **Step 3: Register the route**

In `server/internal/api/routes.go`, after `claimsHandler` is created, add:

```go
claims := api.Group("/claims")
claims.Use(middleware.AuthMiddleware(truAuthClient))
claims.Get("/me", claimsHandler.ListMyClaims)
```

Do not put it under the `businesses` group; the path must be `/api/v1/claims/me`.

- [ ] **Step 4: Run the test to verify it passes**

Run: `cd server && go test ./internal/api -run TestClaimsMeRouteRequiresAuth -count=1`
Expected: PASS.

- [ ] **Step 5: Run the API package tests**

Run: `cd server && go test ./internal/api/... -short -count=1`
Expected: PASS.

- [ ] **Step 6: Commit**

```bash
git add server/internal/api/routes.go server/internal/api/routes_test.go
git commit -m "feat(api): expose GET /claims/me"
```

---

### Task 3: Add the minimal web BFF

**Files:**
- Create: `web/src/lib/bff.ts`
- Create: `web/src/app/api/businesses/search/route.ts`
- Create: `web/src/app/api/businesses/tin/[tin]/route.ts`
- Create: `web/src/app/api/businesses/[businessId]/route.ts`
- Create: `web/src/app/api/businesses/[businessId]/claim/route.ts`
- Create: `web/src/app/api/claims/me/route.ts`
- Create: `web/src/app/api/businesses/[businessId]/profile/route.ts`
- Create: `web/src/app/api/businesses/[businessId]/profile/completion/route.ts`
- Create: `web/src/app/api/businesses/[businessId]/profile/publish/route.ts`
- Modify: `web/.env.example`

**Interfaces:**
- Consumes: `HUBEL_API_URL` from `web/src/lib/env.ts`.
- Reference: `admin/src/lib/bff.ts` for same-origin/forwarding style; `admin/src/lib/api.ts` for server-side fetch style.
- Produces:
  - `isSameOrigin(request: Request): boolean`
  - `isJSON(request: Request): boolean`
  - `errorResponse(status: number, title: string, detail: string): Response`
  - `forwardResponse(response: Response): Promise<Response>`
  - `proxyToHubel(request: Request, path: string, init?: { method?: string; body?: BodyInit | null }): Promise<Response>`

- [ ] **Step 1: Create `web/src/lib/bff.ts`**

Implement the five exports above. Requirements:

- `isSameOrigin`: read `origin` and `host` headers; return `true` when `origin` is missing, otherwise compare `new URL(origin).host` to `host`. Wrap the parse in `try/catch` and return `false` for an invalid `Origin`.
- `isJSON`: `content-type` starts with `application/json`.
- `errorResponse`: return JSON `{ error: { title, detail } }` with the given status and `cache-control: no-store`.
- `forwardResponse`: return a new `Response` with the upstream body, status, `content-type`, and `cache-control: no-store`.
- `proxyToHubel`: build the URL from `HUBEL_API_URL` and `path`; copy the incoming query string; forward only `cookie`, `content-type`, and `accept`; use `cache: "no-store"`; call `forwardResponse`; on a fetch error return `errorResponse(502, "Bad Gateway", "Hubel API is unavailable.")`.

Do not import anything client-side. Do not forward the browser's `authorization` header.

- [ ] **Step 2: Add the read routes**

Each route calls `proxyToHubel` with the upstream path from the spec table:

- `search/route.ts` → `/api/v1/businesses/search`
- `tin/[tin]/route.ts` → `/api/v1/businesses/tin/${encodeURIComponent(tin)}`
- `[businessId]/route.ts` → `/api/v1/businesses/${encodeURIComponent(businessId)}`
- `claims/me/route.ts` → `/api/v1/claims/me`

Dynamic route signature (Next 16, matching `admin/src/app/(admin)/companies/[id]/page.tsx`):

```ts
export async function GET(
  request: Request,
  { params }: { params: Promise<{ tin: string }> },
) {
  const { tin } = await params;
  return proxyToHubel(request, `/api/v1/businesses/tin/${encodeURIComponent(tin)}`);
}
```

- [ ] **Step 3: Add the mutation routes**

For `claim/route.ts` and `profile/publish/route.ts`:

```ts
export async function POST(
  request: Request,
  { params }: { params: Promise<{ businessId: string }> },
) {
  if (!isSameOrigin(request)) {
    return errorResponse(403, "Forbidden", "Cross-origin request rejected.");
  }
  if (!isJSON(request)) {
    return errorResponse(415, "Unsupported Media Type", "Expected application/json.");
  }
  const { businessId } = await params;
  const body = await request.text();
  return proxyToHubel(
    request,
    `/api/v1/businesses/${encodeURIComponent(businessId)}/claim`,
    { method: "POST", body: body || undefined },
  );
}
```

For `claim/route.ts`, keep the `isJSON` check. For `profile/publish/route.ts`, enforce same-origin but allow an empty body: only call `isJSON` when `request.headers.get("content-length") !== "0"` and a `content-type` is present; otherwise proxy with no body.

`profile/route.ts` exports both `GET` and `PATCH`; `PATCH` uses the same same-origin + JSON checks and forwards to `/api/v1/businesses/{businessId}/profile`. `profile/completion/route.ts` exports `GET` to `/api/v1/businesses/{businessId}/profile/completion`.

Use the correct upstream path per route. Do not add any other BFF routes.

- [ ] **Step 4: Update `web/.env.example`**

Replace the stale `NEXT_PUBLIC_HUBEL_API_BASE_URL` and `AUTH_API_URL` entries with the variables the code actually reads:

```bash
HUBEL_API_URL=http://localhost:3000
HUBEL_API_KEY=
HUBEL_AUTH_MODE=session
```

- [ ] **Step 5: Build the web app**

Run: `cd web && npm run build`
Expected: PASS and the route list includes the new `/api/...` paths.

- [ ] **Step 6: Verify behavior with a throwaway upstream**

Start a fake upstream that echoes the path and returns `401` for `/claim`:

```bash
node -e 'require("http").createServer((req,res)=>{res.writeHead(req.url.includes("/claim")?401:200,{"content-type":"application/json"});res.end(JSON.stringify({path:req.url}))}).listen(3999)'
```

In another shell:

```bash
cd web
HUBEL_API_URL=http://127.0.0.1:3999 npm run dev -- -p 3100
```

Checks:

```bash
curl -sS 'http://127.0.0.1:3100/api/businesses/search?q=acme'
# expected: {"path":"/api/v1/businesses/search?q=acme"}

curl -sS -o /dev/null -w '%{http_code}\n' 'http://127.0.0.1:3100/api/admin/me'
# expected: 404

curl -sS -o /dev/null -w '%{http_code}\n' -X POST \
  -H 'Origin: http://evil.example' -H 'content-type: application/json' \
  -d '{}' 'http://127.0.0.1:3100/api/businesses/00000000-0000-0000-0000-000000000000/claim'
# expected: 403

curl -sS -o /dev/null -w '%{http_code}\n' -X POST \
  -H 'Origin: http://127.0.0.1:3100' -H 'content-type: application/json' \
  -d '{}' 'http://127.0.0.1:3100/api/businesses/00000000-0000-0000-0000-000000000000/claim'
# expected: 401 (passed through from the fake upstream)
```

Stop both processes when done.

- [ ] **Step 7: Commit**

```bash
git add web/src/lib/bff.ts web/src/app/api web/.env.example
git commit -m "feat(web): add minimal onboarding BFF"
```

---

### Task 4: Build arm64 images and tighten build contexts

**Files:**
- Modify: `server/Dockerfile`
- Modify: `web/next.config.ts`
- Create: `web/Dockerfile`
- Create: `server/.dockerignore`
- Create: `admin/.dockerignore`
- Create: `web/.dockerignore`

**Interfaces:**
- Produces: a `server` image at `/api`, `/crawler`, and `/init-typesense`; a `web` standalone image on port 3000; an `admin` standalone image on port 3001.
- Consumes: `admin/Dockerfile` as the pattern for the web image.

- [ ] **Step 1: Add `init-typesense` to the server image**

In `server/Dockerfile`, extend the builder `RUN`:

```dockerfile
RUN CGO_ENABLED=0 GOOS=linux go build -a -installsuffix cgo -o api ./cmd/api \
 && CGO_ENABLED=0 GOOS=linux go build -a -installsuffix cgo -o crawler ./cmd/crawler \
 && CGO_ENABLED=0 GOOS=linux go build -a -installsuffix cgo -o init-typesense ./cmd/tools/init-typesense
```

Copy it in the runtime stage:

```dockerfile
COPY --from=builder /build/init-typesense /init-typesense
```

- [ ] **Step 2: Make the web app standalone**

In `web/next.config.ts`, add `output: "standalone"` to the config object.

- [ ] **Step 3: Create `web/Dockerfile`**

Model it on `admin/Dockerfile`:

- deps: `node:22-alpine`, copy `package.json` and `package-lock.json`, `npm ci`.
- builder: copy `node_modules`, copy source, `npm run build`.
- runner: `node:22-alpine`, `NODE_ENV=production`, `PORT=3000`, non-root `nextjs` user, copy `.next/standalone`, `.next/static`, and `public/`, expose `3000`, `CMD ["node", "server.js"]`.

- [ ] **Step 4: Add `.dockerignore` files**

- `server/.dockerignore`: `bin/`, `hubel-api`, `*.test`, `.env*`, `coverage*`.
- `admin/.dockerignore`: `node_modules/`, `.next/`, `.env*`, `*.tsbuildinfo`.
- `web/.dockerignore`: `node_modules/`, `.next/`, `.env*`, `*.tsbuildinfo`.

- [ ] **Step 5: Build the images for arm64**

Ensure QEMU is available locally (`docker run --privileged --rm tonistiigi/binfmt --install arm64` if needed), then:

```bash
docker buildx build --platform linux/arm64 -t hubel-server:test ./server
docker buildx build --platform linux/arm64 -t hubel-admin:test ./admin
docker buildx build --platform linux/arm64 -t hubel-web:test ./web
```

Expected: all three build successfully. If the local Docker cannot run arm64 builds, record that and defer the arm64 runtime check to the server; do not claim the images ran.

- [ ] **Step 6: Verify the server image contents and the web standalone output**

```bash
docker run --rm --platform linux/arm64 --entrypoint /init-typesense hubel-server:test 2>&1 | head -5
test -f web/.next/standalone/server.js
```

Expected: the init tool starts and reports a database connection attempt (it may fail without a DB, which is fine for this check); `server.js` exists.

- [ ] **Step 7: Commit**

```bash
git add server/Dockerfile server/.dockerignore admin/.dockerignore web/.dockerignore web/Dockerfile web/next.config.ts
git commit -m "build: add arm64 images and standalone web runtime"
```

---

### Task 5: Add the production Compose stack

**Files:**
- Create: `docker-compose.prod.yml`

**Interfaces:**
- Consumes: images `ghcr.io/abenezer/hubel/{server,admin,web}:${IMAGE_TAG}`.
- Produces: seven services on the external `truwrk` network, with host ports `3200`/`3201`/`3202`.

- [ ] **Step 1: Write `docker-compose.prod.yml`**

Implement the Compose file from §7.5 of the spec. Required service names and key values:

- `hubel-postgres`: `postgres:16-alpine`, DB/user `hubel`, password `${POSTGRES_PASSWORD}`, volume `hubel-postgres-data`, healthcheck.
- `hubel-typesense`: `typesense/typesense:26.0`, `--api-key=${TYPESENSE_API_KEY}`, volume `hubel-typesense-data`, bash `/dev/tcp` healthcheck.
- `hubel-api`: server image, `platform: linux/arm64`, build context `./server`, port `127.0.0.1:${API_HOST_PORT:-3202}:3000`, `DATABASE_URL=postgres://hubel:${POSTGRES_PASSWORD}@hubel-postgres:5432/hubel?sslmode=disable`, `TYPESENSE_URL=http://hubel-typesense:8108`, `TRUAUTH_URL=https://iam.truwrk.com`.
- `hubel-crawler-addisbiz`: server image, entrypoint `/crawler`, command `serve --source addisbiz`, crawler env.
- `hubel-crawler-etrade`: server image, entrypoint `/crawler`, command `serve --source etrade`, plus `ETRADE_CA_FILE=/certs/gsgccr3evtlsca2025.crt` and `ETRADE_USER_AGENT`.
- `hubel-admin`: admin image, `platform: linux/arm64`, build context `./admin`, port `127.0.0.1:${ADMIN_HOST_PORT:-3201}:3001`, `HUBEL_API_URL=http://hubel-api:3000`, `TRUAUTH_LOGIN_URL`, `ADMIN_BASE_URL=https://hubco.truwrk.com`.
- `hubel-web`: web image, `platform: linux/arm64`, build context `./web`, port `127.0.0.1:${WEB_HOST_PORT:-3200}:3000`, `HUBEL_API_URL=http://hubel-api:3000`, `HUBEL_AUTH_MODE=session`, `HUBEL_API_KEY` optional.
- Top-level `name: hubel`, volumes `hubel-postgres-data` and `hubel-typesense-data`, `networks.truwrk.external: true`.

Include `build:` blocks for `hubel-api`, `hubel-admin`, and `hubel-web` so CI can build; the server runs `up --no-build`. The crawler services reuse the server image without a `build` block.

- [ ] **Step 2: Validate the Compose file**

```bash
POSTGRES_PASSWORD="$(openssl rand -hex 24)" \
TYPESENSE_API_KEY="$(openssl rand -hex 24)" \
docker compose -f docker-compose.prod.yml config >/dev/null
```

Expected: exit 0, no warnings about unset required variables.

- [ ] **Step 3: Verify the service list and platform**

```bash
POSTGRES_PASSWORD=deadbeef TYPESENSE_API_KEY=deadbeef \
docker compose -f docker-compose.prod.yml config --services
# expected exactly:
# hubel-postgres
# hubel-typesense
# hubel-api
# hubel-crawler-addisbiz
# hubel-crawler-etrade
# hubel-admin
# hubel-web

POSTGRES_PASSWORD=deadbeef TYPESENSE_API_KEY=deadbeef \
docker compose -f docker-compose.prod.yml config | grep -c 'platform: linux/arm64'
# expected: 3
```

- [ ] **Step 4: Verify a required secret is enforced**

```bash
docker compose -f docker-compose.prod.yml config 2>&1 | grep -i 'POSTGRES_PASSWORD'
```

Expected: Compose reports that `POSTGRES_PASSWORD` is required (or the command exits non-zero).

- [ ] **Step 5: Commit**

```bash
git add docker-compose.prod.yml
git commit -m "build: add production compose stack"
```

---

### Task 6: Add the CI/CD workflow

**Files:**
- Create: `.github/workflows/ci-cd.yml`

**Interfaces:**
- Consumes: `docker-compose.prod.yml`, `server/go.sum`, `admin/package-lock.json`, `web/package-lock.json`.
- Produces: jobs `server`, `admin`, `web`, `images`, `deploy`; `workflow_dispatch` input `deploy_tag`.

- [ ] **Step 1: Write the workflow**

Use the shape in §8 of the spec. Required details:

- Triggers: `push` to `main`, `pull_request` to `main`, `workflow_dispatch` with `deploy_tag` (string, optional).
- `permissions: actions: read, contents: read, packages: write`.
- `concurrency.group: hubel-${{ github.workflow }}-${{ github.ref }}`, `cancel-in-progress: false`.
- `server`: Go 1.25.x, `go build ./...`, `go vet ./...`, `go test ./...`, `golangci-lint` v1.64.8.
- `admin`: Node 22, `npm ci`, `npm run lint`, `npm run typecheck`, `npm run build`.
- `web`: Node 22, `npm ci`, `npm run lint`, `npm run build`.
- `images`: `needs: [server, admin, web]`; skipped when `inputs.deploy_tag != ''`; `docker/setup-qemu-action@v3` with `platforms: arm64`; `docker/setup-buildx-action@v3`; GHCR login on `main`; export lowercase `GITHUB_REPOSITORY`; `IMAGE_TAG=${{ github.sha }}`; `docker compose -f docker-compose.prod.yml build --pull`; push only on `main`.
- `deploy`: `needs: [server, admin, web, images]`; runs on `main` push or `workflow_dispatch`; use `always()` plus explicit result checks so a skipped `images` job does not skip deploy; checkout with `ref: ${{ inputs.deploy_tag || github.sha }}`; `IMAGE_TAG=${{ inputs.deploy_tag || github.sha }}`; SCP `docker-compose.prod.yml` to `/opt/hubel/`; SSH with secrets passed through `envs`.
- Remote script: `set -euo pipefail`, `cd /opt/hubel`, export `REGISTRY`, `GITHUB_REPOSITORY`, `IMAGE_TAG`, `POSTGRES_PASSWORD`, `TYPESENSE_API_KEY`, optional `HUBEL_API_KEY`; `mkdir -p releases`; copy Compose to `releases/${IMAGE_TAG}.yml`; `docker login ghcr.io`; `docker compose pull`; `docker compose up -d --remove-orphans --no-build`; `docker image prune -f`; retry `curl` the API health endpoint; verify all seven services are `running` with `docker compose ps --services --status running`; curl web and admin.

Do not interpolate secrets directly into the script body; use `envs`. Pass `GITHUB_TOKEN` and `GITHUB_ACTOR` through `envs` as well, since the remote script uses them for `docker login`.

- [ ] **Step 2: Validate the YAML**

Run: `python3 -c 'import yaml; yaml.safe_load(open(".github/workflows/ci-cd.yml"))'`
Expected: exit 0. If `actionlint` is installed, run it too and expect no findings.

- [ ] **Step 3: Run the same checks locally**

```bash
cd server && go build ./... && go vet ./... && go test ./... -short
cd ../admin && npm ci && npm run lint && npm run typecheck && npm run build
cd ../web && npm ci && npm run lint && npm run build
```

Expected: all PASS. The full non-short Go suite runs in Task 8.

- [ ] **Step 4: Validate the image build command**

With QEMU available:

```bash
export GITHUB_REPOSITORY=abenezer/hubel IMAGE_TAG=test REGISTRY=ghcr.io
export POSTGRES_PASSWORD=deadbeef TYPESENSE_API_KEY=deadbeef
docker compose -f docker-compose.prod.yml build --pull
```

Expected: all three images build for `linux/arm64`. If local QEMU is unavailable, note it and rely on the runner.

- [ ] **Step 5: Verify the service check fails when one service is missing**

Run the same loop locally against a fake list that omits `hubel-web`:

```bash
running=$'hubel-postgres\nhubel-typesense\nhubel-api\nhubel-admin\nhubel-crawler-addisbiz\nhubel-crawler-etrade'
for service in hubel-postgres hubel-typesense hubel-api hubel-admin hubel-web \
               hubel-crawler-addisbiz hubel-crawler-etrade; do
  echo "$running" | grep -qx "$service" || { echo "missing: $service"; exit 1; }
done
```

Expected: exit 1 and print `missing: hubel-web`.

- [ ] **Step 6: Commit**

```bash
git add .github/workflows/ci-cd.yml
git commit -m "ci: build arm64 images and deploy on main"
```

---

### Task 7: Write the deployment runbook

**Files:**
- Create: `docs/runbooks/deployment.md`

**Interfaces:**
- Consumes: the service names, ports, secrets, and commands from Tasks 5 and 6.
- Produces: an operator runbook for first rollout, verification, rollback, and troubleshooting.

- [ ] **Step 1: Write the runbook**

Include these sections:

1. **Overview** — single arm64 VPS, `/opt/hubel`, GHCR, `truwrk` network, Caddy.
2. **Hostnames** — web `hubel.truwrk.com`, admin `hubco.truwrk.com`, API `apis.truwrk.com/hubel`.
3. **Access model** — all three hosts are public; admin is protected by TruAuth role checks. No IP allowlist or VPN in v1. Add a Caddy `remote_ip` matcher later if that changes.
4. **Prerequisites** — DNS records, `truwrk` network, ports `3200`/`3201`/`3202` free, `/opt/hubel` writable.
5. **GitHub secrets** — `SSH_HOST`, `SSH_USERNAME`, `SSH_KEY`, `POSTGRES_PASSWORD`, `TYPESENSE_API_KEY`, optional `HUBEL_API_KEY`; note the password-manager copy.
6. **Caddy** — the three site blocks from §7.3 of the spec, including `handle_path /hubel/*`.
7. **First rollout** — the ordered steps from §9 of the spec, including `init-typesense`.
8. **Verification** — public URLs, admin login, all seven services, BFF search, BFF claim without a session returns 401.
9. **TruAuth cookie check** — sign in and confirm the cookie reaches `hubco.truwrk.com`; if host-only, stop and use the path-based fallback rather than assuming the subdomain works.
10. **Rollback** — `workflow_dispatch` with `deploy_tag`; emergency manual fallback with a short-lived PAT; migrations are forward-only.
11. **Troubleshooting** — crash-looping crawler, `exec format error`, missing Typesense collection, Compose required-variable errors, migration lock.

- [ ] **Step 2: Check the commands are copy-pasteable**

Read the runbook and verify every shell block uses the actual service names and paths. Run any command that does not need the server (for example, `openssl rand -hex 24`).

- [ ] **Step 3: Commit**

```bash
git add docs/runbooks/deployment.md
git commit -m "docs: add deployment runbook"
```

---

### Task 8: Full verification

**Files:**
- No new files unless a fix is needed.

**Interfaces:**
- Consumes: everything from Tasks 1–7.
- Produces: evidence that the repo is ready to deploy.

- [ ] **Step 1: Run the full Go suite**

```bash
cd server
go build ./...
go vet ./...
go test ./...
```

Expected: PASS. The testcontainers tests need Docker; if Docker is unavailable, stop and report that the full suite could not run. Do not substitute `-short` and claim it passed the full suite.

- [ ] **Step 2: Run the frontend checks**

```bash
cd admin && npm ci && npm run lint && npm run typecheck && npm run build
cd ../web && npm ci && npm run lint && npm run build
```

Expected: PASS.

- [ ] **Step 3: Validate the production Compose file and image platform**

```bash
POSTGRES_PASSWORD="$(openssl rand -hex 24)" \
TYPESENSE_API_KEY="$(openssl rand -hex 24)" \
docker compose -f docker-compose.prod.yml config >/dev/null
```

Expected: exit 0. Confirm `platform: linux/arm64` appears three times.

- [ ] **Step 4: Start the stack locally with a fake `truwrk` network**

If Docker and QEMU can run arm64 images locally:

```bash
docker network create truwrk 2>/dev/null || true
export REGISTRY=ghcr.io GITHUB_REPOSITORY=abenezer/hubel IMAGE_TAG=test
export POSTGRES_PASSWORD=deadbeef TYPESENSE_API_KEY=deadbeef
export CRAWLER_ENABLED=false
docker compose -f docker-compose.prod.yml build
docker compose -f docker-compose.prod.yml up -d --no-build
curl --retry 30 --retry-delay 2 --retry-connrefused -fsS http://127.0.0.1:3202/api/v1/health
docker compose -f docker-compose.prod.yml ps
docker compose -f docker-compose.prod.yml down
```

Expected: the health endpoint returns `healthy` and all seven services are up. If the local host cannot run arm64 containers, say so and defer this step to the server; do not claim it passed.

- [ ] **Step 5: Validate the workflow YAML**

```bash
python3 -c 'import yaml; yaml.safe_load(open(".github/workflows/ci-cd.yml"))'
```

Expected: exit 0.

- [ ] **Step 6: Review the diff**

```bash
git status --short
git diff --stat
```

Expected: only the files listed in this plan. No `.env`, no built images, no `node_modules`, no `web/.next`, no `server/bin`.

- [ ] **Step 7: Commit any verification fixes**

If a check required a change, commit it with a message describing the fix. If no changes were needed, do not create an empty commit.

---

## Execution Handoff

This plan stops before implementation. When approved for execution:

- **Subagent-driven** is recommended: the tasks touch separate areas (Go DB, Go API, Next BFF, Docker, CI, docs), but the interfaces between them are exact and a fresh review per task catches drift early.
- **Native** execution is also viable if you want the fastest path; the plan carries the design decisions.
