# Install

One CloudFormation stack per payer (management) account, in us-east-1. An MSP with several payer orgs installs one stack in each, all with the same `MSPId`; each reads its own config, named by its payer account. A payer account can hold only one guard: a second stack is refused, whatever its name or MSP id (see [One guard per payer](#one-guard-per-payer)). Deploy it through your own pipeline from a version you reviewed. To do it in the AWS console instead of the AWS CLI, follow [install from the console](install-console.md). To move an installed stack to a newer release, see [upgrading](upgrade.md).

## Before you start

1. Make sure service control policies are enabled in the organization (see below).
2. [Set up the payer org in Jennah and mint the guard's two credentials](operating.md). Store them in Secrets Manager in the payer account.
3. Publish a first config with every scope in `dry-run` (the default).
4. Run `guardrail preflight` to confirm every target has a free SCP slot and the payer account has room for the budget actions (see [Operating](operating.md#before-installing-check-scp-slots-and-budget-actions)).
5. Build the function package with `make guard` and upload `bin/guard.zip` to an S3 bucket in us-east-1 that you control.

### Service control policies must be enabled

The freeze is a service control policy (SCP). If SCPs are not enabled on the organization's root, AWS Budgets cannot attach a freeze policy to anything, and every freeze fails.

Check, from the management account:

```
aws organizations list-roots --query 'Roots[].[Id,PolicyTypes]'
```

The root is ready when its policy types include `SERVICE_CONTROL_POLICY` with status `ENABLED`. An empty list means SCPs are off. To enable them:

```
aws organizations enable-policy-type --root-id <root id, r-...> --policy-type SERVICE_CONTROL_POLICY
```

The guard never does this itself. It is an organization-wide decision for the organization's owner:

- AWS attaches its default `FullAWSAccess` policy to the root, every OU, and every account, so nobody's access changes, but every account is evaluated against SCPs from then on.
- It is not undone when the guard's stack is deleted, since other policies may come to rely on it.
- Many organizations already have SCPs enabled, in which case there is nothing to do.

## Deploy

```
aws cloudformation deploy \
  --region us-east-1 \
  --stack-name guardrail-msp-a \
  --template-file guard/template.yaml \
  --capabilities CAPABILITY_IAM \
  --parameter-overrides \
    MSPId=msp_a \
    ReaderSecretArn=<reader secret arn> \
    WriterSecretArn=<writer secret arn> \
    LooseningApprovers=finops-lead@example.com,platform-lead@example.com \
    LooseningRequiredApprovals=1 \
    FunctionPackageBucket=<bucket> \
    FunctionPackageKey=<key>/guard.zip \
    GuardVersion=<version> \
    AlertEmail=oncall@example.com
```

Within 5 minutes the guard pulls the config and creates one budget per scope. Watch the inbox in Jennah or the alert topic.

## Stack parameters

| Parameter | Default | Purpose |
|---|---|---|
| `MSPId` | | MSP id. With the payer account (taken from the stack's account), it names the Jennah datasets `guardrail.<MSPId>.<payer>.config` and `.inbox`. |
| `ExpectedPayerAccountId` | empty | When set, the stack can only be created in this account. Install links always set it. |
| `JennahEndpoint` | empty | Jennah gRPC endpoint as `host:port`. Empty uses Jennah's public endpoint. |
| `ReaderSecretArn` | | Secret with the reader key. |
| `WriterSecretArn` | | Secret with the writer key. |
| `LooseningApprovers` | | Emails asked to approve a loosening. |
| `LooseningRequiredApprovals` | `1` | Approvals needed: `1` for any one approver, or the number of approvers to require all of them. Jennah supports no other count; with any other value the guard raises no approval, alerts, and keeps the stricter config. For separation of duties, list two approvers and set `2`. |
| `LooseningApprovalWindow` | `24h` | How long approvers have. Unanswered means not applied. |
| `LooseningDelay` | `30m` | Minimum time from first seeing a loosening version to applying it, even when it's approved sooner. See [Why the delay](#why-the-delay). |
| `FunctionPackageBucket`, `FunctionPackageKey` | | Where the function zip is. |
| `GuardVersion` | `dev` | Recorded with every event. |
| `AlertEmail` | empty | Optional email for local alerts. Config can add more recipients (`alert_emails`), but can never remove this one, so use an address that will stay monitored, such as a distribution list. |
| `EnableAIGuard` | `false` | When `true`, adds the [AI guard](ai-guard.md): reads the organization trail every minute and can cut off an account's Bedrock and AgentCore access. |
| `TrailBucket` | empty | Bucket the organization trail writes to. Required with `EnableAIGuard=true`. |
| `TrailPrefix` | empty | The trail's S3 key prefix, if it has one. |
| `TrailKmsKeyArn` | empty | KMS key the trail encrypts its files with, if any. |
| `MetricRegions` | empty | Regions whose Bedrock usage metrics the AI guard reads, comma-separated: `bedrock-mantle` usage, and the prompt-cache tokens of runtime calls. Each needs an observability sink in the payer account that member accounts link to; see [mantle calls](ai-guard.md#mantle-calls) and [prompt caching](ai-guard.md#prompt-caching). Empty, mantle calls aren't counted, and cache tokens count only from the bill, about a day late. |
| `PublishSharedPrices` | `false` | When `true`, the guard publishes the enterprise's shared AI prices daily ([publishing on a schedule](operating.md#publishing-on-a-schedule)). Turn it on in one payer org per enterprise. |
| `PricePublisherSecretArn` | empty | Secret holding the price publisher key. Required when `PublishSharedPrices` is `true`. |
| `ExportDailyCosts` | `false` | When `true`, the guard writes each account's daily cost to the payer org's Jennah inbox, for analysis such as the planned learning agent ([daily cost extract](operating.md#daily-cost-extract)). Off by default, because it sends spend data out of the payer account. |
| `ReactToAccountEvents` | `false` | When `true`, a new, invited, or moved account is checked within minutes instead of at the daily run. Only works when a CloudTrail trail in the payer account records management events; without one, account events never reach EventBridge, and the daily check is the only one. |

The approval settings are stack parameters on purpose: changing them takes a stack update in the payer account, which a Jennah credential can't do.

### Why the delay

An approval alone doesn't guard against a fast mistake: a careless click, or an approver talked into approving a loosening they didn't check. `LooseningDelay` gives everyone else time to notice. The guard records a `loosening_raised` event when it first sees the version, and the delay is counted from then, not from the approval. Within that time, anyone who can publish config can publish a stricter version, which cancels the pending approval, so the loosening never applies. Tightening is never delayed.

`0m` turns the delay off, which can help in a test organization. For production, keep it long enough for someone to see the event or the approval email and react.

## What the stack creates

- Two freeze SCPs, unattached: style A (deny cost-creating actions) and style B (deny all but reads and cost-reducing actions of common services, and support, billing, and security tooling; unlisted services are blocked entirely).
- The role AWS Budgets assumes to attach them.
- The guard function, run every 5 minutes and daily, and on budget notifications, with an alarm that alerts on the alert topic when its runs keep failing. Its role can read Cost Explorer (`ce:GetCostAndUsage`) and attach or detach the two freeze policies, so it can freeze a scope whose budget AWS hasn't recalculated yet and lift a freeze.
- A DynamoDB table for the guard's state, an SQS outbox for events (with a dead-letter queue and an alarm), an outbox function that writes the queued events to Jennah (`guardrail-<MSPId>-outbox`, from the same package, with a role that can only read the queue and the two key secrets), and an SNS alert topic.
- A delete-time step that lifts every freeze the guard recorded and removes the budgets it owns.
- With `ReactToAccountEvents=true`, an EventBridge rule that runs the coverage check when accounts change.
- With `EnableAIGuard=true`, the AI cutoff SCP (unattached), a one-minute schedule to read the organization trail, and permission for the guard to read the trail's bucket (and decrypt with its KMS key, if set) and to attach or detach the AI cutoff policy on accounts only. The delete-time step also detaches every AI cutoff.

- An SSM parameter, `/spend-guardrail/guard`, that marks this payer's one guard (see below).

Budgets are not stack resources. The guard creates and updates them from config, named `guardrail-<account|ou>-<id>` and tagged `guardrail:owned=true`. It never touches other budgets.

### One guard per payer

Every guard treats every `guardrail-` budget in its payer account as its own, and removes the ones its config doesn't list. Two guards in one payer would delete each other's budgets and lift each other's freezes on every run. So the stack creates the SSM parameter `/spend-guardrail/guard`, and its value names the guard that holds the payer (for example `msp=msp_a stack=guardrail-msp-a`). That name is the same in every payer, so a second stack fails on it with an error that the parameter already exists. The second stack's guard function is never created, its rollback touches nothing of the first guard's, and the first guard keeps running unchanged.

To see which stack holds a payer:

```
aws ssm get-parameter --region us-east-1 --name /spend-guardrail/guard --query Parameter.Value
```

To move a payer to another MSP id or stack name, delete the old stack first (which lifts its freezes and removes its budgets), then create the new one. Don't delete the parameter by hand: it is the only thing that stops a second guard.

## Protect the payer account side

SCPs don't apply to the management account, so IAM there is the only lock on the guard. Anyone who can change the guard's function, schedules, roles, or stack can loosen protection without an approval: for example, by pointing the function at another config source (`lambda:UpdateFunctionConfiguration`), stopping it (`lambda:PutFunctionConcurrency` set to 0, or a changed schedule), or giving its role more power. Restrict all of these to your deployment pipeline's role:

- the stack (it holds the approvers, the delay, and the Jennah endpoint) and its roles, including creating a role whose name matches theirs;
- the guard and outbox functions, the outbox's event source mapping, and the schedules that run the guard;
- the two secrets;
- the state table, the outbox queue, and the alert and notification topics;
- the two freeze policies.

For example, with the stack named `guardrail-msp-a` and `MSPId` `msp_a` (the functions are `guardrail-<MSPId>` and `guardrail-<MSPId>-outbox`; the stack's other resources are named after the stack), deny these to everyone except the pipeline role and the stack's own roles:

```json
{
  "Version": "2012-10-17",
  "Statement": [
    {
      "Sid": "ProtectGuardrail",
      "Effect": "Deny",
      "Action": [
        "cloudformation:UpdateStack",
        "cloudformation:DeleteStack",
        "cloudformation:CreateChangeSet",
        "cloudformation:ExecuteChangeSet",
        "cloudformation:SetStackPolicy",
        "secretsmanager:PutSecretValue",
        "secretsmanager:UpdateSecret",
        "secretsmanager:DeleteSecret",
        "secretsmanager:PutResourcePolicy",
        "lambda:UpdateFunctionCode",
        "lambda:UpdateFunctionConfiguration",
        "lambda:DeleteFunction",
        "lambda:PutFunctionConcurrency",
        "lambda:DeleteEventSourceMapping",
        "lambda:UpdateEventSourceMapping",
        "scheduler:UpdateSchedule",
        "scheduler:DeleteSchedule",
        "dynamodb:PutItem",
        "dynamodb:DeleteItem",
        "dynamodb:UpdateItem",
        "dynamodb:BatchWriteItem",
        "dynamodb:DeleteTable",
        "sqs:PurgeQueue",
        "sqs:SetQueueAttributes",
        "sqs:DeleteQueue",
        "sns:SetTopicAttributes",
        "sns:DeleteTopic",
        "iam:CreateRole",
        "iam:PutRolePolicy",
        "iam:AttachRolePolicy",
        "iam:DeleteRolePolicy",
        "iam:DetachRolePolicy",
        "iam:UpdateAssumeRolePolicy",
        "organizations:UpdatePolicy",
        "organizations:DeletePolicy"
      ],
      "Resource": [
        "arn:aws:cloudformation:us-east-1:<payer>:stack/guardrail-msp-a/*",
        "arn:aws:secretsmanager:us-east-1:<payer>:secret:guardrail/msp_a/*",
        "arn:aws:lambda:us-east-1:<payer>:function:guardrail-msp_a",
        "arn:aws:lambda:us-east-1:<payer>:function:guardrail-msp_a-outbox",
        "arn:aws:lambda:us-east-1:<payer>:event-source-mapping:<outbox mapping id>",
        "arn:aws:scheduler:us-east-1:<payer>:schedule/default/guardrail-msp-a-*",
        "arn:aws:dynamodb:us-east-1:<payer>:table/guardrail-msp-a-*",
        "arn:aws:sqs:us-east-1:<payer>:guardrail-msp-a-*",
        "arn:aws:sns:us-east-1:<payer>:guardrail-msp-a-*",
        "arn:aws:iam::<payer>:role/guardrail-msp-a-*",
        "arn:aws:organizations::<payer>:policy/<org id>/service_control_policy/<freeze policy A id>",
        "arn:aws:organizations::<payer>:policy/<org id>/service_control_policy/<freeze policy B id>"
      ],
      "Condition": {
        "ArnNotLike": {
          "aws:PrincipalArn": [
            "arn:aws:iam::<payer>:role/<pipeline role>",
            "arn:aws:iam::<payer>:role/guardrail-msp-a-*"
          ]
        }
      }
    }
  ]
}
```

Attach it as an IAM policy to the groups and roles that administer the payer account. The stack's outputs give the freeze policy ids, and `aws lambda list-event-source-mappings --function-name guardrail-msp_a-outbox` gives the outbox mapping id. The exception for `role/guardrail-msp-a-*` covers the stack's own roles, which need some of these actions (the guard writes its state table); the deny on `iam:CreateRole` keeps anyone else from creating a role with such a name. Before relying on the policy, check it with the IAM policy simulator (`aws iam simulate-custom-policy`) for an administrator, the pipeline role, and the guard's role.

## Going to enforce

After a dry-run period whose `would_freeze` events match what you expect, publish a version that sets `mode` to `enforce` for chosen scopes. That's a tightening, so it applies on the next pull.

## What AWS charges

- **Each enforcing scope** has a budget with an action. AWS bills these action-enabled budgets at about $0.10 per budget per day, so about $3 a month each, after the first two in the payer account, whether or not the freeze ever fires.
- **Each dry-run scope** has a plain budget with a notification and no action, which costs nothing in its basic form. Going back from `enforce` to `dry-run` removes the action.
- **The function, queue, table, and topics** run a few minutes a day and cost cents a month.
- **Cost Explorer reads** cost $0.01 each. The guard makes them only to decide whether a raised ceiling lifts a freeze (at most about once an hour per frozen scope, and none while the scope's budget already shows spend over the new threshold), and about once an hour after it changes a budget, until the budget reports spend again: at most 48 hours for a scope with no spend, and for as long as the budget lags for a scope that is spending (see [Operating](operating.md#when-budgets-reports-no-spend)). A typical org pays cents a month.
- **The daily cost extract,** when `ExportDailyCosts` is on, makes 3 to 6 Cost Explorer requests a day (about $1 to $2 a month), and at most 30 on the daily run and 10 on any other run. Turning it on costs a one-time backfill of roughly 36 to 72 requests, under $1.

Prefer OU scopes where accounts can share a ceiling: one OU scope is one budget however many accounts it covers, while 100 account scopes enforcing would cost about $300 a month. AWS also allows at most 100 budget actions per account, so a payer org can have at most 100 enforcing scopes; an org with more accounts to protect must group them into OU scopes.

## Known gaps

- **Budgets lags spend by hours**, so a scope can go past its ceiling before it freezes. Use a threshold below 100%, such as 90.
- **Existing resources keep billing** during a freeze: data transfer, storage growth, Lambda triggered by existing events, on-demand DynamoDB, log ingestion. A freeze stops new resources, not all spend.
- **AWS services acting through service-linked roles are not bound by SCPs.** An Auto Scaling group, EKS managed node group, or ECS capacity provider can still scale out during a freeze.
- **The payer account itself can't be frozen.** Do not run workloads there.

## Remove

Delete the stack. Before the function and policies go, it lifts every freeze the guard recorded and deletes the budgets it owns. Deleting it also removes `/spend-guardrail/guard`, so the payer can take a new guard. The data in Jennah stays for the record. If you create the stack again, the new guard resumes from the config version that was in force, and a loosening still waiting for approval keeps waiting (see [Reinstall a guard](operating.md#reinstall-a-guard)).
