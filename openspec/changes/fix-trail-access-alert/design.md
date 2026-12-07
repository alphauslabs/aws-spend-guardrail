# Design

## Context

- `Engine.trackStall` (`internal/activity/engine.go`) raises the stall when no file arrived for `StallAfter` (30 minutes) or when `isAccessError(readErr)`: the error text contains `AccessDenied`, or `KMS` and `denied`. For an access error, the cause is `"the guard can't read the trail: " + readErr.Error()`, put in parentheses inside the alert's first sentence and recorded as the event's `cause`.
- `readErr` comes from the trail reader (`internal/activity/reader.go`): `errors.Join` of one `read <key>: <SDK error>` per refused file, plus any listing error.
- A denied S3 or KMS call through the AWS SDK reads like: `operation error S3: GetObject, https response error StatusCode: 403, RequestID: ..., HostID: ..., api error AccessDenied: User: arn:aws:sts::<acct>:assumed-role/<role>/<session> is not authorized to perform: s3:GetObject on resource: "arn:aws:s3:::<bucket>/<key>" because no resource-based policy allows the s3:GetObject action`. A KMS refusal names `kms:Decrypt` and the key ARN in the same form.
- `alerttext.Check` enforces the alert rules in tests: sentences first, any error text on a last `Error: ` line.

## Goals / Non-Goals

**Goals:**
- An on-call reader sees the action, the resource, the role, the count, the reason, and what to check, in sentences.
- One raw error, on the last line, for whoever needs the request id.

**Non-Goals:**
- Changing when the stall is raised or lifted.
- Diagnosing the policy itself (reading the bucket or key policy): the guard's role may not be allowed to, and the alert only points to it.
- Changing the stall for "no new file for 30 minutes".

## Decisions

### D1: Parse the denial from the error text

`accessDenial(err)` walks the joined errors (`errors.Join` gives `Unwrap() []error`) and, for each that is an access error, reads with regular expressions:
- the action: `is not authorized to perform: (\S+)`;
- the resource: `on resource: "?(arn:[^"\s]+)`, then the bucket (`arn:aws:s3:::<bucket>[/...]`) or the KMS key ARN;
- the role: the role name in `assumed-role/<role>/`;
- the reason: `because (no resource-based policy allows|an explicit deny|no identity-based policy allows)`.

It returns the first denial's fields, the count of refused trail files (the errors that start with `read `), and the first error. The SDK's typed errors (`smithy.APIError`) give only the code and message, which is where this text lives, so parsing the message is what's possible either way.

Alternative: map only on the error code. Rejected: `AccessDenied` alone doesn't say whether the bucket, the key, or the role is wrong, which is the one thing the reader needs.

### D2: The alert's wording

With a parsed denial:

> The guard can't read the organization trail, so AI spend is not being watched until it can; caps and totals are kept. S3 refused s3:GetObject on 2 trail files in bucket `<bucket>` to the guard's role `<role>`, because no bucket policy statement allows it. Check the bucket policy and that the bucket's Object Ownership is Bucket owner enforced (see "Enabling it" in docs/ai-guard.md).
>
> Error: read `<key>`: `<SDK error>`

The service word follows the action (`s3:` is S3, `kms:` is KMS), and the resource phrase follows the resource (bucket or key). The check sentence follows the reason: key policy for a KMS refusal with no resource-based policy; "a service control policy, the bucket or key policy, or a VPC endpoint policy denies it" for an explicit deny; "the guard's role isn't allowed it: check the stack's TrailBucket and TrailKmsKeyArn" for no identity-based policy. With no reason given, the sentence says only what was refused, and the check is the bucket and key policies.

Without a parsed denial (an access error in another form), the alert is the first sentence plus "Access to the trail's files was denied." and the `Error: ` line.

The subject stays "guardrail: trail stalled", so filters and the resume alert pair as before.

### D3: The event

`trail_stalled` keeps `cause` and `last_file`. `cause` becomes the short sentence ("S3 refused s3:GetObject on 2 trail files in bucket X to role Y, because no bucket policy statement allows it."). New fields: `error` (the first error) and `files` (the count). Nothing reads `cause` today.

## Risks / Trade-offs

- [AWS changes the message's form] The parse fails, and the alert falls back to D2's general form with the error on its last line, which is still within the alert rules. Tests pin the current form from the 2026-12-03 alert.
- [The first error isn't representative] Different files could be refused for different reasons. The count covers every refused file; the alert describes the first one, which is the common case of one policy change.
