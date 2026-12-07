## 1. errors.Join in healer

- [x] 1.1 Replace `fmt.Errorf("healing errors: %v", errs)` with `errors.Join(errs...)` in `internal/healer/healer.go`
- [x] 1.2 Add test case to `internal/healer/healer_test.go` verifying that when multiple dependents fail, `errors.Is` matches each individual error in the returned aggregate

## 2. Watcher tests

- [x] 2.1 Create `internal/watcher/watcher_test.go` with a `mockClient` struct implementing the `Client` interface via pre-loaded channels
- [x] 2.2 Add `TestWatch_NormalEvent` — send a Docker `events.Message`, assert the output `Event` has correct Name, Action, ContainerID (≥12 chars), and Time
- [x] 2.3 Add `TestWatch_DockerError` — send an error on the error channel, assert it is forwarded to the watcher's error channel and the goroutine exits
- [x] 2.4 Add `TestWatch_ContextCancellation` — cancel the context, assert the goroutine exits without sending events or errors
- [x] 2.5 Add `TestWatch_ChannelClose` — close the message channel, assert clean goroutine exit
- [x] 2.6 Add `TestWatch_BackpressureCancel` — block the output channel, cancel context, assert no goroutine leak

## 3. Extract app.run() from cmd/eir

- [x] 3.1 Define `app` struct in `cmd/eir/main.go` holding detector, healer, metrics, logger
- [x] 3.2 Extract the event loop (lines 79-121) into `(a *app) run(ctx, events, errs) error`
- [x] 3.3 Update `main()` to construct `app` and call `a.run()`
- [x] 3.4 Create `cmd/eir/app_test.go` with `TestRun_EventTriggersClassifyAndHeal` — send an event, assert Classify → Heal → RecordHeal sequence
- [x] 3.5 Add `TestRun_ErrorChannelExitsWithError` — send error on errCh, assert `run()` returns it
- [x] 3.6 Add `TestRun_ContextDoneExitsCleanly` — cancel context, assert `run()` returns nil

## 4. Verification

- [x] 4.1 Run `go test ./...` — all tests pass
- [x] 4.2 Run `go vet ./...` — no issues
- [ ] 4.3 Run `golangci-lint run` — no new warnings (golangci-lint not available as system command)
