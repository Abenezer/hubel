# Deployment runbook

Operator procedure for Hubel's production deployment: first rollout, verification,
rollback, and the failures seen most often.

## 1. Overview

Hubel runs on one amd64 (x86_64) Ubuntu VPS. The host runs Docker Engine with
Compose v2 and Caddy for TLS. Images are built natively for `linux/amd64` by
GitHub Actions, pushed to GHCR as immutable commit-SHA tags, and deployed by SSH.

- Runtime contract: `/opt/hubel/docker-compose.prod.yml`.
- Compose project name: `hubel`.
- Shared external network: `truwrk`. Every service is named `hubel-*` so it
  cannot collide with Efoy's `postgres` or another stack.
- Per-release Compose snapshots: `/opt/hubel/releases/<sha>.yml`. The deploy job
  writes these; nothing prunes them (see §11.8).
- No `/opt/hubel/.env` exists. Secrets live in GitHub Actions secrets and are
  passed to the SSH step for each deploy.

| Service | Image | Host port | Role |
|---|---|---|---|
| `hubel-postgres` | `postgres:16-alpine` | none | Database |
| `hubel-typesense` | `typesense/typesense:26.0` | none | Search index |
| `hubel-api` | `ghcr.io/abenezer/hubel/server:<sha>` | `127.0.0.1:3202` → `3000` | Go API |
| `hubel-crawler-addisbiz` | same server image | none | AddisBiz worker |
| `hubel-crawler-etrade` | same server image | none | eTrade worker |
| `hubel-crawler-reporterjobs` | same server image | none | Ethiopian Reporter Jobs worker |
| `hubel-crawler-ethiojobs` | same server image | none | Ethiojobs worker |
| `hubel-crawler-ethyp` | same server image | none | Ethiopia YP worker |
| `hubel-crawler-hulunem` | same server image | none | Hulunem worker |
| `hubel-crawler-shegergebeta` | same server image | none | Sheger Gebeta worker |
| `hubel-admin` | `ghcr.io/abenezer/hubel/admin:<sha>` | `127.0.0.1:3201` → `3001` | Admin console |
| `hubel-web` | `ghcr.io/abenezer/hubel/web:<sha>` | `127.0.0.1:3200` → `3000` | Consumer web + BFF |

Host ports bind loopback only. Postgres and Typesense publish no host ports.

The Reporter Jobs source starts `stopped`; migration 012 seeds the control row but
does not run it. Start its first pass from the admin console. A full pass is
expected to take about 4,858 requests (1 sitemap index + 25 employer sitemaps +
4,832 company profiles) and roughly 81 minutes at the shared 1 request/second
pace. After it completes, verify 4,832 detail work items were attempted and that
a sample company shows its phones, email, website, industry, logo, and full
description.

The Ethiojobs source also starts `stopped`; migration 013 seeds its control row.
Start it from the admin console when ready. The sitemap lists 5,738 URLs but only
5,665 distinct companies (the site repeats some slugs); the adapter dedupes them,
so a full pass is about 5,666 requests (1 sitemap + 5,665 profiles) and roughly
95 minutes at the shared 1 request/second pace. After it completes, measure
whether the source earned its place:

```sql
-- created vs linked (publish_status: applied = created)
SELECT count(*) FILTER (WHERE publish_status = 'applied')              AS created,
       count(*) FILTER (WHERE publish_status IN ('linked','updated'))  AS linked
FROM business_source_records WHERE source = 'ethiojobs';

-- canonical rows whose email only ethiojobs could supply
SELECT count(*) FROM businesses b
WHERE b.contact_email IS NOT NULL
  AND NOT EXISTS (SELECT 1 FROM business_source_records r
                  WHERE r.business_id = b.id
                    AND r.source IN ('owner','manual','reporterjobs'));

-- industries with no canonical sector (expected zero after migration 013)
SELECT DISTINCT category_slug
FROM business_categories
WHERE source = 'ethiojobs' AND sector_id IS NULL
ORDER BY 1;
```

The Ethyp (Ethiopia YP) source also starts `stopped`; migration 014 seeds its
control row. It has no sitemap, so discovery walks the category tree: 1 browse
page, 272 populated categories, about 1,400 category listing pages, and roughly
19,560 company profiles. A full pass is about 21,000 requests and takes about
two days at the shared 1 request/second pace and the default 10,000 requests/day
budget. The source publishes no public email; its value is reach, addresses,
phones, websites, descriptions, and categories. After it completes, measure it:

```sql
-- created vs linked (publish_status: applied = created)
SELECT count(*) FILTER (WHERE publish_status = 'applied')              AS created,
       count(*) FILTER (WHERE publish_status IN ('linked','updated'))  AS linked
FROM business_source_records WHERE source = 'ethyp';

-- canonical rows that now have an address only ethyp could supply
SELECT count(*) FROM businesses b
WHERE b.address IS NOT NULL AND b.address <> ''
  AND EXISTS (SELECT 1 FROM business_source_records r
              WHERE r.business_id = b.id AND r.source = 'ethyp')
  AND NOT EXISTS (SELECT 1 FROM business_source_records r
                  WHERE r.business_id = b.id
                    AND r.source IN ('owner','manual','etrade','addisbiz','reporterjobs','ethiojobs'));
```

The Compose project is named `hubel` and the volume keys are `hubel-postgres-data`
and `hubel-typesense-data`, so Docker creates:

- `hubel_hubel-postgres-data`
- `hubel_hubel-typesense-data`

Use those exact names when inspecting volumes. Prefer the Compose file for data
commands; see §12.

## 2. Hostnames

| Public origin | Proxied to | Purpose |
|---|---|---|
| `https://hubel.truwrk.com` | `127.0.0.1:3200` (`hubel-web`) | Consumer app and browser BFF at `/api` |
| `https://hubco.truwrk.com` | `127.0.0.1:3201` (`hubel-admin`) | Admin console |
| `https://apis2.truwrk.com/hubel` | `127.0.0.1:3202` (`hubel-api`) | Go API for non-browser consumers |

The browser-facing API surface is the web BFF at `https://hubel.truwrk.com/api`.
It is an explicit allowlist of eight onboarding routes that forwards the browser
session cookie; it is not a catch-all proxy. Browsers must not call the Go API
directly. The Go API URL is for scripts and other non-browser consumers only.

## 3. Access model

All three hostnames are public.

- `hubel.truwrk.com` is the public consumer site.
- `hubco.truwrk.com` is public but the Go API enforces TruAuth role checks on
  every admin route. The admin app also sets noindex headers. Treat those as
  defense in depth, not access control.
- `apis2.truwrk.com/hubel` is public.

v1 has no IP allowlist and no VPN. If the admin must stop being internet-reachable,
add a Caddy `remote_ip` matcher (office IP or VPN range) in front of the existing
reverse proxy. That is a host Caddy change; no application change is needed. Do
not describe the current admin host as private.

## 4. Prerequisites

Complete these once, before the first deploy.

1. DNS A/AAAA records exist for `hubel.truwrk.com` and `hubco.truwrk.com`.
   `apis2.truwrk.com` is already served by the host Caddy.
2. The `truwrk` network exists:

   ```bash
   docker network inspect truwrk >/dev/null 2>&1 || docker network create truwrk
   ```

3. `/opt/hubel` exists and is writable by the SSH deploy user:

   ```bash
   sudo mkdir -p /opt/hubel
   sudo chown "$(id -un)" /opt/hubel
   ```

   Run this as the deploy user, or replace `$(id -un)` with `SSH_USERNAME` from
   the GitHub secrets.

4. Host ports `3200`, `3201`, and `3202` are free:

   ```bash
   ss -ltn | grep -E ':(3200|3201|3202)\b' || echo "ports 3200-3202 free"
   ```

   Expected output is the `ports 3200-3202 free` line. Defaults deliberately
   avoid Efoy's ports.

5. The host has Docker Engine and Compose v2 (`docker compose version`) and
   Caddy. `curl` is available on the host. The Postgres image provides `psql`,
   which you reach through `docker compose exec`.

## 5. GitHub secrets

Add these under **Settings → Secrets and variables → Actions** in the repository.

| Secret | Value |
|---|---|
| `SSH_HOST` | Server address. |
| `SSH_USERNAME` | Deploy user that owns `/opt/hubel`. |
| `SSH_KEY` | Private key for that user. |
| `SSH_FINGERPRINT` | SHA256 host-key fingerprint, e.g. `SHA256:...`. Obtain it with `ssh-keyscan <host> 2>/dev/null \| ssh-keygen -lf -` and copy the `SHA256:...` token from the **ECDSA** line (see note below). |
| `POSTGRES_PASSWORD` | Hex string: `openssl rand -hex 24`. |
| `TYPESENSE_API_KEY` | Hex string: `openssl rand -hex 24`. |
| `HUBEL_API_KEY` | Optional. Only used when the web BFF runs in `api-key` mode; the default is `session`. |

The deploy verifies the server's host key against `SSH_FINGERPRINT` before
authenticating, so the first deploy **fails if this secret is missing or does not
match the host**. Re-run `ssh-keyscan` after any host-key rotation.

The fingerprint must belong to the host-key algorithm the action actually
negotiates. appleboy actions use Go's `crypto/ssh`, whose preference order tries
ECDSA before RSA and ED25519. On a host that offers all three, the runner
negotiates `ecdsa-sha2-nistp256`, so pin the **ECDSA** fingerprint. Pinning the
ED25519 value fails with `ssh: host key fingerprint mismatch` even though the
host's keys are correct.

Generate each secret separately:

```bash
openssl rand -hex 24
```

Use hex for `POSTGRES_PASSWORD` so it is safe inside `DATABASE_URL` without
percent-encoding.

Keep a copy of the secret values in a password manager. This approach creates no
server-side `.env`; the password-manager copy is the only way to run
`init-typesense`, an emergency manual deploy, or disaster recovery. Do not create
`/opt/hubel/.env`.

### Manual shell setup

Every manual `docker compose -f /opt/hubel/docker-compose.prod.yml ...` command
parses the whole file, so Compose rejects it unless the required variables are
present. Export them in your shell first:

```bash
cd /opt/hubel
export REGISTRY=ghcr.io
export GITHUB_REPOSITORY=abenezer/hubel
export POSTGRES_PASSWORD='...'   # GitHub secret / password-manager copy
export TYPESENSE_API_KEY='...'  # GitHub secret / password-manager copy
```

`IMAGE_TAG` is only needed for `pull`, `up`, and `run`. The deploy writes the
snapshot file before pulling and starting the new images, so the newest file in
`/opt/hubel/releases` is **not** a reliable record of the running release. Derive
the deployed tag from the running containers instead:

```bash
docker compose -f /opt/hubel/docker-compose.prod.yml ps --format json \
  | grep -o 'ghcr.io/[^"]*:[0-9a-f]\{40\}' | head -n 1 | sed 's/.*://'
# or inspect the image references directly:
docker compose -f /opt/hubel/docker-compose.prod.yml images |
  awk 'NR > 1 && $1 ~ /^hubel-/ { print $3; exit }'
```

Export the tag you need explicitly, for example the full 40-character SHA of a
release you are reinstalling:

```bash
export IMAGE_TAG=<40-char-sha>  # full commit SHA previously built by the pipeline
```

## 6. Caddy

The host Caddy terminates TLS and proxies the three origins. Add these two new
site blocks:

```caddyfile
hubel.truwrk.com {
    reverse_proxy 127.0.0.1:3200
}

hubco.truwrk.com {
    reverse_proxy 127.0.0.1:3201
}
```

If the DNS zone is proxied by Cloudflare, set the `hubel` and `hubco` records to
**DNS only** (grey cloud) until Caddy has issued certificates. With the proxy on
and no origin certificate yet, Cloudflare returns `525 SSL handshake failed`.

Then merge this route into the existing `apis2.truwrk.com` site. Do not create a
second `apis2.truwrk.com { ... }` block; duplicate site definitions make
`caddy reload` fail with `ambiguous site definition`.

```caddyfile
# Paste inside the existing apis2.truwrk.com site.
route /hubel* {
    uri strip_prefix /hubel
    reverse_proxy 127.0.0.1:3202
}
```

`uri strip_prefix` strips the `/hubel` prefix. `https://apis2.truwrk.com/hubel/api/v1/health`
reaches `http://127.0.0.1:3202/api/v1/health`.

Reload Caddy with the host's normal command, for example:

```bash
sudo systemctl reload caddy
```

If Caddy runs as a container on `truwrk` instead of on the host, proxy directly
to `hubel-web:3000`, `hubel-admin:3001`, and `hubel-api:3000`. The loopback
bindings are then unnecessary but harmless.

## 7. First rollout

The first rollout must build and deploy from `main`: either a normal push or a
manual dispatch on `main` with an empty `deploy_tag`. Both build and push images
for the current `main`. A dispatch with `deploy_tag` set can only target an image
this pipeline already built, so it cannot bootstrap a new environment.

### Deploy modes

The `deploy` job runs on `main` pushes and on `workflow_dispatch` started from
`main`.

| Trigger | What happens |
|---|---|
| Push to `main` | Build and push images for the commit SHA, then deploy that SHA. |
| Pull request | Build only. No push, no deploy. |
| Manual dispatch on `main`, empty `deploy_tag` | Build and push current `main`, then deploy its SHA. |
| Manual dispatch on `main`, set `deploy_tag` | Skip the build; pull and deploy that existing SHA. |

A dispatch from any other branch does not deploy: the deploy job requires
`github.ref == refs/heads/main`.

### Steps

1. Complete §4 prerequisites and confirm DNS resolves.

2. Merge the `/hubel` route into the existing `apis2.truwrk.com` site, add the
   two new site blocks from §6, and reload Caddy.

3. Add the GitHub secrets from §5, including the password-manager copy.

4. Push to `main`:

   ```bash
   git push origin main
   ```

5. Watch the `CI/CD` run. The deploy job:

   - checks out the deployed commit;
   - copies `docker-compose.prod.yml` to `/opt/hubel/`;
   - saves a snapshot at `/opt/hubel/releases/<sha>.yml`;
   - logs in to GHCR with the run's ephemeral `GITHUB_TOKEN`;
   - pulls and runs `docker compose -f docker-compose.prod.yml up -d --remove-orphans --no-build`;
   - waits up to 60 seconds for `http://127.0.0.1:3202/api/v1/health`;
   - asserts all twelve `hubel-*` services are running;
   - checks `http://127.0.0.1:3200/` and `http://127.0.0.1:3201/`;
   - runs `docker logout ghcr.io`.

6. Confirm `hubel-typesense` is healthy before bootstrapping search. The shell
   must already have the §5 exports (`POSTGRES_PASSWORD`, `TYPESENSE_API_KEY`):

   ```bash
   docker compose -f /opt/hubel/docker-compose.prod.yml ps hubel-typesense
   ```

   Wait for `(healthy)` in the status.

7. Run the one-time Typesense bootstrap.

   > **Warning: this deletes and recreates the `businesses` collection and
   > reindexes it from Postgres.** It is a first-rollout step only. Re-running it
   > on a live system destroys the current search index and rebuilds it; that is
   > a deliberate, disruptive operation, not routine maintenance. Never add it to
   > the deploy job.

   The tool is `/init-typesense` in the server image. It reads `DATABASE_URL`,
   `TYPESENSE_URL`, and `TYPESENSE_API_KEY`, which the Compose service already
   provides.

   ```bash
   cd /opt/hubel
   export REGISTRY=ghcr.io
   export GITHUB_REPOSITORY=abenezer/hubel
   export IMAGE_TAG=...            # SHA deployed in step 5
   export POSTGRES_PASSWORD='...'  # password-manager copy
   export TYPESENSE_API_KEY='...'  # password-manager copy
   docker compose -f /opt/hubel/docker-compose.prod.yml run --rm --no-deps \
     --entrypoint /init-typesense hubel-api
   ```

   `--no-deps` prevents `compose run` from recreating `hubel-postgres` and
   `hubel-typesense` when the exported values differ from the running
   containers' environment. Use the real password-manager values; placeholders
   fail with `401 Forbidden` (Typesense) or `password authentication failed`
   (Postgres).

   Success ends with the collection created and business data indexed. If it
   reports that Typesense is unreachable, go back to step 6.

8. Verify the rollout with §8, then complete the TruAuth cookie check in §9
   before announcing the admin host.

### Not in the pipeline yet

There is intentionally no `golangci-lint` job. The repository's
`server/.golangci.yml` is v1-format and incompatible with the Go 1.25 toolchain,
and the baseline already has 143 pre-existing findings. The `server` job runs
`go build ./...`, `go vet ./...`, and `go test ./...` only.

Do not read the missing lint job as an oversight, and do not add a lint gate
that fails on the existing baseline without a separate cleanup decision.

## 8. Verification

Run the public-URL checks from outside the server. Some servers cannot hairpin
to their own public hostname, so the deploy job checks loopback ports instead.
The service checks run on the server.

### Public URLs

```bash
curl -fsS https://apis2.truwrk.com/hubel/api/v1/health
curl -fsS -o /dev/null -w '%{http_code}\n' https://hubel.truwrk.com/
```

Expect a JSON health body with `"status":"healthy"` and `200` from the web host.

The admin host is expected to redirect when signed out:

```bash
curl -sS -o /dev/null -w '%{http_code} %{redirect_url}\n' https://hubco.truwrk.com/
```

Expect a `3xx` to the TruAuth sign-in URL, not a `200`. Then sign in with an
account that has the `admin` role and confirm the console loads. Complete §9
before trusting the subdomain.

### All twelve services

```bash
cd /opt/hubel
export POSTGRES_PASSWORD='...'
export TYPESENSE_API_KEY='...'
docker compose -f /opt/hubel/docker-compose.prod.yml ps
docker compose -f /opt/hubel/docker-compose.prod.yml ps --services --status running
```

The running list must contain all twelve names:

```
hubel-postgres
hubel-typesense
hubel-api
hubel-crawler-addisbiz
hubel-crawler-etrade
hubel-crawler-reporterjobs
hubel-crawler-ethiojobs
hubel-crawler-ethyp
hubel-crawler-hulunem
hubel-crawler-shegergebeta
hubel-admin
hubel-web
```

### Browser BFF

Verify the browser surface through the BFF on the web origin. Do not verify it by
calling the Go API from a browser.

Search is unauthenticated:

```bash
curl -fsS 'https://hubel.truwrk.com/api/businesses/search?q=abebe'
```

Expect a JSON search response, not a `404` and not an HTML error page.

A claim without a session must return `401` from the Go API, not a BFF crash:

```bash
curl -sS -o /dev/null -w '%{http_code}\n' \
  -X POST 'https://hubel.truwrk.com/api/businesses/00000000-0000-0000-0000-000000000000/claim' \
  -H 'content-type: application/json' \
  --data '{}'
```

Expect `401`. A `403` means curl sent an `Origin` that did not match the host. A
`415` means the JSON content type was missing.

Optional sanity check that the allowlist is closed:

```bash
curl -sS -o /dev/null -w '%{http_code}\n' https://hubel.truwrk.com/api/admin/me
```

Expect `404`.

## 9. TruAuth cookie check

Do this once after the first sign-in, before treating `hubco.truwrk.com` as a
working admin origin.

1. Open `https://hubco.truwrk.com/` and sign in with an account that has the
   `admin` role.
2. Open browser DevTools → Network, reload `https://hubco.truwrk.com/`, and
   inspect the request headers for that navigation.
3. Confirm the request actually carries the TruAuth session cookie to
   `hubco.truwrk.com`. Also inspect the sign-in response's `Set-Cookie`: the
   session cookie must have a `Domain` that covers `hubco.truwrk.com` (for
   example `.truwrk.com`), not be host-only for `iam.truwrk.com`.

If the cookie is host-only for `iam.truwrk.com`, the admin app will look signed
out even though sign-in succeeded. **Stop the rollout. Do not assume the
subdomain works.**

Fallback: move the admin console under the web origin at
`https://hubel.truwrk.com/admin` (path-based) so the cookie is sent to
`hubel.truwrk.com`. That is a Caddy route plus an `ADMIN_BASE_URL` change, not a
configuration this Compose file already performs; re-verify both the sign-in flow
and the admin app under the path prefix before announcing it.

The deploy workflow does not pass `ADMIN_BASE_URL`, so a shell-only export lasts
only until the next deploy. Commit the new default in `docker-compose.prod.yml`,
or add `ADMIN_BASE_URL` to the workflow's deploy env (sourced from a GitHub
secret), so the next deploy does not revert it.

## 10. Rollback

The deploy replaces containers with images pulled by SHA. Rolling back means
redeploying a previously built SHA. There is no rebuild.

### Preferred: dispatch with `deploy_tag`

1. Open **Actions → CI/CD → Run workflow**.
2. Select branch `main`.
3. Set `deploy_tag` to the previous image SHA (exactly 40 lowercase hex
   characters, the full commit SHA this pipeline built).
4. Run.

The workflow checks out that commit (so it uses that release's Compose file),
skips the build job, logs in to GHCR with the run's ephemeral token, pulls the
existing images, and runs `up -d --no-build`. It then runs the same health and
service checks as a normal deploy.

A dispatch from another branch will not deploy. Rollback targets must be SHAs
this pipeline built.

### Emergency manual fallback

Use this only when Actions is unavailable. It needs a short-lived personal access
token with `read:packages`; discard the token after the operation.

```bash
set -euo pipefail

cd /opt/hubel
export REGISTRY=ghcr.io
export GITHUB_REPOSITORY=abenezer/hubel
export IMAGE_TAG=<40-char-sha>  # full target SHA previously built by the pipeline
export POSTGRES_PASSWORD='...'  # password-manager copy
export TYPESENSE_API_KEY='...'  # password-manager copy
export HUBEL_API_KEY=''         # optional; leave empty for session mode
export GHCR_USER=...            # GitHub username for the PAT
export GHCR_READ_TOKEN=...      # short-lived read:packages PAT

trap 'docker logout ghcr.io' EXIT

echo "$GHCR_READ_TOKEN" | docker login ghcr.io -u "$GHCR_USER" --password-stdin

COMPOSE="/opt/hubel/releases/${IMAGE_TAG}.yml"
test -f "$COMPOSE" || COMPOSE=/opt/hubel/docker-compose.prod.yml
docker compose -f "$COMPOSE" pull
docker compose -f "$COMPOSE" up -d --remove-orphans --no-build

for i in $(seq 1 30); do
  if curl -fsS http://127.0.0.1:3202/api/v1/health >/dev/null; then
    break
  fi
  sleep 2
done
curl -fsS http://127.0.0.1:3202/api/v1/health >/dev/null
```

`set -euo pipefail` makes a failed pull, `up`, or final health check exit
non-zero; the retry loop is intentionally tolerant, and the unconditional
`curl -fsS` after it is the binding check. The `EXIT` trap logs out of GHCR even
when the script fails, so the PAT login does not linger.

Using the release snapshot keeps the Compose file matched to the image. If the
snapshot is missing, the current `/opt/hubel/docker-compose.prod.yml` is used;
say so in the incident note because it may differ from the target release.

### Migrations are forward-only

Database migrations run at API and crawler boot. A rollback to an older API image
does not undo schema changes, and an older binary may not be compatible with a
newer schema. Schema rollback is a separate, deliberate operation: take a backup
(§12), inspect `goose_db_version`, and decide explicitly. Do not delete or edit
`goose_db_version` rows as part of an image rollback.

## 11. Troubleshooting

Start every session with the §5 manual shell exports. Without
`POSTGRES_PASSWORD` and `TYPESENSE_API_KEY`, Compose refuses to parse the file.

### 11.1 A crawler is crash-looping

```bash
docker compose -f /opt/hubel/docker-compose.prod.yml ps
docker compose -f /opt/hubel/docker-compose.prod.yml logs --tail=200 hubel-crawler-addisbiz
docker compose -f /opt/hubel/docker-compose.prod.yml logs --tail=200 hubel-crawler-etrade
docker compose -f /opt/hubel/docker-compose.prod.yml logs --tail=200 hubel-crawler-reporterjobs
docker compose -f /opt/hubel/docker-compose.prod.yml logs --tail=200 hubel-crawler-ethiojobs
docker compose -f /opt/hubel/docker-compose.prod.yml logs --tail=200 hubel-crawler-ethyp
docker compose -f /opt/hubel/docker-compose.prod.yml logs --tail=200 hubel-crawler-hulunem
docker compose -f /opt/hubel/docker-compose.prod.yml logs --tail=200 hubel-crawler-shegergebeta
```

Check, in order:

- Postgres and Typesense are `(healthy)`;
- migrations completed (see §11.5);
- the crawler can reach `hubel-postgres` and `hubel-typesense` on `truwrk`;
- `CRAWLER_ENABLED` is not set to `false` unless intended.

Restart one worker after fixing the cause:

```bash
docker compose -f /opt/hubel/docker-compose.prod.yml restart hubel-crawler-etrade
```

The deploy job only proves the container is running; it does not prove a crawler
is making progress. Check the admin console or the logs.

### 11.2 `exec format error`

This means an image built for a different CPU architecture is running on the host.

```bash
docker compose -f /opt/hubel/docker-compose.prod.yml logs --tail=50 hubel-api
docker image inspect ghcr.io/abenezer/hubel/server:... --format '{{.Architecture}}'
```

The architecture must be `amd64`. Redeploy through the pipeline, which builds
`linux/amd64` natively on the amd64 GitHub runner with no emulation. A manual
`docker build` on an amd64 host needs no `--platform` flag; the Compose build
services declare `platform: linux/amd64`.

### 11.3 Missing Typesense collection

Symptoms: search returns an error or empty results, and the API logs mention the
`businesses` collection as missing or not found.

The collection is created only by `init-typesense`; the API does not create it.
On a first rollout, run the bootstrap in §7 step 7 after `hubel-typesense` is
healthy.

On a live system, re-running `init-typesense` deletes and recreates the
collection and reindexes from Postgres. Treat that as a deliberate, disruptive
operation with the §7 warning, not a quick fix.

### 11.4 Compose "required variable" errors

Examples: `POSTGRES_PASSWORD is required`, `TYPESENSE_API_KEY is required`.

Compose interpolates the whole file even for `ps`, `logs`, or `restart`, so the
variables must be exported in the shell. There is no server-side `.env`. Export
the values from the password-manager copy as shown in §5, then rerun the command.

### 11.5 A deploy hangs at startup or migrations look stuck

The API and every crawler run goose migrations at boot. Concurrent attempts are
serialized with a Postgres session lock. If a deploy hangs during startup, one
process may be waiting on that lock or on a long migration.

Check the logs for every migration runner:

```bash
docker compose -f /opt/hubel/docker-compose.prod.yml logs --tail=100 hubel-api
docker compose -f /opt/hubel/docker-compose.prod.yml logs --tail=100 hubel-crawler-addisbiz
docker compose -f /opt/hubel/docker-compose.prod.yml logs --tail=100 hubel-crawler-etrade
docker compose -f /opt/hubel/docker-compose.prod.yml logs --tail=100 hubel-crawler-reporterjobs
docker compose -f /opt/hubel/docker-compose.prod.yml logs --tail=100 hubel-crawler-ethiojobs
docker compose -f /opt/hubel/docker-compose.prod.yml logs --tail=100 hubel-crawler-ethyp
docker compose -f /opt/hubel/docker-compose.prod.yml logs --tail=100 hubel-crawler-hulunem
docker compose -f /opt/hubel/docker-compose.prod.yml logs --tail=100 hubel-crawler-shegergebeta
```

Inspect the applied migration versions:

```bash
docker compose -f /opt/hubel/docker-compose.prod.yml exec -T hubel-postgres \
  psql -U hubel -d hubel -c \
  "select version_id, is_applied, tstamp from goose_db_version order by id;"
```

Inspect active sessions and advisory locks:

```bash
docker compose -f /opt/hubel/docker-compose.prod.yml exec -T hubel-postgres \
  psql -U hubel -d hubel -c \
  "select pid, state, wait_event_type, wait_event, left(query, 80) as query from pg_stat_activity where datname = 'hubel';"

docker compose -f /opt/hubel/docker-compose.prod.yml exec -T hubel-postgres \
  psql -U hubel -d hubel -c \
  "select locktype, classid, objid, pid, granted from pg_locks where locktype = 'advisory';"
```

Do not kill a database session or edit `goose_db_version` while a migration is
running. Wait for the health window, or restart the stuck container so goose can
resume from the recorded version.

### 11.6 First-boot healthcheck timing

Postgres and Typesense have healthchecks (10-second interval, 5 retries).
`hubel-api` waits for both to be healthy. The deploy job then waits up to 60
seconds for the API health endpoint.

On a fresh volume the first start can take longer than a warm restart. Check:

```bash
docker compose -f /opt/hubel/docker-compose.prod.yml ps
docker compose -f /opt/hubel/docker-compose.prod.yml logs --tail=100 hubel-postgres
docker compose -f /opt/hubel/docker-compose.prod.yml logs --tail=100 hubel-typesense
```

If the containers are healthy but the deploy job failed at the health loop,
rerun the workflow or run `up -d` again after the services are healthy.

### 11.7 A failed deploy left a GHCR login behind

A successful deploy ends with `docker logout ghcr.io`. If a deploy fails before
that line, the runner's `GITHUB_TOKEN` can remain in the deploy user's
`~/.docker/config.json`. Remove it:

```bash
docker logout ghcr.io
grep -n 'ghcr.io' ~/.docker/config.json || echo "no ghcr.io entry"
```

Expect the `no ghcr.io entry` line. Run the same cleanup after any manual
`docker login` used for a rollback.

### 11.8 `releases/` growth

Each successful deploy writes `/opt/hubel/releases/<sha>.yml`. Nothing prunes
that directory, so it grows by one small file per deploy.

List the oldest candidates and delete only what you no longer need:

```bash
ls -1t /opt/hubel/releases | tail -n +11
find /opt/hubel/releases -maxdepth 1 -name '*.yml' -mtime +90 -print
```

The first command shows everything except the ten newest snapshots. The second
shows snapshots older than 90 days. Delete selected files explicitly:

```bash
# Replace <40-char-sha> with a full commit SHA you selected from the list above.
rm /opt/hubel/releases/<40-char-sha>.yml
```

Keep at least the current release and the rollback target you still rely on.
There is no automatic retention policy.

### 11.9 The pipeline is red but the server looks fine

Read the failed job before changing the server. Common causes:

- `server`, `admin`, or `web` failed; the deploy never ran;
- the deploy's API health loop expired;
- one of the twelve `hubel-*` services was not in `running` state;
- `http://127.0.0.1:3200/` or `http://127.0.0.1:3201/` did not respond.

The failed deploy leaves the new containers in place for inspection. Redeploy the
previous SHA with §10 when the cause is understood.

## 12. Data volumes and backup

The design leaves backup automation to the operator. Back up Postgres; Typesense
is a derived index and can be rebuilt from Postgres.

These commands use the Compose file, so export the §5 values first.
`POSTGRES_PASSWORD` and `TYPESENSE_API_KEY` are mandatory; without them Compose
fails with "required variable ... is missing a value" (see §11.4).

Confirm the actual volume names:

```bash
docker volume ls --filter name=hubel
```

Expect `hubel_hubel-postgres-data` and `hubel_hubel-typesense-data`.

### Postgres backup

```bash
mkdir -p /opt/hubel/backups
docker compose -f /opt/hubel/docker-compose.prod.yml exec -T hubel-postgres \
  pg_dump -U hubel -d hubel -Fc \
  > "/opt/hubel/backups/hubel-$(date +%F).dump"
```

### Postgres restore

Restoring overwrites data. Stop writers first, restore, then start them:

```bash
export DUMP=...  # path from the backup step, e.g. /opt/hubel/backups/hubel-2026-11-26.dump

docker compose -f /opt/hubel/docker-compose.prod.yml \
  stop hubel-api hubel-crawler-addisbiz hubel-crawler-etrade hubel-crawler-reporterjobs hubel-crawler-ethiojobs hubel-crawler-ethyp hubel-crawler-hulunem hubel-crawler-shegergebeta
cat "$DUMP" | docker compose -f /opt/hubel/docker-compose.prod.yml exec -T hubel-postgres \
  pg_restore -U hubel -d hubel --clean --if-exists
docker compose -f /opt/hubel/docker-compose.prod.yml \
  start hubel-api hubel-crawler-addisbiz hubel-crawler-etrade hubel-crawler-reporterjobs hubel-crawler-ethiojobs hubel-crawler-ethyp hubel-crawler-hulunem hubel-crawler-shegergebeta
```

### Typesense rebuild

If the Typesense volume is lost, start a healthy empty `hubel-typesense` and run
`init-typesense` from §7 step 7. That recreates the `businesses` collection and
reindexes from Postgres. It is disruptive to search while it runs, so schedule it
accordingly.
