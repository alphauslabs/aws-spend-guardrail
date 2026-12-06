# Spec Delta

## ADDED Requirements

### Requirement: Prompt-cache tokens are priced
The price tables SHALL hold each model's prompt-cache read and write rates per 1,000 tokens, per region and service tier, from the AWS Price List, and a manual or config price MAY set them. Merging tables SHALL take the higher cache rate, as for input and output.

#### Scenario: A model with listed cache rates
- **WHEN** the Price List lists a model's cache read at 0.0005 and cache write at 0.00625 USD per 1,000 tokens in a region
- **THEN** cache tokens of that model in that region are priced at those rates

### Requirement: Cache writes are priced at the shortest cache duration
Where the Price List lists a model's cache writes for several cache durations, the rate of the shortest duration listed SHALL be used, a usage type naming no duration being the default 5 minutes. Writes of a longer duration are then estimated low within the day, and the monthly correction raises the month total to the bill.

#### Scenario: Writes listed for two cache durations
- **WHEN** the Price List lists a model's 5-minute cache write at 0.0055 and its 1-hour cache write at 0.0088 USD per 1,000 tokens in a region
- **THEN** its cache writes in that region are priced at 0.0055

### Requirement: A model without cache rates is priced high
A model with no cache rate SHALL be priced at its input rate for cache reads and at 1.25 times its input rate for cache writes.

#### Scenario: A model with no cache rate
- **WHEN** a model's input rate is 0.003 USD per 1,000 tokens and no cache rate is listed
- **THEN** its cache reads are priced at 0.003 and its cache writes at 0.00375 USD per 1,000 tokens

### Requirement: Cache tokens are counted from CloudWatch where linked
For each region in the stack's `MetricRegions`, the AI pack SHALL read Bedrock's `CacheReadInputTokenCount` and `CacheWriteInputTokenCount` per account and model, through the cross-account observability link, at least every 5 minutes, and SHALL add each minute's cache tokens, priced at the model's cache rates in that region, to the account's totals for that minute, counting each minute's growth once.

#### Scenario: A minute of cache use
- **WHEN** an account's Claude Opus 5.5 calls in ap-northeast-1 report 400,000 cache-read and 60,000 cache-write tokens in one minute
- **THEN** the account's totals for that minute grow by those tokens at Opus 5.5's ap-northeast-1 cache rates

#### Scenario: A minute read again
- **WHEN** a later read of the same minute reports the same counts
- **THEN** the totals don't grow again

### Requirement: Cache spend counts like other AI spend
Cache spend SHALL count against the same caps as other AI spend. A model id reached through an inference profile SHALL be priced as the model it names, and a model with no price SHALL fall under the unknown-model policy.

#### Scenario: Cache spend trips a cap
- **WHEN** an enforce scope's daily cap is 200 USD, and the account's output tokens come to 60 USD and its cache tokens to 150 USD in a day
- **THEN** the account is cut off for the daily cap

#### Scenario: A global profile
- **WHEN** cache metrics name `global.anthropic.claude-opus-5-5`
- **THEN** the tokens are priced as `anthropic.claude-opus-5-5` in the region the metrics were read from

### Requirement: The month total is corrected upward from the bill
Once a day, the AI pack SHALL read each account's Bedrock cost for the month so far from Cost Explorer, counting every service whose name contains "Bedrock", and where it is higher than the account's month total SHALL raise the month total to it, and SHALL never lower a total. The correction SHALL be recorded as an inbox event naming the account, the guard's total before, and the billed cost.

#### Scenario: The guard saw less than the bill
- **WHEN** an account's month total is 400 USD and Cost Explorer shows 1,600 USD of Bedrock cost for the month so far
- **THEN** the month total becomes 1,600 USD, and the monthly cap is checked against it

#### Scenario: The guard saw more than the bill
- **WHEN** an account's month total is 900 USD and Cost Explorer shows 850 USD
- **THEN** the month total stays at 900 USD

### Requirement: Accounts without cache metrics are reported once
When an account's correction raises its month total by more than a quarter and by at least 5 USD, and the guard has no cache metrics for it in any region it calls, the guard SHALL alert once that the account's cache use is counted only from the bill, about a day late, and how to link it. It SHALL alert again only after the account has had cache metrics and lost them.

#### Scenario: A small correction
- **WHEN** an account's correction raises its month total from 0.03 to 0.09 USD, and no cache metrics arrive for it
- **THEN** the guard doesn't alert

#### Scenario: A cache-heavy account not linked
- **WHEN** a production account's correction raises its month total from 450 to 1,766 USD, and no cache metrics for it arrive in ap-northeast-1
- **THEN** the guard alerts once, naming the account and the region, and the heartbeat shows its total came mostly from the correction
