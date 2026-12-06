# Proposal

## Why

Some accounts in a payer org are left out of protection on purpose, and new ones of the same kind keep joining. Accounts that hold only Savings Plans fees are an example: nothing in them can be frozen usefully, and each new one is reported as unprotected (and, where cache metrics are read, as not sharing them) until someone publishes a version that adds its id to `excluded_accounts`. Today exclusion is by account id only, so every such account costs an alert and a config change. Grouping them in an OU and excluding the OU lets the organization's structure say what is left out, and an account placed in that OU is left out without a config change.

## What Changes

- A config document MAY list `excluded_ous`: OU ids whose active accounts, at any depth, are excluded exactly as if listed in `excluded_accounts`. Membership is read from AWS Organizations whenever exclusion is checked, so an account moved into or out of the OU is excluded or not from the next check on.
- An account named as an account scope stays protected even when it sits in an excluded OU. An OU can't be both a scope and excluded, and an excluded OU can't be the organization root.
- Adding or removing an excluded OU is a notice: it applies on the next pull with no approval, like `excluded_accounts`, since it changes what is reported, not what is protected.
- An excluded OU that is no longer in the organization excludes nothing and is reported once, like a stale account scope.
- Everything that skips excluded accounts today skips the excluded OUs' accounts too: the unprotected-account report, the not-sharing-metrics report, the ultrafast tier's priced usage, the monthly AI correction, and `guardrail preflight`'s metrics-link check.
- The heartbeat lists the excluded OUs next to the excluded accounts.
- Not in this change: excluding by account name (names can be changed by anyone with account access, which would silently change what is protected), and exempting excluded accounts from the AI guard's cut-off rules, which apply to every account today.

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `account-coverage`: the config can exclude OUs as well as accounts; an excluded OU that is gone is reported once.
- `guard-jennah-contract`: the heartbeat lists the excluded OUs.

## Impact

- `config`: a new `excluded_ous` field in the document and in `Resolved`, its validation, its diff classification, and the JSON schema `guardrail schema` prints.
- `internal/guard`: one exclusion set per run, built from `excluded_accounts`, the payer account, and the excluded OUs' members, used by coverage, the mantle-link report, the ultrafast tier, and the monthly correction; the stale-OU report; the heartbeat field.
- `cmd/guardrail`: `preflight` expands excluded OUs for its metrics-link check; `diff` prints the new notices.
- Docs: `docs/config.md` and `docs/operating.md`; a CHANGELOG entry. Guards before this release reject a document with `excluded_ous` as an unknown field, so the upgrade note says to update every guard of a payer org before publishing one. Programs that parse config documents with the public `config` package need the new release to read such documents.
- IAM: none. The guard already reads OU membership for OU scopes.
