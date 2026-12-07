# Tasks

## 1. First-run coverage

- [ ] 1.1 Add `FirstReport` to the state, set by `checkInstall` on a new install; after `evaluate`, when it's set and a config is in force, read the exclusions and run `coverage` and `mantleCoverage`, then clear it; `Daily` clears it too (D1).
- [ ] 1.2 Tests: an empty first config with 5 member accounts writes 5 `unprotected_account` events and one alert in the first run; an excluded OU's accounts aren't reported; the next daily run reports none again; a restart with state writes none; a first run with no valid version keeps the flag, and the run that applies one reports.

## 2. SCP readiness

- [ ] 2.1 Add `awsx.SCPsEnabled` (`ListRoots`, root policy types) beside `CheckSCPSlots`, with tests for enabled, disabled, and a refused call.
- [ ] 2.2 Keep `OrgReadiness` in the state, checked on the first report, in `Daily`, and when the applied version's scope targets change; AccessDenied gives `checked: false` with the update hint (D2). Tests: enabled, disabled, a full target, a target already carrying a freeze, a refused call, and no Organizations call on an ordinary run.
- [ ] 2.3 Add `org` to the heartbeat snapshot (D3). Tests: a change in readiness writes a heartbeat; an unchanged result doesn't; a guard with no check yet has no `org`.

## 3. Template

- [ ] 3.1 Grant the guard role `organizations:ListRoots` and `organizations:ListPoliciesForTarget`; `TEMPLATE_REVISION` 12, `MinTemplateRevision` unchanged (D4). `cfn-lint` and the template tests pass.

## 4. Docs and release

- [ ] 4.1 `docs/operating.md`: the first report and the heartbeat's `org` section. `docs/install.md`: the two permissions. `CHANGELOG.md`: the upgrade step (stack update to revision 12), and the two read-only permissions under Security-relevant. No em dashes, serial comma.
- [ ] 4.2 Release checks (state fixture, rollback, changelog, pins, govulncheck); with the user's OK, release, deploy the package and template to the three payers, and confirm each payer's next heartbeat carries `org` with `checked: true`.
