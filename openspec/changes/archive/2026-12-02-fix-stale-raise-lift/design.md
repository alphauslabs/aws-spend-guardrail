# Design

## Context

`liftRaised` (`internal/guard/reconcile.go`) runs in every reconcile, before `carryPeriodResets`. For each recorded freeze whose scope's current threshold is above the freeze's `ThresholdUSD`, it reads the scope's spend for the current budget period (skipping the read while the budget's own figure is already at or over the threshold, and reading Cost Explorer at most hourly), and lifts when spend is below the threshold. `Frozen.ThresholdUSD` is set when the freeze fires and never changes afterwards. `Frozen.PeriodStart` is the period the freeze fired in, and `inNewPeriod` tells whether a `stay_frozen` freeze's period has ended. `State` records the applied version but not when it was applied.

## Goals / Non-Goals

**Goals:**
- A raise is judged once against spend in the period it was applied in, and its result sticks.
- A `stay_frozen` freeze survives a new period unless a config applied during that period raises it.

**Non-Goals:**
- Changing how `auto_lift` freezes end (the daily run's period lift), or the carry itself.

## Decisions

### D1. Settle a raise that isn't enough

When `liftRaised` reads Cost Explorer and finds spend at or above the new threshold, it sets the freeze's `ThresholdUSD` to the new threshold through a new state-store method, `SettleFrozen(ctx, target, thresholdUSD)`. The check's guard condition (`threshold <= f.ThresholdUSD` means nothing to do) then skips the scope until a higher threshold is applied. Within a period, spend only rises apart from credits and refunds, so a raise that wasn't enough wouldn't become enough. Settling makes the credit case stricter (the freeze holds), which is the safe direction.

The budget's own figure at or over the threshold still skips the paid read, but doesn't settle: until AWS recalculates a new period's spend (on e2e, 14 hours into 2026-12-01), the figure is still the previous period's, and settling on it could wrongly settle a raise applied early in the new period. A raise left unsettled this way at the end of its period is settled by D2.

Alternative: keep the threshold and compare spend over the freeze's own period. That still lets a stale raise lift whenever it is checked late, and needs a period-bounded spend read for each check.

### D2. Settle a pre-period threshold at the new period

`State` gains `AppliedAt`, set whenever `AppliedVersion` changes. In `liftRaised`, for a freeze where `inNewPeriod` holds and the current threshold is above `f.ThresholdUSD`: if `AppliedAt` is before the scope's current period start (or is zero, as in state written by an older guard), the raise was decided in an earlier period, so the guard settles it (D1) without reading spend. Otherwise, the raise was applied in this period and is checked against this period's spend as usual.

This covers every raise that wasn't checked before its period ended. That includes the observed case, where the budget's own figure (17.57 USD against a 7.20 USD threshold) kept the November raise from ever being read, and a Cost Explorer outage in the last hour of a month.

### D3. Carry before the raise check

In `Reconcile`, `carryPeriodResets` moves before `liftRaised`. A carried freeze is attached again before any lift decision, so a lift, when one is right, detaches a policy that is in fact attached, and its event says so.

### D4. Events and alerts

Settling emits no event and sends no alert: the freeze's state doesn't change. The scope's next heartbeat shows the same freeze. A lift keeps reason `budget_raised` and its existing detail.

## Risks / Trade-offs

- [A raise applied just before midnight on the last day of the period] -> It is settled at the new period without a check (D2), so the freeze stays. The operator raises again, or lowers and raises, during the new period. This is stricter, which is the guard's rule when in doubt.
- [Older state has no `AppliedAt`] -> Treated as before the period start, so a `stay_frozen` freeze in a new period isn't lifted by a raise made before the upgrade. Any raise after the upgrade sets `AppliedAt`.

## Migration Plan

A normal guard release with a new state fixture. Upgrading a guard with a `stay_frozen` freeze whose raise is pending settles it at the next check. Rolling back to the previous release ignores `AppliedAt` and the settled threshold reads as the freeze's threshold, which the previous release handles.
