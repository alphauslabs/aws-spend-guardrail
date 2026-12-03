# Tasks

## 1. Reader

- [x] 1.1 Have `ReadNew` note the run's start on a wall clock (injectable for tests) and stop taking files after `ReadBudget` (40 seconds) as well as `MaxFilesPerTick` (D1). Verify with a test on a fake bucket whose reads take time: a run stops at the budget, commits only what it read, and the next run continues with no file read twice or skipped.
- [x] 1.2 List due prefixes and fetch the run's chosen files with up to `ReadParallel` (8) requests in flight, keeping the fair order and processing results in order (D2). Verify with tests: the same records and position as sequential reading, at most 8 requests at once, and a fetch failure retried next run.
- [x] 1.3 Skip the management account's prefixes (D3): the fast path passes `MasterAccountId` from `DescribeOrganization`, discovery leaves it out, and a saved prefix of it is dropped. Verify with a test: its files are never fetched, and a member's are.
- [x] 1.4 Record the unread count when a run stops at a limit, and show it as `ai.trail.backlog` in the heartbeat, outside the change digest (D4). Verify with reader and heartbeat tests.

## 2. Docs and build

- [x] 2.1 Update `docs/ai-guard.md` (the management account's AI calls aren't counted; how a backlog is read and shown) and the CHANGELOG under Unreleased. Verify with the changelog check against a draft version.
- [x] 2.2 Write the state fixture for the release, run `go vet ./...` and `go test ./...`, and verify all pass.

## 3. Live check

- [x] 3.1 Release and deploy to the three payer orgs. In the payer org where the AI guard was turned off, turn it back on, and confirm runs finish within a minute, the backlog in the heartbeat drains, and `pull` runs aren't delayed.
