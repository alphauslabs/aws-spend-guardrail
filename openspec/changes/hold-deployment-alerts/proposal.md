# Proposal

## Why

The guard's deployment check sends a false "stack GuardVersion label is stale" alert during a normal stack update. CloudFormation changes the function's settings (including `GUARD_VERSION`) a few seconds before its code. A run that starts the function fresh in that window gets the new label with the old code, sees them differ, and alerts at once. This happened on two of the last six upgrades, and it tells the operator to set the label back to the old version, which is wrong.

## What Changes

- The guard no longer alerts on the first sighting of a deployment mismatch. It records when it first saw the mismatch and alerts only when a check at least 10 minutes later still sees the same mismatch. That check can come from the same function instance or a later one.
- While a mismatch is held, the guard checks it again on each invocation, not only when the function starts fresh, so a real stale label is still reported within minutes of the 10-minute hold ending.
- The hold applies to both deployment alerts (the label check and the template-revision check), since either could fire in the window between a settings change and a code change.
- The heartbeat is unchanged: it still records both values whenever they differ.
- A patch release (bug fix only).

## Capabilities

### New Capabilities

None.

### Modified Capabilities
- `guard-upgrades`: the template-revision and version-label alerts are sent only when the mismatch persists for 10 minutes, not on its first sighting.

## Impact

- `internal/guard/deployment.go` (the check and its hold) and the invocation path in `guard/main.go` (checking a held mismatch on each invocation).
- Tests in `internal/guard/deployment_test.go`.
- State: first sightings are recorded under the existing `reported` deployment kind; no new table, field, or layout change.
- `docs/upgrade.md` or `docs/operating.md` where the deployment alerts are described; CHANGELOG.
- No IAM, template, parameter, or config schema change.
