# Proposal

## Why

Nothing stops a payer account from getting a second guard stack, and two guards in one payer break each other. Each guard treats every budget named `guardrail-*` with the `guardrail:owned` tag as its own, and on every 5-minute run it lifts the freezes on, and deletes, any such budget missing from its own config. So two guards delete each other's budgets and lift each other's freezes. Recreated budgets start at zero spend, so their actions can't fire. Budget names carry no MSP id, so two guards covering one account also fight over the same budget, and each update resets an executed action and detaches its freeze. Removing either stack deletes the other's budgets too. One guard per payer is the supported setup. Now that install links make installing easier, and guided install is next, the template should enforce it.

## What Changes

- **A per-payer claim in the template.** The stack creates a resource with a fixed name, the same in every payer and for every MSP id. A second stack in the same payer fails on that resource, because AWS refuses to create a name that already exists.
- **Nothing runs before the claim.** The guard function depends on the claim, and so does everything that invokes or calls it: the schedules, the event rule, and the teardown. A refused stack rolls back without ever running the guard. That matters because a teardown on rollback would delete the first guard's budgets.
- **Docs.** The install docs say one guard per payer, describe the error a second install gets, and explain how to tell which stack holds the claim.

Non-goals: supporting several guards in one payer (MSP-scoped budget names and tags, plus a rule for accounts that two configs both cover), a runtime check in the guard, and a pre-check in the `install-link` command (which makes no network calls by design).

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `guard-install`: adds the requirement that a payer account holds at most one guard stack, and that a second stack is refused before any guard code runs.

## Impact

- **Template:** one new resource with a fixed name, and a `DependsOn` on the guard function. An upgraded stack creates the claim on its first update.
- **Docs:** `docs/install.md`, `docs/install-console.md`, and `docs/upgrade.md`, plus a CHANGELOG entry.
- **No guard code changes.**
