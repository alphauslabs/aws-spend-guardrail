# Tasks

## 1. Template

- [x] 1.1 Add `GuardClaim` (`AWS::SSM::Parameter`, name `/spend-guardrail/guard`, value `msp=<MSPId> stack=<StackName>`, with a description saying it marks the payer's one guard) and add it to the `DependsOn` of `GuardFunction` and `OutboxFunction` (design D1, D2). Verify with cfn-lint on `guard/template.yaml`, and by checking that every resource referencing either function still reaches the claim through it. Also bump the template revision to 9 (`TEMPLATE_REVISION` and `MinTemplateRevision`), so a guard left on an older template alerts until its stack takes the claim.

## 2. Docs and build

- [x] 2.1 Document one guard per payer in `docs/install.md` (before you start, what the stack creates, and remove), the "already exists" error on `/spend-guardrail/guard` and how to read its value in `docs/install-console.md`, and the claim appearing on the first update in `docs/upgrade.md`. Add a CHANGELOG entry under Unreleased. Verify with `go run ./tools/changelogcheck CHANGELOG.md` and a read of the docs for the no-em-dash, Oxford comma, and no-emoji style.
- [x] 2.2 Run `go vet ./...` and `go test ./...`, and check whether a test pins the template's resource list or fixture; verify all pass.

## 3. Live check (e2e, with the user's OK)

- [x] 3.1 Deploy the template to `guardrail-e2e` as an update, then confirm that the update succeeded and that the parameter exists with `msp=e2e stack=guardrail-e2e`. 2026-12-01: released as v0.2.21 and deployed at 11:29 UTC; `GuardClaim` was created in the update, the parameter reads `msp=e2e stack=guardrail-e2e` (version 1), `guardrail versions` shows v0.2.21 current with the release zip's code hash, no errors and 9 budgets after the update.
- [x] 3.2 Prove the refusal without risking e2e. Create a throwaway stack from a minimal template holding only the same `GuardClaim` definition plus one inert resource that depends on it. Confirm that the claim fails with "already exists", that the inert resource is never created, that the stack rolls back, and that the e2e parameter and the guard's budgets are unchanged. Then delete the throwaway stack. 2026-12-01: stacks `claimtest-a` (holding the claim) and `claimtest-b` in the e2e payer. B failed at pre-deployment validation (`NAME_CONFLICT_VALIDATION`, "Resource of type 'AWS::SSM::Parameter' with identifier '/spend-guardrail/guard' already exists.") before any resource was created, so the dependent never existed; A's value stayed at version 1, and the guard's 9 budgets were unchanged. Both stacks were deleted, which removed the parameter. Recorded in `docs/aws-facts.md`.

## Workflow follow-up

- Release as the next guard version (v0.2.21) when the user asks, then archive.
