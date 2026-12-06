# guard-jennah-contract Specification

## Purpose
Defines what the guard reads from and writes to Jennah: the per-MSP datasets and tables, the two credentials and their reach, the event records, and how the guard behaves when Jennah is unreachable. It is the versioned interface the phase 2 learning agent will build on.

## Requirements

### Requirement: Inbox events are kept for 400 days
The inbox's events table SHALL declare a retention of 400 days on the event time, so Jennah removes an event some time after it is 400 days old, without the guard or an operator deleting it. Retention SHALL be a lower bound: an event SHALL NOT be removed before it is 400 days old. The config dataset SHALL declare no retention.

#### Scenario: An old event expires
- **WHEN** an event in a payer org's inbox is 401 days old
- **THEN** it is removed within a few days, with no request from the guard or an operator

#### Scenario: A recent event is kept
- **WHEN** an event is 399 days old
- **THEN** it is still in the inbox

#### Scenario: Config versions are kept
- **WHEN** a config version was published more than 400 days ago
- **THEN** it is still in the config dataset

### Requirement: Setup applies the retention to an existing inbox
The setup command SHALL apply the inbox retention to an inbox whose events table has a different retention or none, and SHALL say before applying it that events older than 400 days will be removed. An inbox that already has the retention SHALL be left unchanged, and a second run SHALL still report that nothing changed.

#### Scenario: An inbox created before retention
- **WHEN** setup runs for a payer org whose inbox was created without a retention
- **THEN** the retention is applied, and setup's output says that events older than 400 days will be removed

#### Scenario: Running setup again
- **WHEN** setup runs again for the same payer org
- **THEN** no schema change is made, and setup reports that nothing changed

### Requirement: Loosening approvals show the reason given
An approval the guard raises for a loosening SHALL show the config version's note in its summary as the reason given, and SHALL carry it in its payload. When the version has no note, the summary SHALL say that no reason was given. A note longer than 4,000 characters SHALL be shortened in the summary, saying it was shortened and naming the version that holds the full note. The `loosening_raised` event SHALL record the note.

#### Scenario: A raise with evidence
- **WHEN** version 7 raises a ceiling and its note reads "Month-end batch, on trend for 6 months; forecast reaches the ceiling tomorrow"
- **THEN** the approval's summary shows that text as the reason given, its payload carries it, and the `loosening_raised` event records it

#### Scenario: No reason given
- **WHEN** version 8 removes a scope and has no note
- **THEN** the approval's summary says no reason was given

#### Scenario: A very long note
- **WHEN** a version's note is 10,000 characters
- **THEN** the summary shows the first part of it, says it was shortened, and names the version holding the full note, and the approval is created

### Requirement: Loosening approvals carry a quorum rule Jennah accepts
An approval the guard raises for a loosening SHALL state a quorum rule. When the stack requires one approval, the rule SHALL be "any one approver". When the stack requires as many approvals as it lists approvers, the rule SHALL be "all approvers", and the required count SHALL equal the number of approvers. Approvers SHALL be counted once each, ignoring blanks.

#### Scenario: One approval required
- **WHEN** the stack lists one or more approvers and requires 1 approval
- **THEN** the approval is raised with the rule "any one approver", and Jennah accepts it

#### Scenario: Every approver required
- **WHEN** the stack lists two approvers and requires 2 approvals
- **THEN** the approval is raised with the rule "all approvers" and a required count of 2, and Jennah accepts it

### Requirement: An unsupported approval count is a setup error
When the stack's required approvals is neither 1 nor the number of approvers, the guard SHALL NOT send an approval request. It SHALL report a setup error naming the required count, the number of approvers, and the two values that work, through the same alert and reminders as any other failure to apply a config version. The stricter config SHALL stay in force, and protection that needs no approval SHALL keep working.

#### Scenario: Two of three approvers
- **WHEN** the stack lists three approvers, requires 2 approvals, and a published version loosens a ceiling
- **THEN** no approval is raised, the alert says 2 of 3 is not supported and that the value must be 1 or 3, the previous ceiling stays in force, and any tightening in that version applies

#### Scenario: More approvals than approvers
- **WHEN** the stack lists one approver and requires 2 approvals, and a version loosens anything
- **THEN** no approval is raised, and the alert says the value must be 1

### Requirement: Each freeze is its own inbox event
Every time a scope is frozen, the guard SHALL write a `freeze` event whose id names the scope and when that freeze began, so a scope frozen again after a lift in the same budget period gets a second event. A repeat of a freeze already in force SHALL reuse that freeze's id, so the inbox holds it once, and SHALL NOT send a second local alert. A `would_freeze` event SHALL stay at one per scope per budget period.

#### Scenario: Frozen, lifted, and frozen again in one month
- **WHEN** a scope is frozen on November 11 at 20:17, lifted at 21:15, and frozen again at 21:40
- **THEN** the inbox holds two `freeze` events and one `lift` event for it, and the latest is a `freeze`

#### Scenario: Budgets fires on a scope the guard already froze
- **WHEN** the guard froze a scope itself, and the Budgets action later fires and notifies the guard
- **THEN** the inbox still holds one `freeze` event for that freeze, and one alert was sent

#### Scenario: The first event write was lost
- **WHEN** a freeze was recorded in the guard's state but its event never reached the outbox, and the budget notification is delivered again
- **THEN** the `freeze` event is written with the original freeze's time, and no second alert is sent

### Requirement: A loosening approval describes each change in a sentence
An approval the guard raises for a loosening SHALL have a title naming the kind of change and the payer account in plain words, or saying it loosens spend protection when there are several kinds. It SHALL list each loosening change as a full sentence that names the scope by kind and id and gives money in USD with two decimals, without config field names, arrows, or direction labels.

#### Scenario: A raised ceiling
- **WHEN** version 8 raises account 891376926337's ceiling from 5.30 to 7.00 USD
- **THEN** the title is "Raise a spend cap for payer 339712710400 (config version 8)" and the summary lists "Raise the ceiling of account 891376926337 from 5.30 USD to 7.00 USD."

#### Scenario: A removed scope
- **WHEN** a version removes the scope for OU ou-ab12-cdef3456
- **THEN** the summary lists "Stop protecting OU ou-ab12-cdef3456." and the title names a removed scope

### Requirement: A loosening approval says what it does to a freeze
For each scope a loosening changes that the guard has recorded as frozen, the summary SHALL say the scope is frozen, give its spend this month as read from Cost Explorer, and say whether the change would lift the freeze. When the spend can't be read, the summary SHALL say the scope is frozen and that its spend couldn't be read. A scope that isn't frozen SHALL get no freeze line.

#### Scenario: A raise above spend
- **WHEN** a version raises frozen account 891376926337 to 7.00 USD and its spend is 6.16 USD
- **THEN** the summary says the account is frozen, its spend this month is 6.16 USD, and the change would lift the freeze

#### Scenario: A raise still below spend
- **WHEN** a version raises frozen account 891376926337 to 6.00 USD and its spend is 6.16 USD
- **THEN** the summary says the change would not lift the freeze, because spend is still over the new ceiling

### Requirement: A loosening approval gives exact times
The summary SHALL give the loosening delay in words, the earliest time the change can apply (the time the guard first saw the version plus the delay) in UTC, and the time the request expires in UTC, and SHALL say that if the request is rejected or not answered by then, the stricter config stays in force. The payload SHALL carry the same times as `earliest_apply_at` and `expires_at`, and keep its existing fields.

#### Scenario: A 30-minute delay
- **WHEN** the guard first sees version 8 at 12:55 UTC on 2026-11-12, with a 30-minute delay and a 24-hour window
- **THEN** the summary says the change applies 30 minutes after the guard first saw it, at 13:25 UTC on 2026-11-12 at the earliest, and that the request expires at 12:55 UTC on 2026-11-13

### Requirement: Config refresh alerts give times in words
The reminder sent while the guard can't read its config from Jennah, and the alert sent when it recovers, SHALL give how long reads have failed in words, rounded to the minute, and the time the failures started in UTC in the form "14:45 UTC on 2026-11-12", not in Go duration or RFC 3339 form.

#### Scenario: A six-hour outage reminder
- **WHEN** config reads have failed since 14:45 UTC on 2026-11-12 and the six-hour reminder is sent
- **THEN** the reminder says the guard has been failing since 14:45 UTC on 2026-11-12 (6 hours), and does not contain `6h0m0s`

### Requirement: A new install resumes from the version last in force
On its first run with no stored state, the guard SHALL find, from the inbox, the last config version a guard for this payer org applied in full, SHALL put that version in force at once, and SHALL then handle the latest version as a change from it: its tightening parts apply at once and its loosening parts wait for approval and the loosening delay, as for any new version.

#### Scenario: Reinstall while a loosening is pending
- **WHEN** version 9 (ceiling 6.50 USD) was applied in full, version 10 raises the ceiling to 7.00 USD and is awaiting approval, and the stack is deleted and recreated
- **THEN** the new guard puts version 9 in force with the 6.50 USD ceiling, and applies version 10 only after its approval is approved and the loosening delay has passed

#### Scenario: Reinstall after a rejected loosening
- **WHEN** version 10's loosening was rejected, so version 9 stayed in force, and the stack is deleted and recreated
- **THEN** the new guard puts version 9 in force and does not apply version 10's loosening

#### Scenario: Reinstall with nothing pending
- **WHEN** version 10 was applied in full and is the latest version, and the stack is deleted and recreated
- **THEN** the new guard puts version 10 in force at once, with no approval

### Requirement: A first install applies the latest version at once
When the inbox records no version applied in full for the payer org, the guard's first run SHALL apply the latest valid version at once, with no approval.

#### Scenario: First install
- **WHEN** a guard is installed for a payer org whose inbox records no version applied in full
- **THEN** the latest valid version applies at once, with no approval

### Requirement: A pending approval is reused across a reinstall
When a reinstalled guard needs approval for a version whose approval an earlier install raised and recorded in the inbox, it SHALL use that existing approval and SHALL NOT ask approvers a second time. When no such record can be found, it SHALL raise a new approval for the version rather than leave the loosening unable to proceed. The loosening delay SHALL be counted from when the new guard first saw the version.

#### Scenario: Approval raised before the reinstall
- **WHEN** version 10's approval was raised at 01:45 UTC, the stack is recreated at 02:20 UTC, and the approval is approved at 02:30 UTC
- **THEN** no second approval request reaches the approvers, and version 10 applies once the loosening delay has passed since 02:20 UTC

#### Scenario: The earlier approval was not recorded
- **WHEN** version 10's approval was raised, but its `loosening_raised` event never reached the inbox, and the stack is recreated
- **THEN** the new guard raises a new approval for version 10, and the config refresh keeps working

### Requirement: A new install is recorded in the inbox
On its first run with no stored state, the guard SHALL write a `guard_installed` event once, giving the version last applied in full before the install (or none), the latest version, and what the guard did: resumed from the earlier version, installed fresh, or could not check. Events the guard writes about config versions SHALL be recorded even when an earlier install wrote an event of the same kind for the same version.

#### Scenario: Reinstall is visible
- **WHEN** the stack is deleted and recreated, and the new guard applies version 10, which the old guard had also applied
- **THEN** the inbox has a `guard_installed` event saying it resumed from version 10, and a second `config_applied` event for version 10 from the new install, beside the old one

#### Scenario: A restart is not an install
- **WHEN** an installed guard's function restarts with its state intact
- **THEN** no `guard_installed` event is written

### Requirement: The reader key reads the inbox
The guard's reader key SHALL be able to read the payer org's inbox, and SHALL NOT be able to write it. When the reader key can't read the inbox, a new install SHALL alert once that it could not check which version was in force, SHALL apply the latest valid version at once, and SHALL record the check as not done in its `guard_installed` event.

#### Scenario: Setup mints the reader
- **WHEN** setup creates the reader key for a payer org
- **THEN** the key can read the config dataset, the shared prices dataset, and the payer org's inbox, and can write none of them

#### Scenario: Reader key minted before this change
- **WHEN** a guard is reinstalled with a reader key that can't read the inbox
- **THEN** one alert says the reinstall check could not run and how to fix the key, the latest valid version applies, and the `guard_installed` event says the check was not done

### Requirement: The guard reports its keys' expiry
Once a day, the guard SHALL read the expiry of its reader and writer keys from Jennah, using each key to describe itself, and SHALL record for each key in that day's heartbeat event its label and either its expiry, `never`, or `unknown`. A failure to read a key's expiry SHALL NOT stop the daily run.

#### Scenario: Both keys expire
- **WHEN** the reader expires on 2027-11-11 and the writer on 2027-11-12
- **THEN** the day's heartbeat records both labels and both expiry times

#### Scenario: Jennah doesn't report the key
- **WHEN** Jennah answers without the calling key's metadata, or the call fails
- **THEN** the heartbeat records that key's expiry as `unknown`, and the rest of the daily run proceeds

### Requirement: The guard warns before a key expires
The guard SHALL publish a local alert when a key's expiry is 30, 14, 7, 3, or 1 days away, once per threshold per key, naming which key (reader or writer), its label, the expiry, and that it must be rotated. A key with no expiry or an unknown expiry SHALL raise no warning. When a key's id or expiry changes, its warnings SHALL start over.

#### Scenario: The first warning
- **WHEN** the daily run finds the reader expires in 29 days
- **THEN** one alert says the reader key expires on that date and must be rotated, and the next day's run sends nothing new

#### Scenario: Thresholds passed while the guard wasn't running
- **WHEN** the daily run finds a key expires in 6 days and no warning was sent for it before
- **THEN** one alert is sent for the 7-day threshold, not one per missed threshold

#### Scenario: A rotated key
- **WHEN** the reader was warned at 14 days and is then replaced by a key that expires in a year
- **THEN** no alert is sent, and the new key is warned 30 days before its own expiry

#### Scenario: A key that never expires
- **WHEN** the writer key has no expiry
- **THEN** no warning is ever sent for it, and the heartbeat records its expiry as `never`

### Requirement: The heartbeat lists the scopes in force and what is frozen
Each heartbeat event SHALL list every scope in force with its target, mode, ceiling, threshold, period, freeze style, and Budgets' actual spend when known, and SHALL give, for each frozen scope, since when and how it was frozen. It SHALL carry a `state_layout` number that changes when the shape of the state changes.

#### Scenario: A frozen scope
- **WHEN** account 891376926337 has been frozen since 03:02 UTC by the guard's own attach
- **THEN** the next heartbeat lists that scope as frozen since 03:02 UTC, with how it was frozen, beside its ceiling and threshold

### Requirement: The heartbeat names the pending loosening and the accounts left out
Each heartbeat SHALL name the pending loosening, if any, with its version, approval id, and earliest apply time, and SHALL list the excluded accounts, the excluded OUs, and the accounts reported as unprotected.

#### Scenario: A pending loosening
- **WHEN** version 11 is waiting for approval `98319342`
- **THEN** the heartbeat names version 11, that approval id, and the earliest time it can apply

#### Scenario: Excluded OUs
- **WHEN** the config in force lists `ou-ab12-cd34ef56` in `excluded_ous`
- **THEN** each heartbeat lists that OU id among the excluded OUs, next to the excluded accounts

### Requirement: The heartbeat carries the AI guard's state when it is on
When the AI guard is on, each heartbeat SHALL give its mode, the accounts cut off with their rule and since when, whether the trail is stalled, how unpriced models are treated, the accounts and kinds the block policy denies and whether it is attached, and each watched mantle region with whether its usage can be read and the accounts not linked in it. When it is off, the heartbeat SHALL have no AI section.

#### Scenario: No AI guard
- **WHEN** the AI guard is off
- **THEN** the heartbeat has no AI section

#### Scenario: Blocks and mantle
- **WHEN** the AI guard blocks agents on account 730335604511, watches mantle in us-east-1, and can't read us-west-2
- **THEN** the heartbeat's AI section lists 730335604511 with `agents` under the blocks, us-east-1 as read, and us-west-2 as not read with the error

### Requirement: The heartbeat is written when the guard's state changes
Besides the daily heartbeat, the guard SHALL write a heartbeat at the end of any run in which its state changed since the last heartbeat it wrote: a scope frozen or lifted, an account cut off or its cutoff lifted, a version applied, a loosening raised or closed, the trail stalling or resuming, the set of unprotected accounts changing, what the block policy denies changing, or a mantle region becoming unreadable or readable again.

#### Scenario: A freeze between daily runs
- **WHEN** the guard freezes a scope at 14:20 UTC
- **THEN** a heartbeat written in that run lists the scope as frozen, and a reader taking the newest heartbeat sees it without waiting for the next day

#### Scenario: A mantle region stops being read
- **WHEN** the guard can't read mantle usage in us-east-1 on a run where it could before
- **THEN** a heartbeat written in that run shows us-east-1 as not read

### Requirement: Spend alone doesn't write a heartbeat, and the newest one is the latest state
Spend figures moving SHALL NOT count as a change. Each state-change heartbeat SHALL have its own id, and the daily heartbeat SHALL keep its id of one per day, so the newest heartbeat is always the guard's latest state.

#### Scenario: Nothing changed
- **WHEN** a run changes nothing but the spend figures
- **THEN** no heartbeat is written in that run

#### Scenario: The daily heartbeat
- **WHEN** the daily run writes its heartbeat on a day with earlier state-change heartbeats
- **THEN** it is recorded as that day's heartbeat, with the keys' expiry and the state, and the earlier ones stay

### Requirement: Two datasets per payer org
Each payer org SHALL use two datasets in the distributor's Jennah enterprise: a config dataset holding config versions, and an inbox dataset holding the guard's events. Their ids SHALL be `guardrail.<msp>.<payer>.config` and `guardrail.<msp>.<payer>.inbox`, so one MSP can have several payer orgs, and a dataset selector can reach one payer org or all of an MSP's.

#### Scenario: MSP reach by prefix
- **WHEN** a role holds dataset selector `guardrail.msp_a.*`
- **THEN** it reaches the config and inbox datasets of every payer org of MSP A, and no other MSP's

#### Scenario: One MSP with two payer orgs
- **WHEN** MSP A has payer accounts `123456789012` and `210987654321`, each with its own guard
- **THEN** each guard reads and writes only its own pair of datasets, and a role with selector `guardrail.msp_a.123456789012.*` reaches only the first pair

### Requirement: The table layouts are versioned in this repo
The tables of both datasets SHALL be defined in this repo with a layout version. A layout change SHALL only add tables or columns, so a guard written for an older layout keeps working against a newer one.

#### Scenario: An older guard on a newer layout
- **WHEN** the inbox gains a column a deployed guard does not know
- **THEN** the guard's writes still succeed

### Requirement: The guard holds two credentials
The guard SHALL use two Jennah credentials, stored in the payer account. The reader SHALL be able to read the config dataset and create, read and cancel approvals, and nothing else. The writer SHALL be able to write the inbox dataset, and nothing else. Neither SHALL be able to write the config dataset. A guard whose stack publishes prices SHALL also hold a price publisher credential, able to read and write the prices dataset and nothing else.

#### Scenario: A stolen writer cannot loosen
- **WHEN** someone uses the guard's writer credential to write a config version
- **THEN** Jennah refuses the write

#### Scenario: A stolen reader cannot loosen
- **WHEN** someone uses the guard's reader credential to write a config version or decide an approval
- **THEN** Jennah refuses both

#### Scenario: A stolen publisher cannot loosen
- **WHEN** someone uses the price publisher credential to write a config version, write the inbox, or decide an approval
- **THEN** Jennah refuses each

### Requirement: Config versions are written once
Writing a config version SHALL fail if that version already exists, so two concurrent publishers cannot both write the same version.

#### Scenario: Concurrent publishers
- **WHEN** two operators publish version 8 at the same time
- **THEN** exactly one write succeeds and the other is told the version already exists

### Requirement: Every guard action is an inbox event
The guard SHALL write one inbox event for each freeze, would-freeze, lift, applied config version, rejected config version, loosening approval raised, approved, rejected or expired, drift, and daily heartbeat. Each event SHALL carry a unique id, its time, its kind, the scope it concerns if any, the config version in force, and the guard's version.

#### Scenario: A freeze event
- **WHEN** scope `111122223333` is frozen while config version 4 is applied
- **THEN** an event of kind `freeze` naming that scope, version 4, the ceiling, threshold and actual cost is written to the inbox

#### Scenario: The daily heartbeat
- **WHEN** a day passes with no other event
- **THEN** a `heartbeat` event is written, so silence in the inbox means the guard is not running

### Requirement: Events are written at most once
An event SHALL keep the same id across retries, and each write SHALL use that id as its idempotency key, so a retried write never produces a second event.

#### Scenario: A lost response
- **WHEN** an event write times out after Jennah committed it, and the guard retries
- **THEN** the inbox holds the event once

### Requirement: Events survive Jennah being unreachable
When an event cannot be written, the guard SHALL keep it in a queue in the payer account and retry until it succeeds. An event that still fails after the queue's retention SHALL be kept in a dead-letter queue and alerted locally, never dropped silently.

#### Scenario: Jennah is down for an hour
- **WHEN** Jennah is unreachable for an hour during which a freeze happens
- **THEN** the freeze event is written to the inbox once Jennah is reachable again, with its original time

### Requirement: Loosening approvals identify their version
An approval the guard raises for a loosening SHALL carry the payer account and config version in its payload, show the loosening differences in its summary, and use a request key derived from the payer account and version, so a retry never raises a second approval.

#### Scenario: Approval content
- **WHEN** version 6 raises scope Y's ceiling from 50000 to 60000 USD
- **THEN** the approval summary shows that change and its payload names the payer account and version 6

### Requirement: The setup command creates an MSP's datasets
The CLI SHALL create an MSP's two datasets and declare their tables, using an operator's own Jennah credentials. It SHALL be safe to run again, and SHALL print the dataset selectors and permissions each guard credential needs.

#### Scenario: Running setup twice
- **WHEN** setup is run twice for MSP `msp_a`
- **THEN** both datasets and their tables exist once, and the second run reports that nothing changed

### Requirement: AI events and summaries reach the inbox
The guard SHALL write to the inbox an event for each AI cutoff and would-cut-off (cutoff id, account, the cap or tripwire, totals, and the top callers and models), each lift, and each stalled or resumed trail. Once an hour it SHALL write a usage summary per account and model with calls, input and output tokens, and estimated USD for that hour. It SHALL NOT write raw trail records or prompts to Jennah. The layout version SHALL stay the same, since existing events keep their shape.

#### Scenario: An hour of usage
- **WHEN** an account called two models during an hour
- **THEN** the inbox gets two summaries for that hour, one per model, with calls, tokens, and estimated USD

#### Scenario: A cutoff
- **WHEN** the AI pack cuts off an account
- **THEN** the inbox gets one cutoff event with its id, the reason, the totals, and the top callers and models

### Requirement: The reader reads shared prices
The guard's reader credential SHALL reach the enterprise's `guardrail.prices` dataset with read-only data access, in addition to its payer org's config dataset, and nothing more. `setup` SHALL create `guardrail.prices` and declare its tables when the enterprise has none, leave it unchanged otherwise, and print the reader's reach including it.

#### Scenario: One table for every MSP
- **WHEN** guards of two MSPs run in the same enterprise
- **THEN** both read the same `guardrail.prices`

#### Scenario: Setting up a second payer org
- **WHEN** `setup` runs for a payer org in an enterprise that already has `guardrail.prices`
- **THEN** the prices dataset is left unchanged and the printed reader reach names both datasets

### Requirement: The prices name is reserved
An MSP id SHALL NOT be `prices`, so that no MSP's datasets can be confused with the shared prices dataset. Validation of an MSP id SHALL refuse it, naming the reason.

#### Scenario: An MSP named prices
- **WHEN** an operator runs `setup` or `install-link` with `--msp prices`
- **THEN** the command fails, saying the id is reserved for the shared prices dataset

### Requirement: The inbox records the price version in use
When a guard starts using a new price version, it SHALL write a `prices_applied` event naming the version and, per chunk it uses, how many models the shared table raised, added, or listed lower than the release (and so ignored). Each AI cutoff and would-cutoff event SHALL name the price version in use.

#### Scenario: A new version is applied
- **WHEN** a guard starts using price version 12, which raises two prices and adds one model
- **THEN** a `prices_applied` event records version 12 with two raised and one added, and later cutoffs name version 12

### Requirement: The publisher key's expiry is reported and warned
A guard that publishes prices SHALL report the price publisher key's expiry in the daily heartbeat and warn before it expires, exactly as for its reader and writer keys.

#### Scenario: The publisher key expires soon
- **WHEN** the daily run finds the publisher key expires in 13 days
- **THEN** one alert says the price publisher key expires on that date and must be rotated, and the heartbeat records its expiry

### Requirement: Setup prints the publisher key's reach
`guardrail setup` SHALL print the reach the price publisher credential needs (the prices dataset, read and write) alongside the guard credentials, saying it is needed only in the one payer org that publishes prices.

#### Scenario: A first setup
- **WHEN** an operator runs setup for a payer org
- **THEN** the output lists the reader, the writer, and the price publisher with their dataset selectors and permissions

### Requirement: The heartbeat names the accounts it mentions
Each heartbeat SHALL carry the organization's name for each account its state mentions, when the guard can list the organization's accounts. A change in names alone SHALL NOT write a heartbeat, and a failure to list names SHALL NOT stop a heartbeat from being written.

#### Scenario: A cut-off account
- **WHEN** account 730335604511, named e2enormal, is cut off from AI
- **THEN** the heartbeat lists 730335604511 under the cutoffs and names it e2enormal

#### Scenario: Names can't be listed
- **WHEN** the guard can't list the organization's accounts on a run that writes a heartbeat
- **THEN** the heartbeat is written with ids only

#### Scenario: A rename
- **WHEN** an account mentioned in the state is renamed and nothing else changes
- **THEN** no heartbeat is written for it, and the next heartbeat carries the new name

### Requirement: A low config price is an inbox event
When the guard reports that a payer org's `ai.prices` entry is below the price it otherwise knows, it SHALL write a `price_override_low` event whose detail gives the model, the entry's input and output prices, and the known input and output prices, per 1,000 tokens. Its id SHALL be the same for the same model, entry, known price, and UTC day, so a retried write doesn't add a second event, while a report made again on a later day is its own event.

#### Scenario: A low entry
- **WHEN** the guard reports `openai.gpt-6.2-sol` at $0.0022 in and $0.011 out against a known $0.0025 in and $0.011 out
- **THEN** one `price_override_low` event carries the model, both prices, and the config version in force

### Requirement: Events don't wait on guard tasks
Writing queued events to the inbox SHALL NOT share the guard's one-at-a-time task slot. While Jennah is reachable, a queued event SHALL be written within a few minutes, however often the guard's pull, trail, daily, and other tasks run.

#### Scenario: The AI guard is on
- **WHEN** the trail task runs every minute and a pull applies a version
- **THEN** the `config_applied` event is in the inbox within 5 minutes

### Requirement: An event already in the inbox counts as delivered
When Jennah refuses an event's write as invalid, the guard SHALL check the inbox for the event's id. If the id is there, the queued event SHALL count as delivered and leave the queue, and the inbox SHALL keep the event first written under that id. If it isn't, the write SHALL be retried as for any other failure.

#### Scenario: The same id with different content
- **WHEN** an event is queued whose id the inbox already holds with a different time or detail
- **THEN** it leaves the queue on its next delivery attempt, the inbox keeps the first event, and nothing reaches the dead-letter queue

#### Scenario: An invalid event never written
- **WHEN** Jennah refuses an event as invalid and the inbox has no event with its id
- **THEN** it stays queued and is retried, and reaches the dead-letter queue and its alert if it never succeeds

### Requirement: Failed event writes are logged
Each failed attempt to write a queued event SHALL be logged in the payer account with the event's id and kind and the error, without the event's detail.

#### Scenario: Jennah is unreachable
- **WHEN** a write fails because Jennah can't be reached
- **THEN** the guard's outbox log has a line naming the event id, its kind, and the error

### Requirement: Each daily run writes its own heartbeat
The daily heartbeat's id SHALL be derived from its date and its content, so a second daily run on the same day with a different state writes its own heartbeat, while a retried write of the same heartbeat stays one event.

#### Scenario: A second daily run
- **WHEN** the daily task runs again on the same day after the state changed
- **THEN** the inbox holds both daily heartbeats, and no event is left undeliverable

### Requirement: The inbox holds the daily cost extract
The inbox dataset SHALL declare an `account_daily_costs` table keyed by account, then day, breakdown, and value, so that writes for many accounts spread across the table instead of all landing at its end. It SHALL be written only by the guard's writer key and read with its reader key. Its layout SHALL be versioned in this repo like the other tables, and `guardrail setup` SHALL add it to an existing inbox without changing the inbox's other tables or rows.

#### Scenario: Setup on an existing inbox adds the table
- **WHEN** `guardrail setup` runs for a payer org whose inbox predates the table
- **THEN** the inbox gains `account_daily_costs`, and its `events` table and rows are unchanged

#### Scenario: The writer key's reach is unchanged
- **WHEN** a guard writes `account_daily_costs` rows
- **THEN** it uses the writer key, which still reaches only the payer org's inbox dataset

#### Scenario: The table's key leads with the account
- **WHEN** the table is declared
- **THEN** its primary key is account id, day, breakdown, and value, in that order

### Requirement: An earlier daily_costs table is left unused
A `daily_costs` table left in an inbox by an earlier release SHALL be left as it is, with its rows, and no longer written.

#### Scenario: An inbox with the earlier table
- **WHEN** `guardrail setup` runs for a payer org whose inbox has the earlier `daily_costs` table
- **THEN** `daily_costs` and its rows are unchanged, and the guard writes only `account_daily_costs`

### Requirement: The heartbeat reports the extract's progress
When the extract is on, the heartbeat SHALL report the latest day fully extracted, the earliest day the backfill has reached, and whether the backfill is complete. When the extract is off, the heartbeat SHALL say so.

#### Scenario: A backfill in progress
- **WHEN** a guard is part way through its backfill
- **THEN** its heartbeat shows the earliest day written so far and that the backfill isn't complete

### Requirement: Every local alert is recorded in the inbox
Every local alert the guard's code sends SHALL also be recorded in the inbox as an event of kind `alert`, carrying the subject and message exactly as sent to the alert topic, the time it was sent, and whether the topic accepted it. Recording SHALL NOT delay or prevent the alert, and SHALL go through the same delivery as other events, so an alert sent while Jennah is unreachable is recorded once Jennah is reachable again. An alert the topic refused SHALL be recorded as not delivered.

#### Scenario: An alert is recorded as emailed
- **WHEN** the guard sends an alert naming account 111122223333, whose organization name is known
- **THEN** the inbox gains one `alert` event whose subject and message match the email, account name and payer prefix included, marked delivered

#### Scenario: Jennah is unreachable when an alert is sent
- **WHEN** the guard sends an alert while Jennah can't be reached
- **THEN** the email goes out, and the `alert` event reaches the inbox once Jennah is reachable again

#### Scenario: The topic refuses an alert
- **WHEN** publishing an alert to the topic fails
- **THEN** the inbox gains an `alert` event marked not delivered, with the error

#### Scenario: Alerts from the AI guard are recorded too
- **WHEN** the AI guard cuts off an account and alerts
- **THEN** that alert is recorded as an `alert` event like any other
