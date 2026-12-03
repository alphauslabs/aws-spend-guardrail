# Tasks

## 0. Check the model

- [ ] 0.1 Confirm `gemini-4-neon` is callable on Vertex AI from the Alphaus project (global endpoint, thinking level high, a JSON schema response) and record its id, pricing, and limits in `docs/agent.md`. If it isn't available, record the model used instead (D5 risk).

## 1. Identity and setup

- [ ] 1.1 Add `guardrail agent-setup --msp <id>` (D2): spawn `guardrail-agent.<msp>`, mint its scoped key, and print it with the Secret Manager entry to create. Verify with a test against the Jennah fake: the key's datasets, agent, and subject selectors are exactly the MSP's.
- [ ] 1.2 Add the `agent/` program skeleton (D1): read the MSP list and keys, process MSPs one by one and payer orgs a few at a time, a `--dry-run` that creates no approvals, and the daily pass after 01:00 UTC. Verify with a test where one MSP's key fails and the other MSP is still processed.

## 2. Reading the record

- [ ] 2.1 Read a payer org's snapshot (D3): events after the cursor plus the look-back, config versions, latest heartbeats, and daily costs, with paging; keep and move the cursor in the payer org's memory only after its checks finish. Verify with tests: no event read twice or missed across runs, and a failed run redone from the same cursor.

## 3. Auditor

- [ ] 3.1 Add the event and heartbeat rules (D4): stay_frozen lift near a period start, stale `budget_raised` lift, missing `freeze_carried`, freeze with no event, no daily heartbeat for 26 hours, drift three days running, trail stalled or backlog growing, AI guard configured but not running, key expiry within 14 days, extract over two days behind. Verify each with a test built from a recorded case (the 2026-12-01 stale raise and the 2026-12-03 AI guard outage among them) and a quiet month with no findings.
- [ ] 3.2 Add the daily rules (D4): the payer account's Cost Explorer line against its 14-day median, and a guard over one minor release behind. Verify with tests.

## 4. Alert review

- [ ] 4.1 Add the model call (D5): Vertex AI, the job's service account, a JSON schema for kind, claims, and what looks unusual, the alert passed as data. Verify with a fake model client and a schema test.
- [ ] 4.2 Add the claim checkers (D5) and the verdict rules, including "not checked" as `explained`. Verify with tests from recorded alerts: the Ergo flex-price publish (`explained`), the 0.09 USD correction (`wrong`), a normal freeze (`fine`).

## 5. Reaching people

- [ ] 5.1 Create approvals for findings and `wrong` verdicts with the evidence (D6), key them, keep open keys in memory, close them when conditions clear, remember answers, and log every finding and verdict to the execution log. Verify with tests: a lasting condition asks once; a returning one asks again; `--dry-run` creates none.

## 6. Release and docs

- [ ] 6.1 Add the agent release workflow (D7): `agent-v*` tags build, push, and sign the container image. Verify with a dry run of the workflow on a branch.
- [ ] 6.2 Write `docs/agent.md` (what it checks and why, the thresholds, verdicts, costs, setup, the log-only week) and the CHANGELOG entry. Verify with the docs style check.
- [ ] 6.3 Run `go vet ./...` and `go test ./...`, and verify all pass.

## 7. Live check

- [ ] 7.1 With the user's OK: run `agent-setup` for `alphaus` and `e2e`, deploy the job to the Alphaus Google Cloud project, and run it with `--dry-run` for a week over the three payer orgs. Confirm it would have flagged the 2026-12-01 stale raise and the 2026-12-03 AI guard outage from the recorded events, and compare its verdicts on that week's alerts with a person's. Then turn on approvals.
