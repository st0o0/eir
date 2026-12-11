package main

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/moby/moby/api/types/container"
	dockersdk "github.com/moby/moby/client"
	"github.com/prometheus/client_golang/prometheus"

	"github.com/st0o0/eir/internal/detector"
	"github.com/st0o0/eir/internal/healer"
	"github.com/st0o0/eir/internal/metrics"
	"github.com/st0o0/eir/internal/watcher"
)

type mockClient struct {
	containers []container.Summary
	inspects   map[string]container.InspectResponse
}

func (m *mockClient) ContainerList(_ context.Context, _ dockersdk.ContainerListOptions) (dockersdk.ContainerListResult, error) {
	return dockersdk.ContainerListResult{Items: m.containers}, nil
}

func (m *mockClient) ContainerInspect(_ context.Context, id string, _ dockersdk.ContainerInspectOptions) (dockersdk.ContainerInspectResult, error) {
	if resp, ok := m.inspects[id]; ok {
		return dockersdk.ContainerInspectResult{Container: resp}, nil
	}
	return dockersdk.ContainerInspectResult{}, fmt.Errorf("no such container: %s", id)
}

func (m *mockClient) ContainerStart(_ context.Context, _ string, _ dockersdk.ContainerStartOptions) (dockersdk.ContainerStartResult, error) {
	return dockersdk.ContainerStartResult{}, nil
}

func (m *mockClient) ContainerStop(_ context.Context, _ string, _ dockersdk.ContainerStopOptions) (dockersdk.ContainerStopResult, error) {
	return dockersdk.ContainerStopResult{}, nil
}

func (m *mockClient) ContainerRemove(_ context.Context, _ string, _ dockersdk.ContainerRemoveOptions) (dockersdk.ContainerRemoveResult, error) {
	return dockersdk.ContainerRemoveResult{}, nil
}

func (m *mockClient) ContainerCreate(_ context.Context, _ dockersdk.ContainerCreateOptions) (dockersdk.ContainerCreateResult, error) {
	return dockersdk.ContainerCreateResult{ID: "new123456789"}, nil
}

func (m *mockClient) ContainerRestart(_ context.Context, _ string, _ dockersdk.ContainerRestartOptions) (dockersdk.ContainerRestartResult, error) {
	return dockersdk.ContainerRestartResult{}, nil
}

func (m *mockClient) Events(_ context.Context, _ dockersdk.EventsListOptions) dockersdk.EventsResult {
	return dockersdk.EventsResult{}
}

func (m *mockClient) Ping(_ context.Context, _ dockersdk.PingOptions) (dockersdk.PingResult, error) {
	return dockersdk.PingResult{}, nil
}

func (m *mockClient) Close() error { return nil }

var discardLogger = slog.New(slog.NewTextHandler(io.Discard, nil))

func newTestApp(t *testing.T) *app {
	t.Helper()
	mc := &mockClient{
		containers: []container.Summary{
			{ID: "dep111111111111", Names: []string{"/sidecar"}},
		},
		inspects: map[string]container.InspectResponse{
			"dep111111111111": {
				Name:  "/sidecar",
				State: &container.State{Running: true},
				HostConfig: &container.HostConfig{
					NetworkMode: "container:vpn",
				},
				Config: &container.Config{Image: "myapp:latest"},
			},
		},
	}
	reg := prometheus.NewRegistry()
	return &app{
		detector: detector.New(mc, "inspect", discardLogger),
		healer:   healer.New(mc, 0, 0, time.Millisecond, discardLogger),
		metrics:  metrics.New(reg),
		logger:   discardLogger,
	}
}

func TestRun_EventTriggersClassifyAndHeal(t *testing.T) {
	t.Parallel()
	a := newTestApp(t)
	eventCh := make(chan watcher.Event, 1)
	errCh := make(chan error, 1)

	ctx, cancel := context.WithCancel(context.Background())

	eventCh <- watcher.Event{
		MasterName:  "vpn",
		Action:      "start",
		ContainerID: "master123456789012",
		Time:        time.Now(),
	}

	go func() {
		// Give run() time to process the event, then shut down
		time.Sleep(100 * time.Millisecond)
		cancel()
	}()

	err := a.run(ctx, eventCh, errCh)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestRun_ErrorChannelExitsWithError(t *testing.T) {
	t.Parallel()
	a := newTestApp(t)
	eventCh := make(chan watcher.Event, 1)
	errCh := make(chan error, 1)

	ctx := context.Background()
	sentinel := fmt.Errorf("docker connection lost")
	errCh <- sentinel

	err := a.run(ctx, eventCh, errCh)
	if err == nil {
		t.Fatal("expected error from errCh")
	}
	if err.Error() != sentinel.Error() {
		t.Errorf("error = %q, want %q", err, sentinel)
	}
}

func TestRun_ContextDoneExitsCleanly(t *testing.T) {
	t.Parallel()
	a := newTestApp(t)
	eventCh := make(chan watcher.Event)
	errCh := make(chan error)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	err := a.run(ctx, eventCh, errCh)
	if err != nil {
		t.Fatalf("expected nil error on context cancel, got: %v", err)
	}
}
