# Spec Delta

## ADDED Requirements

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
