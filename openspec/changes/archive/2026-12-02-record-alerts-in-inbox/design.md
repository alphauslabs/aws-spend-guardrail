# Design

## Context

Alerts reach people through `awsx.Alerts.Alert` (`internal/awsx/aws.go`): it adds organization account names to the subject and body, prefixes the subject with the payer account, trims the subject to SNS's limit, and publishes to the alert topic. The guard's `alert` helper (38 call sites), the AI guard's engine (wired to the same helper in `internal/guard/fast.go`), and the startup alert in `guard/main.go` all end there. Inbox events go through `EventSink.Emit`, the SQS outbox, which survives Jennah being down and writes each event id at most once.

## Goals / Non-Goals

**Goals:**
- The inbox holds exactly the text each person received, so a reviewer (a person or the agent) needs no mailbox access.
- No alert is delayed, dropped, or changed by recording it.

**Non-Goals:**
- Recording CloudWatch alarm notifications, which never pass through the guard's code.

## Decisions

### D1. Record in the sender, after rendering

`awsx.Alerts` gains an optional `Record func(ctx, subject, message string, sendErr error)`, called after publishing with the final subject and message (names added, prefix added, subject trimmed) and the publish error, if any. Recording at the call sites instead would miss the rendering and need three wirings; recording in the sender covers every path and stores what was actually sent.

### D2. Through the outbox, as an `alert` event

`guard/main.go` sets `Record` to a guard method that emits an event of the new kind `schema.KindAlert`, with detail `{subject, message, delivered, error}`, through the guard's `EventSink`. The event id is `alert:<send time in Unix nanoseconds>:<first 8 hex of SHA-256 of subject and message>`, unique per send, so a reminder repeated hours later is its own event and a retry of one send isn't. The event has no scope and no config version.

Alternative: a separate `alerts` table. An event of its own kind fits the inbox's existing reader patterns, retention, and delivery, and needs no setup step.

### D3. Never on the alert's path

The publish happens first and its result is returned as before. `Record` runs afterwards and its own failure (the outbox send) is logged, never returned, so callers that act on an alert's error see exactly what they saw before.

## Risks / Trade-offs

- [Alert text goes to Jennah] -> The same facts already go there as events (account ids and names, amounts, versions). The heartbeat already carries account names.
- [An alert storm] -> Alerts are deduplicated at their sources (each condition alerts once, reminders at most every few hours), so recording adds at most a few events a day in normal operation.
- [CloudWatch alarm emails aren't recorded] -> Documented. Their conditions show in the guard's own events and heartbeat.

## Migration Plan

A normal guard release; no template, IAM, or table change. Older guards simply don't write `alert` events.
