# Tasks

## 1. The guard

- [x] 1.1 Hold the alert in `trackRefresh` (`internal/guard/pull.go`) until the failure has lasted 10 minutes, rounded to the minute (D1), when Jennah is unreachable (D3), and count reminders from its start (D2). Verify in `internal/guard/pull_test.go`: failures at 0 and 5 minutes send nothing, nor does the recovery; the run at about 10 minutes alerts once, also when runs drift early and after a restart; a 13-hour outage still reminds at 6 and 12 hours; an expired key, missing access, or an unsupported approval count alerts on the first failure.
- [x] 1.2 Add the CHANGELOG entry (Fixed; Upgrade: update the package; Security-relevant: none).

## 2. Release

- [ ] 2.1 Run the release gates, release the patch, update the payer orgs' stacks, then archive the change.
