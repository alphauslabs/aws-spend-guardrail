# Proposal

## Why

The guard alerts on the first failed config read from Jennah. On 2026-12-16 at 05:47 UTC, one read failed 41 seconds after a Jennah release was published, most likely while its deploy restarted the service. The next read, 5 minutes later, worked. The operator got an alert and a recovery alert for a gap that changed nothing: the last valid config stays in force while Jennah can't be reached.

## What Changes

- When Jennah can't be reached or doesn't answer in time, the guard sends the "config not refreshed" alert only once that has lasted 10 minutes: on the third failed 5-minute run in a row. The alert says since when.
- Any other failure, such as an expired key or an approval count Jennah doesn't support, is still alerted at once.
- A failure that ends sooner sends neither an alert nor a recovery alert.
- Reminders still come every 6 hours, counted from when the failure started.
- A patch release (bug fix only).

## Capabilities

### New Capabilities

None.

### Modified Capabilities
- `guard-config`: when Jennah is unreachable, the outage alert is sent once that has lasted 10 minutes, not on the first failed pull.

## Impact

- `internal/guard/pull.go` (`trackRefresh`), `internal/jennah/jennah.go` (`IsUnreachable`), their tests, and the CHANGELOG.
- State: the same two fields. `last_failure_alert` stays zero while a failure is held.
- No IAM, template, parameter, or config schema change.
