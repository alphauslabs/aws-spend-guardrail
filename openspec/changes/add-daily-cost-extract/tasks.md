# Tasks

## 1. Schema and setup

- [x] 1.1 Declare `daily_costs` in `schema.InboxTables` (columns, primary key, and 400-day retention on `day`, design D3), and bump `LayoutVersion` to 2. Verify a schema test that checks the declaration and that `events` is unchanged.
- [x] 1.2 Make `guardrail setup` add the table to an existing inbox without touching `events` (spec: guard-jennah-contract). Verify with a CLI test against the fake Jennah, and that rerunning it changes nothing.

## 2. Guard

- [x] 2.1 Add the three daily queries to `internal/awsx/cost.go` (design D2), returning rows per day, account, breakdown, and value with both amounts, and counting each page against a request budget. Verify with tests on paged and unpaged responses, the cap cutting at the last complete day, and zero-cost rows dropped.
- [x] 2.2 Add batched upserts with an `extracted_at` per day to `internal/jennah` (design D3: `extracted_at` instead of reading a day back and deleting dropped values), and bump jennah-sdk-go from v0.79.0 to v0.81.0, which has query paging for readers. Verify with fake-Jennah tests: a re-extract replaces amounts and `extracted_at`, leaves no duplicates, and batches large writes.
- [x] 2.3 Add the extract step to `internal/guard`: windows, backfill, caps, progress in state, and the 3-day-behind alert (design D5, D6). Verify with tests: off by default; daily window; previous month in days 1 to 5; a gap is covered; backfill resumes after an error and stops at the oldest data; caps on daily and other runs; a Cost Explorer or Jennah failure leaves the rest of the run's results and the run's error unchanged.
- [x] 2.4 Add `cost_extract` to the heartbeat (design D7). Verify with heartbeat tests for on, off, and a backfill in progress.
- [x] 2.5 Add `ExportDailyCosts` to `guard/template.yaml` and pass `EXPORT_DAILY_COSTS`; bump `TEMPLATE_REVISION` and `MinTemplateRevision` to 10. Verify with cfn-lint and the template revision test.

## 3. Docs and build

- [x] 3.1 Document the parameter, exactly what leaves the payer account, and the cost in `docs/install.md` and `docs/install-console.md`; how to read `daily_costs` with `jnh` in `docs/operating.md`; and add a CHANGELOG entry under Unreleased with the upgrade steps (rerun setup, update the stack). Verify with the changelog check against a draft version and the docs style (no em-dashes, Oxford comma, no emojis).
- [x] 3.2 Run `go vet ./...` and `go test ./...`; verify all pass.

## 4. Live check (e2e, with the user's OK)

- [x] 4.1 On e2e, deploy this build, rerun setup, set `ExportDailyCosts=true`, and confirm: the backfill finishes and how far back Cost Explorer's daily data goes (record it in `docs/aws-facts.md`); a day's breakdowns sum to the same total as Cost Explorer's own total for that day; the number of Cost Explorer requests per day from CloudTrail is within the caps; and the heartbeat shows the extract's progress. Done 2026-12-02 with v0.2.23: enabled 10:27 UTC; the backfill reached its target, 2025-11-01, at 10:47 (Cost Explorer keeps 14 months by default and refuses older days with `ValidationException` "You haven't enabled historical data beyond 14 months.", which the extract's check matches); the three breakdowns of 2026-11-15 and 2026-06-10 each summed exactly to Cost Explorer's daily total; CloudTrail shows 9, 9, 9, 9, and 6 requests on the five runs, 42 in all; the 10:27 heartbeat carried `cost_extract` with the backfill in progress. Recorded in `docs/aws-facts.md`.

## Workflow follow-up

- Release as the next guard version when the user asks, then archive.
- Then propose the learning agent's version 1, in this order: auditor checks over the guard's own events and config versions (they need no extract, and would have caught the 2026-12-01 wrong lift fixed by `fix-stale-raise-lift`), then forecasts with raise proposals, then questions about unusual spend, reading from `daily_costs`. The plan is in the design page's "Learning agent, version 1" section.
