# Design

## Context

`CheckDeployment` runs once per function instance, at cold start (`guard/main.go`, after `SetCodeHash`). It compares the stack's `TEMPLATE_REVISION` with `MinTemplateRevision`, and the stack's `GUARD_VERSION` with the version built into the code. On a mismatch it alerts at once, keyed in the `reported` store under kind `deployment` (`template:<have><<need>`, `label:<stack>!=<code>`), so each pair alerts once.

During a stack update, CloudFormation updates the function's configuration before its code. On one payer org, an instance started 2 seconds after the configuration change and 4 seconds before the code change, read label v0.4.0 with code v0.3.2, and alerted. The same happened on an earlier upgrade. Lambda routes invocations to the new code once the update completes, so the instance that saw the mismatch is not invoked again.

## Goals / Non-Goals

**Goals:**
- No deployment alert from the seconds between the configuration and code changes of one stack update.
- A real mismatch still alerts, at most a few minutes after the hold ends.

**Non-Goals:**
- Changing the heartbeat. It still records `stack_guard_version` and `template_revision_needed` whenever an instance sees a mismatch; a heartbeat from an instance in the update window is accurate for that instance and is replaced by the next one.
- Making the deploy order of CloudFormation or Lambda different.

## Decisions

### D1. Hold each mismatch for 10 minutes, keyed by its pair

On a mismatch, the guard reads the `deployment` kind from the `reported` store. If the pair's alert key is there, it does nothing (as today). Otherwise, if a first-sighting key (`seen:` plus the alert key) is absent, it writes it with the current time and sends nothing. If it is present and at least 10 minutes old, it sends the alert, marks the alert key, and clears the first-sighting key.

Keying by the pair means a later pair (the next release) starts its own hold, and a stale first sighting from an update window never counts toward another mismatch. Using the existing `reported` store needs no new state shape.

10 minutes is far longer than the update window (seconds) and short next to how long a forgotten label matters.

Alternative: compare the code hash Lambda reports (read at cold start) with the running code's own hash. Rejected: the running code doesn't know its package's hash, only Lambda's view of it, which in the window may already be the new package.

### D2. Check a held mismatch on every invocation

`CheckDeployment` is kept for cold start. A new method, called at the start of each invocation, re-runs the check only when this instance saw a mismatch that hasn't been alerted yet (an in-memory flag set by the cold-start check). An instance with no mismatch does no extra work and no state reads. An instance with a held mismatch reads the `reported` store once per invocation until it alerts, which at the guard's invocation rate (about once a minute) is a few reads.

Without this, a real stale label would wait for the next cold start, which can be hours.

### D3. The same hold for the template check

The template check uses the same hold. The configuration-then-code order makes a false label alert likely; a template alert in the window needs the reverse order, but holding it too costs nothing and keeps one rule for both.

## Risks / Trade-offs

- [A real mismatch is alerted 10 minutes later than today] -> The guard keeps running either way, and the heartbeat records the mismatch at once.
- [State is unreadable when the hold ends] -> As today, the guard alerts on a later invocation rather than guessing.
- [A first-sighting key is left behind by an update window] -> It names one pair, which the next release doesn't repeat; it is a few bytes in the `reported` partition.

## Migration Plan

Release as a patch; update the package. No template, parameter, or config change. Rollback: install the previous package; leftover first-sighting keys are ignored by it.
