## ADDED Requirements

### Requirement: The heartbeat reports the organization's SCP readiness
Each heartbeat SHALL carry an `org` section saying whether service control policies are enabled on the organization's root, and listing each scope target that has no free SCP slot for its freeze policy. When the guard could not check, the section SHALL say so instead of guessing.

#### Scenario: SCPs disabled
- **WHEN** a guard is installed in an organization whose root does not have service control policies enabled
- **THEN** its first heartbeat's `org` section says SCPs are not enabled

#### Scenario: A full target
- **WHEN** a scope names an OU that already has 10 SCPs attached directly, none of them a freeze policy
- **THEN** the heartbeat's `org` section lists that OU as having no free slot

#### Scenario: The check could not run
- **WHEN** the guard's call to list the organization's roots is refused, as on a stack still at an older template
- **THEN** the `org` section says the check was not done and why, and no other field of the section claims a state

### Requirement: The guard checks SCP readiness on its first run and when scopes change
The guard SHALL check SCP readiness on a new install's first run, at the daily run, and in any run that applies a version changing the set of scope targets, and SHALL keep the result between runs. A change in the result SHALL count as a change of state for writing a heartbeat.

#### Scenario: SCPs turned on after install
- **WHEN** an organization's owner enables SCPs the day after the guard was installed
- **THEN** the next daily run's heartbeat says SCPs are enabled

#### Scenario: A new scope on a full target
- **WHEN** a version adds a scope whose target has no free SCP slot
- **THEN** the run that applies it writes a heartbeat listing that target

#### Scenario: Nothing changed
- **WHEN** the daily check finds the same readiness as the day before
- **THEN** it doesn't by itself write a heartbeat beyond the daily one
