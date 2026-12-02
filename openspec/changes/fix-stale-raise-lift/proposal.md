# Proposal

## Why

A `stay_frozen` freeze was lifted at the start of a new month, which that setting exists to prevent. On e2e, account 891376926337 froze on 2026-11-13 at a 7.00 USD threshold. Its ceiling was later raised to a 7.20 USD threshold, which wasn't enough: November's spend stayed at 17.57 USD, so the freeze correctly held all month. On 2026-12-01 at 14:34 UTC, AWS Budgets ran its first December recalculation and reset the budget's automatic action, detaching the policy. At 14:37, the guard's raise check read December's spend so far (0.19 USD), found it below 7.20 USD, and lifted the freeze with reason `budget_raised`. The re-attach step for period resets runs after the raise check in the same run, so it found nothing left to carry.

Two faults combine. A raise that wasn't enough stays pending forever, so any later drop in measured spend, such as a new period, counts as that raise succeeding. And the raise check runs before the period-reset carry.

## What Changes

- **A raise that isn't enough is settled.** When the guard checks a raise and finds spend at or over the new threshold, it records the new threshold on the freeze. Only a later, higher threshold triggers another check.
- **A raise from before a new period doesn't lift at the new period.** At the first raise check of a `stay_frozen` freeze in a new budget period, a threshold already in force before the period began is settled without reading spend. A raise applied during the new period still lifts the freeze when the period's spend is below it, as the docs promise.
- **The guard records when the config in force was applied,** so it can tell the two apart. State written by older guards has no time, which is treated as "before the period began": the stricter reading.
- **The period-reset carry runs before the raise check** in each reconcile.
- **The AWS fact from `fix-period-reset-unfreeze` is recorded:** at the first recalculation of a new period, AWS reset an executed automatic action (detaching its policy), but not an executed manual one.

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `spend-freeze`: raising a budget lifts a freeze only through a raise not yet settled, and a raise from before a new period doesn't lift a `stay_frozen` freeze at the new period.

## Impact

- **Guard:** `liftRaised` and the reconcile order in `internal/guard/reconcile.go`; a settled-threshold update in the state store (`internal/awsx`); the applied time in `State`.
- **State:** one new field on `State`, written on every apply. Records from older guards read as before. New state fixture.
- **Docs:** `docs/config.md` (`month_end`), `docs/aws-facts.md` (the new-period row), and the CHANGELOG.
- No template or IAM change.
