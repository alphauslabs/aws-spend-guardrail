# Tasks

## 1. Parsing the denial

- [x] 1.1 Add `accessDenial(err)` in `internal/activity` (D1): walk joined errors; return the action, the bucket or key, the role, the reason, the count of refused trail files, and the first access error. Test it with the 2026-12-03 S3 error (two files, account ids and names replaced), a KMS `kms:Decrypt` refusal, an explicit deny, a no-identity-based-policy refusal, a listing refusal (`s3:ListBucket` on the bucket), and an `AccessDenied` with no action or resource.

## 2. The alert and the event

- [x] 2.1 In `trackStall`, build the access-error alert as D2 says: the sentences, the check by reason and service, the docs pointer, and one `Error: ` line; the general form when nothing parsed. Record `cause`, `error`, and `files` on `trail_stalled` (D3).
- [x] 2.2 Engine tests: the alert for an S3 denial, a KMS denial, and an unparsed one passes `alerttext.Check`, names the action and resource, carries one error line, and has no second file's error; the event has the short cause, the error, and the count. The 30-minute stall alert is unchanged.

## 3. Docs and release

- [x] 3.1 `docs/ai-guard.md` ("When the trail stops"): what the alert says for an access error and what to check. `CHANGELOG.md` under Unreleased. No em dashes, serial comma, no customer names or account ids.
- [ ] 3.2 Fixture test, changelogcheck, pincheck, and govulncheck; with the user's OK, release a patch and deploy it to the three payers.
