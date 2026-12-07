# activity-guard Specification

## Purpose

Cuts off fast-moving spend from the management account, within minutes, by reading the organization CloudTrail trail as it lands, pricing what each pack recognizes, keeping per-account totals, and attaching a pack's narrow deny policy. Shared by every pack; the AI pack is the first.

## Requirements

### Requirement: The guard reads the organization trail
When a pack is enabled, the guard SHALL read every new log file the organization trail writes to its bucket, from every account and region in the organization, without anything installed in member accounts. It SHALL read each file once, including after a restart, and SHALL work from a bucket in the management account or in another account that grants it read access, and with files encrypted by a KMS key the guard is allowed to decrypt with.

#### Scenario: A call in a member account
- **WHEN** a member account makes a Bedrock call and the trail writes the file holding it
- **THEN** the guard reads that record within about a minute of the file landing

#### Scenario: Encrypted files in a log archive account
- **WHEN** the trail's bucket and KMS key are in another account whose bucket and key policies grant the guard's role read and decrypt
- **THEN** the guard reads the files as it would from its own account

#### Scenario: Access is lost
- **WHEN** the key policy stops allowing the guard to decrypt
- **THEN** within 30 minutes the stalled-trail alert names the access error

#### Scenario: A restart
- **WHEN** the guard's function restarts while files are arriving
- **THEN** no file is read twice and none is skipped

### Requirement: Totals are kept per account over rolling windows
The guard SHALL keep, for each account and pack, the estimated spend over the last hour, the current UTC day, and the current calendar month, and SHALL count a call at the time CloudTrail recorded it, not when the file was read.

#### Scenario: A late file
- **WHEN** a file holding calls from 10:58 lands at 11:03
- **THEN** those calls count toward the hour ending at 11:00 and later windows that include 10:58

### Requirement: A pack cuts off an account with its own deny policy
When a pack's cap is passed or one of its tripwires fires, the guard SHALL attach that pack's deny policy to the account in `enforce` mode, record the cutoff with its evidence, and alert locally. In `dry-run` mode it SHALL record and alert what it would have cut off, and attach nothing. The policy SHALL deny only what the pack covers. An account already cut off by the pack SHALL NOT be cut off again.

#### Scenario: A cap is passed in enforce mode
- **WHEN** an account's estimated hourly AI spend passes its hourly cap
- **THEN** the AI deny policy is attached to that account, a cutoff event records the cap, the total, and the top callers and models, and a local alert is sent

#### Scenario: Dry-run
- **WHEN** the same happens in dry-run mode
- **THEN** a would-cut-off event and an alert are recorded, and no policy is attached

### Requirement: A cutoff is lifted only by an approved loosening
A cutoff SHALL stay until a config version that lifts it, or raises the cap it passed, is approved and past the stack's delay. A lifted cutoff SHALL be detached and recorded. When a lift is approved but the account still breaks a cap or tripwire, the guard SHALL lift it and cut it off again only on a new breach, recording both.

#### Scenario: A lift is approved
- **WHEN** a version listing a cutoff under lifts is approved and the delay has passed
- **THEN** the deny policy is detached from the account and a lift event is recorded

### Requirement: The guard reports a stalled trail
When no new trail file has arrived for 30 minutes, the guard SHALL alert locally and record it, and SHALL alert again when files resume. Totals SHALL NOT be reset by a stall.

#### Scenario: The trail stops
- **WHEN** the trail is stopped or its bucket stops receiving files
- **THEN** within 30 minutes an alert says the trail is stalled, since when, and that AI spend is not being watched

### Requirement: A trail file counts once its spend is stored
The guard SHALL treat a trail file as read only once the spend of every priced call in it is stored. When storing fails, the guard SHALL read the same files again on the next run, SHALL alert locally once that AI spend is not being counted, and SHALL alert again when storing works. A call MAY be counted twice after a partial failure, but SHALL never be dropped.

#### Scenario: The state table refuses writes
- **WHEN** the guard reads a file of priced calls and can't store their spend
- **THEN** it alerts once that AI spend is not counted, keeps reading that file on every run, and once storing works counts the calls, checks caps against them, and alerts that spend is counted again

### Requirement: The fast path never waits on Jennah
Reading the trail, keeping totals, and cutting off SHALL work while Jennah is unreachable, on the last valid config. Events SHALL reach the inbox when Jennah returns.

#### Scenario: Jennah is down during a breach
- **WHEN** an account passes its cap while Jennah is unreachable
- **THEN** the account is cut off on time and the cutoff event arrives in the inbox after Jennah returns

### Requirement: The guard reads mantle usage from shared metrics
When a pack is enabled and the stack lists mantle regions, the guard SHALL read, once a minute in each listed region, the `bedrock-mantle` input and output tokens and inference counts per account and model that member accounts share with the payer account through a CloudWatch cross-account observability sink. It SHALL count each usage at the minute of its datapoint, and nothing SHALL be installed in member accounts beyond the link.

#### Scenario: A mantle call in a member account
- **WHEN** a linked member account makes a Chat Completions call on the `bedrock-mantle` endpoint in a listed region
- **THEN** within about two minutes the guard counts its tokens toward that account's totals, at the minute of the call

#### Scenario: No mantle regions listed
- **WHEN** the stack lists no mantle regions
- **THEN** the guard reads no metrics, and the trail is read as before

### Requirement: A minute's mantle usage counts once
The guard SHALL count each account, model, and minute's tokens and calls once. When a datapoint grows after the guard read it, the guard SHALL count only the growth. It SHALL keep what it has counted until usage is stored, as for trail files, and SHALL stop revisiting a minute 15 minutes after it.

#### Scenario: A datapoint grows
- **WHEN** the guard reads 12 input tokens for a minute, and a later read of the same minute shows 30
- **THEN** 18 more tokens are counted, and the minute's total is 30

#### Scenario: Usage can't be stored
- **WHEN** the guard reads mantle usage and can't store it
- **THEN** it reads the same minutes again on the next run, and counts them once storing works

### Requirement: The guard reports mantle metrics it can't read
When the guard can't read a listed region's mantle metrics, it SHALL alert locally once that mantle spend in that region is not being watched, naming the error, and SHALL alert again when reading works. Totals SHALL NOT be reset.

#### Scenario: The sink is deleted
- **WHEN** the payer account's sink in a listed region is deleted
- **THEN** within a few minutes one alert says mantle spend in that region is not watched, and no further alert is sent until reading works again

### Requirement: Accounts not sharing mantle metrics are reported once
At least daily, for each listed region, the guard SHALL find the active member accounts not linked to the payer account's sink, and SHALL write a `mantle_unlinked` event and alert locally the first time it finds an account so. It SHALL NOT report the account again until it has been linked and then unlinked again.

#### Scenario: A new account without a link
- **WHEN** an account joins the organization and isn't linked to the sink in `us-east-1`, a listed region
- **THEN** the next daily check writes one `mantle_unlinked` event naming the account and region, and alerts once

### Requirement: A cutoff detached outside the guard is noticed
When a recorded cutoff's account no longer has the pack's deny policy attached, the guard SHALL, within a few minutes, record the cutoff as lifted with the reason "detached outside the guard", write a lift event and a drift event, alert once, and watch the account again, cutting it off again only on a new breach. When the pack's deny policy is attached to an account the guard has no cutoff for, the guard SHALL report it once a day with a drift event and an alert, and SHALL NOT detach it.

#### Scenario: An emergency lift by hand
- **WHEN** an administrator detaches the AI cutoff policy from account 730335604511, which the guard cut off at 15:08
- **THEN** within a few minutes the guard records that cutoff as lifted, detached outside the guard, writes a `cutoff_lifted` and a `drift` event, and alerts once

#### Scenario: Watched again
- **WHEN** the account later makes calls that pass its hourly cap
- **THEN** it is cut off again with a new cutoff id

#### Scenario: A policy attached by hand
- **WHEN** the AI cutoff policy is attached to an account the guard has no cutoff for
- **THEN** the daily run alerts once that the policy is attached without a cutoff, and leaves it attached

### Requirement: A backlog in one place doesn't delay the others
When the guard has more new trail files than it reads in one run, it SHALL share that run's reading among every account and region that has new files, so each reads some of its files on every run. No account or region SHALL wait for another's backlog to clear, and the order SHALL rotate so none is always read last.

#### Scenario: A busy account and an active one
- **WHEN** one account's region has 2,000 unread files and another active account writes a file
- **THEN** the other account's file is read within about a minute of landing, while the backlog is still being read

#### Scenario: An idle account bursts during a backlog
- **WHEN** an account with no files in the last 24 hours starts writing files while another account has a backlog
- **THEN** its first files are read at the next 10-minute rediscovery, and it is read every minute after that

#### Scenario: Many backlogs
- **WHEN** 40 account and region prefixes each have 100 unread files
- **THEN** each run reads about 10 files from each of them, and every file is read once within 10 runs

#### Scenario: More prefixes than the run reads
- **WHEN** more prefixes have new files than the run's file limit
- **THEN** each run reads one file from as many as the limit allows, starting after the last prefix the previous run read, so every prefix is reached within a few runs

### Requirement: The trail bucket's region is found from any account and region
The guard and `guardrail preflight --ai` SHALL find the trail bucket's region without needing permission to read it, so a bucket in another account and another region works once its policy grants listing and reading the trail's files. A bucket that doesn't exist SHALL be reported as such.

#### Scenario: A log archive bucket in another region
- **WHEN** the trail writes to a bucket in a member account in ap-northeast-1, whose policy grants the guard's role `s3:ListBucket` and `s3:GetObject`, and the guard runs in us-east-1
- **THEN** the guard reads the trail from ap-northeast-1

#### Scenario: A bucket that doesn't exist
- **WHEN** the stack's `TrailBucket` names a bucket that doesn't exist
- **THEN** the AI guard doesn't start, and its alert says the bucket doesn't exist

### Requirement: A failed start of the AI guard is retried
When the AI guard can't start, the guard SHALL try again on every scheduled trail run until it starts, without waiting for a new instance of its function. It SHALL alert once when the AI guard first fails to start, and not again while it keeps failing, across instances and retries. When it starts after a failure, it SHALL alert once that it started.

#### Scenario: A brief failure at start
- **WHEN** the AI guard fails to start because a permission is still propagating, and the next trail run a minute later succeeds
- **THEN** the AI guard watches spend from that run, and the guard has sent one "not started" alert and one "started" alert

#### Scenario: A lasting failure
- **WHEN** the AI guard fails to start on every run for a day, across several new instances
- **THEN** the guard has sent one "not started" alert

#### Scenario: A start that never failed
- **WHEN** the AI guard starts on the first try
- **THEN** no start alert is sent

### Requirement: A trail run reads for a bounded time
A trail run SHALL stop taking new files once it has read for 40 seconds or read 400 files, whichever comes first, and SHALL store the usage and save the reading position of the files it read, so the next run continues after them. A backlog of any size SHALL drain over successive runs, and no run SHALL hold the function past a minute because of reading.

#### Scenario: A large first backlog
- **WHEN** the trail holds 4,000 unread files totalling 690 MB in a bucket in another region
- **THEN** each run reads files for at most about 40 seconds and saves its position, and later runs continue where it stopped until the backlog is read

#### Scenario: A run cut short
- **WHEN** a run stops reading at its time limit
- **THEN** the files it read are counted once, and the rest are read by later runs

### Requirement: The management account's trail files are skipped
The guard SHALL NOT read the trail files of the organization's management account, since AWS doesn't apply SCPs to it and the guard can't cut it off.

#### Scenario: A busy management account
- **WHEN** the management account writes 150 MB of trail files an hour and a member account writes a file
- **THEN** the guard reads the member account's file and none of the management account's

### Requirement: A trail backlog is visible
When a run stops reading before it reads every new file, the heartbeat's trail section SHALL show how many files were waiting.

#### Scenario: A guard behind on the trail
- **WHEN** a run stops at its time limit with 1,200 files still unread
- **THEN** the next heartbeat shows a backlog of about 1,200 files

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
