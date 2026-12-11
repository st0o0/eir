package detector

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/moby/moby/api/types/container"
	dockersdk "github.com/moby/moby/client"

	"github.com/st0o0/eir/internal/watcher"
)

type mockClient struct {
	containers     []container.Summary
	inspectResults map[string]container.InspectResponse
}

func (m *mockClient) ContainerList(_ context.Context, opts dockersdk.ContainerListOptions) (dockersdk.ContainerListResult, error) {
	if len(opts.Filters) > 0 {
		var filtered []container.Summary
		labelFilters := opts.Filters["label"]
		for _, c := range m.containers {
			info := m.inspectResults[c.ID]
			for lf := range labelFilters {
				parts := splitLabel(lf)
				if len(parts) == 2 && info.Config != nil && info.Config.Labels[parts[0]] == parts[1] {
					filtered = append(filtered, c)
				}
			}
		}
		return dockersdk.ContainerListResult{Items: filtered}, nil
	}
	return dockersdk.ContainerListResult{Items: m.containers}, nil
}

func splitLabel(s string) []string {
	for i, c := range s {
		if c == '=' {
			return []string{s[:i], s[i+1:]}
		}
	}
	return []string{s}
}

func (m *mockClient) ContainerInspect(_ context.Context, id string, _ dockersdk.ContainerInspectOptions) (dockersdk.ContainerInspectResult, error) {
	if info, ok := m.inspectResults[id]; ok {
		return dockersdk.ContainerInspectResult{Container: info}, nil
	}
	return dockersdk.ContainerInspectResult{}, fmt.Errorf("container %s not found", id)
}

func (m *mockClient) ContainerStart(context.Context, string, dockersdk.ContainerStartOptions) (dockersdk.ContainerStartResult, error) {
	return dockersdk.ContainerStartResult{}, nil
}
func (m *mockClient) ContainerStop(context.Context, string, dockersdk.ContainerStopOptions) (dockersdk.ContainerStopResult, error) {
	return dockersdk.ContainerStopResult{}, nil
}
func (m *mockClient) ContainerRemove(context.Context, string, dockersdk.ContainerRemoveOptions) (dockersdk.ContainerRemoveResult, error) {
	return dockersdk.ContainerRemoveResult{}, nil
}
func (m *mockClient) ContainerCreate(context.Context, dockersdk.ContainerCreateOptions) (dockersdk.ContainerCreateResult, error) {
	return dockersdk.ContainerCreateResult{}, nil
}
func (m *mockClient) ContainerRestart(context.Context, string, dockersdk.ContainerRestartOptions) (dockersdk.ContainerRestartResult, error) {
	return dockersdk.ContainerRestartResult{}, nil
}
func (m *mockClient) Events(context.Context, dockersdk.EventsListOptions) dockersdk.EventsResult {
	return dockersdk.EventsResult{}
}
func (m *mockClient) Ping(context.Context, dockersdk.PingOptions) (dockersdk.PingResult, error) {
	return dockersdk.PingResult{}, nil
}
func (m *mockClient) Close() error { return nil }

var discardLogger = slog.New(slog.NewTextHandler(io.Discard, nil))

func TestClassify_DieEvent(t *testing.T) {
	t.Parallel()
	d := New(&mockClient{}, "inspect", discardLogger)

	_, _, ok := d.Classify(context.Background(), watcher.Event{
		MasterName:  "vpn",
		Action:      "die",
		ContainerID: "aabbccddee112233",
		Time:        time.Now(),
	})

	if ok {
		t.Error("die events should not trigger healing")
	}
}

func TestClassify_RestartCase(t *testing.T) {
	t.Parallel()
	client := &mockClient{
		containers: []container.Summary{
			{ID: "dep111111111111"},
		},
		inspectResults: map[string]container.InspectResponse{
			"dep111111111111": {
				Name:  "/sidecar",
				State: &container.State{Running: true},
				HostConfig: &container.HostConfig{
					NetworkMode: "container:vpn",
				},
				Config: &container.Config{},
			},
		},
	}

	d := New(client, "inspect", discardLogger)
	masterID := "master1111111111"

	d.lastKnownIDs["vpn"] = masterID

	classification, deps, ok := d.Classify(context.Background(), watcher.Event{
		MasterName:  "vpn",
		Action:      "start",
		ContainerID: masterID,
		Time:        time.Now(),
	})

	if !ok {
		t.Fatal("start event should trigger healing")
	}
	if classification != RestartCase {
		t.Errorf("classification = %v, want RestartCase", classification)
	}
	if len(deps) != 1 {
		t.Fatalf("deps = %d, want 1", len(deps))
	}
	if deps[0].Name != "sidecar" {
		t.Errorf("dep name = %q, want 'sidecar'", deps[0].Name)
	}
	if !deps[0].WasRunning {
		t.Error("dep should have been running")
	}
}

func TestClassify_RecreateCase(t *testing.T) {
	t.Parallel()
	client := &mockClient{
		containers:     []container.Summary{},
		inspectResults: map[string]container.InspectResponse{},
	}

	d := New(client, "inspect", discardLogger)
	d.lastKnownIDs["vpn"] = "oldid11111111111"

	classification, _, ok := d.Classify(context.Background(), watcher.Event{
		MasterName:  "vpn",
		Action:      "start",
		ContainerID: "newid22222222222",
		Time:        time.Now(),
	})

	if !ok {
		t.Fatal("start event should trigger healing")
	}
	if classification != RecreateCase {
		t.Errorf("classification = %v, want RecreateCase", classification)
	}
}

func TestClassify_FirstSeen(t *testing.T) {
	t.Parallel()
	client := &mockClient{
		containers:     []container.Summary{},
		inspectResults: map[string]container.InspectResponse{},
	}

	d := New(client, "inspect", discardLogger)

	classification, _, ok := d.Classify(context.Background(), watcher.Event{
		MasterName:  "vpn",
		Action:      "start",
		ContainerID: "first111111111111",
		Time:        time.Now(),
	})

	if !ok {
		t.Fatal("first start event should trigger healing")
	}
	if classification != RecreateCase {
		t.Errorf("classification = %v, want RecreateCase for first-seen", classification)
	}
}

func TestClassify_RecreateCase_DiscoversByPreviousID(t *testing.T) {
	t.Parallel()
	oldMasterID := "oldmaster111111111"
	newMasterID := "newmaster222222222"

	client := &mockClient{
		containers: []container.Summary{
			{ID: "dep111111111111"},
		},
		inspectResults: map[string]container.InspectResponse{
			"dep111111111111": {
				Name:  "/sidecar",
				State: &container.State{Running: true},
				HostConfig: &container.HostConfig{
					NetworkMode: container.NetworkMode("container:" + oldMasterID),
				},
				Config: &container.Config{},
			},
		},
	}

	d := New(client, "inspect", discardLogger)
	d.lastKnownIDs["vpn"] = oldMasterID

	classification, deps, ok := d.Classify(context.Background(), watcher.Event{
		MasterName:  "vpn",
		Action:      "start",
		ContainerID: newMasterID,
		Time:        time.Now(),
	})

	if !ok {
		t.Fatal("recreate start event should trigger healing")
	}
	if classification != RecreateCase {
		t.Errorf("classification = %v, want RecreateCase", classification)
	}
	if len(deps) != 1 {
		t.Fatalf("deps = %d, want 1", len(deps))
	}
	if deps[0].Name != "sidecar" {
		t.Errorf("dep name = %q, want 'sidecar'", deps[0].Name)
	}
}

func TestDiscoverByLabel(t *testing.T) {
	t.Parallel()
	client := &mockClient{
		containers: []container.Summary{
			{ID: "labeled11111111"},
		},
		inspectResults: map[string]container.InspectResponse{
			"labeled11111111": {
				Name:  "/labeled-dep",
				State: &container.State{Running: false},
				HostConfig: &container.HostConfig{
					NetworkMode: "container:vpn",
				},
				Config: &container.Config{
					Labels: map[string]string{"eir.master": "vpn"},
				},
			},
		},
	}

	d := New(client, "label", discardLogger)
	d.lastKnownIDs["vpn"] = "oldvpn111111111"

	_, deps, ok := d.Classify(context.Background(), watcher.Event{
		MasterName:  "vpn",
		Action:      "start",
		ContainerID: "newvpn222222222",
		Time:        time.Now(),
	})

	if !ok {
		t.Fatal("should trigger healing")
	}
	if len(deps) != 1 {
		t.Fatalf("deps = %d, want 1", len(deps))
	}
	if deps[0].Name != "labeled-dep" {
		t.Errorf("dep name = %q, want 'labeled-dep'", deps[0].Name)
	}
}
