# Shared-Spine Change Request (from etrade plan review)

**Date:** 2026-11-25  
**For:** the AddisBiz ingestion implementer  
**Why:** etrade is source #2 and must plug into the same spine. These are interface/hook changes only; no etrade-specific code goes into the shared packages. Land them before etrade Tasks 3+.

## 1. Fetcher request headers and TLS

`ingest.Fetcher` is `Get(ctx, url)` and `fetch.Config` has only a global `UserAgent`. Etrade needs `x-clientid`, `referer`, `accept-language`, and the bundled GlobalSign intermediate.

- Add `DefaultHeaders map[string]string` to `fetch.Config` (simplest; one fetcher per source), or change `Get` to accept `Request{URL, Headers}`.
- Add TLS options to `fetch.Config`: `CAFile string` and `InsecureSkipVerify bool`, or allow a caller-provided `HTTPClient` and document that it owns TLS. Do not force etrade to construct its own client.
- Acceptance: `internal/ingest/fetch` test proves per-source headers and a custom CA are used; AddisBiz behavior is unchanged (`DefaultHeaders` empty).

## 2. `run` dispatch through `Source.Run`

`cmd/crawler` currently builds `pagecrawl.New(addisbiz.New())` directly for `run`; the `Source` interface is defined but not used for dispatch. `crawler run --source etrade` must call `etrade.Source.Run`.

- Wrap `pagecrawl` in a `Source` adapter (`Run(ctx, deps)` calls the driver).
- Put sources in a registry/map and dispatch `run` through `Source.Run`.
- Acceptance: `TestRunDispatchesSourceRun` with a fake source; AddisBiz still runs end-to-end.

## 3. `status` and `retry` per source

`status`/`retry` read `crawl_runs`/`crawl_work`. Etrade uses `etrade_crawl_state`/`etrade_tin_fetch_jobs`.

- Add an optional `Reporter`/`Retryer` capability (methods on `Source`, or separate interfaces checked by the CLI). Branch in the CLI; do not special-case etrade in the shared package.
- Acceptance: fake-source tests for status/retry; AddisBiz unchanged.

## 4. Merge hook for source-owned tables

`publish.Merge` repoints shared tables only. Etrade must repoint `business_licenses` and `business_managers` in the same transaction, and dedupe by `license_number`/`main_guid`.

- Add `MergeHook func(ctx context.Context, tx pgx.Tx, fromID, intoID uuid.UUID) error` to `publish.Config` (or register one on `Publisher`), invoked inside `Merge` before commit. Default no-op.
- Acceptance: a test with a fake hook asserts it runs in the transaction and that a hook error rolls the merge back.

## Small confirmation

- `Record.Address` is `ingest.Address{Street, City, Region, Country}` and the publisher joins the non-empty parts. Etrade will set `Street` to HouseNo/Kebele/Woreda, `City` to Zone/Region, `Region` to Region. No change if already true.
- Do not add etrade fields to the shared `Record`; etrade uses `Extras`, and the Task 7 authority matrix already applies `trade_name`, `registration_date`, `operational_status`, `business_type`, `paid_up_capital`, `source_reg_no`, and `registered_name_am`.
- Do not add `claim_state` to Typesense. Etrade's API computes it; search labels by `data_source`/`sources`.
