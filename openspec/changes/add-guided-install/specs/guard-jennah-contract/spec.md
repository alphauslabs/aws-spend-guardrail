# Spec Delta

## MODIFIED Requirements

### Requirement: The guard holds two credentials
The guard SHALL use two Jennah credentials, stored in the payer account, either in secrets the operator created or in secrets the stack created from an install code. The reader SHALL be able to read the config dataset and create, read and cancel approvals, and nothing else. The writer SHALL be able to write the inbox dataset, and nothing else. Neither SHALL be able to write the config dataset. A guard whose stack publishes prices SHALL also hold a price publisher credential, able to read and write the prices dataset and nothing else.

#### Scenario: A stolen writer cannot loosen
- **WHEN** someone uses the guard's writer credential to write a config version
- **THEN** Jennah refuses the write

#### Scenario: A stolen reader cannot loosen
- **WHEN** someone uses the guard's reader credential to write a config version or decide an approval
- **THEN** Jennah refuses both

#### Scenario: A stolen publisher cannot loosen
- **WHEN** someone uses the price publisher credential to write a config version, write the inbox, or decide an approval
- **THEN** Jennah refuses each

#### Scenario: Keys from an install code
- **WHEN** a stack is created with an install code
- **THEN** the guard holds the same two credentials, with the same reach, read from the secrets the stack created
