# Tasks

## 1. Schema and setup

- [x] 1.1 Declare `account_daily_costs` in `schema.InboxTables` instead of `daily_costs` (primary key `account_id, day, breakdown, value`, same columns and retention, no index; design D1, D2, D4), and bump `LayoutVersion` to 3. Verify with the schema test, updated for the new name and key order.
- [x] 1.2 Verify with CLI tests that setup adds `account_daily_costs` to an inbox that has `events` only, and to one that also has `daily_costs`, leaving `daily_costs` and its rows unchanged, and that a second run changes nothing.

## 2. Guard

- [x] 2.1 Write extract rows to `account_daily_costs` in `internal/jennah/costs.go`, and keep the extract's progress under `cost_extract.account_daily_costs` (D3). Verify with the jennah and guard tests, including that a guard with only the old progress item starts the extract again (last 14 days, then the backfill).

## 3. Docs and build

- [x] 3.1 Update `docs/operating.md` (table name, the `jnh` query by day and by account) and add a CHANGELOG entry under Unreleased with the upgrade steps and the note that an existing `daily_costs` table is left unused. Verify with the changelog check against a draft version and the docs style.
- [x] 3.2 Run `go vet ./...` and `go test ./...`; verify all pass.

## 4. Live check (e2e, with the user's OK)

- [x] 4.1 On e2e, rerun setup and confirm Jennah declares `account_daily_costs` without the hotspot warning; deploy this build and confirm the new table fills from the last 14 days back to 12 months, a day's breakdowns still sum to Cost Explorer's total, and `daily_costs` gets no new rows. Done 2026-12-02 with v0.2.25: setup declared layout 3; the console's warning is a check on the first key column's type, which is now a string; deployed 11:38 UTC; the backfill reached 2025-11-01 at 12:02 (9, 9, 9, 9, and 6 Cost Explorer requests per run); 2026-11-15's three breakdowns each sum to Cost Explorer's 4.1402203259 USD; `daily_costs` still has 48 rows for 2026-12-01 and no write after 10:47 UTC.

## Workflow follow-up

- Release with the next guard version when the user asks, then archive.
