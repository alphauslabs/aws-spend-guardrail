# Spec Delta

## MODIFIED Requirements

### Requirement: Raising the budget lifts a freeze
When an applied config raises a frozen scope's ceiling so that actual cost is below the new threshold, the guard SHALL detach the scope's freeze policy and record a `lift` event. Raising a ceiling is a loosening and SHALL take effect only as `guard-config` allows. When the guard checks a raise and finds actual cost at or above the new threshold, it SHALL settle that raise by recording the new threshold on the freeze, and only a later, higher threshold SHALL lead to another check.

#### Scenario: An approved raise lifts the freeze
- **WHEN** a frozen scope at 46000 USD actual cost has its ceiling raised from 50000 to 60000 USD with a 90% threshold, and the raise is applied
- **THEN** the freeze policy is detached from the scope's target and a `lift` event is recorded

#### Scenario: A raise that is still too low keeps the freeze
- **WHEN** the same scope's ceiling is raised to 51000 USD with a 90% threshold
- **THEN** the freeze stays attached, because actual cost is still above the new threshold

#### Scenario: A settled raise doesn't lift later
- **WHEN** a raise to a 45900 USD threshold was checked and settled while actual cost was 46000 USD, and actual cost later reads lower, for example after a credit
- **THEN** the freeze stays attached until a later raise sets a threshold above 45900 USD and that raise's check finds actual cost below it

### Requirement: A new period lifts a freeze only when configured
Each scope SHALL have a month-end setting, `auto_lift` or `stay_frozen`, defaulting to `stay_frozen`. At the start of a new budget period, a frozen scope with `auto_lift` SHALL be lifted and a `lift` event recorded. A scope with `stay_frozen` SHALL remain frozen until its ceiling is raised by a config applied during the new period, or later. A threshold already in force before the new period began SHALL NOT lift a `stay_frozen` freeze in the new period, whatever the new period's spend.

#### Scenario: Auto lift at the new month
- **WHEN** a new month starts and a frozen scope has `auto_lift`
- **THEN** the freeze policy is detached and a `lift` event with reason `period_start` is recorded

#### Scenario: Stay frozen at the new month
- **WHEN** a new month starts and a frozen scope has `stay_frozen`
- **THEN** the freeze policy stays attached

#### Scenario: A raise from the previous month doesn't lift at the new month
- **WHEN** a `stay_frozen` scope froze at a 7.00 USD threshold, its ceiling was raised to a 7.20 USD threshold during the same month while spend stayed at 17.57 USD, and the new month's spend so far is 0.19 USD
- **THEN** the freeze stays in force in the new month, and no `lift` event is recorded

#### Scenario: A raise in the new month lifts
- **WHEN** a `stay_frozen` scope is frozen into a new month, and a config applied during the new month raises its threshold above the new month's spend
- **THEN** the freeze is lifted and a `lift` event with reason `budget_raised` is recorded
