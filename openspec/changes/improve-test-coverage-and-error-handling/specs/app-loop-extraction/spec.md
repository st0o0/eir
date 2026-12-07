## ADDED Requirements

### Requirement: Event loop is testable in isolation

The event processing loop SHALL be extracted into a testable method that accepts event and error channels, enabling deterministic testing without a Docker client.

#### Scenario: Event triggers classify and heal

- **WHEN** an event arrives on the event channel
- **THEN** the app calls `detector.Classify`, then `healer.Heal`, then `metrics.RecordHeal` in sequence

### Requirement: Error channel causes graceful exit

The event loop SHALL return an error when the Docker error channel delivers one.

#### Scenario: Docker error exits loop

- **WHEN** an error arrives on the error channel
- **THEN** `run()` returns that error

### Requirement: Context cancellation causes clean exit

The event loop SHALL exit without error when its context is cancelled.

#### Scenario: Context done exits loop

- **WHEN** the context is cancelled
- **THEN** `run()` returns nil
