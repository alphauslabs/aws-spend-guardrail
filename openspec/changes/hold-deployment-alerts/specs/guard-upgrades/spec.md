## MODIFIED Requirements

### Requirement: The guard reports a stack template older than its code
The guard SHALL know the lowest template revision its code needs. On a stack whose template has a lower revision, it SHALL keep running, send one alert, once the mismatch has lasted 10 minutes, naming both revisions and that the stack must be updated with the release's template, and record both revisions in its heartbeat until the stack is updated.

#### Scenario: Only the package was updated
- **WHEN** a stack's function package is replaced with a release that needs template revision 3, and the stack still has revision 2
- **THEN** one alert, 10 minutes after the guard first sees it, says the template is older than the code needs, the heartbeat records revisions 2 and 3, and freezes and pulls continue

### Requirement: The guard reports a version label that doesn't match its code
When the stack's `GuardVersion` parameter differs from the release version built into the running code, the guard SHALL record both in its heartbeat and send one alert, once the mismatch has lasted 10 minutes, and SHALL report the built-in version as its version.

#### Scenario: A forgotten parameter
- **WHEN** a stack runs the v0.2.0 package with `GuardVersion` still set to v0.1.0
- **THEN** the heartbeat reports guard version v0.2.0 and stack label v0.1.0, and one alert, 10 minutes after the guard first sees it, says the label is stale

## ADDED Requirements

### Requirement: Deployment alerts wait for the mismatch to persist
The guard SHALL send a template-revision or version-label alert only when a check at least 10 minutes after it first saw that mismatch still sees the same one, from the same function instance or a later one. While a mismatch is waiting, the guard SHALL check it on every invocation. A mismatch seen only during a stack update SHALL NOT be alerted.

#### Scenario: A run during a stack update
- **WHEN** a stack update changes `GuardVersion` from v0.1.0 to v0.2.0 a few seconds before the code, and a run in between starts with label v0.2.0 and code v0.1.0
- **THEN** no alert is sent, and once the update completes no later check sees that mismatch

#### Scenario: A label that stays stale
- **WHEN** a stack runs the v0.2.0 package with `GuardVersion` set to v0.1.0, and the guard first sees it at 10:00
- **THEN** no alert is sent before 10:10, and the first invocation at or after 10:10 sends one alert that the label is stale

#### Scenario: Seen again after a fresh start
- **WHEN** a function instance first sees a stale label, is replaced, and a new instance starts 30 minutes later with the same label and code
- **THEN** the new instance sends the alert on its first check, since the mismatch was first seen more than 10 minutes earlier
