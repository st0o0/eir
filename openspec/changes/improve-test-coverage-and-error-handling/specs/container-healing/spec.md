## MODIFIED Requirements

### Requirement: Retry with exponential backoff

The system SHALL retry failed healing operations with exponential backoff up to a configurable maximum number of attempts. When multiple dependents fail, the returned error SHALL preserve individual error identity via `errors.Join` so that callers can use `errors.Is`/`errors.As` on each failure.

#### Scenario: Retry on failure

- **GIVEN** `EIR_MAX_RETRIES=3` and `EIR_RETRY_BACKOFF=5s`
- **WHEN** a heal operation fails
- **THEN** it retries after 5s, 10s, 20s, then gives up

#### Scenario: All retries exhausted

- **GIVEN** `EIR_MAX_RETRIES=3`
- **WHEN** all 3 retry attempts fail
- **THEN** the error is logged and eir continues with the next dependent

#### Scenario: Multiple dependent failures preserve error identity

- **GIVEN** dependents `app1` and `app2` both fail healing
- **WHEN** `Heal()` returns the aggregated error
- **THEN** `errors.Is(err, app1Err)` and `errors.Is(err, app2Err)` both return true
