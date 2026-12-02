# Spec Delta

## MODIFIED Requirements

### Requirement: The inbox holds the daily cost extract
The inbox dataset SHALL declare an `account_daily_costs` table keyed by account, then day, breakdown, and value, so that writes for many accounts spread across the table instead of all landing at its end. It SHALL be written only by the guard's writer key and read with its reader key. Its layout SHALL be versioned in this repo like the other tables, and `guardrail setup` SHALL add it to an existing inbox without changing the inbox's other tables or rows. A `daily_costs` table left in an inbox by an earlier release SHALL be left as it is and no longer written.

#### Scenario: Setup on an existing inbox adds the table
- **WHEN** `guardrail setup` runs for a payer org whose inbox predates the table
- **THEN** the inbox gains `account_daily_costs`, and its `events` table and rows are unchanged

#### Scenario: The writer key's reach is unchanged
- **WHEN** a guard writes `account_daily_costs` rows
- **THEN** it uses the writer key, which still reaches only the payer org's inbox dataset

#### Scenario: The table's key leads with the account
- **WHEN** the table is declared
- **THEN** its primary key is account id, day, breakdown, and value, in that order

#### Scenario: An inbox with the earlier table
- **WHEN** `guardrail setup` runs for a payer org whose inbox has the earlier `daily_costs` table
- **THEN** `daily_costs` and its rows are unchanged, and the guard writes only `account_daily_costs`
