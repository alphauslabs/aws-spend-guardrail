# Tasks

## 1. Config

- [x] 1.1 Add `excluded_ous` to `config.Document` and `config.Resolved` (sorted), to the validator in `config/schema.go` and to `config/schema.json` (the OU id definition, unique items), and the cross-field checks in `config/config.go`: no OU both excluded and an OU scope, no root id (D1). Verify with `config/schema_test.go` and `config/config_test.go` cases: a valid list, a malformed id, `r-...`, a duplicate, and an OU both excluded and scoped, each with the problem's field path.
- [x] 1.2 Classify OU exclusion changes in `config.Diff` as notices with target `ou:<id>` and field `excluded`, in both directions, with their own sentence; carry `excluded_ous` from the desired version in `Stricter`, since exclusions apply at once; and include it in the equality check that decides whether a version changed anything (D5). Verify with `config/diff_test.go`: adding and removing an OU are notices, raise no approval, and a version changing only `excluded_ous` is not a no-op.
- [x] 1.3 Document `excluded_ous` in `docs/config.md` (the field table, the invalid-document list, and the change-classification table) and add an example to `config/examples` if the examples cover `excluded_accounts`. Verify `guardrail validate` accepts the example and `guardrail schema` prints the field.

## 2. The guard

- [x] 2.1 Build the per-pass exclusion set (D2, D3, D4): the payer account, `ExcludedAccounts`, and each excluded OU's members through `Org.AccountsInOU`, minus account scopes; an OU that Organizations reports as not found contributes nothing and is returned as stale; any other error fails the build. Verify with unit tests against the fake `Org`: membership at depth, an account scope inside an excluded OU stays out of the set, a not-found OU is returned as stale, and a throttling error fails.
- [x] 2.2 Use the set in `coverage`, `mantleCoverage`, `ultrafastUnseen`, and `correctAIMonth`, built once in the daily pass in `internal/guard/freeze.go` and once in the account-event coverage path; when building it fails, skip those checks for the run and return the error. Report a stale excluded OU once through `reportOnce` as `stale_scope` with `ou_id` and the `what` text, with a local alert (D4). Verify with `internal/guard/coverage_test.go` and the mantle, ultrafast, and correction tests: a new account in an excluded OU is not reported; moved out, it is; a deleted excluded OU is reported once and its former members are reported; a throttled read reports nothing new and the next run does.
- [x] 2.3 Add `excluded_ous` to the heartbeat next to `excluded` (D6). Verify with the heartbeat test that the field lists the configured OUs and that the state fixture test still passes unchanged.
- [x] 2.4 Update `docs/operating.md` ("Accounts nobody protects" and the heartbeat field list) for OU exclusion and the stale excluded OU report. Verify the text matches the scenarios in `specs/account-coverage/spec.md`.

## 3. The CLI

- [x] 3.1 In `guardrail preflight`, build the same set from the checked document and leave its accounts out of the metrics-link check (D7). Verify with a preflight test using a fake Organizations client: an unlinked account in an excluded OU is not listed as missing.

## 4. Release

- [x] 4.1 Run `go vet ./...`, `go test ./...`, and the release gates (changelog check, action pins, govulncheck); add the CHANGELOG entry with its **Upgrade** note (update every guard of a payer org before publishing `excluded_ous`; roll back by removing the field first) and **Security-relevant** section (none: no IAM, policy, or approval-parameter change). Verify all pass.

## Workflow follow-up

- Release and deploy to the payer orgs, then, with the user's OK, move the Savings-Plans-only accounts into an OU, exclude it, and remove them from `excluded_accounts`.
- Archive the change after release.
