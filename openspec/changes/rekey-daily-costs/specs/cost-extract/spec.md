# Spec Delta

## MODIFIED Requirements

### Requirement: The extract is off unless the stack turns it on
The guard SHALL extract costs only when the stack parameter `ExportDailyCosts` is `true`. It SHALL default to `false`. No setting in the config document SHALL turn the extract on.

#### Scenario: A stack without the parameter extracts nothing
- **WHEN** a guard runs on a stack whose `ExportDailyCosts` is `false` or unset
- **THEN** it makes no Cost Explorer request for the extract and writes no `account_daily_costs` rows

#### Scenario: Turning it off stops new rows
- **WHEN** `ExportDailyCosts` is changed from `true` to `false`
- **THEN** the guard writes no further rows, and rows already written stay until their retention ends

### Requirement: Extracted rows are kept for 400 days
The `account_daily_costs` table SHALL declare a retention of 400 days on the row's day, the same period as inbox events.

#### Scenario: An old row expires
- **WHEN** a row's day is more than 400 days in the past
- **THEN** Jennah removes it, typically within three more days
