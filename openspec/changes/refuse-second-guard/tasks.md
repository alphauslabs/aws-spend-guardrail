# Tasks

## 1. Template

- [ ] 1.1 Add `GuardClaim` (`AWS::SSM::Parameter`, name `/aws-spend-guardrail/guard`, value `msp=<MSPId> stack=<StackName>`, with a description saying it marks the payer's one guard) and add it to the `DependsOn` of `GuardFunction` and `OutboxFunction` (design D1, D2). Verify with cfn-lint on `guard/template.yaml`, and by checking that every resource referencing either function still reaches the claim through it.

## 2. Docs and build

- [ ] 2.1 Document one guard per payer in `docs/install.md` (before you start, what the stack creates, and remove), the "already exists" error on `/aws-spend-guardrail/guard` and how to read its value in `docs/install-console.md`, and the claim appearing on the first update in `docs/upgrade.md`. Add a CHANGELOG entry under Unreleased. Verify with `go run ./tools/changelogcheck CHANGELOG.md` and a read of the docs for the no-em-dash, Oxford comma, and no-emoji style.
- [ ] 2.2 Run `go vet ./...` and `go test ./...`, and check whether a test pins the template's resource list or fixture; verify all pass.

## 3. Live check (e2e, with the user's OK)

- [ ] 3.1 Deploy the template to `guardrail-e2e` as an update, then confirm that the update succeeded and that the parameter exists with `msp=e2e stack=guardrail-e2e`.
- [ ] 3.2 Prove the refusal without risking e2e. Create a throwaway stack from a minimal template holding only the same `GuardClaim` definition plus one inert resource that depends on it. Confirm that the claim fails with "already exists", that the inert resource is never created, that the stack rolls back, and that the e2e parameter and the guard's budgets are unchanged. Then delete the throwaway stack.

## Workflow follow-up

- Release as the next guard version (v0.2.21) when the user asks, then archive.
