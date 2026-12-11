package watcher

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/moby/moby/api/types/events"
	dockersdk "github.com/moby/moby/client"
)

type mockClient struct {
	msgCh chan events.Message
	errCh chan error
}

func (m *mockClient) Events(_ context.Context, _ dockersdk.EventsListOptions) dockersdk.EventsResult {
	return dockersdk.EventsResult{Messages: m.msgCh, Err: m.errCh}
}

func (m *mockClient) ContainerList(_ context.Context, _ dockersdk.ContainerListOptions) (dockersdk.ContainerListResult, error) {
	return dockersdk.ContainerListResult{Items: nil}, nil
}

func (m *mockClient) ContainerInspect(_ context.Context, _ string, _ dockersdk.ContainerInspectOptions) (dockersdk.ContainerInspectResult, error) {
	return dockersdk.ContainerInspectResult{}, nil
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
	return dockersdk.ContainerCreateResult{}, nil
}

func (m *mockClient) ContainerRestart(_ context.Context, _ string, _ dockersdk.ContainerRestartOptions) (dockersdk.ContainerRestartResult, error) {
	return dockersdk.ContainerRestartResult{}, nil
}

func (m *mockClient) Ping(_ context.Context, _ dockersdk.PingOptions) (dockersdk.PingResult, error) {
	return dockersdk.PingResult{}, nil
}

func (m *mockClient) Close() error { return nil }

var discardLogger = slog.New(slog.NewTextHandler(io.Discard, nil))

func newMockClient() *mockClient {
	return &mockClient{
		msgCh: make(chan events.Message, 1),
		errCh: make(chan error, 1),
	}
}

func TestWatch_NormalEvent(t *testing.T) {
	t.Parallel()
	mc := newMockClient()
	w := New(mc, []string{"vpn"}, discardLogger)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	out, errCh := w.Watch(ctx)

	now := time.Now()
	mc.msgCh <- events.Message{
		Action: events.Action("start"),
		Actor: events.Actor{
			ID:         "abcdef123456abcd",
			Attributes: map[string]string{"name": "vpn"},
		},
		Time:     now.Unix(),
		TimeNano: 0,
	}

	select {
	case ev := <-out:
		if ev.MasterName != "vpn" {
			t.Errorf("MasterName = %q, want %q", ev.MasterName, "vpn")
		}
		if ev.Action != "start" {
			t.Errorf("Action = %q, want %q", ev.Action, "start")
		}
		if ev.ContainerID != "abcdef123456abcd" {
			t.Errorf("ContainerID = %q, want %q", ev.ContainerID, "abcdef123456abcd")
		}
		if ev.Time.Unix() != now.Unix() {
			t.Errorf("Time = %v, want %v", ev.Time.Unix(), now.Unix())
		}
	case err := <-errCh:
		t.Fatalf("unexpected error: %v", err)
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for event")
	}
}

func TestWatch_DockerError(t *testing.T) {
	t.Parallel()
	mc := newMockClient()
	w := New(mc, []string{"vpn"}, discardLogger)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	out, errCh := w.Watch(ctx)

	mc.errCh <- fmt.Errorf("connection lost")

	select {
	case err := <-errCh:
		if err == nil {
			t.Fatal("expected non-nil error")
		}
	case <-out:
		t.Fatal("unexpected event on out channel")
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for error")
	}
}

func TestWatch_ContextCancellation(t *testing.T) {
	t.Parallel()
	mc := newMockClient()
	w := New(mc, []string{"vpn"}, discardLogger)

	ctx, cancel := context.WithCancel(context.Background())
	out, errCh := w.Watch(ctx)

	cancel()

	// Both channels should be closed without sending anything
	for ev := range out {
		t.Fatalf("unexpected event: %+v", ev)
	}
	for err := range errCh {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestWatch_ChannelClose(t *testing.T) {
	t.Parallel()
	mc := newMockClient()
	w := New(mc, []string{"vpn"}, discardLogger)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	out, errCh := w.Watch(ctx)

	close(mc.msgCh)

	// Goroutine should exit cleanly, closing both output channels
	for ev := range out {
		t.Fatalf("unexpected event: %+v", ev)
	}
	for err := range errCh {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestWatch_BackpressureCancel(t *testing.T) {
	t.Parallel()
	mc := &mockClient{
		msgCh: make(chan events.Message, 1),
		errCh: make(chan error, 1),
	}
	w := New(mc, []string{"vpn"}, discardLogger)

	ctx, cancel := context.WithCancel(context.Background())

	// Use unbuffered out channel (default from Watch) — it blocks if nobody reads
	out, errCh := w.Watch(ctx)

	// Send a message that will block on the out channel (nobody is reading it)
	mc.msgCh <- events.Message{
		Action: events.Action("start"),
		Actor: events.Actor{
			ID:         "abcdef123456abcd",
			Attributes: map[string]string{"name": "vpn"},
		},
		Time: time.Now().Unix(),
	}

	// Give the goroutine time to pick up the message and block on out<-
	time.Sleep(50 * time.Millisecond)

	// Cancel should unblock the goroutine
	cancel()

	// Drain and verify channels close
	timeout := time.After(2 * time.Second)
	drained := false
	for !drained {
		select {
		case _, ok := <-out:
			if !ok {
				drained = true
			}
		case <-timeout:
			t.Fatal("goroutine leaked: channels not closed after context cancel under backpressure")
		}
	}

	// errCh should also close
	select {
	case _, ok := <-errCh:
		if !ok {
			return
		}
	case <-time.After(time.Second):
		t.Fatal("errCh not closed")
	}
}
