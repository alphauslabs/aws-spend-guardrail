# Design

## Context

`schema.InboxTables` declares `events` and `daily_costs` (primary key `day, account_id, breakdown, value`; retention 400 days on `day`). The guard writes extract rows with `jennah.Client.WriteCosts` (batched upserts, 500 per commit) and keeps its progress in the state table's `meta#cost_extract` item. Jennah's datastore runs on Spanner, which orders rows by primary key and splits a table by key range; a key that increases with time sends every write to the last range. Jennah declares tables additively: a declaration without a table leaves it, and a table is dropped only with its dataset (`dsstore.DropDatasetDDL`). Each payer org has its own physical table, so a hotspot is never shared across payer orgs.

## Goals / Non-Goals

**Goals:**
- A key whose writes spread, set before any real payer org has the table.
- Reads of one account's history stay a key range.

**Non-Goals:**
- Fast reads of one day across all accounts (no index now).
- Migrating e2e's existing `daily_costs` rows.

## Decisions

### D1. A new table, account first

`account_daily_costs`, columns as in `daily_costs`, primary key `account_id, day, breakdown, value`, retention 400 days on `day`. Account ids are 12-digit numbers AWS assigns without a pattern useful for ordering, so consecutive writes from one extract run fall across many key ranges. A shard column or a hash prefix would spread writes as well, but would make an account's history non-contiguous for readers; the account id already is a well-spread, meaningful leading column.

Alternatives: keep `daily_costs` and accept the cap (every payer org's table would then have it permanently); delete and recreate e2e's inbox dataset to reuse the name (loses e2e's event history).

### D2. No index on day

An index is its own key-ordered structure, so an index led by `day` writes at its end exactly like the table did. Reading one day across all accounts scans the payer org's table: at e2e's size (about 16,000 rows a year) that is trivial, and a 1,000-account org's table (about 14 million rows over 400 days) would be a slow read, not a write limit. If a reader needs per-day reads at that scale, the fix is a separate daily rollup table (one row per day per breakdown value, a few hundred rows a day), added in its own change; any index that starts with `day` would bring the hotspot back.

### D3. Progress under a new name, so the extract starts again

The progress item becomes `meta#cost_extract.account_daily_costs`. A guard of this release finds none, so its next run treats the extract as newly enabled: it writes the last 14 days, then backfills up to 12 months over the following runs. The old `meta#cost_extract` item is left; nothing reads it. The heartbeat's `cost_extract` field reads the new item.

### D4. Setup and the old table

`schema.InboxTables` declares `events` and `account_daily_costs` and no longer `daily_costs`. Since declarations are additive, an inbox that has `daily_costs` keeps it with its rows; setup's "nothing changed" check compares only the declared tables. `LayoutVersion` becomes 3.

## Risks / Trade-offs

- [e2e keeps an unused `daily_costs` table] -> About one day's backfill of rows, removed by retention within 400 days, and harmless meanwhile. Documented in the CHANGELOG.
- [Per-day reads scan] -> See D2.
- [The extract's backfill runs again] -> About 42 Cost Explorer requests in e2e, under 1 USD; no other payer org has run the extract.

## Migration Plan

Release with table layout 3. Upgrade: rerun `guardrail setup` for each payer org (adds `account_daily_costs`), then update the stack's package; the template is unchanged. Rolling back to the previous release resumes writing `daily_costs` from its old progress item.
