# Proposal

## Why

The planned learning agent (version 1: an advisor that forecasts each scope's month-end spend and asks the MSP about unusual spend) needs each payer org's spend history, per account and per day, in Jennah. Today the guard sends only events: freezes, approvals, and heartbeats. No spend history leaves the payer account, and the guard reads Cost Explorer only to decide whether a raised limit lifts a freeze. This change is the data foundation. It doesn't build the agent.

## What Changes

- **A daily cost extract, off by default.** A new stack parameter, `ExportDailyCosts` (default `false`), turns it on. It is a stack parameter rather than a config setting, because sending spend data out of the payer account is the MSP's decision, not something the config in Jennah can switch on.
- **What is extracted.** From Cost Explorer in the payer account, the cost of every account in the organization per day, broken down three ways: by service, by region, and by record type (usage, credits, refunds, fees, tax). Each breakdown is one Cost Explorer query, since a query can group by at most two dimensions. Both unblended and amortized cost are kept.
- **Where it goes.** A new `daily_costs` table in the payer org's inbox dataset, written with the guard's writer key, kept 400 days like the inbox's events. Rows are upserted by day, account, breakdown, and value, so re-extracting a day replaces it.
- **When.** The daily run re-extracts the last 14 days, since Cost Explorer's figures settle over several days. In the first 5 days of a month it also re-extracts the previous month, which AWS still adjusts until it closes.
- **A one-time backfill** of up to 12 months when the extract is first turned on, spread over runs and capped per run, resuming where it stopped.
- **Bounded cost.** The extract makes a small, capped number of Cost Explorer requests a day (0.01 USD each). The heartbeat reports how far the extract has reached.
- **Never on the freeze path.** A failed extract is retried on the next run. It never delays budgets, freezes, or lifts.
- **Upgrade:** template revision 10 and table layout version 2. Rerunning `guardrail setup` declares the new table.

Non-goals: the learning agent itself, forecasting, anomaly detection, Ripple's billed prices, hourly granularity, resource-level data, and costs of accounts outside the organization.

## Capabilities

### New Capabilities

- `cost-extract`: the opt-in daily export of a payer org's Cost Explorer spend to its Jennah inbox: what is extracted, the backfill, re-extraction of recent days, retention, request bounds, and failure behavior.

### Modified Capabilities

- `guard-jennah-contract`: the inbox dataset gains the `daily_costs` table, and the heartbeat reports the extract's progress when it is on.

## Impact

- **Guard:** an extract step in the daily run and a backfill step on the 5-minute runs, in `internal/guard`; Cost Explorer queries in `internal/awsx/cost.go`; batched upserts in `internal/jennah`; extract progress in the guard's state table.
- **Schema:** the `daily_costs` table in `schema/schema.go`; `LayoutVersion` 2.
- **Template:** the `ExportDailyCosts` parameter and its environment variable; revision 10. No IAM change: the guard role already has `ce:GetCostAndUsage`.
- **CLI:** `guardrail setup` declares the new table on an existing inbox.
- **Docs:** install (the parameter, what leaves the payer account, the cost), operating (reading the extract), `docs/aws-facts.md` (Cost Explorer's daily history and paging), and the CHANGELOG.
