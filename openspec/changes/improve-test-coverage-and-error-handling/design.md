## Context

A code quality audit identified three issues in eir: the healer loses error identity when aggregating multiple healing failures, the watcher package (the event-driven core) has zero test coverage, and the cmd/eir entrypoint embeds orchestration logic that can't be tested in isolation. All three are independent and can be addressed in sequence.

## Goals / Non-Goals

**Goals:**
- Preserve individual error unwrapping in `Heal()` return values
- Reach ~70% test coverage for the watcher package via channel-based mock testing
- Make the event loop orchestration testable by extracting it from `main()`

**Non-Goals:**
- Changing watcher's production behavior or Docker event filtering
- Full cmd/eir coverage (Docker client creation, signal setup remain untestable glue)
- Changing the Classification enum type (already has a manual `String()` method, works fine)

## Decisions

### 1. errors.Join over fmt.Errorf for aggregated errors

`errors.Join(errs...)` replaces `fmt.Errorf("healing errors: %v", errs)`. This preserves the error chain so `errors.Is`/`errors.As` work on individual errors. The only consumer logs the error (`main.go:114`), so the message format change (newline-separated vs bracketed list) has no behavioral impact.

**Alternative:** Wrapping with a custom `HealError` type. Rejected — overengineered for a logged-only error.

### 2. Channel-based mock for watcher tests

The `Client` interface already exposes `Events()` returning `(<-chan events.Message, <-chan error)`. The mock injects pre-loaded channels that the test controls. This avoids needing a real Docker daemon or complex HTTP mocking.

**Alternative:** `httptest` server faking the Docker API. Rejected — fragile, couples tests to Docker's HTTP protocol.

**Constraint:** Mock container IDs must be ≥12 characters because `watcher.go` line 73 truncates with `[:12]` for logging.

### 3. App struct for event loop extraction

Extract the select loop into `app.run(ctx, events, errs)` on a struct holding detector, healer, metrics, and logger. This keeps `main()` as thin glue (create deps → call `app.run`) while making the orchestration deterministically testable.

**Alternative:** Standalone `run()` function with 7 parameters. Rejected — the struct groups related deps cleanly and avoids a long parameter list.

## Risks / Trade-offs

- [Error message format change] → Only consumed by `slog.Error` in main.go. No parsers depend on the format.
- [Watcher mock fidelity] → Channel-based mocks don't exercise Docker SDK serialization. Mitigated by existing e2e tests that use a real Docker daemon.
- [app struct in cmd/eir] → Adds a type to a package that previously had none. The struct is package-private and thin, so the complexity cost is minimal.
