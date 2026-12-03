# Proposal

## Why

The guard records everything it does in each payer org's Jennah inbox, but nothing reads that record to check it. Three problems in two days were found only because a person happened to read an email:

- On 2026-12-01 the guard lifted a `stay_frozen` freeze at the new month using a raise applied the month before (fixed in fix-stale-raise-lift). The config versions and the `lift` event held everything needed to see the rule was broken within minutes.
- On 2026-12-03 an alert said an account's AI spend was "counted mostly from the bill" after it rose from 0.03 to 0.09 USD (fixed with a 5 USD minimum). Any reader of the alert would have called it noise.
- On 2026-12-03 a payer org's AI guard was off for hours, first failing to start and then rereading the same trail files on every run (fixed in fix-ai-guard-start and bound-trail-reading). The heartbeat showed it; nobody was looking.

This is the first version of the learning agent the guard was always meant to have: an advisor that watches the guard's record, checks it, and tells people when something is off. It never acts on AWS and never changes config.

## What Changes

- **A new `agent` program in this repo**, run by Alphaus as one scheduled job for every MSP (hourly, plus a daily pass). For each MSP it uses that MSP's own Jennah agent and a key that reaches only `guardrail.<msp>.*`, the agent, and its memory scopes. Each payer org gets its own memory scope.
- **Auditor checks**: rules run against each payer org's config versions, events, heartbeats, and daily costs, that flag the guard breaking its own rules or going quiet:
  - lifts that don't add up (a `stay_frozen` freeze lifted around a period start; a `budget_raised` lift whose raise was applied in an earlier period);
  - missing events (a `stay_frozen` freeze with no `freeze_carried` after a new period; a freeze in the heartbeat with no `freeze` event; no daily heartbeat for over 26 hours);
  - guard health (repeated `drift`; a stalled trail or a trail backlog that keeps growing; the AI guard configured but not running; keys within 14 days of expiry; the cost extract falling behind; a release older than the latest);
  - the guard's own cost (the payer account's Cost Explorer line rising, the bug class that cost 53 USD in November).
- **Alert review**: every `alert` event is read by a model, which says what the alert claims and what looks off. The claim is then checked against its source by code (events, config, heartbeat, daily costs, the public AWS Price List), and the alert gets a verdict: fine, odd but explained, or wrong.
- **Telling people**: a finding or a "wrong" verdict goes to the MSP's approvers as a Jennah approval worded as a question ("is this intended?"), and to Alphaus. Findings and verdicts are written to the agent's execution log, and remembered, so the same thing isn't raised twice. Fixing anything stays with people.
- **Model**: Gemini on Vertex AI (`gemini-4-neon`, high thinking level), called from the job with its own Google Cloud identity; no API key is stored.

Not in this change: forecasts and proposed raises, questions about unusual spend, a working limit inside a band, and anything that freezes. Each is a later change on the same agent.

## Capabilities

### New Capabilities

- `learning-agent`: the agent's identity and reach per MSP, its schedule, the auditor checks, alert review, and how findings reach people.

### Modified Capabilities

None. The agent only reads what the guard already writes.

## Impact

- New: `agent/` (the program), `internal/audit` (checks), `internal/review` (alert review), a container build and its own release stream (`agent-v*` tags).
- `guardrail setup` gains a step that creates an MSP's Jennah agent and prints the key the agent job needs (or a new `guardrail agent-setup`).
- Docs: `docs/agent.md` (what it checks, what it costs, how to run it), `CHANGELOG.md`.
- Operations, outside this repo: a Cloud Run job and scheduler in an Alphaus Google Cloud project, Secret Manager entries for each MSP's key, and Vertex AI access for the job's service account.
