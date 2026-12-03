# Design

## Context

`activity.Reader.ReadNew` lists every due prefix (`<account>/CloudTrail/<region>/`) one after another, then reads up to `MaxFilesPerTick` (400) files, shared fairly among prefixes (fair-trail-reading). The engine prices and stores the records, then calls `Reader.Commit`, which saves the position (`reader` meta). Nothing is saved if the run doesn't finish. The function has 256 MB, a 300-second timeout, and one concurrent execution for every task (`trail` every minute, `pull` every 5 minutes, `daily`, and the rest).

Measured on 2026-12-03 in a payer org whose trail bucket is in ap-northeast-1: 224 prefixes with files in the last 24 hours; 4,038 files and 690 MB in four hours, 620 MB from the management account, files up to 8.8 MB compressed; every run timed out, with up to 90 MB of memory used.

## Goals / Non-Goals

**Goals:**
- A run's reading ends in well under a minute and saves its progress, whatever the backlog.
- Listing hundreds of prefixes in a distant region takes seconds.
- Don't read what the guard can't act on.

**Non-Goals:**
- A larger function or a second function for reading. Bounding the run is enough, and keeps the template unchanged.
- Reading only Bedrock events from a file without downloading it (S3 Select is closed to new customers; byte-range reads don't help with gzip).

## Decisions

### D1. A time budget beside the file budget

`ReadNew` takes the run's start time and stops taking new files once 40 seconds have passed since it (`ReadBudget`), as well as after `MaxFilesPerTick`. A file already being fetched finishes. Everything after reading (pricing, storing usage, cutoffs, `Commit`) is unchanged, so the position saved is exactly the files read.

40 seconds leaves room in a one-minute schedule for storing usage and the other packs' work, so the next scheduled run isn't throttled by this one, and `pull` and `daily` aren't held up.

### D2. Bounded parallelism

Listing due prefixes and fetching a run's files each use up to 8 requests at a time (`ReadParallel`). The fair order of fair-trail-reading D2 is kept: the run decides which files to take, in order, then fetches them with up to 8 in flight, and processes results in that same order. When the time budget passes, no new fetch starts; fetches in flight finish and count.

Memory: 8 files of up to about 9 MB compressed (about 90 MB uncompressed) in flight would be too much for 256 MB if all were the largest. Records are parsed and the raw body dropped as each fetch completes, and the management account's files, where the largest come from, are skipped (D3). The concurrency stays at 8; if memory proves tight, it can drop without a design change.

### D3. Skip the management account

The fast path already reads the organization (`DescribeOrganization`) to build the trail's base path; it passes `MasterAccountId` to the reader, whose discovery leaves that account's prefixes out. A prefix already in saved state for the management account is dropped at the next discovery.

Trade-off: AI spend in the management account is no longer estimated, capped, or summarized. The guard couldn't cut it off anyway, and MSP management accounts are expected to run no workloads (the docs already say the management account can't be frozen).

### D4. Backlog in the heartbeat

When a run stops at a limit with files still listed and unread, the reader records how many, in the `stall` meta the heartbeat already reads; the heartbeat shows it as `ai.trail.backlog`. Like `last_file`, it is volatile and left out of the change digest, so it shows on every heartbeat without writing change heartbeats on its own.

## Risks / Trade-offs

- [A trail growing faster than 400 files or 40 seconds a minute] -> The backlog grows and shows in the heartbeat; cutoffs come later. With the management account skipped, the measured org writes about 12 files a minute.
- [Parallel fetches throttled by S3] -> Far below S3's per-prefix limits; a throttled fetch fails, isn't counted, and is retried next run, as today.

## Migration Plan

Release; deploy the package. Turn the AI guard back on in the payer org where it was turned off, and watch the backlog drain in the heartbeat.
