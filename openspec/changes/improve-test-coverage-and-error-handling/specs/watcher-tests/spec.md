## ADDED Requirements

### Requirement: Watcher converts Docker events to domain events

The watcher SHALL convert Docker `events.Message` values into `watcher.Event` values with correct field mapping.

#### Scenario: Normal container event

- **WHEN** Docker emits a container event with name `mycontainer`, action `start`, ID `abcdef123456abcd`, and Unix timestamp
- **THEN** `Watch()` sends an `Event` on the output channel with matching Name, Action, ContainerID, and Time fields

### Requirement: Watcher propagates Docker errors

The watcher SHALL forward Docker event stream errors to the error channel and exit cleanly.

#### Scenario: Docker error on event stream

- **WHEN** Docker sends an error on the error channel
- **THEN** `Watch()` forwards the error to its own error channel and the goroutine exits

### Requirement: Watcher exits on context cancellation

The watcher SHALL stop cleanly when its context is cancelled.

#### Scenario: Context cancelled

- **WHEN** the context passed to `Watch()` is cancelled
- **THEN** the goroutine exits without sending further events or errors

### Requirement: Watcher exits on channel close

The watcher SHALL handle the Docker message channel closing gracefully.

#### Scenario: Message channel closed

- **WHEN** Docker closes the message channel
- **THEN** the goroutine exits cleanly

### Requirement: Watcher does not leak goroutines under backpressure

The watcher SHALL exit cleanly even when the output channel is blocked.

#### Scenario: Backpressure with context cancel

- **WHEN** the output channel is full (not being read) and the context is cancelled
- **THEN** the goroutine exits without blocking indefinitely
