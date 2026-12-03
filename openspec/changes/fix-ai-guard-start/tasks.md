# Tasks

## 1. Bucket region

- [x] 1.1 Add `awsx.BucketRegion` (D1): `HeadBucket` from a us-east-1 client, the region from `BucketRegion` on success or from the `X-Amz-Bucket-Region` header of an error's HTTP response, and a "doesn't exist" error on 404. Verify with tests on a fake HeadBucket: success, 403 with the header, 301 with the header, 404, and an error with no response.
- [x] 1.2 Use it in `fastPath` (`guard/main.go`) and `preflightAI` (`cmd/guardrail/main.go`) in place of `GetBucketLocation`. Verify with `go vet` and the existing guard and CLI tests.

## 2. Retried start

- [x] 2.1 Move the AI guard's start out of `newApp` into a function the app calls at start and, while `a.g.Fast` is nil, at the beginning of each `trail` run (D2). Verify with a test: a start that fails once then succeeds leaves `Fast` set after the second trail run.
- [x] 2.2 Keep the start's alert state in meta `ai_start` (D3): alert on the first failure only, alert "guardrail: AI guard started" on a success after a failure, nothing on a first success; fall back to alerting once per instance if the meta can't be read. Verify with tests: two failing instances alert once; recovery alerts once with the time it was off; alert bodies pass `alerttext.Check`.

## 3. Docs and build

- [x] 3.1 Add the S3 behavior to `docs/aws-facts.md`; in `docs/ai-guard.md`, drop `s3:GetBucketLocation` from the log archive bucket policy example and say the region is found without it; add the CHANGELOG entry under Unreleased. Verify with the changelog check against a draft version.
- [x] 3.2 Write the state fixture for the release, run `go vet ./...` and `go test ./...`, and verify all pass.

## 4. Live check

- [ ] 4.1 Release and deploy to the three payer orgs. In the payer org that hit this, confirm the AI guard starts on the first trail run (heartbeat shows the trail read, one "started" alert), and that `guardrail preflight --ai` with that trail bucket finds the region.
