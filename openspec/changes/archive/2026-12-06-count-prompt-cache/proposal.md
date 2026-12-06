# Proposal

## Why

The AI guard estimates spend from the token counts CloudTrail records for each call, priced at input and output rates. CloudTrail records no prompt-cache tokens: on 2026-12-02 in the second payer org, 170 streamed Claude Opus 5.5 calls had completion records with only `inputTokens` (2 a call on average), `outputTokens`, and `inferenceRegion`, and AWS documents that `inputTokens` excludes cached tokens. The price builder also leaves out cache rates (`internal/prices/build.go`). On the production account, cache writes (843 USD) and cache reads (476 USD) were about 75% of November's 1,766 USD Claude bill, so the guard saw about a quarter of the real spend, and an AI cap would trip at about four times the spend it names. The user wants this fixed before turning on enforcement in the second payer org.

## What Changes

- **Cache rates in the price table.** The price builder keeps each model's prompt-cache read and write rates from the AWS Price List, per region (and service tier, where listed). Manual prices and `ai.prices` can set them too. Writes are priced at the default (5-minute) write rate where several cache durations are listed, since metrics count them together. A model with no listed cache rate is priced at its input rate for reads and 1.25 times its input rate for writes, which leans high, as the guard's prices do.
- **Cache tokens counted from CloudWatch.** Bedrock publishes `CacheReadInputTokenCount` and `CacheWriteInputTokenCount` per model in each account and region. Through the CloudWatch cross-account link the guard already uses for `bedrock-mantle`, it reads them every 5 minutes for the regions in a stack parameter, and adds each minute's cache spend to the account's hourly, daily, and monthly totals.
- **One region list for metrics.** The stack parameter `MantleRegions` is renamed `MetricRegions`: the same list and the same link now serve both mantle usage and cache counts.
- **A monthly correction from the bill, for accounts no metric covers.** Once a day, the guard reads each account's Bedrock cost for the month so far from Cost Explorer (every service with "Bedrock" in its name, which includes Anthropic's and OpenAI's models and AgentCore) and, where it exceeds the guard's own month total, raises the month total to it. The correction only ever raises a total, and lags the bill by about a day.
- **Reporting.** The heartbeat shows, per account, how much of the month total came from cache metrics and from the correction, and the guard alerts once when an account with AI spend has no cache metrics in a region it calls.
- **Upgrade:** template revision 11 (the renamed parameter); price tables gain optional cache fields that older guards ignore.

Non-goals: cache counts for `bedrock-mantle` (its namespace publishes none), turning on enforcement in the second payer org (a config change after this ships), and corrections finer than the month.

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `ai-pack`: prompt-cache tokens are priced and counted, from CloudWatch where linked, and the month total is corrected upward from the bill.

## Impact

- **Prices:** `config.ModelPrice` gains `cache_read_per_1k` and `cache_write_per_1k`; `internal/prices/build.go` keeps cache usage types; merging (release, shared, and config prices) takes the higher cache rate the same way as input and output; config price changes classify like other prices.
- **Guard:** a cache-metrics reader beside the mantle reader (`internal/activity/metrics.go`, `internal/awsx/mantle.go`); the monthly correction in the daily run; heartbeat fields; the coverage alert.
- **Template:** `MantleRegions` becomes `MetricRegions` (`METRIC_REGIONS`); revision 11. No IAM change: the guard role already reads CloudWatch metrics and Cost Explorer.
- **Cost:** about 0.17 USD a month per account and model with cache use, read every 5 minutes; one or two Cost Explorer requests a day for the correction.
- **Docs:** `docs/ai-guard.md` (cache pricing, linking accounts, costs, the correction), `docs/install.md`, the CHANGELOG, and `docs/aws-facts.md` for what the live check confirms.
