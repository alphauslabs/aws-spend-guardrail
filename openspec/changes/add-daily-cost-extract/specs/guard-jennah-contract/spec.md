# Spec Delta

## ADDED Requirements

### Requirement: The inbox holds the daily cost extract
The inbox dataset SHALL declare a `daily_costs` table keyed by day, account, breakdown, and value, written only by the guard's writer key and read with its reader key. Its layout SHALL be versioned in this repo like the other tables, and `guardrail setup` SHALL add it to an existing inbox without changing the inbox's other tables or rows.

#### Scenario: Setup on an existing inbox adds the table
- **WHEN** `guardrail setup` runs for a payer org whose inbox predates the table
- **THEN** the inbox gains `daily_costs`, and its `events` table and rows are unchanged

#### Scenario: The writer key's reach is unchanged
- **WHEN** a guard writes `daily_costs` rows
- **THEN** it uses the writer key, which still reaches only the payer org's inbox dataset

### Requirement: The heartbeat reports the extract's progress
When the extract is on, the heartbeat SHALL report the latest day fully extracted, the earliest day the backfill has reached, and whether the backfill is complete. When the extract is off, the heartbeat SHALL say so.

#### Scenario: A backfill in progress
- **WHEN** a guard is part way through its backfill
- **THEN** its heartbeat shows the earliest day written so far and that the backfill isn't complete
