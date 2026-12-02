# Proposal

## Why

The guard's local alerts (the emails from its SNS alert topic) are the main way people learn what it did, and they exist only in mailboxes. Many have a matching inbox event, but several don't: reconcile and config-refresh failures, key expiry warnings, the cost extract falling behind, unpriced models, a trail that stalled, and the wording of the price publish summary. The planned learning agent's version 1 reviews what the guard does and says, and checks each claim against its source, the way a person checked the 2026-12-02 price publish email (a new model whose flex price equals its standard price, which matched the AWS Price List). For that, Jennah has to hold exactly what each alert said and when it was sent.

## What Changes

- **Every alert the guard's code sends is also recorded in the inbox** as an `alert` event, carrying the subject and message exactly as emailed (with account names and the payer prefix), and whether SNS accepted it. One hook in the alert sender covers every path: the guard, the AI guard's engine, and the startup alert.
- **Recording never holds up or blocks an alert.** The email goes first. The event goes through the existing outbox, so it survives Jennah being unreachable. A failure to queue it is logged, and the alert still counts as sent.
- **Alerts SNS refused are recorded too,** marked as not delivered, so a reviewer can see what people missed.
- **Known limit:** the two CloudWatch alarms (the guard error alarm and the outbox dead-letter alarm) email from CloudWatch directly, not through the guard's code, and aren't recorded. The guard's own events and heartbeat already show the conditions behind them.

Non-goals: the agent's review of the alerts (proposed with the agent's version 1), recording who received each email, and changing any alert's wording.

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `guard-jennah-contract`: every local alert the guard's code sends is recorded as an inbox event.

## Impact

- **Guard:** a record hook on `awsx.Alerts`, wired in `guard/main.go` to the guard's event sink; an `alert` event kind in `schema`.
- **Volume:** alerts are rare by design (each condition alerts once, with reminders every few hours at most), so a few events a day at most.
- **Docs:** `docs/operating.md` (reading alerts from the inbox) and the CHANGELOG. No template, IAM, or table change.
