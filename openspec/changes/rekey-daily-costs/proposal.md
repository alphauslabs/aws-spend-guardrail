# Proposal

## Why

Jennah warns that the inbox's `daily_costs` table (add-daily-cost-extract) is likely to have a write hotspot: its primary key starts with `day`, so new rows land at the end of the table and its writes can't be spread, whatever the table's size. At today's volume (about 45 rows a day per day in e2e) that doesn't matter, but a payer org with 1,000 accounts writes about 36,000 rows a day, and each daily run rewrites 14 days of them, about 500,000 upserts, all into the same last stretch of the table. A key can't change on an existing table, and Jennah drops tables only together with their dataset, which would take the inbox's events with it. The table exists only in e2e, one day old, so this is the last cheap moment to change the key.

## What Changes

- **A new table, `account_daily_costs`, keyed by account, then day, breakdown, and value.** Account ids are effectively random 12-digit numbers, so writes spread across the table. The columns, retention (400 days on `day`), and `extracted_at` rule are unchanged. It also suits the planned learning agent, which reads one account's history at a time.
- **The guard writes the extract there, and starts it again from scratch:** its progress is kept under a new name, so the next run writes the last 14 days and the backfill reaches back 12 months again, about 42 Cost Explorer requests (0.42 USD) in e2e.
- **`daily_costs` is no longer declared or written.** `guardrail setup` declares the new table; an inbox that already has `daily_costs` (only e2e) keeps it as it is, unused, since Jennah can't drop one table.
- **No secondary index on `day`.** An index entry is written in its own key order, so an index led by `day` would have the same hotspot. Reading one day across all accounts scans the table, which is fine at current sizes; if a reader needs it, an index led by a spread column can be added later.
- **Upgrade:** table layout version 3; rerun `guardrail setup`, then update the package. No template change.

Non-goals: moving the one day of rows already in e2e's `daily_costs` (the fresh backfill rewrites them), and any change to what is extracted or when.

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `guard-jennah-contract`: the extract's table is `account_daily_costs`, keyed account first.
- `cost-extract`: the requirements that name the table refer to `account_daily_costs`.

## Impact

- **Schema:** `schema/schema.go` (new table and constants, `LayoutVersion` 3, `daily_costs` no longer declared).
- **Guard:** `internal/jennah/costs.go` writes the new table; `internal/guard/extract.go` keeps its progress under a new name.
- **CLI:** `guardrail setup` declares the new table; its tests.
- **Docs:** `docs/operating.md` (table name, the `jnh` query, reading one account's history) and the CHANGELOG.
