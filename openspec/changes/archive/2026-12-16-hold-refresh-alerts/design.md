# Design

## Context

`trackRefresh` runs on every pull, every 5 minutes. It keeps `failing_since` and `last_failure_alert` in the guard's stored state, and alerted as soon as `failing_since` was set.

## Goals / Non-Goals

**Goals:**
- No alert for a gap of one or two runs.
- A real outage is still alerted, about 10 minutes in.

**Non-Goals:**
- Holding the shared-prices, mantle, or prompt-cache read alerts. They have their own status and haven't been seen to flap.
- Retrying a failed read within a run. A deploy can outlast any retry that fits in one.

## Decisions

### D1. Hold on the stored start time, rounded to the minute

A failure is held while `failing_since` is set and `last_failure_alert` is zero. The elapsed time is rounded to the minute before it is compared with 10 minutes: runs drift by up to a few seconds, and the two runs on 2026-12-16 were 4 minutes 59.6 seconds apart, so a strict comparison would often wait for the run at 15 minutes.

### D2. Reminders count from the start of the failure

The first alert sets `last_failure_alert` to `failing_since`, so reminders stay at 6 and 12 hours into the outage instead of moving by the hold.

### D3. Only an unreachable Jennah is held

The same alert reports failures that don't pass by themselves: an expired key, a key without access, or a loosening whose approval Jennah can't hold. Someone has to act on those, often right after publishing a version, so they alert at once, even during a hold. Held errors are gRPC `Unavailable` and `DeadlineExceeded`, and a context deadline.

## Risks / Trade-offs

- [A real Jennah outage is alerted 10 minutes later] -> The last valid config stays in force.
- [Reads that fail for one or two runs, again and again, are never alerted] -> Config still refreshes between them.

## Migration Plan

Release as a patch; update the package. State written by the previous release reads the same. Rollback: the previous release sends a "still not refreshed" alert for a failure that was being held.
