# Spec Delta

## ADDED Requirements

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
