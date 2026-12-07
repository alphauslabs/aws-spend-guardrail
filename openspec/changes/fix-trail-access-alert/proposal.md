# Proposal

## Why

When the guard can't read the organization trail because access is denied, its "trail stalled" alert puts the raw error in the middle of a sentence. The raw error is every refused file's full AWS SDK error, each with its object key, request id, host id, and role ARN, joined one after another. On 2026-12-03 one such alert carried two of these, about 1,800 characters, inside parentheses. The person reading it during an incident has to dig out the three facts that matter: what was refused, on which bucket or key, and why. It also breaks the alert rules from fix-alert-wording, which put error text on a last line of its own.

## What Changes

- When the trail can't be read because of an access error, the stalled-trail alert says in plain sentences what was refused and what to check:
  - the action (`s3:GetObject`, `s3:ListBucket`, or `kms:Decrypt`), the bucket or KMS key, and the guard's role;
  - how many trail files were refused in that run;
  - why, when AWS says: no resource-based policy allows it (check the bucket or key policy, and the bucket's Object Ownership), an explicit deny, or no identity-based policy allows it (check the stack's `TrailBucket` and `TrailKmsKeyArn`);
  - a pointer to "Enabling it" in `docs/ai-guard.md`.
- One refused file's error follows on a last `Error: ` line, not every file's.
- An access error AWS doesn't explain in this form (no action or resource in the message) still gets the plain-sentence alert, with the first error on the `Error: ` line.
- The `trail_stalled` event records the same short cause, plus the first error and the count of refused files, in place of the joined errors.
- The stall caused by no new file for 30 minutes is unchanged.

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `activity-guard`: the stalled-trail alert for an access error says what was refused, why, and what to check, with one error on its last line.

## Impact

- `internal/activity/engine.go` (`trackStall`), a new parser of S3 and KMS access errors in `internal/activity`, and their tests.
- `docs/ai-guard.md` ("When the trail stops") and `CHANGELOG.md`.
- The `trail_stalled` event's `cause` field becomes a short sentence, with new `error` and `files` fields. Nothing reads `cause` today: neither the console nor the learning agent.
- A patch release.
