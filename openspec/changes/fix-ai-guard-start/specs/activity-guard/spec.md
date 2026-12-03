# Spec Delta

## ADDED Requirements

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
