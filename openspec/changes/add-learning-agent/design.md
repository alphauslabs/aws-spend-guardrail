# Design

## Context

Each payer org's guard writes to two Jennah datasets: `guardrail.<msp>.<payer>.config` (config versions) and `.inbox` (tables `events`, with kinds such as `freeze`, `lift`, `drift`, `heartbeat`, `alert`, `cost_corrected`; and `account_daily_costs`). The heartbeat carries the guard's state: scopes and freezes, pending loosening, keys and their expiry, the cost extract's progress, the release, and the AI section (mode, cutoffs, trail last file, stalled, backlog). Every alert the guard emails is also an `alert` event with its subject and message (record-alerts-in-inbox).

The Jennah Go SDK in use (v0.81.0) covers what the agent needs: dataset queries with paging, agents (`Spawn`, `Agent`), memory (`Commit`, `Query`), execution logs (`Create`, `Recent`), and approvals (`Create`, `Get`, `List`). Jennah keys are scoped by permission and by three independent selectors: datasets, agents, and memory subjects.

Decided before this change: one agent per MSP with memory per payer org, run by Alphaus as one job (not one per payer, not one for everything); it runs on Cloud Run in an Alphaus Google Cloud project; alert review uses Gemini on Vertex AI.

## Goals / Non-Goals

**Goals:**
- Catch the guard breaking its own rules, or going quiet, within an hour of it showing in the record.
- Give every alert a verdict that rests on data.
- Tell the MSP's approvers and Alphaus once per problem, with the evidence.

**Non-Goals:**
- Acting: freezing, lifting, publishing config, or deciding approvals.
- Forecasts, raises, questions about unusual spend, the working limit: later changes on this agent.
- Hosting on Jennah's own workers (`add-hosted-run-workers`), a managed-agent catalog, or a consent flow.

## Decisions

### D1. One Cloud Run job, scheduled

The program `agent/` runs as a Cloud Run job, started hourly by Cloud Scheduler. The first run after 01:00 UTC also does the daily checks (D4). It reads a list of MSPs and, for each, the Secret Manager name of its key and its notification settings (D6), from one JSON document in Secret Manager. MSPs are processed one after another and payer orgs within an MSP in parallel, a few at a time; one MSP's failure doesn't stop the others.

### D2. Identity and reach per MSP

`guardrail agent-setup --msp <id>`, run by an operator, spawns the MSP's Jennah agent `guardrail-agent.<msp>` and mints its key: datasets `guardrail.<msp>.*` with `datastore.data:read`; agent `guardrail-agent.<msp>`; subjects `guardrail.<msp>.*`; and the permissions for memory, execution logs, and creating and reading approvals. The key goes into Secret Manager. Each payer org's memory lives under subject `guardrail.<msp>.<payer>`, so an MSP can erase one payer org's memory alone.

### D3. Where each check stopped

For each payer org, memory keeps a cursor: the newest event (`occurred_at`, then id) and config version the agent has checked. A run reads events after the cursor, plus a fixed look-back (the last 2 days of events and the last 30 daily cost rows) that some rules need as context, and moves the cursor only when that payer org's checks and reviews finished. A failed run is redone from the same cursor; findings are keyed (D6) so a redo raises nothing twice.

### D4. Auditor rules as code

Each rule is a Go function over a payer org's snapshot (events since the look-back, config versions, the latest heartbeats, daily costs) returning findings with a key, a title, the evidence (event ids, versions, values), and whether the condition still holds. The hourly rules are the event and heartbeat rules; the daily rules use `account_daily_costs` (the payer's own Cost Explorer line against its 14-day median) and the release check, which reads the latest `v*` release from GitHub's public API.

Rule thresholds (26 hours, three days, 14 days, two days) are constants in the rules, documented in `docs/agent.md`.

### D5. Alert review: the model reads, code checks

For each new `alert` event, the agent asks Gemini on Vertex AI (`gemini-4-neon`, thinking level high, global endpoint, the job's service account) to return, against a JSON schema, the alert's kind, its claims (accounts, scopes, amounts, models, prices, times), and what in it looks unusual. Code then checks each claim against its source:

| Claim | Checked against |
|---|---|
| A freeze, lift, carried freeze, or drift | events and config versions of that payer org |
| Spend, totals, or a correction | the event's detail and `account_daily_costs` |
| A price change or price oddity | the public AWS Price List offer files (no credentials) |
| Guard health (stalled trail, AI guard, keys) | heartbeats |

A claim that every check confirms gives `fine`; one confirmed but unusual gives `explained` with the reason; one contradicted, or an alert whose stakes are trivially small, gives `wrong`. A claim no code can check gives `explained` with "not checked" and the reason, never `fine`. Alert text is untrusted input to the model: it is passed as data, and the model's output is used only through the schema.

Cost: tens of alerts a day at a few thousand tokens each, at about $3 per million input and $15 per million output tokens (unconfirmed against Google's pricing page), comes to under $1 a day.

Alternative: rules only, no model. That covers the alert kinds known today, but each new alert kind would need a new rule before it gets any review.

### D6. Reaching people once

A finding or a `wrong` verdict becomes a Jennah approval in the MSP's enterprise, titled as a question, with the evidence in its context, sent to the MSP's notification approvers (from D1's settings; the guard's own approvers are stack parameters the agent can't read) and to Alphaus's operations address. Its two answers, "Expected" and "Not expected", are remembered in the payer org's memory; the agent does nothing with them in v1 beyond not asking again.

Each finding has a key (rule, subject, and when its condition started). Memory keeps open keys; a key raised before isn't raised again while open, and closes when the condition clears, so a later return is raised anew. Every finding and verdict, raised or not, is a step in the agent's execution log.

### D7. Its own release stream

The agent is released apart from the guard, with `agent-v*` tags: CI builds a container image, pushes it to the GitHub container registry, and signs it with Sigstore, as the guard's release does for its package. The guard's releases and numbering are unaffected.

## Risks / Trade-offs

- [`gemini-4-neon` not yet available to the project on Vertex AI] -> The first task checks it; if it isn't, review runs on the newest available Gemini model at high thinking until it is.
- [Approvers flooded by findings] -> One question per open finding, and rules tuned on the record of the three running payer orgs before going live.
- [A model misreading an alert] -> Verdicts rest on code checks; an unchecked claim is never `fine`.
- [The Price List offer files are large] -> Only the Bedrock offer for the alert's region is fetched, and cached for the run.

## Migration Plan

Run `guardrail agent-setup` for MSPs `alphaus` and `e2e`; deploy the job; run it in a log-only mode (no approvals created) for a week against the three payer orgs, compare its findings and verdicts with what a person concludes, then turn on approvals.
