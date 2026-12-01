# Design

## Context

Every named resource in `guard/template.yaml` includes `${MSPId}` (policies, functions, and log groups). So a second stack with another MSP id creates cleanly, and its guard starts deleting the first guard's budgets on its first run (`internal/guard/reconcile.go`, the loop over existing budgets missing from the config). The template already asserts us-east-1 (`UsEast1Only`), so a regional resource is enough to cover the whole payer. CloudFormation `Rules` can only compare parameters and pseudo parameters, so they can't detect another stack.

## Goals / Non-Goals

**Goals:**
- The second stack fails before any of its guard code can run.
- The first stack is never touched by the refused one, including by a rollback.

**Non-Goals:**
- Detecting two stacks that were both created before this change. Only e2e runs a guard today, and it runs one.

## Decisions

### D1. The claim is an SSM parameter with a fixed name

The stack creates `AWS::SSM::Parameter` named `/spend-guardrail/guard`, with a `String` value such as `msp=<MSPId> stack=<StackName>` and a description saying it marks the payer's one guard. Creating a parameter whose name exists fails with an "already exists" error, so the second stack's creation fails on it. A rollback deletes only the resources that stack created, so it leaves the first stack's parameter in place. A standard parameter is free.

Alternatives:
- **A fixed-name IAM role or managed policy.** This also collides, but IAM names are global, and a fixed-name role holding no permissions is an odd resource for an operator to find. The SSM parameter can carry the owner in its value.
- **A fixed-name DynamoDB table or log group.** These would collide too, but they cost money or hold data, and renaming the existing state table would replace it.
- **A check in the guard at run time.** The guard would refuse to reconcile when another guard holds the payer. But a guard running pre-claim code wouldn't check, and the stack would still create fine, so the operator only learns of the problem from alarms. The claim covers new installs, which is where a second guard comes from.

### D2. The guard function depends on the claim

In practice (task 3.2), CloudFormation refuses the second stack even earlier: its pre-deployment validation checks for the parameter's name and fails the stack before creating any resource. The dependency stays as the backstop in case that validation is skipped or a race gets past it.

`GuardFunction` gets `DependsOn: [GuardLogGroup, GuardClaim]`. CloudFormation creates a resource only after the resources it depends on succeed. So if the claim fails, the function isn't created, and neither is anything that references it: `PullSchedule`, `DailySchedule`, `TrailSchedule`, `PricePublishSchedule`, `AccountEventsRule`, the invoke permissions, `NotifySubscription`, and `Teardown`. The teardown is what makes this matter. On rollback it would run its delete handler, which deletes every owned budget in the payer, including the first guard's. Without the function, there is no teardown to run.

Resources without that dependency (the freeze policies, roles, state table, topics, and queues) may be created in parallel before the claim fails. The rollback then deletes them. They're inert, because none of them can act without the guard function. The freeze policies are created detached. `OutboxFunction` only reads its own empty queue. It also gets `DependsOn: GuardClaim`, so a refused stack creates no functions at all.

## Risks / Trade-offs

- [Someone deletes the parameter by hand] → A second stack could then be created. The parameter's description says what it is for. Operators deleting stack resources by hand is already unsupported.
- [The claim error message is generic] → CloudFormation reports the parameter name and "already exists". The install docs map that error to "this payer already has a guard" and show how to read the parameter's value to find the owning stack.
- [The parameter name is fixed forever] → Renaming it later would let an old and a new stack coexist during an upgrade. The name is treated as part of the template's contract.

## Migration Plan

Release as a normal guard version. On update, an existing stack creates the claim (an add, not a replacement). Rolling back to an earlier version deletes the claim, which is harmless while only one stack exists.
