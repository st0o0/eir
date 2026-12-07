## Why

A code quality audit found that the healer package silently loses error identity by formatting `[]error` with `%v`, the watcher package has 0% test coverage despite being the event-driven core, and the cmd/eir entrypoint buries orchestration logic that's hard to test. Fixing these improves correctness, debuggability, and confidence in the most critical code paths.

## What Changes

- Replace `fmt.Errorf("healing errors: %v", errs)` with `errors.Join(errs...)` in `healer.Heal` so individual errors remain unwrappable via `errors.Is`/`errors.As`.
- Add comprehensive tests for `watcher.Watch()` using a mock Docker client that feeds canned events through channels.
- Extract the event loop from `cmd/eir/main.go` into a testable `app.run()` method, covering the Classify → Heal → RecordHeal orchestration.

## Capabilities

### New Capabilities

- `watcher-tests`: Test suite for the watcher package covering event conversion, error propagation, context cancellation, channel close, and backpressure scenarios.
- `app-loop-extraction`: Testable event-loop extraction from cmd/eir enabling orchestration tests for the Classify → Heal → RecordHeal flow.

### Modified Capabilities

- `container-healing`: `Heal()` error return changes from formatted string to `errors.Join` output, preserving individual error unwrapping.

## Impact

- `internal/healer/healer.go` — 2-line change + import
- `internal/watcher/watcher_test.go` — new file (~100 lines)
- `cmd/eir/main.go` — refactor event loop into `app` struct method
- `cmd/eir/app_test.go` — new file (~80 lines)
- No API or dependency changes. No breaking changes to external behavior.
