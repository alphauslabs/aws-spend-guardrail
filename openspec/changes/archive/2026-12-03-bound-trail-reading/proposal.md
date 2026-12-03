# Proposal

## Why

Once the AI guard started in a payer org on 2026-12-03 (after fix-ai-guard-start), every trail run ran into the function's 5-minute timeout and never made progress. The organization trail had written 4,038 files (690 MB compressed) in its first four hours, 620 MB of them from the management account itself, whose workload writes about 150 MB an hour. The bucket is in another region (ap-northeast-1) from the guard (us-east-1).

- A run reads up to 400 files (`MaxFilesPerTick`), which here is tens of MB of compressed JSON fetched across regions and parsed. It didn't finish in 5 minutes.
- The reader saves its position only when a run finishes (`Reader.Commit`), so a timed-out run saved nothing, and the next run started over from the same files.
- The function runs one invocation at a time (`ReservedConcurrentExecutions: 1`), shared by every task, so each hung run also held up the budget guard's pull and daily runs.
- Listing is slow too: the reader lists each account and region prefix in turn (224 here), from us-east-1 against an ap-northeast-1 bucket.
- Most of the volume can't lead to anything: AWS never applies SCPs to the management account, so the guard can't cut it off.

The AI guard in that org was turned off until this ships.

## What Changes

- **A run reads for a bounded time.** The reader stops taking new files once a run has read for 40 seconds, or after 400 files, whichever comes first, and the run stores and saves what it read as usual. A backlog drains over several runs, and a run never holds the function for long.
- **Listing and reading in parallel.** The reader lists due prefixes and fetches files with a few requests at a time (8), so a run across hundreds of prefixes or a distant region takes seconds, not minutes. Files are still counted in the same order and each once.
- **The management account's files are skipped.** The reader doesn't read the trail files of the organization's management account, which the guard can't cut off. AI calls made in the management account are no longer estimated or capped; the docs say so, as they already say the management account can't be frozen.
- **Reporting.** The heartbeat's trail section shows how many files are waiting when a run stopped at its limit (`backlog`), so a guard that can't keep up is visible.

No template change.

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `activity-guard`: trail runs are bounded in time and saved as they go; the management account's files are skipped.

## Impact

- `internal/activity/reader.go` (time budget, parallel listing and fetching, skipped account), `internal/activity/engine.go` (passing the run's start), `guard/main.go` (the management account id from `DescribeOrganization`, already read there).
- The heartbeat's AI trail section.
- `docs/ai-guard.md` (what isn't covered, reading limits), `CHANGELOG.md`.
