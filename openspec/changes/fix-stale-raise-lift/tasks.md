# Tasks

## 1. Guard

- [x] 1.1 Add `SettleFrozen(ctx, target, thresholdUSD)` to the state store (interface, DynamoDB implementation in `internal/awsx`, and the test fake). Verify with a state test that it updates only `threshold_usd` of an existing freeze record and is a no-op for a target with no freeze.
- [x] 1.2 Add `AppliedAt` to `State`, set whenever `AppliedVersion` changes (design D2). Verify with tests that applying a version sets it, that a tightening-only pending version doesn't, and that state without the field loads as zero.
- [x] 1.3 In `liftRaised`, settle a raise that Cost Explorer shows isn't enough (D1; the budget's own figure only skips the read), and settle without a spend read a pre-period threshold for a `stay_frozen` freeze in a new period (D2). Verify with tests: the 2026-12-01 e2e case (frozen at 7.00, raised to 7.20 with spend 17.57, new period spend 0.19) keeps the freeze and records no lift; a raise applied in the new period with spend below it lifts; a settled raise isn't checked again until a higher threshold; a credit after settling doesn't lift; zero `AppliedAt` settles; `auto_lift` behavior is unchanged. Done: `internal/guard/stale_raise_test.go` and `TestRaiseCheckedOnceThenSettled` (replacing the hourly re-read test); the e2e-case, settled-raise, and zero-`AppliedAt` tests fail on the old `reconcile.go`.
- [x] 1.4 Run `carryPeriodResets` before `liftRaised` in `Reconcile` (D3). Verify with a test of the first reconcile of a new period: an AWS-reset `stay_frozen` freeze is attached again and not lifted.

## 2. Docs and build

- [x] 2.1 Update `docs/config.md` (`month_end`: a raise from an earlier period doesn't end a `stay_frozen` freeze; a raise applied in the new period does), and the new-period row of `docs/aws-facts.md` to confirmed: on 2026-12-01 at 14:34:38 UTC, the first December recalculation reset the guard's executed automatic action on 891376926337 and detached its policy within a second, while the executed manual action of `facts-tmp-manual` was not reset (still `EXECUTION_SUCCESS`, policy attached, after its budget recalculated for December at 01:11 UTC on 12-02). Add a CHANGELOG "Fixed" entry under Unreleased. Verify with the changelog check against a draft version and the docs style.
- [x] 2.2 Write the state fixture for the release, run `go vet ./...` and `go test ./...`, and verify all pass, including the previous fixture's load test.

## 3. Close the period-reset check

- [x] 3.1 Mark `fix-period-reset-unfreeze` task 3.1 done with what was observed: the reset happened, but the freeze was lifted by the raise check (this change's cause) instead of carried; point to this change. Verify with `openspec list` showing it complete.

## Workflow follow-up

- Release as the next guard version when the user asks, and deploy to e2e.
- Archive `fix-period-reset-unfreeze`, then this change.
- After asking the user, clean up the `facts-tmp` resources (budget, SCP, OU, role, topic).
- At the next period start with a `stay_frozen` freeze in e2e, confirm a `freeze_carried` event and no lift.
