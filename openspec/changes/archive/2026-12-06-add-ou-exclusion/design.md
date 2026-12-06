# Design

## Context

Exclusion today is a static list. `config.Resolved.Excluded(account)` answers from `ExcludedAccounts` and the payer account, with no AWS call, and four checks use it: `coverage` (unprotected accounts), `mantleCoverage` (accounts not sharing usage metrics), `ultrafastUnseen` (priced usage from metrics), and `correctAIMonth` (the monthly AI correction). All four run in the daily pass in `internal/guard/freeze.go`; `coverage` also runs alone when an account event arrives (`ReactToAccountEvents`). `guardrail preflight` uses the same method for its metrics-link check.

OU scopes already read membership at run time through `Org.AccountsInOU`, which walks the OU and the OUs below it and returns active accounts. The guard's role can already list accounts and OUs, so no IAM change is needed.

The config decoder refuses unknown fields, so a guard from before this change rejects a document that has `excluded_ous`.

## Goals / Non-Goals

**Goals:**
- One answer to "is this account excluded?" per pass, the same for every check in it.
- Membership read fresh each pass, with no state kept between runs.

**Non-Goals:**
- Changing what exclusion means. It still changes only what is reported and counted, never a budget, freeze, or cut-off.
- Name-based or tag-based exclusion.

## Decisions

### D1. `excluded_ous` in the document; membership is not part of `Resolved`

The document gains `excluded_ous` (OU ids). `Resolved` carries the list, sorted, but not its members: membership is organization state, not config, and resolving it at apply time would freeze it until the next version. Validation, which needs no AWS access, checks only the form: each id matches `ou-`, none repeats, none is also an OU scope, and none is the root (a root id matches the OU id pattern, as for OU scopes, so that it can be refused with a clear message).

Alternative: accept a root id to mean "exclude everything not scoped". Rejected: it would silence every new-account report, which is the check's whole purpose.

### D2. One exclusion set per pass

A new `exclusions` value is built once at the start of the daily pass, and once in the account-event path: the payer account, `ExcludedAccounts`, the members of each excluded OU, minus every account named as an account scope. The four checks take it instead of calling `Resolved.Excluded`. `Resolved.Excluded` stays for callers with no organization access and keeps its present meaning (listed accounts and the payer).

Building it once means one walk per excluded OU per pass (a few `ListAccountsForParent` and `ListOrganizationalUnitsForParent` calls each, well inside Organizations' rate limits), and all four checks agree even if an account moves during the pass.

Alternative: resolve membership inside each check. Rejected: four walks per pass, and checks in one pass could disagree.

### D3. An account scope wins over an excluded OU

An account named as an account scope is removed from the set (D2), so it keeps its budget and is counted as protected. This mirrors the existing rule that an account can't be both, without making a document invalid because of where an account sits today: validation can't see membership, and an account moved into an excluded OU shouldn't make the config fail.

An OU both scoped and excluded is invalid, since validation can see it. An excluded OU inside a scoped OU (or the reverse) is valid; coverage already counts the scoped OU's members as covered, so exclusion only changes the other three checks for them, as it does today for an excluded account covered by a scoped OU.

### D4. A missing OU versus a failed read

When the walk for an excluded OU fails with Organizations' `ParentNotFoundException` (or `OrganizationalUnitNotFoundException`), that OU excludes nothing and is reported once through the existing `reportOnce` with kind `stale_scope`, detail `{"ou_id": ..., "what": "an excluded OU is not in the organization"}`, and a local alert. Reusing `stale_scope` keeps the public `schema` package's event kinds unchanged; the `what` field already distinguishes stale account scopes.

Any other error (throttling, access denied) fails building the set. The pass then skips the four checks for that run, returning the error so the run is marked failed, rather than reporting every member account as unprotected because one read failed. Spend protection (reconcile, freezes, lifts) does not use the set and is unaffected.

### D5. Diff and approval

`config.Diff` classifies an OU added to or removed from `excluded_ous` as a notice, with target `ou:<id>` and field `excluded`, like `excluded_accounts`. `guardrail diff` prints it with the other notices.

### D6. Heartbeat

The heartbeat gains `excluded_ous`, the configured list, next to `excluded` (which stays the configured account list). Members are not listed: they're organization state, and the list would change the heartbeat's digest whenever an account moves. `state_layout` doesn't change, since the guard's DynamoDB state is untouched.

### D7. Preflight

`guardrail preflight` builds the same set from the document being checked (using its own Organizations client) and leaves those accounts out of its metrics-link check, so a payer org whose Savings-Plans-only accounts sit in an excluded OU passes without linking them.

## Risks / Trade-offs

- [Someone moves an account into an excluded OU to silence its report] -> Moving accounts between OUs already needs organization admin rights, which could equally edit the guard's config; the move is in the organization trail. Exclusion never removes a budget or freeze from an account scope (D3).
- [A guard older than this release reads a document with `excluded_ous`] -> It rejects the document, keeps its previous config, and alerts; the upgrade note says to update every guard of the payer org first.
- [An OU deleted while still excluded] -> Reported once (D4); its former accounts are reported unprotected if nothing covers them, which is the safe direction.
- [Organizations throttles during the daily pass] -> That pass reports nothing new (D4); the next run, at most a day later or on the next account event, tries again.

## Migration Plan

1. Release with the upgrade note: update the stack's package; the template is unchanged.
2. Update every guard of a payer org, then publish a version that adds `excluded_ous` and, if wanted, removes the accounts it now covers from `excluded_accounts` (a notice in both directions, no approval).
3. Rollback: publish a version without `excluded_ous` before rolling the package back, since the older guard would refuse the document.
