## MODIFIED Requirements

### Requirement: The config can exclude accounts
A config document MAY list `excluded_accounts`, account ids the guard SHALL never report as unprotected, and `excluded_ous`, OU ids whose active member accounts, at any depth, SHALL count as excluded in the same way. OU membership SHALL be read from the organization whenever exclusion is checked, so an account moved into or out of an excluded OU is excluded, or not, from the next check on. An account SHALL NOT be both excluded and named as an account scope; an account named as an account scope SHALL stay protected, and not count as excluded, even when it is a member of an excluded OU. An OU SHALL NOT be both excluded and a scope, an excluded OU SHALL NOT be the organization root, and an OU SHALL NOT be listed twice. The payer account SHALL always count as excluded. Changing `excluded_accounts` or `excluded_ous` SHALL NOT need approval, since it changes no protection.

Wherever the guard leaves excluded accounts out (the unprotected-account report, the report of accounts not sharing usage metrics, the priced usage it reads from metrics, and the monthly correction of AI spend), it SHALL leave out the excluded OUs' member accounts too, and `guardrail preflight` SHALL do the same.

#### Scenario: An SSO account left out on purpose
- **WHEN** `excluded_accounts` contains the SSO account's id
- **THEN** the check never reports it

#### Scenario: Excluded and scoped at once
- **WHEN** a document lists an account in `excluded_accounts` and as an account scope
- **THEN** the document is invalid and the previous config stays applied

#### Scenario: Excluding does not need approval
- **WHEN** a version only adds an account to `excluded_accounts`, or an OU to `excluded_ous`
- **THEN** it applies on the next pull with no approval raised

#### Scenario: A new account in an excluded OU
- **WHEN** `excluded_ous` lists OU `ou-ab12-cd34ef56`, and account `555566667777` is created in an OU below it
- **THEN** the next check doesn't report the account as unprotected, or as not sharing usage metrics, and no config change is needed

#### Scenario: An account moved out of an excluded OU
- **WHEN** an account in an excluded OU, covered by no scope, is moved to the root
- **THEN** the next check reports it as unprotected

#### Scenario: A scoped account in an excluded OU
- **WHEN** account `222233334444` is an account scope and a member of an excluded OU
- **THEN** it keeps its budget and freeze, and the guard counts it as protected, not excluded

#### Scenario: An OU both excluded and a scope
- **WHEN** a document lists an OU in `excluded_ous` and as an OU scope
- **THEN** the document is invalid and the previous config stays applied

## ADDED Requirements

### Requirement: An excluded OU that is gone is reported once
When an OU in `excluded_ous` is not in the organization, the guard SHALL exclude nothing through it, SHALL report it once with a `stale_scope` event and a local alert saying an excluded OU is not in the organization, and SHALL go on checking every other account. It SHALL NOT report it again until the OU is removed from the config or returns.

#### Scenario: An excluded OU is deleted
- **WHEN** an OU in `excluded_ous` is deleted from the organization
- **THEN** the next check writes one `stale_scope` event naming it, publishes one local alert, and reports the accounts it used to exclude as unprotected if no scope covers them

### Requirement: A failed read of an excluded OU reports nothing new
A failure to read an excluded OU's members that is not the OU's absence SHALL NOT count as the OU being gone. The checks that leave excluded accounts out SHALL report nothing new on that run, and SHALL try again on the next.

#### Scenario: Organizations is throttled
- **WHEN** reading an excluded OU's members fails with a throttling error
- **THEN** that run reports no new unprotected accounts and no stale OU, and the next run checks again
