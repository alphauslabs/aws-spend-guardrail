# Proposal

## Why

Some Bedrock runtime calls leave no token counts in CloudTrail. A streamed Chat Completions call on `bedrock-runtime` has a call record and a completion record, and neither carries tokens (`docs/aws-facts.md`, 2026-11-24). After add-tier-pricing, the guard trips `unmeasured_call` on such a call unless an org allows it, and an allowed one counts at $0. Either way the spend isn't measured within the day. The daily correction from the bill (count-prompt-cache) raises an account's month total to Cost Explorer's a day later, so the monthly cap catches up, but the hourly and daily caps never see these calls. Bedrock runtime publishes per-model token counts to CloudWatch, split by service tier, and those metrics counted a streamed call's tokens that the trail left out. The guard already reads mantle's and prompt-cache metrics through the same cross-account link, so it can measure these calls too.

No payer org has hit this yet: as of 2026-12-07 there are no `unmeasured_call` events in the three running payer orgs, and none sets `ai.unmeasured_calls`. Streamed Claude calls through `InvokeModelWithResponseStream` carry their tokens in the trail; only OpenAI-compatible streamed calls don't. The change is ready for the first payer org whose accounts stream Chat Completions.

## What Changes

- When the trail shows a call it can't measure in a region the stack lists in `MetricRegions`, the guard reads Bedrock runtime's `AWS/Bedrock` token metrics (`InputTokenCount` and `OutputTokenCount`) for that account and model only, per service tier, for the 5-minute window holding the call. It reads every 5 minutes, and only where such calls happened, so the cost follows unmeasured usage rather than the size of the organization.
- For that account, model, and tier, the guard charges the tokens the metrics show beyond what it counted from the trail over the same window, at the model's price for that tier. A shortfall is never refunded.
- A call the trail can't measure no longer trips `unmeasured_call` in an account and region whose runtime metrics the guard reads, since the gap pays for it. It still trips where the metrics aren't read (no listed region, or an account not linked), as add-tier-pricing specifies.
- The metric checks extend to runtime metrics: an unreadable region alerts once, as mantle and prompt-cache metrics do, and the daily unlinked-account check covers runtime metrics too.
- Prompt-cache tokens, already charged from `CacheReadInputTokenCount` and `CacheWriteInputTokenCount`, are never charged again through the gap.

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `activity-guard`: the guard reads runtime usage metrics in the listed regions and charges the gap between them and the trail, once per account, model, tier, and window.
- `ai-pack`: a call the trail can't measure is charged from metrics where they're read, and trips `unmeasured_call` only where they aren't.

## Impact

- Builds on add-tier-pricing (tier prices, `unmeasured_call`, and `ai.unmeasured_calls`) and count-prompt-cache (`MetricRegions`, the `AWS/Bedrock` reads and their per-kind read status, and the daily bill correction), both shipped.
- `internal/activity` (gap reconciliation beside the mantle and prompt-cache readers), `internal/awsx` (targeted `AWS/Bedrock` token reads, reusing the query code in `mantle.go`), `internal/packs/ai` (pricing gap records by tier, the `unmeasured_call` exception), and `guard/main.go` (wiring).
- No template change: `MetricRegions` already names the regions whose `AWS/Bedrock` metrics are read, and the guard's role can already read CloudWatch metrics.
- CloudWatch cost: one `GetMetricData` read per region every 5 minutes, only when unmeasured calls happened, with about two metrics per tier for each account and model involved. An organization with no streamed Chat Completions calls reads nothing.
- `docs/ai-guard.md` and `docs/install.md` (what the listed regions cover), and `docs/aws-facts.md` (how runtime metric minutes line up with trail event times).
