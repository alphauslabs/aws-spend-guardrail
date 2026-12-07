# Design

## Context

- Coverage (`internal/guard/coverage.go`) and the usage-metrics sharing check (`mantleCoverage`, `internal/guard/mantle.go`) run in `Daily` (`freeze.go`) and, for coverage, on account events (`CheckCoverage`). Both need an applied config (`st.Effective`) and the exclusion set from `exclusionsFor`, which reads the excluded OUs; if that read fails, the checks wait for the next run.
- `checkInstall` (`install.go`) runs once, on a new install's first run that reaches Jennah (`st.InstallID` set, `st.InstallChecked` not), from `evaluate` in `pull.go`, before the latest version is applied.
- `awsx.CheckSCPSlots` (`internal/awsx/preflight.go`) counts SCPs attached directly to each scope target, against `MaxSCPsPerTarget` (10), and doesn't count a target already carrying a guardrail freeze policy as full. `guardrail preflight` uses it.
- `organizations:ListRoots` is granted today only in `AIGuardPolicy`, under the `AIGuard` condition. Nothing grants `organizations:ListPoliciesForTarget`.
- The heartbeat (`heartbeat.go`) is written daily and when the snapshot's digest changes; its snapshot holds `state_layout` 1, the guard and template versions, and the scopes and freezes. Added fields keep `state_layout` 1.
- The template is at revision 11 (`TEMPLATE_REVISION`, `MinTemplateRevision`).

## Goals / Non-Goals

**Goals:**
- A new install reports unprotected and non-sharing accounts within minutes, with the same exclusions as the daily run.
- Each heartbeat says whether SCPs are enabled and which scope targets are full, at the cost of a few Organizations calls a day.
- Existing stacks keep working on the new package before their template is updated.

**Non-Goals:**
- The install code, hosted files, and `install-link --hosted` (add-guided-install).
- Alerting on SCP readiness. The heartbeat carries it; an alert, a console view, or a learning-agent rule can come later.
- Turning SCPs on.

## Decisions

### D1: A first-report flag, acted on after the first apply

`checkInstall` sets `st.FirstReport` when it records a new install. After `evaluate` returns, the run checks the flag: if a config is in force (`st.Effective`), it reads the exclusions, runs `coverage` and `mantleCoverage` as `Daily` does, and clears the flag. If no version is in force yet (none published, or the first is invalid), or the exclusions can't be read, the flag stays and the next run tries again; the daily run clears it too, since it ran the same checks. A restart with state intact never sets it, because `checkInstall` has already run.

Alternative: run coverage on every run until something is reported. Rejected: the once-only reporting would hide whether the first check ran, and it calls Organizations every 5 minutes.

### D2: SCP readiness, kept in the state

The state gains `OrgReadiness`:

```
{ "checked": true, "scps_enabled": true, "full_targets": [ { "target": "ou-ab12-cd34ef56", "attached": 10 } ], "targets_key": "<sorted scope targets>", "at": "<time>" }
```

or `{ "checked": false, "error": "<short reason>", ... }` when a call fails.

- `scps_enabled` comes from a new `awsx.SCPsEnabled`: `ListRoots`, and whether the root's policy types include `SERVICE_CONTROL_POLICY` with status `ENABLED`.
- `full_targets` comes from `CheckSCPSlots` with the stack's two freeze policy names, listing the reports with `Full` set.
- The check runs when `FirstReport` is acted on, in `Daily`, and in a run that applies a version whose sorted scope targets differ from `targets_key`. Otherwise the stored result is reused, so the 5-minute runs make no Organizations calls.
- An AccessDenied on either call (a stack still at revision 11 without the AI guard) gives `checked: false` with the reason "the stack's template predates this check; update the stack". No alert: the template-revision mechanism already tells operators when an update is needed, and this check doesn't raise `MinTemplateRevision`.

### D3: The heartbeat's `org` section

The snapshot gains `org`: the stored result without `targets_key` and `at`, so the digest changes only when the readiness does. A section not yet checked is left out rather than shown as unknown, so a guard upgraded from the old package doesn't write a heartbeat until its first check.

### D4: Template revision 12

The guard role's Organizations statement gains `organizations:ListRoots` and `organizations:ListPoliciesForTarget`. `TEMPLATE_REVISION` becomes 12. `MinTemplateRevision` stays 11, per D2. The CHANGELOG upgrade step is a stack update with the new template.

## Risks / Trade-offs

- [Organizations rate limits] One `ListRoots` and one `ListPoliciesForTarget` per scope target, a few times a day. An organization with 100 targets makes about 100 calls per check, as `preflight` does, well within the limits.
- [First-run alert volume] An organization with many accounts and an empty first config gets one alert listing them all, as the daily run would send that night. That's the point of the first report; the list format already handles long lists.
- [Stale readiness between checks] A target filled by someone else during the day shows as free until the daily run. Acceptable: the freeze itself still alerts if attaching fails.
