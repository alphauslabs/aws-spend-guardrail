# Design

## Context

The guard runs every 5 minutes (pull and reconcile) and once a day (drift, coverage, and checks), in the payer account, with `ce:GetCostAndUsage` already granted (`internal/awsx/cost.go`, used only by the spend watch). Events reach Jennah through an SQS outbox, one event per message, so they survive outages. The guard process also holds the writer key (`guard/main.go`), and price publishing already writes batched upserts directly (`internal/jennah/prices.go`). Inbox tables are declared in `schema/schema.go`, with retention on a timestamp column. Every Cost Explorer request costs 0.01 USD, and an unbounded loop of them cost 53 USD in e2e before v0.2.20.

## Goals / Non-Goals

**Goals:**
- History good enough for baselines: per account and day, by service, region, and record type.
- A small, fixed number of Cost Explorer requests per day, with a hard cap per run.
- Nothing on the freeze path depends on the extract.

**Non-Goals:**
- A full account × service × region cube. Three two-dimension breakdowns cover what version 1 of the agent needs: a new service, a new region, and credits or fees that distort a baseline.

## Decisions

### D1. Opt-in by stack parameter

`ExportDailyCosts` (default `false`) reaches the function as `EXPORT_DAILY_COSTS`. The config document lives in Jennah, and anything that sends more data out of the payer account must be the MSP's own decision, in the same way that only the stack can loosen trust. Template revision 10, so a guard of this release on an older template alerts as usual.

### D2. Three queries per window, two dimensions each

Cost Explorer groups by at most two dimensions. For each date window, the guard runs one daily-granularity query grouped by `LINKED_ACCOUNT` plus `SERVICE`, one by `LINKED_ACCOUNT` plus `REGION`, and one by `LINKED_ACCOUNT` plus `RECORD_TYPE`, each with metrics `UnblendedCost` and `AmortizedCost` and no record-type filter (the same cost types as the guard's budgets). Global services report a region such as `global` or `NoRegion`, kept as given.

Alternatives: one query per account grouped by service and region gives the full cube, but costs one request per account per window (1,000 accounts means 10 USD a day). Only account × service loses regions, which is the clearest sign of a leaked key.

### D3. One table, rows upserted by natural key

`daily_costs` columns: `day` (TIMESTAMP, 00:00 UTC), `account_id` (STRING), `breakdown` (STRING: `service`, `region`, or `record_type`), `value` (STRING), `unblended_usd` and `amortized_usd` (FLOAT64), `extracted_at` (TIMESTAMP), and `layout_version` (INT64). The primary key is (`day`, `account_id`, `breakdown`, `value`), and retention is 400 days on `day`. Rows are written as upserts in batches under the commit size limit, as price chunks are. A row with zero cost in both amounts isn't written.

A value that drops out of a re-extracted day, such as a service whose cost Cost Explorer later moves elsewhere, leaves its old row behind. Deleting it would mean reading the day's rows back first to learn their keys, since Jennah deletes only by exact key: a paged read (jennah-sdk-go v0.81.0 has `page_token`; this change bumps the guardrail to it) for each re-extracted day, 14 to 45 days on every daily run. Instead, every row of a day is written in one run with the same `extracted_at`, and readers keep, per day, only the rows with that day's newest `extracted_at`. The extract makes no reads and no deletes; readers page through a day with the same SDK.

### D4. Written directly, not through the outbox

The outbox exists so a single event is written at most once and survives an outage. The extract is idempotent and re-derivable: if Jennah is down, the progress cursor in the guard's state table doesn't advance, and the next run reads the same days again. Pushing thousands of rows through SQS, one message each, would add cost and nothing else.

### D5. Windows, progress, and caps

State keeps `extract_through` (the latest day fully written) and `backfill_from` (the earliest day written, or empty before the first run) and `backfill_done`.

- **Daily run:** the window is from the later of (`extract_through` minus 13 days) and the backfill's start, through yesterday (UTC). In the first 5 days of a month, it starts no later than the first of the previous month. A long gap (the guard was off) is covered by starting at `extract_through` plus one day, so nothing is skipped.
- **Backfill:** while `backfill_done` is false, each run writes the month before `backfill_from`, oldest last, down to 12 months before the first enabled day, or to the oldest month Cost Explorer returns data for. It runs on the 5-minute runs so it finishes within an hour or so instead of 12 days.
- **Caps:** at most 30 requests on the daily run and 10 on any other run, counting pages, shared evenly among the three breakdowns so one can't use them all. A window that hits the cap is cut at the last complete day and continued on the next run, including the 5-minute runs, so a capped day doesn't wait a day. With 3 queries per window and one or two pages each, a normal day uses 3 to 6 requests: about 1 to 2 USD a month, and a one-time backfill of roughly 36 to 72 requests.

### D6. Off the freeze path

The extract runs last in each run, after reconcile, freezes, drift, and alerts, and its error is logged and recorded in state rather than returned as the run's error. So it never trips `GuardErrorAlarm` and never causes Lambda to retry the run. If `extract_through` is more than 3 days behind yesterday, the guard alerts once until it catches up.

### D7. Heartbeat

The heartbeat gains `cost_extract`: `{enabled, through, backfill_from, backfill_done}`. When it is off, `{enabled: false}`.

## Risks / Trade-offs

- [Spend data leaves the payer account] -> Opt-in, documented in the install guide. Only account ids, service and region names, record types, and daily totals are sent. No resource ids, tags, or usage details.
- [Cost Explorer's daily history may be shorter than 12 months] -> The backfill stops at the oldest month that returns data. Task 4.1 measures it and records the fact.
- [Breakdowns don't combine] -> A question such as "GPU spend in a new region" can't be answered exactly from three separate breakdowns. Version 1 of the agent only needs each on its own. A finer breakdown for one account can be fetched on demand later.
- [A very large organization] -> Paging past the cap delays the extract by a run or two but never skips days, and the request cost stays bounded.

## Migration Plan

Release with template revision 10 and layout version 2. The upgrade is: rerun `guardrail setup` for each payer org (adds the table), update the stack, and set `ExportDailyCosts=true` where wanted. A guard of this release with the parameter `false` behaves as before. Rolling back leaves the table and rows in place, unused.
