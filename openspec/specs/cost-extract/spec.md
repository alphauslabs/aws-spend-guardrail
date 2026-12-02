# cost-extract Specification

## Purpose
The opt-in daily export of a payer org's spend from Cost Explorer to its Jennah inbox, per account and day, as history for analysis such as the planned learning agent, without putting anything on the freeze path.

## Requirements

### Requirement: The extract is off unless the stack turns it on
The guard SHALL extract costs only when the stack parameter `ExportDailyCosts` is `true`. It SHALL default to `false`. No setting in the config document SHALL turn the extract on.

#### Scenario: A stack without the parameter extracts nothing
- **WHEN** a guard runs on a stack whose `ExportDailyCosts` is `false` or unset
- **THEN** it makes no Cost Explorer request for the extract and writes no `account_daily_costs` rows

#### Scenario: Turning it off stops new rows
- **WHEN** `ExportDailyCosts` is changed from `true` to `false`
- **THEN** the guard writes no further rows, and rows already written stay until their retention ends

### Requirement: Daily cost per account by service, region, and record type
When the extract is on, the guard SHALL write, for each day and each account in the organization with cost that day, the account's unblended and amortized cost in USD broken down by service, by region, and by record type, as Cost Explorer reports them for the payer account. Each row SHALL name the day, the account, the breakdown (`service`, `region`, or `record_type`), the value within it, and the two amounts.

#### Scenario: One day of an account
- **WHEN** an account spent on two services in one region on a day, with no credits
- **THEN** that day has two `service` rows, one `region` row, and one `record_type` row for the account, and each breakdown's amounts sum to the account's cost that day

#### Scenario: The payer account itself is included
- **WHEN** the payer account has cost on a day
- **THEN** it has rows like any other account

### Requirement: Recent days are re-extracted until they settle
Each daily run SHALL re-extract the last 14 complete days. In the first 5 days of a month it SHALL also re-extract every day of the previous month. A re-extracted day SHALL replace the day's earlier rows for the same breakdown and value, and SHALL NOT leave duplicates. Every row of a day SHALL carry the time that day was last extracted, the same for all its rows, so a value no longer reported for that day can be told apart by its older time.

#### Scenario: A late adjustment replaces the earlier figure
- **WHEN** Cost Explorer reports a different amount for a day that was already extracted
- **THEN** the next daily run's row for that day, account, breakdown, and value carries the new amount, and only one such row exists

### Requirement: A one-time backfill of up to 12 months
When the extract is first turned on, the guard SHALL backfill daily rows for up to the last 12 months, limited to what Cost Explorer still holds. The backfill SHALL proceed over successive runs with a cap on Cost Explorer requests per run, SHALL resume where it stopped, and SHALL stop once it reaches the start of its range.

#### Scenario: A backfill interrupted by an error resumes
- **WHEN** a backfill run fails after writing some months
- **THEN** the next run continues from the first month not fully written, without rewriting the months already done

### Requirement: Cost Explorer requests are bounded
The extract SHALL make at most 30 Cost Explorer requests on a daily run, and at most 10 on any other run, counting every page of a paged response. When a cap stops it, it SHALL continue on the next run. When neither a backfill nor a window cut short by a cap is unfinished, it SHALL make no Cost Explorer requests on runs other than the daily run.

#### Scenario: A large organization pages past the cap
- **WHEN** a daily extract needs more pages than the cap allows
- **THEN** the guard stops at the cap and finishes the remaining days on the next run

### Requirement: A failed extract never affects freezes
A failure to read Cost Explorer or to write to Jennah SHALL NOT delay or prevent budget reconciliation, freezes, lifts, drift checks, or alerts in the same run. The guard SHALL record the extract as incomplete and retry on the next run, and SHALL alert once if the extract has been behind for more than 3 days.

#### Scenario: Jennah is unreachable during the extract
- **WHEN** writing the extract's rows fails
- **THEN** the run's other work completes, the days not written are extracted again on the next run, and no day is lost

### Requirement: Extracted rows are kept for 400 days
The `account_daily_costs` table SHALL declare a retention of 400 days on the row's day, the same period as inbox events.

#### Scenario: An old row expires
- **WHEN** a row's day is more than 400 days in the past
- **THEN** Jennah removes it, typically within three more days
