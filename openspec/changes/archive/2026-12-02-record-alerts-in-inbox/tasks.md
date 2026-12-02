# Tasks

## 1. Guard

- [x] 1.1 Add the optional `Record` hook to `awsx.Alerts`, called after publishing with the final subject and message and the publish error (design D1). Verify with tests: the recorded text has account names and the prefix, the subject is the trimmed one, a publish failure is recorded with its error and still returned, and no hook means no change.
- [x] 1.2 Add `schema.KindAlert` and a guard method that emits it through the event sink with the event id and detail of design D2, logging (not returning) its own failure (D3). Verify with tests: one event per send, distinct ids for two identical alerts sent at different times, `delivered` false with the error when publishing failed.
- [x] 1.3 Wire the hook in `guard/main.go` for the guard function, so the guard's alerts, the AI guard engine's alerts, and the startup alert are all recorded. Verify with a test of the AI engine's alert path reaching the hook, and by reading `main.go`.

## 2. Docs and build

- [x] 2.1 Document in `docs/operating.md` that alerts are recorded as `alert` events, how to read them with `jnh`, and that CloudWatch alarm emails aren't; add a CHANGELOG entry under Unreleased. Verify with the changelog check against a draft version and the docs style.
- [x] 2.2 Run `go vet ./...` and `go test ./...`; verify all pass.

## 3. Live check (e2e, with the user's OK)

- [x] 3.1 Deploy this build to e2e and confirm an `alert` event in the inbox matches the next alert email word for word (for example the next price publish summary, or an alert recipient change). Done 2026-12-02 with v0.2.24: a stack GuardVersion label briefly set to `v0.2.24-alert-check` produced the alert `[339712710400] guardrail: stack GuardVersion label is stale` at 11:12:05 UTC, recorded as an `alert` event marked delivered; the user confirmed the email matches. The label was set back to v0.2.24.

## Workflow follow-up

- Release with the next guard version when the user asks, then archive.
- The learning agent's version 1 reviews these events (see the design page's "Learning agent, version 1" section, "Alert review").
