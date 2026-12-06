## MODIFIED Requirements

### Requirement: The heartbeat names the pending loosening and the accounts left out
Each heartbeat SHALL name the pending loosening, if any, with its version, approval id, and earliest apply time, and SHALL list the excluded accounts, the excluded OUs, and the accounts reported as unprotected.

#### Scenario: A pending loosening
- **WHEN** version 11 is waiting for approval `98319342`
- **THEN** the heartbeat names version 11, that approval id, and the earliest time it can apply

#### Scenario: Excluded OUs
- **WHEN** the config in force lists `ou-ab12-cd34ef56` in `excluded_ous`
- **THEN** each heartbeat lists that OU id among the excluded OUs, next to the excluded accounts
