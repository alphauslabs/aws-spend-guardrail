# Spec Delta

## ADDED Requirements

### Requirement: One guard per payer account
A payer account SHALL hold at most one guard stack. Creating a second guard stack in a payer account that already has one SHALL fail, whatever its stack name or MSP id. The failure SHALL happen before the second stack's guard function exists, so the second stack never reads or changes budgets, freezes, or policies, including during its rollback. The failure SHALL leave the first stack and its budgets, freezes, and policies unchanged.

#### Scenario: A second stack with another MSP id is refused
- **WHEN** a payer account runs a guard stack for MSP id `a`, and a stack for MSP id `b` is created in the same account
- **THEN** the second stack's creation fails and rolls back, its guard function is never created or invoked, and the first guard's budgets and freezes are unchanged

#### Scenario: The refusal names what holds the payer
- **WHEN** a second stack is refused
- **THEN** the failure names the claim that already exists, and that claim shows the MSP id and stack name of the guard that holds the payer

#### Scenario: Updating the existing stack still works
- **WHEN** the one guard stack in a payer account is updated, including the first update after this requirement is introduced
- **THEN** the update succeeds, and the stack holds the claim afterwards

#### Scenario: Removing the stack frees the payer
- **WHEN** the one guard stack in a payer account is deleted
- **THEN** a new guard stack can be created in that account
