# Design: Hubel CI/CD and production deployment pipeline

**Date:** 2026-11-26
**Status:** Draft for approval
**Feature area:** Delivery — GitHub Actions, GHCR images, single-server Docker Compose
**Approach chosen:** A — mirror the Efoy flow: one production Compose file, build/push images to GHCR, SCP + SSH deploy on `main`, shared `truwrk` network.

### Decisions already made

- **BFF scope:** included — a minimal browser-facing BFF at `https://hubel.truwrk.com/api`, proxying only the onboarding endpoints.
- **Admin exposure:** `hubco.truwrk.com` is public behind TruAuth for now; an IP allowlist or VPN can be added to Caddy later without changing the app.
- **VPS architecture:** `linux/arm64` on Ubuntu. Images must be built for `linux/arm64`.

---

## 1. Summary

Hubel currently has **no CI/CD**. There is no `.github/` directory, so nothing builds, tests, or deploys on a push or pull request. The repository has Dockerfiles for `server/` and `admin/`, a local Compose stack under `server/`, and a Makefile, but no production Compose file and no `web/` image.

This design adds a pipeline that mirrors the existing Efoy deployment:

1. Pull requests run Go, admin, and web checks.
2. Pushes to `main` run the same checks, build three images, and push them to GHCR tagged with the commit SHA.
3. The same `main` run copies a production Compose file to `/opt/hubel/` and SSHes in to `docker compose pull && up -d`.
4. All Hubel services join the shared external `truwrk` network, with `hubel-` service names so they cannot collide with Efoy's `postgres` or other stacks.
5. Host Caddy terminates TLS and proxies the three public hostnames.
6. The consumer web app gets a minimal BFF at `https://hubel.truwrk.com/api` so browsers never call the Go API directly.

The Go API remains internal to the Next.js apps. The browser-facing surface is the web BFF; the Go API is only published at `https://apis.truwrk.com/hubel` for non-browser consumers.

---

## 2. Why now and what success looks like

**Why now.** The admin app, crawler control plane, and consumer onboarding app all exist as code but only run locally. Every deployment is manual: build images, copy files, set environment variables, run Compose, and remember the Typesense bootstrap. There is no gate that catches a broken Go test, a Next.js type error, or a Dockerfile regression before it reaches the server.

**Success looks like:**

- A pull request cannot merge with a failing Go build/test, admin typecheck/build, or web build.
- Merging to `main` produces images at immutable SHA tags and deploys them without anyone opening a terminal.
- The server runs `hubel-web`, `hubel-admin`, `hubel-api`, `hubel-postgres`, `hubel-typesense`, and two crawler workers.
- `https://hubel.truwrk.com`, `https://hubco.truwrk.com`, and `https://apis.truwrk.com/hubel/api/v1/health` all respond.
- The BFF routes under `https://hubel.truwrk.com/api` proxy the allowlisted onboarding endpoints and forward the session cookie.
- A rollback is one previous SHA and one `docker compose up -d`.
- Adding a new runtime environment variable does not require editing two workflow jobs.

---

## 3. Goals, non-goals, and anti-goals

### Goals

1. **CI gate:** Go build, vet, tests, and lint; admin lint, typecheck, and build; web lint and build.
2. **Immutable images:** build `server`, `admin`, and `web` images tagged with the commit SHA.
3. **Automatic deployment:** `main` deploys after a successful build.
4. **Single production Compose file:** no local bind mounts, no `build` at runtime, restart policies, health checks for Postgres and Typesense.
5. **Shared network without collisions:** use `truwrk` but prefix every service (`hubel-postgres`, `hubel-api`, …).
6. **BFF-friendly networking:** Next apps call `http://hubel-api:3000`; only Caddy exposes the Go API publicly.
7. **Minimal web BFF:** expose the onboarding endpoints under `https://hubel.truwrk.com/api` with session-cookie forwarding and a same-origin check on mutations.
8. **arm64 images:** build `linux/arm64` images on the amd64 GitHub runner with QEMU + Buildx.
9. **Repeatable first rollout:** bootstrap Postgres, Typesense, migrations, and the Typesense collection in a documented order.
10. **Rollback:** redeploy a previous SHA without rebuilding.
11. **Operable:** a deployment runbook covers secrets, Caddy, verification, and rollback.

### Non-goals (v1)

- Multi-server orchestration, Kubernetes, or autoscaling.
- Blue/green or canary deployments.
- Database backups (documented as an operator responsibility, not automated here).
- Preview deployments per pull request.
- Automatic Typesense reindexing on every deploy.
- Building or deploying the `specs/` or docs sites.
- Building the full onboarding wizard. The BFF only proxies the minimal endpoint set; the placeholder pages stay as they are.
- Changing the auth flow or existing API contracts. The only backend route addition is registering the already-implemented `GET /claims/me`.
- Secret management beyond GitHub Actions secrets and server-side environment variables.
- Admin IP allowlisting or VPN (public behind TruAuth for v1).

### Anti-goals

These make the pipeline a failure even if it runs green:

- A `main` deploy succeeds while a service is crash-looping or unreachable.
- Hubel's `postgres` or `typesense` resolves to another stack on `truwrk`.
- Production images contain `node_modules`, `.next`, `.env`, or local binaries because `.dockerignore` was missing.
- A deploy silently skips the crawlers, admin, or web app.
- A rollback requires a rebuild or a code change.
- The Go API is directly exposed to browsers on `hubel.truwrk.com`.
- Tests are skipped to make the pipeline green.

---

## 4. Constraints

- **Server:** one arm64 Ubuntu VPS, Docker Engine + Compose v2, host Caddy, shared external `truwrk` network.
- **Registry:** GHCR (`ghcr.io`), authenticated with `GITHUB_TOKEN`.
- **Image platform:** `linux/arm64`. The GitHub-hosted runner is amd64, so the build job needs QEMU + Buildx.
- **Repository:** `github.com/Abenezer/hubel`. GHCR paths must be lowercase: `ghcr.io/abenezer/hubel/...`.
- **Go:** `go.mod` declares Go 1.25.5; the server Dockerfile uses `golang:1.25-alpine`.
- **Node:** Next.js 16 apps, Node 22, npm with lockfiles in `admin/` and `web/`.
- **Existing compose:** `server/docker-compose.yml` is the local development stack and must keep working.
- **Existing Dockerfiles:** `server/Dockerfile` builds `api` and `crawler`; `admin/Dockerfile` already uses `output: "standalone"`. `web/` has no Dockerfile and its Next config has no `output: "standalone"`.
- **Domain decisions already made:**
  - Web: `https://hubel.truwrk.com`
  - Admin console: `https://hubco.truwrk.com`
  - Go API: `https://apis.truwrk.com/hubel`
  - TruAuth origin: `https://iam.truwrk.com`
  - TruAuth login: `https://iam.truwrk.com/auth/signin`

---

## 5. Current state

| Area | Today |
|---|---|
| CI/CD | None. No `.github/`, no GitLab/CircleCI/Jenkins config. |
| Server image | `server/Dockerfile` builds `/api` and `/crawler` into a distroless image. |
| Admin image | `admin/Dockerfile` builds a standalone Next.js server on port 3001. |
| Web image | Missing. |
| Local stack | `server/docker-compose.yml`: Postgres, Typesense, API, two crawler profiles, admin profile, bind-mounted source. |
| Tests | `go test ./...`; DB/Typesense tests use testcontainers and skip with `-short`. |
| Lint | `golangci-lint` v1.64.8 with `server/.golangci.yml`; admin/web use ESLint. |
| Migrations | API and both crawlers run `goose.Up` at startup; there is no session lock yet (fixed in §7.11). |
| Typesense | Collection is created by `cmd/tools/init-typesense`, which deletes and recreates it. Not part of any image today. |
| Web BFF | The project has a server-side `hubelApiFetch` helper, but no `/api` route handlers. The onboarding pages are placeholders. |

---

## 6. Approaches considered

### A. Mirror Efoy (chosen)

One production Compose file at the repo root, images in GHCR, `docker compose build/push` in Actions, SCP the Compose file, SSH deploy to `/opt/hubel/`, shared `truwrk` network.

**Pros:** Proven on the same server and the same operator; one mental model; Caddy, TLS, and networking already exist; easy rollback to a previous image tag.

**Cons:** Deploy requires SSH secrets; the server is a single point of failure; Compose interpolation means the SSH step still needs a few environment values.

**Why chosen:** It matches the operator's existing deployment and keeps the Hubel stack beside Efoy on the same network and Caddy.

The design adds one small extension to the Efoy flow: a `workflow_dispatch` rollback input (`deploy_tag`) that redeploys an existing SHA using the workflow's ephemeral GHCR token. That removes the need for a long-lived registry credential on the server.

### B. Efoy flow with server-side `/opt/hubel/.env`

Same build/push/SCP/SSH shape, but runtime secrets live only in `/opt/hubel/.env` and the workflow passes only the image tag.

**Pros:** Fewer values in the workflow; changing a runtime value does not touch CI.

**Cons:** Diverges from the Efoy pattern the operator already knows; the server becomes a second source of configuration truth.

**Not chosen:** The operator explicitly chose A. The design still avoids unnecessary duplication by putting non-secret defaults in Compose and passing only values that vary.

### C. CI and image publishing only

Build/push on `main`; deploy manually or from a `workflow_dispatch` job.

**Pros:** Lowest risk; a human controls when production changes.

**Cons:** Not the requested automatic flow; rollouts remain manual.

**Not chosen:** The operator wants the Efoy-style automatic deploy.

---

## 7. Decisions

### 7.1 Network and naming

- Hubel joins the existing external network:

  ```yaml
  networks:
    truwrk:
      external: true
  ```

- Every service is prefixed with `hubel-`:
  - `hubel-postgres`
  - `hubel-typesense`
  - `hubel-api`
  - `hubel-crawler-addisbiz`
  - `hubel-crawler-etrade`
  - `hubel-admin`
  - `hubel-web`

  This is required, not cosmetic. Efoy already has a service named `postgres` on `truwrk`; two Compose projects with a `postgres` service would register the same DNS alias and connections could land in the wrong database.

- Internal DNS names used in `DATABASE_URL` and service URLs are the prefixed names.
- Postgres and Typesense do **not** publish host ports. Only the three HTTP services bind loopback ports for host Caddy.

### 7.2 Images

| Image | Used by | Build context |
|---|---|---|
| `ghcr.io/abenezer/hubel/server:<sha>` | `hubel-api`, `hubel-crawler-addisbiz`, `hubel-crawler-etrade` | `./server` |
| `ghcr.io/abenezer/hubel/admin:<sha>` | `hubel-admin` | `./admin` |
| `ghcr.io/abenezer/hubel/web:<sha>` | `hubel-web` | `./web` |

- One `server` image serves the API and both crawler workers; the crawler services override the entrypoint with `/crawler`.
- All build services set `platform: linux/arm64`. The server is arm64; an amd64 image would fail with `exec format error`.
- Tags are the full commit SHA. `latest` is not pushed.
- Compose defaults keep local use possible:
  `${REGISTRY:-ghcr.io}/${GITHUB_REPOSITORY:-abenezer/hubel}/server:${IMAGE_TAG:-latest}`.
- The workflow lowercases `github.repository` before exporting `GITHUB_REPOSITORY`; GHCR rejects uppercase paths.

### 7.3 Hostnames, ports, and Caddy

Host ports are loopback-only and overridable:

| Service | Host binding | Container |
|---|---|---|
| `hubel-web` | `127.0.0.1:${WEB_HOST_PORT:-3200}` | `3000` |
| `hubel-admin` | `127.0.0.1:${ADMIN_HOST_PORT:-3201}` | `3001` |
| `hubel-api` | `127.0.0.1:${API_HOST_PORT:-3202}` | `3000` |

Defaults avoid Efoy's ports (3010, 4400–4700, 5064–5067). The first deploy must confirm they are free (`ss -ltn`).

Caddy (host) gets three site blocks:

```caddyfile
hubel.truwrk.com {
    reverse_proxy 127.0.0.1:3200
}

hubco.truwrk.com {
    reverse_proxy 127.0.0.1:3201
}

# Add to the existing apis.truwrk.com site.
apis.truwrk.com {
    handle_path /hubel/* {
        reverse_proxy 127.0.0.1:3202
    }
}
```

`handle_path` strips `/hubel`, so `https://apis.truwrk.com/hubel/api/v1/health` reaches `http://127.0.0.1:3202/api/v1/health`.

If Caddy runs as a container on `truwrk` instead of on the host, it can proxy directly to `hubel-web:3000`, `hubel-admin:3001`, and `hubel-api:3000`; the loopback bindings are then unnecessary but harmless.

`hubco.truwrk.com` is public behind TruAuth for v1. The admin app is role-gated by the Go API and sets noindex headers, but it is still reachable from the internet. If that changes, add a Caddy `remote_ip` matcher (office IP/VPN range) in front of the same reverse proxy; no app change is needed.

### 7.4 Internal API vs public API

- `hubel-web` and `hubel-admin` use `HUBEL_API_URL=http://hubel-api:3000` (server-side only).
- The browser never talks to the Go API directly. The consumer app exposes a minimal BFF under `https://hubel.truwrk.com/api`, and Caddy proxies the whole hostname to `hubel-web`.
- The Go API's public path is only for non-browser consumers. It is not linked from the web app.
- `HUBEL_API_KEY` is optional and only used when the web BFF runs in `api-key` mode. The default remains `session`, which forwards the browser cookie.
- The BFF surface is defined in §7.12.

### 7.5 Production Compose file

Create `docker-compose.prod.yml` at the repo root. It contains no bind mounts, no `develop.watch`, and no profiles. It includes `build:` sections only so CI can build; the server runs `up --no-build`.

Sketch:

```yaml
name: hubel

x-server-image: &server-image
  ${REGISTRY:-ghcr.io}/${GITHUB_REPOSITORY:-abenezer/hubel}/server:${IMAGE_TAG:-latest}

services:
  hubel-postgres:
    image: postgres:16-alpine
    environment:
      POSTGRES_DB: hubel
      POSTGRES_USER: hubel
      POSTGRES_PASSWORD: ${POSTGRES_PASSWORD:?POSTGRES_PASSWORD is required}
    volumes:
      - hubel-postgres-data:/var/lib/postgresql/data
    healthcheck:
      test: ["CMD-SHELL", "pg_isready -U hubel -d hubel"]
      interval: 10s
      timeout: 5s
      retries: 5
    restart: unless-stopped
    networks: [truwrk]

  hubel-typesense:
    image: typesense/typesense:26.0
    command: '--data-dir /data --api-key=${TYPESENSE_API_KEY:?TYPESENSE_API_KEY is required}'
    volumes:
      - hubel-typesense-data:/data
    healthcheck:
      test: ["CMD-SHELL", "bash -c 'exec 3<>/dev/tcp/127.0.0.1/8108'"]
      interval: 10s
      timeout: 5s
      retries: 5
    restart: unless-stopped
    networks: [truwrk]

  hubel-api:
    image: *server-image
    platform: linux/arm64
    build:
      context: ./server
      dockerfile: Dockerfile
    ports:
      - "127.0.0.1:${API_HOST_PORT:-3202}:3000"
    environment:
      PORT: "3000"
      DATABASE_URL: postgres://hubel:${POSTGRES_PASSWORD}@hubel-postgres:5432/hubel?sslmode=disable
      TYPESENSE_URL: http://hubel-typesense:8108
      TYPESENSE_API_KEY: ${TYPESENSE_API_KEY}
      TRUAUTH_URL: ${TRUAUTH_URL:-https://iam.truwrk.com}
    depends_on:
      hubel-postgres:
        condition: service_healthy
      hubel-typesense:
        condition: service_healthy
    restart: unless-stopped
    networks: [truwrk]

  hubel-crawler-addisbiz:
    image: *server-image
    entrypoint: ["/crawler"]
    command: ["serve", "--source", "addisbiz"]
    environment: &crawler-env
      DATABASE_URL: postgres://hubel:${POSTGRES_PASSWORD}@hubel-postgres:5432/hubel?sslmode=disable
      TYPESENSE_URL: http://hubel-typesense:8108
      TYPESENSE_API_KEY: ${TYPESENSE_API_KEY}
      CRAWLER_CONTACT_URL: ${CRAWLER_CONTACT_URL:-https://hubel.truwrk.com/bot}
      CRAWLER_ENABLED: ${CRAWLER_ENABLED:-true}
      CRAWLER_DAILY_REQUEST_BUDGET: ${CRAWLER_DAILY_REQUEST_BUDGET:-100000}
      CRAWLER_SERVE_POLL_INTERVAL: ${CRAWLER_SERVE_POLL_INTERVAL:-3s}
    depends_on:
      hubel-postgres:
        condition: service_healthy
      hubel-typesense:
        condition: service_healthy
    restart: unless-stopped
    networks: [truwrk]

  hubel-crawler-etrade:
    image: *server-image
    entrypoint: ["/crawler"]
    command: ["serve", "--source", "etrade"]
    environment:
      <<: *crawler-env
      ETRADE_USER_AGENT: ${ETRADE_USER_AGENT:-HubelBot/1.0 (+https://hubel.truwrk.com/bot)}
      ETRADE_CA_FILE: /certs/gsgccr3evtlsca2025.crt
      ETRADE_DAILY_REQUEST_BUDGET: ${ETRADE_DAILY_REQUEST_BUDGET:-30000}
    depends_on:
      hubel-postgres:
        condition: service_healthy
      hubel-typesense:
        condition: service_healthy
    restart: unless-stopped
    networks: [truwrk]

  hubel-admin:
    image: ${REGISTRY:-ghcr.io}/${GITHUB_REPOSITORY:-abenezer/hubel}/admin:${IMAGE_TAG:-latest}
    platform: linux/arm64
    build:
      context: ./admin
      dockerfile: Dockerfile
    ports:
      - "127.0.0.1:${ADMIN_HOST_PORT:-3201}:3001"
    environment:
      HUBEL_API_URL: http://hubel-api:3000
      TRUAUTH_LOGIN_URL: ${TRUAUTH_LOGIN_URL:-https://iam.truwrk.com/auth/signin}
      ADMIN_BASE_URL: ${ADMIN_BASE_URL:-https://hubco.truwrk.com}
      PORT: "3001"
    depends_on:
      - hubel-api
    restart: unless-stopped
    networks: [truwrk]

  hubel-web:
    image: ${REGISTRY:-ghcr.io}/${GITHUB_REPOSITORY:-abenezer/hubel}/web:${IMAGE_TAG:-latest}
    platform: linux/arm64
    build:
      context: ./web
      dockerfile: Dockerfile
    ports:
      - "127.0.0.1:${WEB_HOST_PORT:-3200}:3000"
    environment:
      HUBEL_API_URL: http://hubel-api:3000
      HUBEL_AUTH_MODE: ${HUBEL_AUTH_MODE:-session}
      HUBEL_API_KEY: ${HUBEL_API_KEY:-}
      PORT: "3000"
    depends_on:
      - hubel-api
    restart: unless-stopped
    networks: [truwrk]

volumes:
  hubel-postgres-data:
  hubel-typesense-data:

networks:
  truwrk:
    external: true
```

Notes:

- YAML anchors keep the server image and crawler environment in one place. If the builder finds the anchor syntax awkward with Compose interpolation, repeating the two image strings is acceptable.
- `POSTGRES_PASSWORD` should be a hex string (`openssl rand -hex 24`) so it is safe inside the `DATABASE_URL` without percent-encoding.
- The server image is distroless and has no shell, so the API gets no container healthcheck. The deploy job verifies `/api/v1/health` from the host.
- Postgres and Typesense have healthchecks because Compose can use their exit codes.

### 7.6 Docker build contexts and `.dockerignore`

Docker reads `.dockerignore` from the **build context root**, not the repo root. The existing top-level `.dockerignore` does not protect `./server`, `./admin`, or `./web` when they are separate contexts.

Add three files:

- `server/.dockerignore`: `bin/`, `hubel-api`, `*.test`, `.env*`, `coverage*`
- `admin/.dockerignore`: `node_modules/`, `.next/`, `.env*`, `*.tsbuildinfo`
- `web/.dockerignore`: `node_modules/`, `.next/`, `.env*`, `*.tsbuildinfo`

### 7.7 Web Dockerfile

Create `web/Dockerfile`, modeled on `admin/Dockerfile`:

- deps stage: `npm ci`
- builder stage: `npm run build`
- runner stage: copy `.next/standalone` and `.next/static` (no `public/` copy; there is no `web/public` directory today)
- non-root `nextjs` user, `PORT=3000`, `CMD ["node", "server.js"]`

Modify `web/next.config.ts` to add `output: "standalone"`. Without it, `.next/standalone` does not exist and the image fails at runtime.

The web app has no `public/` directory today, so the runner stage must not copy
`public/`; add that `COPY` only if a `web/public` directory is introduced later.
The admin Dockerfile can stay as is (no `admin/public` today).

### 7.8 Typesense bootstrap

First rollout needs a collection. The API does not create it, and the API health check currently reports Typesense as up without probing it.

Add `init-typesense` to the server image:

```dockerfile
RUN CGO_ENABLED=0 GOOS=linux go build -o init-typesense ./cmd/tools/init-typesense
COPY --from=builder /build/init-typesense /init-typesense
```

Manual first-run command on the server:

```bash
cd /opt/hubel
export REGISTRY=ghcr.io
export GITHUB_REPOSITORY=abenezer/hubel
export IMAGE_TAG=<sha>
export POSTGRES_PASSWORD=...
export TYPESENSE_API_KEY=...
docker compose -f docker-compose.prod.yml run --rm --entrypoint /init-typesense hubel-api
```

This tool deletes and recreates the `businesses` collection, so it is **not** part of the deploy job and must not run on every release. It is a first-install and deliberate-reindex step.

The operator reads `POSTGRES_PASSWORD` and `TYPESENSE_API_KEY` from the password-manager copy of the GitHub Secrets. Approach A deliberately creates no `/opt/hubel/.env`.

### 7.9 Environment variables and duplication

The workflow's SSH step exports only values that genuinely vary:

| Source | Name | Why |
|---|---|---|
| Secret | `SSH_HOST` | server address |
| Secret | `SSH_USERNAME` | deploy user |
| Secret | `SSH_KEY` | deploy key |
| Secret | `POSTGRES_PASSWORD` | DB credential |
| Secret | `TYPESENSE_API_KEY` | search credential |
| Secret | `HUBEL_API_KEY` (optional) | BFF api-key mode |
| Computed | `REGISTRY=ghcr.io` | image registry |
| Computed | `GITHUB_REPOSITORY=abenezer/hubel` | image path |
| Computed | `IMAGE_TAG=${{ github.sha }}` | immutable tag |

Everything else has a default in `docker-compose.prod.yml`:

| Variable | Default |
|---|---|
| `TRUAUTH_URL` | `https://iam.truwrk.com` |
| `TRUAUTH_LOGIN_URL` | `https://iam.truwrk.com/auth/signin` |
| `ADMIN_BASE_URL` | `https://hubco.truwrk.com` |
| `CRAWLER_CONTACT_URL` | `https://hubel.truwrk.com/bot` |
| `ETRADE_USER_AGENT` | `HubelBot/1.0 (+https://hubel.truwrk.com/bot)` |
| `CRAWLER_ENABLED` | `true` |
| `CRAWLER_DAILY_REQUEST_BUDGET` | `100000` |
| `ETRADE_DAILY_REQUEST_BUDGET` | `30000` |
| `CRAWLER_SERVE_POLL_INTERVAL` | `3s` |
| `HUBEL_AUTH_MODE` | `session` |
| `WEB_HOST_PORT` / `ADMIN_HOST_PORT` / `API_HOST_PORT` | `3200` / `3201` / `3202` |

This is the answer to "what are the duplicated variables": in Efoy's workflow, every value is repeated in the build job, the deploy job, GitHub settings, and `.env.example`. Here only the six secret names appear in the workflow, and the non-secret names appear once in Compose. If a value needs to differ later, add it as a GitHub secret and one export in the deploy step; build-time variables are not affected because neither Next app bakes runtime config into the client.

Canonical copies live in GitHub Secrets. The operator must keep a copy in a password manager for the first `init-typesense` run, emergency manual deploys, and disaster recovery. Do not create `/opt/hubel/.env` in approach A.

### 7.10 API public path

The Go API is published at `https://apis.truwrk.com/hubel` via Caddy. The Next apps do not use this URL; they use `http://hubel-api:3000` inside `truwrk`. This keeps browser traffic on the web origin and avoids CORS and cookie-domain problems.

### 7.11 Migration concurrency

The API and both crawler workers call `database.RunMigrations` at startup. Today `RunMigrations` uses `goose.Up`, which does not take a session lock. On a deploy with a pending migration, three processes can race, produce duplicate-version/DDL errors, and crash-loop.

Required targeted change in `server/internal/database/migrations.go`:

- Build a `goose.NewProvider(goose.DialectPostgres, sqlDB, migrations, goose.WithSessionLocker(locker))` instead of the legacy package-level `goose.Up`.
- Create the locker with `lock.NewPostgresSessionLocker()`.
- Call `provider.Up(context.Background())`.

This serializes concurrent migration attempts with a Postgres advisory lock. It is the only application-code change in this design. It does not change the schema or the migration files.

If the builder prefers not to touch application code, the alternative is to run migrations in a one-shot Compose service and set `RUN_MIGRATIONS=false` on the crawlers, but that is a larger change and is not the chosen path.

### 7.12 Minimal web BFF

The web app gets a browser-facing BFF at `https://hubel.truwrk.com/api`. It is an explicit allowlist of onboarding endpoints, not a catch-all proxy.

| BFF route | Upstream | Methods |
|---|---|---|
| `/api/businesses/search` | `/api/v1/businesses/search` | `GET` |
| `/api/businesses/tin/[tin]` | `/api/v1/businesses/tin/{tin}` | `GET` |
| `/api/businesses/[businessId]` | `/api/v1/businesses/{businessId}` | `GET` |
| `/api/businesses/[businessId]/claim` | `/api/v1/businesses/{businessId}/claim` | `POST` |
| `/api/claims/me` | `/api/v1/claims/me` | `GET` |
| `/api/businesses/[businessId]/profile` | `/api/v1/businesses/{businessId}/profile` | `GET`, `PATCH` |
| `/api/businesses/[businessId]/profile/completion` | `/api/v1/businesses/{businessId}/profile/completion` | `GET` |
| `/api/businesses/[businessId]/profile/publish` | `/api/v1/businesses/{businessId}/profile/publish` | `POST` |

Behavior:

- One shared helper, `web/src/lib/bff.ts`, builds the upstream URL from `HUBEL_API_URL`, forwards the request body and query string, and returns the upstream status/body/content-type.
- Forward the browser `cookie` header. Do not forward the browser's `authorization` header; user-scoped routes use the TruAuth session. `HUBEL_API_KEY` remains available only for server-side `api-key` mode.
- Mutations (`POST`, `PATCH`, `PUT`, `DELETE`) require a same-origin request. Compare the `Origin` host to the request `Host`; allow a missing `Origin` for curl/tests. Return `403` on mismatch. This mirrors `admin/src/lib/bff.ts`.
- Set `cache-control: no-store` on authenticated responses. Do not cache profile or claim data.
- If the upstream fetch fails, return `502` with a JSON problem body.
- Do not proxy `/admin/*`, `/health`, `POST /businesses/`, `DELETE /businesses/:id`, `POST /businesses/bulk-import`, or any path not in the table.

The Go API does not currently register `GET /claims/me` even though `ClaimsHandler.ListMyClaims` exists. Add:

```go
claims := api.Group("/claims")
claims.Use(middleware.AuthMiddleware(truAuthClient))
claims.Get("/me", claimsHandler.ListMyClaims)
```

The profile endpoints exist as `501` stubs today. The BFF routes can still be added; they will pass through the `501` until the profile handlers are implemented. That is intentional and keeps the surface stable.

Route handlers follow the Next 16 App Router convention used in `admin/` (dynamic `params` are awaited). Keep the existing placeholder pages; this design does not build the wizard UI.

---

## 8. Pipeline design

Create `.github/workflows/ci-cd.yml`.

### Triggers and permissions

```yaml
on:
  push:
    branches: [main]
  pull_request:
    branches: [main]
  workflow_dispatch:
    inputs:
      deploy_tag:
        description: "Existing image SHA to redeploy; leave empty to build current main"
        required: false

permissions:
  actions: read
  contents: read
  packages: write
```

A `workflow_dispatch` with `deploy_tag` set is the rollback path. It skips the image build, checks out the selected commit so the Compose file matches that release, and deploys the existing image. The first rollout must be a normal `main` push; rollback targets must be SHAs previously built by this pipeline.

Add concurrency so two `main` deploys cannot interleave:

```yaml
concurrency:
  group: hubel-${{ github.workflow }}-${{ github.ref }}
  cancel-in-progress: false
```

`cancel-in-progress: false` avoids killing a deploy halfway through.

### Jobs

#### `server`

- `actions/checkout@v4`
- `actions/setup-go@v5` with `go-version: "1.25.x"` and `cache-dependency-path: server/go.sum`
- `working-directory: server`
- `go build ./...`
- `go vet ./...`
- `go test ./...`
- `golangci/golangci-lint-action@v6` with `version: v1.64.8` and `working-directory: server`

The full `go test ./...` runs testcontainers tests on the GitHub runner, which has Docker. If it proves too slow, keep full tests on `main` and use `-short` on pull requests; do not remove the job.

#### `admin`

- `actions/setup-node@v4` with Node 22 and `cache: npm`, `cache-dependency-path: admin/package-lock.json`
- `npm ci`
- `npm run lint`
- `npm run typecheck`
- `npm run build`

#### `web`

- `actions/setup-node@v4` with Node 22 and `cache: npm`, `cache-dependency-path: web/package-lock.json`
- `npm ci`
- `npm run lint`
- `npm run build`

`next build` type-checks, so a separate `tsc` step is optional.

#### `images`

- `needs: [server, admin, web]`
- Runs on PRs and `main`; skipped for a rollback dispatch (`inputs.deploy_tag != ''`).
- Checkout.
- `docker/setup-qemu-action@v3` with `platforms: arm64`.
- `docker/setup-buildx-action@v3`.
- Log in to GHCR only on `main` (`if: github.event_name == 'push'`).
- Export lowercase `GITHUB_REPOSITORY` and `IMAGE_TAG` in the shell.
- `docker compose -f docker-compose.prod.yml build --pull`
- `docker compose -f docker-compose.prod.yml push` only on `main`.

The Compose build services carry `platform: linux/arm64`, so the amd64 runner cross-builds arm64 images through QEMU. This validates the production Dockerfiles on every PR without pushing.

If `docker compose build` proves unreliable for cross-platform builds on the runner, fall back to explicit `docker buildx build --platform linux/arm64 --push` steps for the three images; the Compose file remains the runtime contract.

#### `deploy`

- `needs: [server, admin, web, images]`
- Runs on `main` push, or on `workflow_dispatch` (including a rollback where `images` is skipped).
- Use `if: always()` plus explicit result checks so a skipped `images` job does not skip the deploy. Require `server`, `admin`, and `web` to succeed; allow `images` to be `success` or `skipped`.
- Checkout with `ref: ${{ inputs.deploy_tag || github.sha }}` so a rollback uses the Compose file from the same commit as the image.
- `IMAGE_TAG` is `${{ inputs.deploy_tag || github.sha }}`.
- `appleboy/scp-action@v0.1.7` copies `docker-compose.prod.yml` to `/opt/hubel/`.
- `appleboy/ssh-action@v1.0.3` runs the remote script with secrets passed through `envs`, not string interpolation.

Remote script outline:

```bash
set -euo pipefail
cd /opt/hubel
export REGISTRY=ghcr.io
export GITHUB_REPOSITORY=abenezer/hubel
export IMAGE_TAG=<sha>
export POSTGRES_PASSWORD="$POSTGRES_PASSWORD"
export TYPESENSE_API_KEY="$TYPESENSE_API_KEY"
export HUBEL_API_KEY="${HUBEL_API_KEY:-}"

mkdir -p /opt/hubel/releases
cp docker-compose.prod.yml "/opt/hubel/releases/${IMAGE_TAG}.yml"
echo "$GITHUB_TOKEN" | docker login ghcr.io -u "$GITHUB_ACTOR" --password-stdin
docker compose -f docker-compose.prod.yml pull
docker compose -f docker-compose.prod.yml up -d --remove-orphans --no-build
docker image prune -f

for i in $(seq 1 30); do
  if curl -fsS http://127.0.0.1:3202/api/v1/health >/dev/null; then
    break
  fi
  sleep 2
done
curl -fsS http://127.0.0.1:3202/api/v1/health >/dev/null

running="$(docker compose -f docker-compose.prod.yml ps --services --status running)"
for service in hubel-postgres hubel-typesense hubel-api hubel-admin hubel-web \
               hubel-crawler-addisbiz hubel-crawler-etrade; do
  echo "$running" | grep -qx "$service" || {
    echo "service not running: $service" >&2
    docker compose -f docker-compose.prod.yml ps >&2
    exit 1
  }
done

curl -fsS -o /dev/null http://127.0.0.1:3200/
curl -fsS -o /dev/null http://127.0.0.1:3201/
```

If the health loop or the service check fails, the job fails. The server keeps the new containers for inspection; the operator can redeploy the previous SHA with `workflow_dispatch`.

The public Caddy URLs are verified from outside the server in the runbook. Some servers cannot hairpin to their own public hostname, so a public-URL check inside the SSH step is not reliable.

### Why the build job does not need runtime secrets

Neither Next app needs runtime configuration at build time:

- Admin reads `HUBEL_API_URL`, `TRUAUTH_LOGIN_URL`, and `ADMIN_BASE_URL` at request time in server components.
- Web reads `HUBEL_API_URL`, `HUBEL_API_KEY`, and `HUBEL_AUTH_MODE` at request time in the BFF and server code.
- There are no `NEXT_PUBLIC_*` build-time variables in use.

If a future change adds a `NEXT_PUBLIC_*` variable, it becomes a build arg and must be added to both the image build and the Compose service. That is the one case where duplication is unavoidable.

---

## 9. First rollout and rollback

### First rollout

1. Confirm DNS A/AAAA records exist for `hubel.truwrk.com` and `hubco.truwrk.com`, and that `apis.truwrk.com` is already served by the host Caddy.
2. On the server: `docker network inspect truwrk`; create it only if missing.
3. `sudo mkdir -p /opt/hubel` and make it writable by the SSH deploy user.
4. Confirm host ports 3200, 3201, and 3202 are free (`ss -ltn`).
5. Add the Caddy site blocks and reload Caddy.
6. Add GitHub secrets: `SSH_HOST`, `SSH_USERNAME`, `SSH_KEY`, `POSTGRES_PASSWORD`, `TYPESENSE_API_KEY`, and optional `HUBEL_API_KEY`.
7. Push to `main`; the pipeline runs tests, builds, pushes, and deploys.
8. Run the one-time Typesense bootstrap (`init-typesense`) after `hubel-typesense` is healthy.
9. Verify:
   - `curl -fsS https://apis.truwrk.com/hubel/api/v1/health`
   - `curl -fsS -o /dev/null https://hubel.truwrk.com/`
   - `curl -fsS -o /dev/null https://hubco.truwrk.com/` (expect a redirect to TruAuth when signed out)
   - Sign in to the admin console with an `admin` role and confirm the session cookie is sent to `hubco.truwrk.com`. If TruAuth's cookie is host-only, move the admin under `hubel.truwrk.com/admin` instead of a subdomain.
   - `docker compose -f docker-compose.prod.yml ps` shows all seven services up.

### Rollback

Preferred: run the workflow manually with `deploy_tag=<previous-sha>`. The workflow checks out that commit, copies its Compose file, logs in to GHCR with the ephemeral token, pulls the existing images, and runs `up -d --no-build`. No rebuild and no long-lived registry credential on the server.

Emergency manual fallback (if Actions is unavailable):

```bash
cd /opt/hubel
export REGISTRY=ghcr.io GITHUB_REPOSITORY=abenezer/hubel IMAGE_TAG=<previous-sha>
export POSTGRES_PASSWORD=... TYPESENSE_API_KEY=...
echo "$GHCR_READ_TOKEN" | docker login ghcr.io -u <user> --password-stdin
docker compose -f docker-compose.prod.yml pull
docker compose -f docker-compose.prod.yml up -d --remove-orphans --no-build
```

The fallback requires a PAT with `read:packages`, used only for the emergency and then discarded. Prefer the workflow path.

Images are immutable SHA tags, so no rebuild is needed. Database migrations are forward-only; a rollback to an older API may not be compatible with a newer schema. The runbook must state that schema rollback is a separate, deliberate operation.

---

## 10. Files to create or modify

### Create

- `.github/workflows/ci-cd.yml`
- `docker-compose.prod.yml`
- `web/Dockerfile`
- `server/.dockerignore`
- `admin/.dockerignore`
- `web/.dockerignore`
- `docs/runbooks/deployment.md`
- `web/src/lib/bff.ts`
- `web/src/app/api/businesses/search/route.ts`
- `web/src/app/api/businesses/tin/[tin]/route.ts`
- `web/src/app/api/businesses/[businessId]/route.ts`
- `web/src/app/api/businesses/[businessId]/claim/route.ts`
- `web/src/app/api/claims/me/route.ts`
- `web/src/app/api/businesses/[businessId]/profile/route.ts`
- `web/src/app/api/businesses/[businessId]/profile/completion/route.ts`
- `web/src/app/api/businesses/[businessId]/profile/publish/route.ts`

### Modify

- `server/Dockerfile` — add the `init-typesense` binary
- `server/internal/database/migrations.go` — use goose's Postgres session locker
- `server/internal/api/routes.go` — register `GET /claims/me`
- `web/next.config.ts` — add `output: "standalone"`
- `web/.env.example` — replace the stale `NEXT_PUBLIC_HUBEL_API_BASE_URL` / `AUTH_API_URL` entries with the variables the code actually reads: `HUBEL_API_URL`, `HUBEL_API_KEY`, `HUBEL_AUTH_MODE`

### Leave alone

- `server/docker-compose.yml` — keep the local development stack.
- Existing API routes other than the additive `GET /claims/me`.
- Auth middleware, database schema, and crawler logic.

---

## 11. Verification

The builder must demonstrate:

1. `docker compose -f docker-compose.prod.yml config` resolves with only the documented secrets present.
2. `docker compose -f docker-compose.prod.yml build` succeeds for all three images with `platform: linux/arm64`.
3. The images run:
   - `server`: `/api` responds on 3000
   - `admin`: Next standalone starts on 3001
   - `web`: Next standalone starts on 3000

   If the local host is amd64, use QEMU (`docker run --platform linux/arm64 …`) or defer runtime checks to the arm64 server and say so.
4. `go build ./...`, `go vet ./...`, and `go test ./...` pass in `server/`.
5. `npm run lint`, `npm run typecheck`, and `npm run build` pass in `admin/`.
6. `npm run lint` and `npm run build` pass in `web/`.
7. The BFF behaves as designed:
   - `GET /api/businesses/search` reaches the Go API.
   - `GET /api/claims/me` reaches the new Go route.
   - A disallowed path (e.g. `/api/admin/me`) returns `404`.
   - A cross-origin `POST` to a mutation route returns `403`.
   - A mutation without a session returns `401` (from the Go API), not a BFF crash.
8. The workflow YAML is valid (actionlint or a dry parse).
9. A local Compose run with a fake `truwrk` network starts the stack and the API health endpoint returns `healthy` (or the arm64 runtime check is deferred to the server).
10. A concurrency test starts three `RunMigrations` calls against one testcontainers Postgres database and asserts that all return without error.

If Docker, QEMU, or the `truwrk` network is unavailable locally, the builder must say so and verify as much as possible without claiming the rest passed.

---

## 12. What is left to the builder

- Exact YAML layout of the workflow and Compose file, including anchors versus repetition.
- Whether `golangci-lint` v1.64.8 is the right pin for the runner's Go 1.25 toolchain.
- Whether full `go test ./...` fits the runner time budget, or whether PRs use `-short` while `main` runs the full suite.
- Whether to add a GitHub Environment (`production`) for deploy approvals. The default is no approval, matching Efoy.
- The exact `docker compose` flags for the deploy step if the installed Compose version differs.
- Whether the server has `curl`; if not, use `wget` or a container-based health probe.
- Caddy file placement and reload command on the server.
- The Typesense init command's exact environment; the builder should reuse the service environment.
- Any additional `.dockerignore` entries discovered while building.
- The exact BFF route file names and whether to share more proxy code between routes. The endpoint table in §7.12 is the contract.
- The Next 16 dynamic-params signature for the BFF route handlers; follow the pattern already used in `admin/`.
- Whether `docker compose build` cross-builds arm64 cleanly on the runner, or whether explicit `docker buildx build` steps are needed.

---

## 13. Out of scope

- Backup and restore automation for Postgres or Typesense.
- Log aggregation, metrics, or alerting.
- TLS certificate management beyond the existing Caddy setup.
- Blue/green, canary, or zero-downtime database migrations.
- PR preview environments.
- Secret rotation automation.
- Changing the admin auth flow or the TruAuth parameter names.
