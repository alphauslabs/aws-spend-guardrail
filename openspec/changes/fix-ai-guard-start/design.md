# Design

## Context

`guard/main.go` builds the AI guard's fast path once, when the function's instance starts (`newApp`): `fastPath` calls `s3:GetBucketLocation` on the trail bucket from a us-east-1 client, reads the organization id, and loads the release prices. On an error it alerts "guardrail: AI guard not started" and leaves `a.g.Fast` nil until the next instance. `cmd/guardrail/main.go` (`preflightAI`) finds the region the same way.

Observed on 2026-12-03 with a payer org whose trail writes to a bucket in its security account in ap-northeast-1, with a bucket policy granting the guard's role `s3:ListBucket`, `s3:GetBucketLocation`, and `s3:GetObject`:

- The guard's role was refused `GetBucketLocation` at three starts (03:03, 03:17, 03:22 UTC).
- The policy simulator, given the role's policies and the bucket policy, allowed it.
- A throwaway role with the same grants was refused at us-east-1 and got `ap-northeast-1` at ap-northeast-1.
- `HeadBucket` at us-east-1, refused with 403, still returned `x-amz-bucket-region: ap-northeast-1`.

The S3 SDK in use (`service/s3` v1.114.10) exposes the header as `HeadBucketOutput.BucketRegion` on success; on an error it is in the HTTP response of the returned `*awshttp.ResponseError`.

## Goals / Non-Goals

**Goals:**
- The AI guard starts with a trail bucket in any account and region that grants listing and reading the trail's files.
- A failed start recovers within a minute of its cause going away, with one alert for the failure and one for the recovery.

**Non-Goals:**
- Retrying the budget guard's start, which has no comparable one-time step.
- A template change. The role keeps `s3:GetBucketLocation`; nothing reads it after this change, and removing it would need a template revision for no benefit.

## Decisions

### D1. The region from `HeadBucket`'s header

A new `awsx.BucketRegion(ctx, api, bucket)` calls `HeadBucket` with a us-east-1 client. On success it returns `BucketRegion`. On an error that carries an HTTP response with an `X-Amz-Bucket-Region` header (301, 400, or 403), it returns that header. A 404 returns an error saying the bucket doesn't exist. Any other error is returned as is. `fastPath` and `preflightAI` both use it.

Alternative: call `GetBucketLocation` at each region until one answers. That's many calls and still needs the permission. Another: a `TrailBucketRegion` stack parameter. That's more for the person installing to get right, and a template change.

### D2. A failed start is retried on each trail run

The app keeps the AI guard's settings (policy id, environment) and, while `a.g.Fast` is nil, calls the same start function at the beginning of each `trail` run, the per-minute schedule. A start that succeeds sets `a.g.Fast`, and the run goes on as usual. A failed start returns right away, leaving the trail run a no-op, as today.

A failed start costs a `HeadBucket` and a `DescribeOrganization` call a minute, which is free.

### D3. One alert per failure, across instances

The start's alert state is kept in the guard's state table as meta `ai_start`: whether it is failing, since when, and the last error. On a failure, the guard alerts only if the meta isn't already failing, then records it. On a success after a failure, it alerts "guardrail: AI guard started" with how long it was off, and clears the meta. A first start that succeeds alerts nothing. The meta survives new instances, so a lasting failure across cold starts alerts once, where today each new instance alerts again.

If the state table can't be read, the guard alerts as today (once per instance) rather than staying silent.

## Risks / Trade-offs

- [A bucket that exists only in a region the partition doesn't serve] -> `HeadBucket` returns 301 with the header, which D1 handles.
- [A permanently wrong `TrailBucket`] -> One alert, then silence until fixed, where today a new alert comes with each new instance. The heartbeat already shows the AI guard as off, which the auditor can flag.

## Migration Plan

Release; deploy the package (no template change). In the payer org that hit this, the AI guard starts on the first trail run after the deploy. The `ai_start` meta starts empty, so a guard that is failing at deploy alerts once more.
