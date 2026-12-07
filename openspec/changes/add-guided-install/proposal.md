# Proposal

## Why

Most people who install the guard won't be technical. Today an install takes eight steps across the AWS console, the `guardrail` CLI, and `jnh`: download the release, make a bucket and upload two files, mint two Jennah keys, paste each into Secrets Manager and copy its ARN, run `guardrail setup` and `guardrail install-link`, publish a first config, and only then create the stack. The quick-create link (add-install-link) fills in the form, but everything before it still needs a terminal.

Jennah's console will offer a guided setup, with a Next button per step, that does the Jennah side itself (companion change `add-guardrail-guided-setup` in the jennah repository). For that guide to reach the AWS side without a terminal, the guard has to meet it halfway in two places: where the release files come from, and how the two keys get into the payer account. The third, how soon the guard says what it found, was split out as add-first-run-report, which helps every install and ships first.

## What Changes

- **Hosted release files.** The release workflow also uploads each release's `template.yaml` and `guard.zip`, unchanged, to a public, read-only S3 bucket we own in us-east-1, under `guard/<version>/`. A quick-create link can then point there, so nobody has to download and upload files. The template still takes the package location as parameters and names no bucket of ours, so a client can still deploy from their own bucket, from a package they verified or built.
- **An install code.** A new optional, hidden (`NoEcho`) stack parameter, `InstallCode`, carries both Jennah keys in one value: `jgi1,<reader key>,<writer key>`. When it's set, the stack creates the two Secrets Manager secrets itself, so the person pastes one value into one field instead of creating two secrets and copying their ARNs. `InstallCode` and the two secret ARN parameters are mutually exclusive; the ARNs stay as the path for pipelines and for anyone who manages their own secrets.
- **Template revision.** The new parameter and the two conditional secrets take the next free template revision when this change is implemented (13, if add-first-run-report has taken 12).

The guide also reads what add-first-run-report adds: the first run's `unprotected_account` events and the heartbeat's `org` section, to confirm its steps and offer the accounts for a first cap.

Not in this change: enrollment without a pasted code (the stack proving its account to Jennah to fetch its keys), the AI guard in the guided setup, creating an organization trail, and turning SCPs on from the stack. The guard still never enables SCPs itself.

### Reverses a non-goal of add-install-link

`add-install-link` lists "hosting the template or package in an Alphaus-owned bucket" as a non-goal, so clients deploy what they verified. This change reverses that for the guided path only: hosted files are the default the guide links to, byte-identical to the signed release assets, and the running guard's reported code hash lets anyone check it against the release. The own-bucket path is unchanged and stays documented for clients who require it.

## Dependencies and sequencing

Parked as of 2026-12-07: the install code and the hosted files have no user until Jennah's guided setup reaches its part two. Start this change when that part is about to start.

Before this change (this repository):

- **`add-first-run-report`**, released: the guide's confirmation steps read its first-run events and `org` section. It also takes template revision 12.
- `add-install-link`, `add-mantle-usage`, and `add-regional-prices`, which this plan first waited for, are archived.

Waiting on this change (jennah repository, `add-guardrail-guided-setup`):

- **Part one** (provisioning, the setup record, guide steps 1, 2, 5, and 6, the in-progress list) does not wait for this change.
- **Part two** (the install code step and "Open in AWS" with hosted files) starts only after this change is released, and after Jennah's `add-service-accounts`. It needs the `InstallCode` parameter, the hosted bucket's name (decided here, in task 1.2), and a bump of the vendored module to the release that ships them.

Nothing in this change depends on Jennah's changes. It can be released, and archived, as soon as it's done.

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `guard-install` (introduced by `add-install-link`, which must be archived first): the stack accepts an install code and creates the secrets from it; a link may point at the hosted release files.
- `verifiable-releases`: each release's template and package are also published to a hosted bucket, byte-identical to the release assets; the template still references no bucket of ours.
- `guard-jennah-contract`: the guard's two credentials may come from secrets the stack created from an install code.

## Impact

- `.github/workflows/release.yml`: an upload job using an OIDC role in our AWS account, after the assets are signed, refusing to overwrite an existing version.
- `guard/template.yaml`: `InstallCode` parameter, rules making it exclusive with the secret ARNs, two conditional `AWS::SecretsManager::Secret` resources, function environment and IAM pointing at whichever secrets are in use, template revision.
- `internal/cli/installlink.go`: an option to link to the hosted files.
- `docs/install-console.md`, `docs/install.md`, `docs/operating.md`, `docs/verify.md`: the install code, the hosted files, and how to check them.
- Coordination: see Dependencies and sequencing.
