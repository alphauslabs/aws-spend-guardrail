# Tasks

## 1. The guard

- [x] 1.1 Hold deployment alerts in `internal/guard/deployment.go` (D1, D3): on a mismatch with no alert yet, record a first-sighting key (`seen:` plus the alert key) in the `deployment` kind if absent; alert, mark the alert key, and clear the first-sighting key when the first sighting is at least 10 minutes old. Keep an in-memory flag while a mismatch waits. Verify with `internal/guard/deployment_test.go`: a first check sends nothing; a check 9 minutes later sends nothing; one at 10 minutes sends one alert; later checks send no repeat; a new pair starts its own hold; the template check behaves the same.
- [x] 1.2 Call the held check at the start of each invocation in `guard/main.go` (D2), doing nothing when no mismatch is waiting. Verify with a test that an instance with no mismatch reads no state on invocation, and that a held mismatch alerts on the first invocation at or after 10 minutes.
- [x] 1.3 Update `docs/upgrade.md` (the paragraph on the template and label alerts) to say each is sent once the mismatch has lasted 10 minutes, so a run during a stack update doesn't alert.

## 2. Release

- [x] 2.1 Run `go vet ./...`, `go test ./...`, and the release gates (changelog check, action pins, govulncheck); add the CHANGELOG entry (a patch release: Fixed; Upgrade: update the package; Security-relevant: none). Verify all pass.

## Workflow follow-up

- Release v0.4.1 and deploy to the payer orgs, then archive the change.
