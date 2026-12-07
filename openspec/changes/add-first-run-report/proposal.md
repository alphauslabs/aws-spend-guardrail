# Proposal

## Why

A new install says nothing about the organization until the daily run at 00:15 UTC. An MSP that installs in the morning waits most of a day to learn which accounts no scope covers. Nothing tells them whether service control policies are enabled on the root, or whether a scope's target has no free SCP slot, until a freeze fails to attach. `guardrail preflight` checks the SCP slots, but only when someone runs it from a terminal before installing.

This is the part of add-guided-install that helps every install today, through the CLI or the console. It needs no hosted bucket and no Jennah change, so it was split out of that change to ship now.

## What Changes

- **First-run coverage.** A new install runs the coverage check, and the check for accounts that don't share usage metrics, in its first run that applies a config version, as the daily run does, with the same exclusions. Its `unprotected_account` events and alert arrive within minutes of the stack being created. A restart with its state intact doesn't count as a new install.
- **SCP readiness in the heartbeat.** The heartbeat gains an `org` section: whether service control policies are enabled on the root, and which scope targets have no free SCP slot for their freeze policy. It's checked on the first run, at the daily run, and in a run that applies a version changing the set of scope targets, and kept in the state, so it costs a few Organizations calls a day. A failed check says so (`checked: false`) and claims nothing else.
- **Permissions and template.** The guard's main role gains `organizations:ListRoots` (today only the AI guard's policy has it) and `organizations:ListPoliciesForTarget`, both read-only. That's template revision 12. An older template still works: the guard reports the check as not done until the stack is updated.

Not in this change: the install code, the hosted release files, and `install-link --hosted`, which stay in add-guided-install until Jennah's guided setup can use them.

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `account-coverage`: a new install checks coverage, and usage-metrics sharing, on its first run.
- `guard-jennah-contract`: the heartbeat reports whether SCPs are enabled and which scope targets have no free SCP slot.

## Impact

- `internal/guard`: a first-report flag set by `checkInstall` and acted on after the first apply (`install.go`, `pull.go`, `coverage.go`); SCP readiness kept in the state and added to the heartbeat snapshot (`heartbeat.go`, a new `org.go`).
- `internal/awsx`: a root-policy-type check beside `CheckSCPSlots`.
- `guard/template.yaml`: the two permissions on the guard role, template revision 12.
- `docs/operating.md` (the first report and the `org` section), `docs/install.md` (the permissions), `CHANGELOG.md` (an upgrade step for the template, and a security-relevant entry for the two read-only permissions).
- The console and the learning agent can read the `org` section later; neither needs to for this change.
