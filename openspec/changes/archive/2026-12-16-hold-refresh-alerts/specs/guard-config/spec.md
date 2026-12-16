## MODIFIED Requirements

### Requirement: An outage is alerted once, not on every pull
When refreshing config from Jennah fails, the guard SHALL publish one local alert. While it keeps failing, it SHALL publish a reminder at most every 6 hours, counted from when the failure started, saying since when. When a refresh succeeds again after an alert, it SHALL publish one alert saying it recovered and for how long it was failing. The outage state SHALL survive a restart.

#### Scenario: A two-hour outage
- **WHEN** every pull fails for two hours, then one succeeds
- **THEN** exactly two alerts are sent: one for the failure, and one on recovery naming the duration

#### Scenario: A long outage
- **WHEN** pulls keep failing for 13 hours
- **THEN** one alert is sent for the failure and reminders after 6 and 12 hours, and no others

#### Scenario: A restart during an outage
- **WHEN** the function restarts while pulls are failing
- **THEN** it does not send a new "started failing" alert

## ADDED Requirements

### Requirement: An unreachable Jennah is alerted once it lasts
When a refresh fails because Jennah can't be reached or doesn't answer in time, the guard SHALL send the alert only once refreshes have failed for 10 minutes, saying since when. A failure that ends sooner SHALL send no alert, neither for the failure nor for the recovery. Any other failure SHALL be alerted at once.

#### Scenario: A Jennah deploy
- **WHEN** one or two pulls in a row can't reach Jennah, and the next succeeds
- **THEN** no alert is sent, and a later failure starts its own 10 minutes

#### Scenario: Jennah stays down
- **WHEN** pulls can't reach Jennah from 10:00, and the function restarts at 10:07
- **THEN** one alert is sent at about 10:10, saying refresh has been failing since 10:00

#### Scenario: An expired key
- **WHEN** Jennah refuses the guard's key on a pull
- **THEN** the alert is sent on that pull
