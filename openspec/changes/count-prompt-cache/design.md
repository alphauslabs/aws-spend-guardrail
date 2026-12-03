# Design

## Context

The AI pack prices each runtime call from CloudTrail's `inputTokens` and `outputTokens` and a price table per region and tier (`config.ModelPrice`: `input_per_1k`, `output_per_1k`), merged from the release table, the shared `guardrail.prices`, and config `ai.prices`, taking the higher price. `internal/prices/build.go` skips Price List usage types containing `cache`. Mantle usage comes from CloudWatch through a cross-account observability link: `internal/awsx/mantle.go` runs one `GetMetricData` `SEARCH` per region in `MANTLE_REGIONS`, and `internal/activity/metrics.go` turns each minute's growth into records, keeping per-minute counts for a 15-minute window in a meta item. The engine adds priced usage to minute, hour, day, and month counters and checks caps.

AWS documents, and the 2026-12-02 trail sample shows, that CloudTrail's `inputTokens` excludes cached tokens and that no cache count is recorded. Bedrock's runtime metrics in `AWS/Bedrock` include `CacheReadInputTokenCount` and `CacheWriteInputTokenCount`, with and without the `ModelId` dimension.

## Goals / Non-Goals

**Goals:**
- Caps measure spend including prompt caching, within minutes where accounts are linked and within a day everywhere.
- No double counting between the trail, metrics, and the correction.

**Non-Goals:**
- Cache counts for `bedrock-mantle`.
- Per-call cache attribution (metrics are per minute and model).

## Decisions

### D1. Cache rates in `ModelPrice`

`config.ModelPrice` gains `cache_read_per_1k` and `cache_write_per_1k` (omitted when zero, so older guards and tables read as before). The builder maps Price List usage types containing `cache-read` and `cache-write` (any duration, regional or global) to them, keeping the shortest cache duration's write rate when several are listed (the default 5-minute write over the 1-hour write; a usage type that names no duration is 5 minutes), with the same region and tier keys as input and output. Merging takes the higher of each field independently.

The highest write rate was considered and rejected: CloudWatch counts writes of every duration together, and a production account's November bill (156M write tokens, all 5-minute, 780 USD) would have been estimated at 1,373 USD at the 1-hour rate, putting the whole Claude estimate about 41% over the bill, so caps would trip at about 70% of the spend they name. With the 5-minute rate the estimate is about 9% over (the regional rate over the global one). An account that writes 1-hour caches is estimated low within the day, and D4's correction raises its month total to the bill. When a price has no cache rates, `CacheRead()` returns the input rate and `CacheWrite()` 1.25 times it (D1 fallback). Config validation and classification treat the new fields like input and output: a lower or removed cache rate is a loosening.

### D2. Cache metrics beside mantle

A second `SEARCH` per region: `SEARCH('{AWS/Bedrock,ModelId} MetricName=("CacheReadInputTokenCount" OR "CacheWriteInputTokenCount")', 'Sum', 60)`, labelled by account, model id, and metric. It runs in the fast path every fifth minute over the same 15-minute window, so each minute is seen up to three times and its growth counted once (the mantle reader's state, under a separate meta item per region). Each point becomes a record with no input or output tokens, `cache_read` and `cache_write` counts, and a source of `bedrock-runtime-cache`; the engine prices it with D1 and adds it to the counters like any record. The model id is normalized as for trail records: an inference profile prefix (`global.`, `us.`, `eu.`, `apac.`, `jp.`) is stripped, and a model with no price falls under the unknown-model policy, as for mantle.

Cost: two metrics per account and model with data, every 5 minutes, at 0.01 USD per 1,000 metrics returned: about 0.17 USD a month per pair.

Alternative: every minute, like mantle (about 0.86 USD a month per pair). Cache writes follow the calls they belong to, which the trail sees within minutes anyway; 5 minutes keeps the cost a fifth.

### D3. One region list

`MantleRegions`/`MANTLE_REGIONS` become `MetricRegions`/`METRIC_REGIONS`, used for both searches: an observability link to a region's sink carries every namespace. The installs that exist (e2e and the second payer org) have the list empty, so the rename changes nothing there. Template revision 11. `guardrail preflight --metric-regions` replaces `--mantle-regions`.

### D4. Monthly correction from Cost Explorer

In the daily run, the AI pack makes one `GetCostAndUsage` request (paged) for the month so far, monthly granularity, grouped by linked account and service, unblended cost. For each account it sums the services whose names contain "Bedrock". If that sum exceeds the account's month counter, it adds the difference to the month counter (the existing atomic add, so concurrent fast-path adds stay correct) and records a `cost_corrected` event with the account, the total before, and the billed cost. The correction never lowers a counter, and the next day's correction is again the difference, so it is idempotent. A raised account is listed for the next fast-path tick to check its caps even without a new call, so a monthly cap the correction crosses cuts off within a minute. Only the month counter changes: Cost Explorer can't attribute cost to hours, so hourly and daily caps rely on D2.

It is independent of the daily cost extract (an extra request or two a day, about 0.02 USD), so it works with `ExportDailyCosts` off.

Alternative: read the extract's `account_daily_costs`. That ties the AI cap to an opt-in feature, and the guard would have to read the inbox back.

### D5. Reporting unlinked accounts

The heartbeat's AI section gains, per account with AI spend this month, `cache_metrics_usd` and `corrected_usd`. When a correction raises an account's month total by more than 25% and by at least 5 USD (the live check alerted on an account raised from 0.03 to 0.09 USD), and no cache-metric point for the account was seen this month in any `MetricRegions` region, the guard alerts once (kind `cache_unmeasured`, keyed by account), naming the account and the regions its Bedrock bill names (one more Cost Explorer request, only when alerting: the trail's usage counters keep no region). The key is cleared when cache metrics for the account appear.

## Risks / Trade-offs

- [The `ModelId` of global-profile calls in metrics is unconfirmed] -> D2 normalizes profile prefixes; the live check (task 5.1) records the value seen for a production account's calls.
- [Metrics need each member account linked] -> Documented; the correction (D4) covers unlinked accounts for the monthly cap, and D5 says which accounts rely on it.
- [Global-profile calls priced at the regional rate] -> As today for input and output: about 10% high, the safe direction.
- [The correction counts AgentCore and all Bedrock-billed services] -> The guard caps Bedrock and AgentCore spend together, so the month total and the cap mean the same thing.

## Migration Plan

Release with template revision 11. Upgrade: update the stack's template and package; set `MetricRegions` where an observability sink exists (none of today's installs has one). In the second payer org, linking a production account's metrics to a sink in ap-northeast-1 is a separate setup step, with the user's OK. Price tables published by this release's `prices publish` carry cache rates; older guards ignore them.
