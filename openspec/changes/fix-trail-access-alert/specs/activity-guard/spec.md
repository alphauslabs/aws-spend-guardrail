## ADDED Requirements

### Requirement: A trail access alert says what was refused and what to check
When the guard can't read the trail because access is denied, the stalled-trail alert SHALL say, in sentences, which action was refused (such as `s3:GetObject`, `s3:ListBucket`, or `kms:Decrypt`), on which bucket or KMS key, to which role, and for how many trail files in that run. Where AWS gives the reason, the alert SHALL name it and say which policy or setting to check.

#### Scenario: The bucket policy stops allowing the guard
- **WHEN** two trail files are refused with "not authorized to perform: s3:GetObject ... because no resource-based policy allows the s3:GetObject action"
- **THEN** the alert says that S3 refused `s3:GetObject` on 2 trail files in the bucket to the guard's role, that no bucket policy statement allows it, and to check the bucket policy and the bucket's Object Ownership

#### Scenario: The key policy stops allowing decrypt
- **WHEN** reading trail files is refused with "not authorized to perform: kms:Decrypt on resource: arn:aws:kms:..."
- **THEN** the alert names `kms:Decrypt` and the key, and says to check the key policy

#### Scenario: An access error in another form
- **WHEN** a trail file is refused with an AccessDenied error that names no action or resource
- **THEN** the alert says the guard can't read the trail because access was denied

### Requirement: A trail access alert carries one raw error
The stalled-trail alert for an access error SHALL carry one refused file's error on its last line, starting with `Error: `, and no other raw error text. The `trail_stalled` event SHALL record the same short cause, the first error, and the count of refused files.

#### Scenario: Two files refused
- **WHEN** two trail files are refused in one run
- **THEN** the alert ends with one `Error: ` line holding the first file's error, the second file's error appears nowhere in it, and the event records the cause, that error, and 2 files
