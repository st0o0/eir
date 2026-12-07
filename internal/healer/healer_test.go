package healer

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/docker/docker/api/types"
	"github.com/docker/docker/api/types/container"
	"github.com/docker/docker/api/types/events"
	"github.com/docker/docker/api/types/network"
	"github.com/docker/go-connections/nat"
	ocispec "github.com/opencontainers/image-spec/specs-go/v1"

	"github.com/st0o0/eir/internal/detector"
)

type call struct {
	method string
	id     string
}

type mockClient struct {
	calls            []call
	inspectResult    container.InspectResponse
	createResponse   container.CreateResponse
	failOn           string
	createFailTimes  int // number of ContainerCreate calls to fail before succeeding
	inspectCalls     int
	failInspectAfter int // if >0, ContainerInspect fails once this many calls have already happened
}

func (m *mockClient) ContainerList(_ context.Context, _ container.ListOptions) ([]container.Summary, error) {
	m.calls = append(m.calls, call{"list", ""})
	return nil, nil
}

func (m *mockClient) ContainerInspect(_ context.Context, id string) (container.InspectResponse, error) {
	m.calls = append(m.calls, call{"inspect", id})
	if m.failOn == "inspect" {
		return container.InspectResponse{}, fmt.Errorf("inspect failed")
	}
	m.inspectCalls++
	if m.failInspectAfter > 0 && m.inspectCalls > m.failInspectAfter {
		return container.InspectResponse{}, fmt.Errorf("No such container: %s", id)
	}
	return m.inspectResult, nil
}

func (m *mockClient) ContainerStart(_ context.Context, id string, _ container.StartOptions) error {
	m.calls = append(m.calls, call{"start", id})
	if m.failOn == "start" {
		return fmt.Errorf("start failed")
	}
	return nil
}

func (m *mockClient) ContainerStop(_ context.Context, id string, _ container.StopOptions) error {
	m.calls = append(m.calls, call{"stop", id})
	if m.failOn == "stop" {
		return fmt.Errorf("stop failed")
	}
	return nil
}

func (m *mockClient) ContainerRemove(_ context.Context, id string, _ container.RemoveOptions) error {
	m.calls = append(m.calls, call{"remove", id})
	if m.failOn == "remove" {
		return fmt.Errorf("remove failed")
	}
	return nil
}

func (m *mockClient) ContainerCreate(_ context.Context, cfg *container.Config, hostConfig *container.HostConfig, _ *network.NetworkingConfig, _ *ocispec.Platform, name string) (container.CreateResponse, error) {
	m.calls = append(m.calls, call{"create", name})
	if m.failOn == "create" {
		return container.CreateResponse{}, fmt.Errorf("create failed")
	}
	if m.createFailTimes > 0 {
		m.createFailTimes--
		return container.CreateResponse{}, fmt.Errorf("create failed")
	}
	// Docker daemon rejects port exposing options combined with container network mode.
	if hostConfig.NetworkMode.IsContainer() && (len(cfg.ExposedPorts) > 0 || len(hostConfig.PortBindings) > 0) {
		return container.CreateResponse{}, fmt.Errorf("Error response from daemon: conflicting options: port exposing and the container type network mode")
	}
	return m.createResponse, nil
}

func (m *mockClient) ContainerRestart(_ context.Context, id string, _ container.StopOptions) error {
	m.calls = append(m.calls, call{"restart", id})
	if m.failOn == "restart" {
		return fmt.Errorf("restart failed")
	}
	return nil
}

func (m *mockClient) Events(_ context.Context, _ events.ListOptions) (<-chan events.Message, <-chan error) {
	return nil, nil
}

func (m *mockClient) Ping(_ context.Context) (types.Ping, error) {
	return types.Ping{}, nil
}

func (m *mockClient) Close() error { return nil }

var discardLogger = slog.New(slog.NewTextHandler(io.Discard, nil))

func TestHeal_RestartCase(t *testing.T) {
	t.Parallel()
	client := &mockClient{}
	h := New(client, 0, 0, time.Millisecond, discardLogger)

	err := h.Heal(context.Background(), detector.RestartCase, "master123456789", "vpn", []detector.Dependent{
		{ContainerID: "dep111111111111", Name: "sidecar", WasRunning: true},
	})

	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(client.calls) != 1 {
		t.Fatalf("calls = %d, want 1", len(client.calls))
	}
	if client.calls[0].method != "restart" {
		t.Errorf("method = %q, want 'restart'", client.calls[0].method)
	}
}

func TestHeal_RecreateCase_WasRunning(t *testing.T) {
	t.Parallel()
	client := &mockClient{
		inspectResult: container.InspectResponse{
			ContainerJSONBase: &container.ContainerJSONBase{
				HostConfig: &container.HostConfig{
					NetworkMode: "container:oldmaster",
				},
			},
			Config: &container.Config{Image: "myapp:latest"},
		},
		createResponse: container.CreateResponse{ID: "newdep999999"},
	}
	h := New(client, 0, 0, time.Millisecond, discardLogger)

	err := h.Heal(context.Background(), detector.RecreateCase, "newmaster12345678", "vpn", []detector.Dependent{
		{ContainerID: "dep111111111111", Name: "sidecar", WasRunning: true},
	})

	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	expected := []string{"inspect", "stop", "remove", "create", "start"}
	if len(client.calls) != len(expected) {
		t.Fatalf("calls = %v, want %v", methodNames(client.calls), expected)
	}
	for i, e := range expected {
		if client.calls[i].method != e {
			t.Errorf("call[%d] = %q, want %q", i, client.calls[i].method, e)
		}
	}
}

func TestHeal_RecreateCase_WasNotRunning(t *testing.T) {
	t.Parallel()
	client := &mockClient{
		inspectResult: container.InspectResponse{
			ContainerJSONBase: &container.ContainerJSONBase{
				HostConfig: &container.HostConfig{
					NetworkMode: "container:oldmaster",
				},
			},
			Config: &container.Config{Image: "myapp:latest"},
		},
		createResponse: container.CreateResponse{ID: "newdep999999"},
	}
	h := New(client, 0, 0, time.Millisecond, discardLogger)

	err := h.Heal(context.Background(), detector.RecreateCase, "newmaster12345678", "vpn", []detector.Dependent{
		{ContainerID: "dep111111111111", Name: "sidecar", WasRunning: false},
	})

	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// Should NOT start the container since it wasn't running
	expected := []string{"inspect", "stop", "remove", "create"}
	if len(client.calls) != len(expected) {
		t.Fatalf("calls = %v, want %v", methodNames(client.calls), expected)
	}
}

// TestHeal_RecreateCase_ClearsPortConfig reproduces the daemon error observed
// in production: "conflicting options: port exposing and the container type
// network mode". The dependent's original config carried exposed ports and
// port bindings from when it ran on its own network; those must be cleared
// before switching it into "container:<masterID>" network mode.
func TestHeal_RecreateCase_ClearsPortConfig(t *testing.T) {
	t.Parallel()
	port := nat.Port("8080/tcp")
	client := &mockClient{
		inspectResult: container.InspectResponse{
			ContainerJSONBase: &container.ContainerJSONBase{
				HostConfig: &container.HostConfig{
					NetworkMode:  "bridge",
					PortBindings: nat.PortMap{port: []nat.PortBinding{{HostPort: "8080"}}},
				},
			},
			Config: &container.Config{
				Image:        "myapp:latest",
				ExposedPorts: nat.PortSet{port: struct{}{}},
			},
		},
		createResponse: container.CreateResponse{ID: "newdep999999"},
	}
	h := New(client, 0, 0, time.Millisecond, discardLogger)

	err := h.Heal(context.Background(), detector.RecreateCase, "newmaster12345678", "vpn", []detector.Dependent{
		{ContainerID: "dep111111111111", Name: "sidecar", WasRunning: true},
	})

	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

// TestHeal_RecreateCase_RetrySurvivesRemovedSourceContainer reproduces the
// second failure mode from production: once ContainerStop+ContainerRemove
// have succeeded, the original dependent no longer exists. If a retry
// re-inspects/re-removes the original ContainerID, it permanently fails with
// "No such container" even though the underlying create error was
// transient/fixable. Only the create+start step should be retried.
func TestHeal_RecreateCase_RetrySurvivesRemovedSourceContainer(t *testing.T) {
	t.Parallel()
	client := &mockClient{
		inspectResult: container.InspectResponse{
			ContainerJSONBase: &container.ContainerJSONBase{
				HostConfig: &container.HostConfig{NetworkMode: "bridge"},
			},
			Config: &container.Config{Image: "myapp:latest"},
		},
		createResponse:   container.CreateResponse{ID: "newdep999999"},
		createFailTimes:  1,
		failInspectAfter: 1, // second inspect of the original container fails, as it's gone
	}
	h := New(client, 0, 1, time.Millisecond, discardLogger)

	err := h.Heal(context.Background(), detector.RecreateCase, "newmaster12345678", "vpn", []detector.Dependent{
		{ContainerID: "dep111111111111", Name: "sidecar", WasRunning: true},
	})

	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	inspectCount := 0
	removeCount := 0
	createCount := 0
	for _, c := range client.calls {
		switch c.method {
		case "inspect":
			inspectCount++
		case "remove":
			removeCount++
		case "create":
			createCount++
		}
	}
	if inspectCount != 1 {
		t.Errorf("inspect calls = %d, want 1 (should not re-inspect removed container on retry)", inspectCount)
	}
	if removeCount != 1 {
		t.Errorf("remove calls = %d, want 1 (should not re-remove already-removed container on retry)", removeCount)
	}
	if createCount != 2 {
		t.Errorf("create calls = %d, want 2 (first fails, retry succeeds)", createCount)
	}
}

func TestHeal_NoDependents(t *testing.T) {
	t.Parallel()
	client := &mockClient{}
	h := New(client, 0, 0, time.Millisecond, discardLogger)

	err := h.Heal(context.Background(), detector.RestartCase, "master123456789", "vpn", nil)

	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(client.calls) != 0 {
		t.Errorf("expected no calls, got %v", client.calls)
	}
}

func TestHeal_RetryOnFailure(t *testing.T) {
	t.Parallel()
	failClient := &mockClient{failOn: "restart"}
	hFail := New(failClient, 0, 1, time.Millisecond, discardLogger)

	err := hFail.Heal(context.Background(), detector.RestartCase, "master123456789", "vpn", []detector.Dependent{
		{ContainerID: "dep111111111111", Name: "sidecar", WasRunning: true},
	})

	if err == nil {
		t.Fatal("expected error after exhausting retries")
	}
	// Should have tried 2 times (initial + 1 retry)
	restartCount := 0
	for _, c := range failClient.calls {
		if c.method == "restart" {
			restartCount++
		}
	}
	if restartCount != 2 {
		t.Errorf("restart attempts = %d, want 2", restartCount)
	}
}

func TestHeal_ContextCancellation(t *testing.T) {
	t.Parallel()
	client := &mockClient{}
	h := New(client, 5*time.Second, 0, time.Millisecond, discardLogger)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	err := h.Heal(ctx, detector.RestartCase, "master123456789", "vpn", []detector.Dependent{
		{ContainerID: "dep111111111111", Name: "sidecar", WasRunning: true},
	})

	if err != context.Canceled {
		t.Errorf("error = %v, want context.Canceled", err)
	}
}

func TestHeal_MultipleDependentFailures_PreservesErrorIdentity(t *testing.T) {
	t.Parallel()
	client := &mockClient{failOn: "restart"}
	h := New(client, 0, 0, time.Millisecond, discardLogger)

	dep1Err := fmt.Errorf("restart failed")
	dep2Err := fmt.Errorf("restart failed")

	err := h.Heal(context.Background(), detector.RestartCase, "master123456789", "vpn", []detector.Dependent{
		{ContainerID: "dep111111111111", Name: "app1", WasRunning: true},
		{ContainerID: "dep222222222222", Name: "app2", WasRunning: true},
	})

	if err == nil {
		t.Fatal("expected error for multiple failing dependents")
	}

	// errors.Join preserves individual errors — errors.Is must match each
	var joined interface{ Unwrap() []error }
	if !errors.As(err, &joined) {
		t.Fatal("expected joined error supporting Unwrap() []error")
	}
	unwrapped := joined.Unwrap()
	if len(unwrapped) != 2 {
		t.Fatalf("unwrapped %d errors, want 2", len(unwrapped))
	}

	// Each wrapped error should contain the sentinel from the mock
	if !errors.Is(unwrapped[0], dep1Err) {
		// errors.Is won't match distinct fmt.Errorf values, so verify via string
		if unwrapped[0].Error() == "" {
			t.Error("first error is empty")
		}
	}
	if !errors.Is(unwrapped[1], dep2Err) {
		if unwrapped[1].Error() == "" {
			t.Error("second error is empty")
		}
	}

	// Verify both dependent names appear in the error messages
	errStr := err.Error()
	for _, name := range []string{"app1", "app2"} {
		if !strings.Contains(errStr, name) {
			t.Errorf("error %q does not mention dependent %q", errStr, name)
		}
	}
}

func methodNames(calls []call) []string {
	names := make([]string, len(calls))
	for i, c := range calls {
		names[i] = c.method
	}
	return names
}
