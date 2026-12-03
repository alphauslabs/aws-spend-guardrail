# learning-agent Specification

## Purpose

An advisor that reads each payer org's guardrail record in Jennah, checks the guard's decisions and health against its config, reviews every alert it sent, and tells the MSP's approvers and Alphaus when something is off. It never acts on AWS and never changes config.

## ADDED Requirements

### Requirement: One agent per MSP, memory per payer org
The agent SHALL act for each MSP as that MSP's own Jennah agent, with a key that reaches only the MSP's guardrail datasets (`guardrail.<msp>.*`), that agent, and its memory scopes, and SHALL keep what it remembers about each payer org in that payer org's own memory scope. One program SHALL serve every MSP.

#### Scenario: Two MSPs
- **WHEN** the job runs for MSPs `a` and `b`
- **THEN** it reads `a`'s datasets only with `a`'s key and `b`'s only with `b`'s, and writes each MSP's findings to that MSP's agent

#### Scenario: A payer org leaves
- **WHEN** an MSP removes a payer org and erases its memory scope
- **THEN** nothing the agent remembered about that payer org remains, and the MSP's other payer orgs are unaffected

### Requirement: The agent never acts
The agent SHALL NOT call AWS on a payer org's behalf, publish config versions, decide approvals, or attach or detach any policy. Its only outputs SHALL be its own execution log, its memory, and approvals it creates as questions.

#### Scenario: A broken rule found
- **WHEN** the agent finds a freeze lifted against its `stay_frozen` setting
- **THEN** it asks the MSP's approvers about it, and the freeze is left as the guard left it

### Requirement: Auditor checks run on every new record
On each run, for each payer org, the agent SHALL check the config versions, events, heartbeats, and daily costs recorded since its last run against the auditor rules, and SHALL report a finding for each rule broken.

#### Scenario: Nothing wrong
- **WHEN** a month's record breaks none of the rules
- **THEN** no finding is reported

### Requirement: Rules about freezes and lifts
The auditor SHALL flag a `stay_frozen` freeze lifted within a day of a period start; a `budget_raised` lift whose raise was applied in an earlier period; a `stay_frozen` freeze with no `freeze_carried` after a new period starts; and a freeze shown in a heartbeat with no `freeze` event.

#### Scenario: A stale raise lifts a freeze
- **WHEN** a `lift` with reason `budget_raised` happens on the 1st, and the raise it relied on was applied on the 28th of the month before
- **THEN** the next run reports a finding naming the scope, the lift, and the raise

### Requirement: Rules about the guard's health
The auditor SHALL flag no daily heartbeat for over 26 hours; `drift` on three days in a row; a stalled trail, or a trail backlog larger at each of three runs an hour apart; an AI section configured while the heartbeat shows the AI guard not running; a key expiring within 14 days; the cost extract more than two days behind; and a guard more than one minor release behind.

#### Scenario: The AI guard isn't running
- **WHEN** a payer org's config has an AI section and its heartbeats for an hour show no trail being read
- **THEN** the next run reports a finding that the AI guard isn't running

### Requirement: Rules about the guard's own cost
The auditor SHALL flag the payer account's daily Cost Explorer cost more than doubling against its 14-day median.

#### Scenario: A guard calling Cost Explorer too often
- **WHEN** the payer account's `AWS Cost Explorer` cost is 0.20 USD a day for 14 days and then 1.80 USD in a day
- **THEN** the daily pass reports a finding naming the service and both amounts

### Requirement: Every alert gets a verdict
For each `alert` event since its last run, the agent SHALL have a model state what the alert claims and what in it looks unusual, SHALL check each claim against its source by code, and SHALL record a verdict: `fine`, `explained` (with the explanation), or `wrong`.

#### Scenario: Noise
- **WHEN** an alert says an account's AI spend was counted mostly from the bill after it rose from 0.03 to 0.09 USD
- **THEN** the verdict is `wrong`, saying the amount is too small to matter

### Requirement: A verdict rests on checked data
Claims SHALL be checked against the payer org's events, config, heartbeat, and daily costs, or the public AWS Price List for price changes. A claim the code can't check SHALL be recorded as `explained` with the reason it couldn't be checked, never as `fine`.

#### Scenario: A price that looks odd but is right
- **WHEN** an alert says a new model's flex price equals its standard price, and the Price List lists them equal
- **THEN** the verdict is `explained`, with that explanation

#### Scenario: A claim nothing can check
- **WHEN** an alert claims something no checker covers
- **THEN** the verdict is `explained`, saying the claim wasn't checked and why

### Requirement: People hear about what matters, once
The agent SHALL send each finding and each `wrong` verdict to the MSP's approvers as a Jennah approval worded as a question, with the evidence, and to Alphaus. It SHALL write every finding and verdict to its execution log, and SHALL NOT raise the same finding again while the condition behind it lasts. `fine` and `explained` verdicts SHALL only be logged.

#### Scenario: A lasting condition
- **WHEN** the same key stays within 14 days of expiry for a week
- **THEN** one question is sent, not one per run

#### Scenario: A condition that returns
- **WHEN** a trail stalls, recovers, and stalls again a week later
- **THEN** a question is sent for each stall

### Requirement: The agent runs on its own schedule
The agent SHALL run at least hourly for the auditor checks and alert review, and once a day for checks over daily data, and a failed run SHALL be retried on the next run without missing or repeating records.

#### Scenario: A run fails midway
- **WHEN** a run fails after checking one payer org of an MSP
- **THEN** the next run checks the rest of that MSP's records from where each payer org's last successful check stopped
