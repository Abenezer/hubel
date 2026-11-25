#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/.."

export CRAWLER_CONTACT_URL="${CRAWLER_CONTACT_URL:-https://hubel.example/bot}"
go run ./cmd/crawler run --source addisbiz --new --dry-run --max-details 20
go run ./cmd/crawler run --source addisbiz --new --max-details "${MAX_DETAILS:-200}"
go run ./cmd/crawler status --source addisbiz --json
