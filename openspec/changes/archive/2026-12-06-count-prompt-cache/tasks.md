# Tasks

## 1. Prices

- [x] 1.1 Add `cache_read_per_1k` and `cache_write_per_1k` to `config.ModelPrice` with the D1 fallback accessors, the schema, validation, and loosening classification. Verify with config tests, including that a document without them reads as before and that a lower cache rate is a loosening.
- [x] 1.2 Keep cache read and write usage types in `internal/prices/build.go`, per region and tier, taking the shortest cache duration's write rate (D1), and take the higher cache rate when merging release, shared, and config prices. Verify with builder tests on Price List fixtures (including Claude's and Ergo's cache entries) and merge tests.
- [x] 1.3 Rebuild the release table (`internal/packs/ai/prices.json`) with cache rates. Verify that Claude Opus 5.5 in ap-northeast-1 has cache rates matching the Price List.

## 2. Cache metrics

- [x] 2.1 Add the cache-metric search to `internal/awsx` (D2), returning per account, model, and minute the two counts. Verify with a fake CloudWatch: labels parsed, pages followed, a missing metric read as zero.
- [x] 2.2 Add a cache reader beside the mantle reader in `internal/activity`, every fifth minute over a 15-minute window with growth counted once, and price its records with D1, normalizing profile prefixes. Verify with tests: a minute counted once when read three times, growth after a late update, a global-profile model id priced as its model, an unpriced model under the unknown-model policy, and cache spend tripping a daily cap.
- [x] 2.3 Rename `MantleRegions` to `MetricRegions` in the template, `guard/main.go`, `guard.FastPath`, preflight, and the CLI flag, and bump the template revision to 11 (D3). Verify with cfn-lint, the revision test, and a preflight test.

## 3. Monthly correction and reporting

- [x] 3.1 Add the daily correction (D4): one paged Cost Explorer query, Bedrock services summed per account, the month counter raised by the difference, and a `cost_corrected` event. Verify with tests: raised when lower, unchanged when higher, idempotent on a second run, and a Cost Explorer error leaves counters alone and is retried the next day.
- [x] 3.2 Add `cache_metrics_usd` and `corrected_usd` to the heartbeat's AI section and the once-per-account `cache_unmeasured` alert (D5). Verify with heartbeat and alert tests.

## 4. Docs and build

- [x] 4.1 Update `docs/ai-guard.md` (cache pricing, linking accounts for cache metrics, costs, the correction, mantle's lack of cache counts), `docs/install.md` (`MetricRegions`), and the CHANGELOG under Unreleased. Verify with the changelog check against a draft version and the docs style.
- [x] 4.2 Write the state fixture for the release, run `go vet ./...` and `go test ./...`, and verify all pass.

## 5. Live check (the second payer org, with the user's OK)

- [x] 5.1 Release and deploy to e2e and the second payer org. In the second payer org, with the user's OK, create a CloudWatch observability sink in ap-northeast-1 and link a production account's metrics to it, set `MetricRegions=ap-northeast-1`, and confirm: cache metrics arrive, record the `ModelId` value seen for global-profile Opus calls in `docs/aws-facts.md`, a day's estimate (trail plus cache metrics) is within about 15% of Cost Explorer's Claude cost for that day, and the first monthly correction is small once metrics flow.
  - Checked 2026-12-06: the 2026-12-03 day estimate was 2.4% above Cost Explorer's Claude cost for the production account and matched it for the three small accounts; the first correction after metrics flowed (2026-12-04) added 2.9% of the month's bill, and there were none after it.

## Workflow follow-up

- Archive after release.
- Then turn on AI enforcement in the second payer org as the user decides (caps for the production account and the four small accounts, `unknown_models` for production).
