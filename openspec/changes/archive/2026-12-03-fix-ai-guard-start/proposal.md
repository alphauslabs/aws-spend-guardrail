# Proposal

## Why

Turning on the AI guard in a payer org on 2026-12-03 failed twice over. Its organization trail writes to a bucket in a member account (the organization's security account) in ap-northeast-1, and the guard runs in us-east-1.

1. The guard finds the trail bucket's region with `s3:GetBucketLocation` from a us-east-1 client (`guard/main.go`, `fastPath`). S3 refuses that call to a principal from another account at the us-east-1 endpoint ("no resource-based policy allows the s3:GetBucketLocation action"), even with a bucket policy that allows it. A throwaway role with the same identity policy and bucket policy grant got the same refusal at us-east-1, and the bucket's region at ap-northeast-1. `guardrail preflight --ai` finds the region the same way and fails the same way. So the AI guard can't start with any trail bucket that is in another account and another region, a common layout for a log archive account.
2. When the AI guard fails to start, the guard alerts and tries again only at the function's next cold start. Lambda kept the same instance for over 15 minutes, and can keep one for hours, so a brief failure at start (an API throttle, IAM still propagating a new permission right after a stack update) leaves the AI guard off until someone forces a restart.

## What Changes

- **The bucket's region from `HeadBucket`.** The guard and `guardrail preflight --ai` read the trail bucket's region from `HeadBucket`, whose response names the region (`x-amz-bucket-region`) whether or not the call is allowed. Checked on 2026-12-03: the refused call at us-east-1 returned 403 with `x-amz-bucket-region: ap-northeast-1`. A bucket that doesn't exist still fails, with a clear error.
- **A failed start is retried.** While the AI guard isn't started, every scheduled trail run tries to start it again. It alerts once when it first fails, not again at each new instance or retry, and once when it starts after a failure.
- **Docs.** `docs/aws-facts.md` records the S3 behavior; `docs/ai-guard.md` drops `s3:GetBucketLocation` from what a log archive account's bucket policy must grant, which `HeadBucket` doesn't need for the region.

No template change: the guard's role keeps `s3:GetBucketLocation` (harmless), and `HeadBucket` needs no permission for the region header.

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `activity-guard`: the guard finds the trail bucket's region in any account and region, and retries a failed start.

## Impact

- `guard/main.go` (`fastPath` and the app's start of the AI guard), `cmd/guardrail/main.go` (preflight), a shared region lookup in `internal/awsx`.
- An alert state kept in the guard's state table so the start-failure alert is sent once across instances.
- `docs/aws-facts.md`, `docs/ai-guard.md`, `CHANGELOG.md`.
- Live check in the second payer org, whose AI guard is off until this ships.
