# AI guard

The AI guard caps spend on AI models in Amazon Bedrock and limits the damage from a leaked credential within minutes. AWS Budgets lags by hours, sometimes a day, which works for a monthly budget but is too slow for a leaked key or runaway loop. Instead of waiting for billing data, the AI guard reads CloudTrail events, prices each call, and cuts off an account's AI access when it passes a cap or breaks a rule.

It runs in the same stack as the budget guard, in the payer (management) account, and installs nothing in member accounts. It's off unless you turn it on.

## How it works

1. An organization CloudTrail trail records every Bedrock call in every account, including the caller, model, region, and input and output token counts. Trail files land in S3 0.5 to 5 minutes after a call, and the guard reads new files every minute.
2. The guard multiplies token counts by the model's price from the table shipped with each release (see [Prices](#prices)), and tracks each account's estimated spend for the last hour, the current UTC day, and the current calendar month.
3. When an account passes a cap or breaks a rule, the guard attaches the AI cutoff policy to that account. The policy takes effect within seconds.

From a call to a cutoff is typically 2 to 6 minutes. Nothing on this path waits for Jennah: if Jennah is unreachable, the guard keeps going on the last config, and its events reach the inbox when Jennah returns.

The guard moves past a trail file only once the spend of its calls is stored. If it can't store it (for example, its role lost write access to its state table), it alerts once (`guardrail: AI spend not counted`), reads the same files again on every run, and alerts again when storing works (`guardrail: AI spend counted again`). No call is lost; a call may be counted twice after a partial failure, which can only cut off sooner.

A run reads trail files for at most 40 seconds, and at most 400 files, fetching up to 8 at a time, then saves its place. When there are more (a first run on a busy organization, a burst in one account, or a trail bucket in a distant region), the guard catches up over the next runs, counting each call at the time it was made; the heartbeat's `ai.trail.backlog` shows how many files were left waiting. It never reads the management account's own trail files: the guard can't cut that account off, since AWS doesn't apply SCPs to it, and its files can be most of a busy organization's trail. It shares each run's 400 files evenly among the accounts and regions with new files, and starts each run where the last one stopped, so one account's backlog doesn't hold up another's new calls. An account and region with no file in the last 24 hours is checked every 10 minutes instead of every minute, so its first new calls can take up to 10 minutes longer to be read.

## What a cutoff blocks

The cutoff is a service control policy, `guardrail-ai-cutoff-<msp id>`, attached to one account at a time, never an OU. It denies every way to start paid Bedrock or AgentCore work:

- **Model calls:** `bedrock:InvokeModel` and `bedrock:InvokeModelWithResponseStream`, which also govern `Converse`, `ConverseStream`, the bidirectional stream (Nova Sonic), async invoke, and the OpenAI-compatible API on `bedrock-runtime` (`/openai/v1/chat/completions` and `/openai/v1/responses`).
- **The OpenAI- and Anthropic-compatible endpoint** (`bedrock-mantle`): `CreateInference`, which covers `/v1/chat/completions`, `/v1/responses`, and `/anthropic/v1/messages`, plus `CreateFineTuningJob` and `CreateReservation`.
- **Bedrock API keys**, on both endpoints: `bedrock:CallWithBearerToken` and `bedrock-mantle:CallWithBearerToken`.
- **Knowledge bases, reranking, agents, and flows:** `Rerank`, `Retrieve`, `RetrieveAndGenerate`, `AgenticRetrieveStream`, `InvokeAgent`, `InvokeInlineAgent`, and `InvokeFlow`.
- **New spend commitments:** batch inference (`CreateModelInvocationJob`), provisioned throughput, model customization, and Bedrock Data Automation.
- **AgentCore** invoke and session calls (`bedrock-agentcore:Invoke*` and `Start*`).

Everything else keeps working: EC2, S3, and every other service, and reading, listing, and cleaning up Bedrock resources (listing models, reading a batch job's status, deleting provisioned throughput). Nothing already running is stopped: a batch job or provisioned throughput started before the cutoff keeps running and billing.

When a release widens this list, updating the stack updates the policy in place, so accounts already cut off get the wider cutoff at once, with no new cutoff.

## Caps and rules

Set in the config's `ai` section ([config](config.md#ai)):

- **Caps**, per account or OU: `hourly_usd`, `daily_usd`, and `monthly_usd` of estimated spend. An account scope beats an OU scope. An account no AI scope covers has no caps.
- **Rules that cut off immediately** for every account:
  - a call to a model not on `ai.models` (when set), or to a model with no price, unless `ai.unknown_models` is `count` (see [models with no price](#models-with-no-price));
  - a call in a region not on `ai.regions` (when set);
  - a call made with a Bedrock API key by a caller not on `ai.api_key_callers`. With no list, nobody may use API keys;
  - a call the trail records without token counts, such as a streamed Chat Completions call, unless `ai.unmeasured_calls` is `allow` (see [calls the guard can't measure](#calls-the-guard-cant-measure));
  - a change to Bedrock's model invocation logging settings.
- **Mode.** Each scope has `dry-run` or `enforce`; `ai.defaults.mode` applies to accounts no scope covers. In dry-run, the guard records and alerts what it would have cut off, at most once an hour per account and rule, and attaches nothing. Start in dry-run.

## Models with no price

A model has no price when neither the release's table, the enterprise's shared prices, nor the config's `ai.prices` lists it: a model released this week, or one the Price List names in a way the builder can't match. `ai.unknown_models` sets what happens when an account calls one:

- `cutoff` (the default) cuts off the account at once, as a rule. Safest for spend, harshest for the client.
- `count` counts the call against the account's caps at the highest input and output prices the guard knows, from the release table, shared prices, and `ai.prices`, taken separately (today about $0.015 input and $0.075 output per 1,000 tokens). No priced model is cheaper, so most new models are overestimated, often many times over, and the caps trip sooner. The client keeps working until a cap is passed.

Under `count`, a call whose trail record has no token counts still cuts off, since it can't be estimated at all: models priced per image, second of video, or search would otherwise run uncapped. An allowlist (`ai.models`) still applies first; a model not on it is cut off as `model_not_allowed`.

The first time the guard counts a call to an unpriced model, it sends one alert and writes one `unpriced_model` event naming the model, the account, and the prices used. Later calls to it don't repeat them. To stop the overestimate, price the model for every guard with a manual shared price (`guardrail prices publish --overrides`, see [operating](operating.md#manual-prices)) or for one payer org in `ai.prices`; a model priced and later unpriced again is reported again.

Switching to `count` is a loosening and needs approval, even in a first config; switching back to `cutoff` applies at once.

## Service tiers

A Bedrock call can choose a service tier, and is billed at that tier's price: Flex costs about half the standard rate, Priority about 1.75 times, and Ultrafast, offered for some OpenAI models, 3 to 6 times. CloudTrail records the tier a call asked for (`docs/aws-facts.md` lists where, per call kind), and the guard prices each call at its model's price for that tier, in the call's region:

- A call that names no tier is priced at the standard rate.
- A `ConverseStream` call's tokens come on its completion record, which carries no tier, so the guard takes the tier of the call record it completes. If the guard hasn't seen that call record in the last 15 minutes, the completion is priced at the model's highest tier price.
- A tier the guard's prices don't cover for the model is priced at the model's highest tier price, and reported once per model and tier with an alert and an `unpriced_tier` event.
- A payer org's `ai.prices` entry is the model's standard price. A call on another tier is priced at the higher of the entry and the tier's price, input and output separately, so an entry never makes a premium tier cheap.
- Usage read from mantle metrics names no tier, so it is priced at the model's highest tier price.

How an Ultrafast call is recorded hasn't been seen yet, since no test account could call a model that offers it. As a check, with mantle regions listed, the guard reads each region's Ultrafast tokens per account and model from Bedrock's CloudWatch metrics once a day, and reports, once each, an account and model with Ultrafast tokens that the trail showed no Ultrafast call for that day, with an alert and an `ultrafast_unseen` event. Such a report means those calls were priced at the standard rate; report it so the guard can read where AWS records the tier.

## Calls the guard can't measure

A streamed Chat Completions call on `bedrock-runtime` (`/openai/v1/chat/completions` with `stream: true`) leaves no token counts in CloudTrail: neither its call record nor its completion record carries them. The guard can't estimate it, so by default it cuts the account off as `unmeasured_call`, naming the model and the caller. A successful call of any other kind whose records carry no token counts is treated the same way.

`ai.unmeasured_calls` sets this: `cutoff` (the default), or `allow`, which counts each such call as one call at $0 and reports the first one per account and model with an alert and an `unmeasured_call` event. Under `allow`, streamed Chat Completions spend isn't counted toward the caps. Switching to `allow` is a loosening and needs approval; switching back applies at once. Set and approve `allow` before upgrading for any payer org whose accounts stream Chat Completions calls, or they are cut off on their first streamed call.

## Lifting a cutoff

Every cutoff has an id, such as `ai:111122223333:20261111T0930`, given in its alert and its `cutoff` event. To lift it, publish a config version that adds the id to `ai.lifts`, with a reason in `--note`. That's a loosening, so it waits for the approvers set in the stack and the stack's delay. Raising the cap that was passed also lifts it once applied. If the account breaks a cap or rule again after a lift, it's cut off again with a new id.

If a cutoff must go before an approval can come through (for example, Jennah is unreachable, or the Jennah plan lapsed and no config can be published), an administrator of the payer account can detach the cutoff policy by hand. The guard notices within minutes, counts the cutoff as lifted, and watches the account again; see [lift a freeze or cutoff by hand](operating.md#lift-a-freeze-or-cutoff-by-hand).

## What reaches Jennah

The guard writes to the payer org's inbox:

- `cutoff` and `would_cutoff`, with the cutoff id, account, rule, and evidence;
- `cutoff_lifted`;
- `trail_stalled` and `trail_resumed`;
- `usage_summary` once an hour per account and model: calls, input and output tokens, and estimated USD;
- `unpriced_model` the first time it counts a call to a model with no price (`ai.unknown_models` `count`), with the model, account, caller, region, and the prices used;
- `ai_blocked` when what the block policy denies changes, with the accounts and kinds added and removed;
- `mantle_unlinked` once for each active account that doesn't share its mantle usage in a watched region (see [Mantle calls](#mantle-calls)), with the account, its name, and the region;
- `prices_applied` when it starts using a new shared price version, with how many models it raised, added, or listed lower (ignored).

Each `cutoff` and `would_cutoff` names the shared price version in use (0 for the release's prices only).

Raw trail records and prompts never leave your AWS account.

## When the trail stops

If no new trail file arrives for 30 minutes, or the guard can't read the trail (for example after a bucket or KMS key policy changes), it alerts that AI spend is not being watched, and alerts again when files resume. Totals are kept.

When the guard can't read the trail because access is denied, the alert says what AWS refused, in sentences: the action (`s3:GetObject`, `s3:ListBucket`, or `kms:Decrypt`), the bucket or KMS key, the guard's role, how many trail files were refused, and why, when AWS gives a reason. It then says what to check:

- **No bucket or key policy statement allows it:** the bucket policy and the bucket's Object Ownership (step 2 of [enabling it](#enabling-it)), or the key policy (step 3).
- **A policy explicitly denies it:** a service control policy, the bucket or key policy, or a VPC endpoint policy.
- **The guard's role isn't allowed it:** the stack's `TrailBucket` and `TrailKmsKeyArn` don't name this bucket or key.

The alert ends with one refused file's error, on a line starting with `Error: `, for the request id. The `trail_stalled` event records the same cause, that error, and the count of refused files.

## Blocking what the guard can't count

The guard can't count Bedrock agents and flows, knowledge-base retrieval, bidirectional streams (Nova Sonic), or async invokes: CloudTrail records them without token counts, and they publish no usage it can read. If an account doesn't need them, block them with `blocked` in `ai.defaults` or an AI scope (see [config](config.md#ai)), so a leaked credential or runaway job can't spend through them:

```json
"ai": {
  "defaults": { "mode": "enforce", "blocked": ["agents", "knowledge_bases", "bidirectional_streams", "async_invoke"] },
  "scopes": [{ "account_id": "111122223333", "blocked": ["bidirectional_streams"] }]
}
```

A scope's list replaces the defaults', so the account above may use agents, knowledge bases, and async invokes. Only `enforce` scopes block; `guardrail diff` notes a dry-run scope that sets `blocked`. Blocking applies on the guard's next pull. Allowing again is a loosening: it waits for approval and the delay, and the approval says the use won't be counted toward caps.

| Kind | Denied |
|---|---|
| `agents` | `bedrock:InvokeAgent`, `InvokeInlineAgent`, `InvokeFlow` |
| `knowledge_bases` | `bedrock:Retrieve`, `RetrieveAndGenerate` (and its streaming form), `AgenticRetrieveStream` |
| `async_invoke` | `StartAsyncInvoke`, as `bedrock:InvokeModel` on `async-invoke` resources; plain calls to the same model still work |
| `bidirectional_streams` | `bedrock:InvokeModel` and `InvokeModelWithResponseStream` on the Nova Sonic models, since AWS authorizes a stream only as a call to its model; this also blocks any other use of those models |

The guard keeps one service control policy, `guardrail-ai-blocked-<msp id>`, that lists the blocked accounts per kind, and attaches it to the organization root while anything is blocked; it detaches it when nothing is, and when the stack is deleted. Each change is an `ai_blocked` event. The daily run restores the policy if it was changed by hand. The root takes at most 10 SCPs (`guardrail preflight` shows its free slots when the config blocks anything), and one SCP holds at most 5,120 characters, about 250 to 300 blocked accounts; beyond that the guard keeps the last policy it could write and alerts once.

Before rolling the stack back to a release without this (v0.2.6 or earlier), allow everything again and let the guard detach the policy: the older template can't remove an attached policy, which would stay in force with no guard updating it.

## Mantle calls

Bedrock's `bedrock-mantle` endpoint serves the OpenAI Chat Completions and Responses APIs and the Anthropic Messages API, and AWS's console leads with it. CloudTrail records its calls only as data events, without token counts, so the guard can't count them from the trail. Instead, mantle publishes each account's inferences and input and output tokens per model and minute to CloudWatch (`AWS/BedrockMantle`), and with CloudWatch cross-account observability, member accounts share those metrics with the payer account. The guard reads them once a minute, in each region listed in the stack's `MetricRegions`, and prices and caps them like any other call: at the model's price in that region, against the same caps, allowlists, and unknown-model policy. A minute that grows after the guard read it counts only for its growth.

Mantle usage names no caller or service tier, so the API-key tripwire doesn't apply to it, and it is priced at the model's highest tier price (see [service tiers](#service-tiers)); usage events and cutoffs say "through mantle". An allowlist entry also allows a mantle model id that differs from it only by a version suffix (`openai.gpt-oss-20b-1:0` allows `openai.gpt-oss-20b`).

A metric datapoint appears about 24 seconds after a call, so a mantle cutoff typically lands within 2 minutes. The guard revisits the last 15 minutes each run; a datapoint that first appears later than that isn't counted.

To set it up, in each region you use mantle in (the same setup shares [prompt-cache counts](#prompt-caching)):

1. Create a sink in the payer account, and let the organization link metrics to it:

   ```
   aws oam create-sink --region us-east-1 --name guardrail-mantle
   aws oam put-sink-policy --region us-east-1 --sink-identifier <sink arn> --policy '{"Version":"2012-10-17","Statement":[{"Effect":"Allow","Principal":"*","Action":["oam:CreateLink","oam:UpdateLink"],"Resource":"*","Condition":{"StringEquals":{"aws:PrincipalOrgID":"<org id>"},"ForAllValues:StringEquals":{"oam:ResourceTypes":["AWS::CloudWatch::Metric"]}}}]}'
   ```

2. Link the member accounts, sharing metrics only. The CloudWatch console's monitoring account settings offer a CloudFormation template for an organization or OU; deployed as a StackSet, it links every account and each new one. For one account: `aws oam create-link --region us-east-1 --label-template '$AccountName' --resource-types AWS::CloudWatch::Metric --sink-identifier <sink arn>` with that account's credentials. A new link took about 9 minutes to take effect in testing.
3. Check it: `guardrail preflight --msp msp_a --ai --trail-bucket <bucket> --metric-regions us-east-1 config.json` shows each region's sink and the accounts not linked yet.
4. Wait about 10 minutes after linking, then update the stack with `MetricRegions` (for example `us-east-1,us-west-2`). A new link is listed at once (step 3 shows it) but takes that long to take effect; until then CloudWatch refuses the guard's reads, and a guard already watching the region alerts that mantle spend there is not watched, then that it's watched again. Mantle calls an account makes before its link takes effect are never shared, so they aren't counted.

If the guard can't read a region's metrics (no sink, or access lost), it alerts once that mantle spend there is not watched, and again when it reads again. The daily check reports each active account not linked in a watched region once, as `mantle_unlinked` and an alert.

## Prompt caching

Prompt caching is often most of a Claude bill: on one production account in November 2026, cache writes and reads were 75% of it. CloudTrail records none of it: a call's completion record has only its uncached input tokens and its output tokens. The guard counts cache tokens two ways.

**Within minutes, from metrics.** Bedrock publishes each account's `CacheReadInputTokenCount` and `CacheWriteInputTokenCount` per model and minute to CloudWatch (`AWS/Bedrock`). Through the same observability sink and links as [mantle calls](#mantle-calls), in each region in `MetricRegions`, the guard reads them every 5 minutes over the last 15, counts each minute's growth once, and adds the cost to the account's hourly, daily, and monthly totals, against the same caps. A model reached through a system inference profile (`global.anthropic.claude-opus-5-5`) is priced as the model it names, in the region the metrics were read from. For an application inference profile, Bedrock publishes the 12-character profile id (`a1b2c3d4e5f6`) as `ModelId`; the guard resolves it to the underlying foundation model remembered from the trail, or falls back to a matching application inference profile ARN in `ai.prices`. A model with no price follows the [unknown-model policy](#models-with-no-price); under `cutoff`, its calls already trip from the trail. If the guard can't read a region's cache metrics, it alerts once that prompt-cache spend there is not watched, and again when it reads again.

**A day late, from the bill.** Once a day, the guard reads each account's Bedrock cost for the month so far from Cost Explorer: every service with "Bedrock" in its name, which covers each model publisher's "(Amazon Bedrock Edition)" service, Amazon Bedrock, and AgentCore. Where that is higher than the guard's own month total, it raises the total to it, records a `cost_corrected` event (the account, the total before, and the bill), and checks the account's caps on the next run, so a monthly cap the bill crosses cuts off within a minute. It never lowers a total. This covers accounts and regions not linked, but only for monthly caps, and about a day late. Cost Explorer lags the bill by up to a day.

When a correction raises an account's total by more than a quarter and by at least $5, and no cache metrics arrived for it this month, the guard alerts once (`cache_unmeasured`), naming the regions its Bedrock bill names; link the account there and add those regions to `MetricRegions`. It alerts again only after the account has had cache metrics and lost them. The heartbeat's AI section lists, per account with Bedrock spend this month, the month total, the bill, and how much of the total came from cache metrics (`cache_metrics_usd`) and from corrections (`corrected_usd`).

Cache tokens are priced at the model's cache read and write rates in the region (see [prices](#prices)). AWS bills a 1-hour cache write at about 1.6 times a 5-minute one, and the metrics count both together, so the guard prices every write at the 5-minute rate. An account that writes 1-hour caches is estimated low within the day, and the daily correction raises its month total to the bill. `bedrock-mantle` publishes no cache counts, so mantle cache use is counted only by the correction.

## Prices

`internal/packs/ai/prices.json` lists each Bedrock model's on-demand input and output price per 1,000 tokens in every region the AWS Price List prices it in, with the date the Price List was published. It covers every model Bedrock's model list or the `bedrock-mantle` endpoint's model list names in any region, so models offered only outside us-east-1, and mantle model ids such as `google.gemma-4-31b`, are priced too. It uses the standard (regional) rate where AWS lists one, so estimates lean high against the cheaper global rate. It also lists each model's Flex, Priority, and Ultrafast rates as tier prices (see [service tiers](#service-tiers)). It also lists each model's prompt-cache read and write rates (`cache_read_per_1k`, `cache_write_per_1k`); where cache writes are listed for several durations, the shortest (the default 5-minute write) is used. A model with no listed cache rate is priced at its input rate for cache reads and 1.25 times it for cache writes. It leaves out batch, provisioned, and long-context rates, so a heavy long-context user is estimated low.

Prices differ by region: against us-east-1, a model typically costs the same in us-west-2, about 20% more in Frankfurt, Tokyo, and Mumbai, and about 55% more in London, up to 70% more in São Paulo. The guard prices each call at its model's price in the region the call was made from, which is also how AWS bills a cross-region inference call. A call through a global inference profile is priced at that region's price, about 10% above what AWS charges for it. A model with no price in the call's region is priced at its highest price in any region.

The enterprise's shared table in Jennah (`guardrail.prices`, published with `guardrail prices publish`, see [operating](operating.md#shared-ai-prices)) is merged in tighten-only, input and output separately:

- a model in both tables, in a region, costs the higher of the two prices there;
- a model only the shared table lists costs at least its provider's highest release price in that region (or in any region, or the release's highest overall, for a provider the release lacks), so a new model is never priced as cheap by mistake;
- a payer org's own `ai.prices` wins over both.

So when AWS raises a price or adds a model, publishing the shared table applies it to every guard within 5 minutes, with no stack update. When AWS lowers a price, guards keep the higher one, estimating high, until a release with the lower price is installed (or an org approves a lower `ai.prices`). A guard that can't read the shared table keeps the last version it read, or its release's prices, and alerts once.

To price a model the table lacks for every payer org at once, publish it as a manual shared price (see [manual prices](operating.md#manual-prices)); it is merged like any shared price, so it can only add or raise. To price or correct a model for one payer org, add it to `ai.prices` (and to `ai.models` if you use an allowlist). A higher price applies at once; a lower or new one needs approval, since it lets more spend through. An entry wins until the config changes it, so once a day the guard compares each entry with the model's release and shared price (without the provider floor, and taking the cheapest region), and alerts once when the entry has fallen below it on input or output, with a `price_override_low` event giving both prices. It doesn't change the price used.

A call through an **application inference profile** names the profile's ARN in `requestParameters.modelId`, and CloudTrail also records the underlying foundation model ARN in `resources` (and `CreateInferenceProfile` records the source model in `modelSource.copyFrom`). The guard resolves the profile to its underlying foundation model automatically, remembers the mapping per account and region so `AWS/Bedrock` CloudWatch metrics (which emit only the 12-character profile id) price at the same model's rates, and checks `ai.models` against both the foundation model and the profile ARN. You can still price or allowlist a profile's ARN directly in `ai.prices` or `ai.models`; an explicit `ai.prices` entry for the profile ARN wins over the resolved model and also matches the profile's 12-character id in metrics for that account and region.

## Costs

The AI guard reads the organization trail's S3 files: the first copy of management events is free, and the guard makes one S3 list request per active account and region a minute (one that had a file in the last 24 hours), one list per account every 10 minutes to find new regions, and one read per new file. It doesn't create a trail. A second trail would bill every management event again, at $2 per 100,000.

The list requests are most of the cost, and they grow with the number of active account and region pairs, not with Bedrock use: about $0.22 a month for each pair at S3's list price ($0.005 per 1,000). Measured on a test organization of 10 accounts with 39 pairs: about 40 lists and one file read a minute, about $8.60 a month for S3, plus about $0.15 for the function. An organization of 1,000 accounts with 5 active regions each would list about $1,000 a month.

The daily Ultrafast check reads a handful of metrics per listed region once a day, a few cents a month.

Reading mantle usage costs $0.01 per 1,000 metrics CloudWatch returns: three a minute for each account and model pair that used mantle in a listed region in the last two weeks, about $1.30 a month per pair. Fifty accounts each using two models cost about $130 a month. Cross-account observability itself is free for metrics.

Reading prompt-cache counts costs two metrics every 5 minutes for each account and model pair with cache use in a listed region, about $0.17 a month per pair. The daily correction from the bill makes one or two Cost Explorer requests a day ($0.01 each), and one more for an account it alerts about.

## Enabling it

You need an **organization trail** that records management events (both read and write) in all regions. AWS Control Tower creates one.

1. Check it, with credentials for the payer account:

   ```
   guardrail preflight --msp msp_a --ai --trail-bucket <bucket> [--trail-prefix <prefix>] [--trail-kms-key <key arn>] config.json
   ```

   It finds the trail, checks that it is multi-region, logging, and records all management events, and reads one recent file. It runs with your credentials; the guard's own access is confirmed by its first run.

2. If the trail's **bucket is in another account** (Control Tower's log archive account), add to that bucket's policy:

   ```json
   {
     "Sid": "GuardrailReadTrail",
     "Effect": "Allow",
     "Principal": { "AWS": "<guard role arn, from the stack's resources>" },
     "Action": ["s3:ListBucket", "s3:GetObject"],
     "Resource": ["arn:aws:s3:::<bucket>", "arn:aws:s3:::<bucket>/AWSLogs/*"]
   }
   ```

   The bucket's Object Ownership must be **Bucket owner enforced** (ACLs disabled), AWS's default for buckets created since April 2023. With ACLs enabled, the trail files belong to the account whose trail wrote them, and S3 applies the bucket policy only to objects the bucket owner owns, so the guard is refused every file. Switching an older bucket to Bucket owner enforced makes the bucket owner own every file, existing ones included; CloudTrail keeps writing as before. The guard finds the bucket's region itself, without needing permission for it, so the bucket can be in any region. If the trail was made organization-wide from an existing trail, also let CloudTrail write `AWSLogs/<org id>/*` in the bucket: the trail's files, the management account's included, now land under that path.

3. If the trail's files are **encrypted with a KMS key**, set `TrailKmsKeyArn`, and if the key is in another account, add to its key policy:

   ```json
   {
     "Sid": "GuardrailDecryptTrail",
     "Effect": "Allow",
     "Principal": { "AWS": "<guard role arn>" },
     "Action": "kms:Decrypt",
     "Resource": "*",
     "Condition": { "StringLike": { "kms:ViaService": "s3.*.amazonaws.com" } }
   }
   ```

4. Update the stack with `EnableAIGuard=true`, `TrailBucket`, and if needed `TrailPrefix` and `TrailKmsKeyArn` ([install](install.md#stack-parameters)).
5. Optionally, count mantle calls too: see [Mantle calls](#mantle-calls).
6. Publish an `ai` section in dry-run, watch the `would_cutoff` events and summaries for a while, then switch scopes to `enforce`.

## Limits

- **Detection delay:** CloudTrail delivers in batches, so a cutoff typically lands 2 to 6 minutes after spend starts. A call in a region the account hasn't used in the last 24 hours is found at the guard's next 10-minute scan for new regions, so its cutoff can take up to about 16 minutes (13.5 minutes measured). Leaked spend is bounded by the burn rate in that window. Bedrock's token quotas can't be lowered below AWS's defaults, so the bound depends on how fast the guard sees the calls.
- **Estimated spend:** Prices are list prices; the AWS bill and the budget guard remain authoritative.
- **Not covered:** Bedrock Agents, knowledge bases, flows, async invokes, and bidirectional streams (Nova Sonic), which CloudTrail records only as paid data events, without token counts; mantle calls in regions not in `MetricRegions`, from accounts not linked, or to models that publish no mantle metrics (a June 2026 report found 5 of 48 in us-east-1); AgentCore runtime and session calls themselves, which aren't in the trail; and any AI call made in the management account itself, whose trail files the guard doesn't read, as it can't cut that account off. Models AgentCore calls through Bedrock are counted, and the cutoff blocks all of these.
- **Trails that also log Bedrock data events:** such a trail records each runtime call twice, as a management event and a data event. The guard counts each call once, from its management event (since v0.2.4; earlier releases counted it twice).
- **SCP limit:** An account with 10 SCPs attached directly can't take the cutoff; the guard alerts when an attach fails.
