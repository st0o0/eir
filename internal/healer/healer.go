package healer

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/client"

	"github.com/st0o0/eir/internal/detector"
	dockerclient "github.com/st0o0/eir/internal/docker"
)

// Healer executes recovery actions on dependent containers.
type Healer struct {
	client        dockerclient.Client
	stabilizeWait time.Duration
	maxRetries    int
	retryBackoff  time.Duration
	logger        *slog.Logger
}

// New creates a Healer with the given configuration.
func New(client dockerclient.Client, stabilizeWait time.Duration, maxRetries int, retryBackoff time.Duration, logger *slog.Logger) *Healer {
	return &Healer{
		client:        client,
		stabilizeWait: stabilizeWait,
		maxRetries:    maxRetries,
		retryBackoff:  retryBackoff,
		logger:        logger,
	}
}

// Heal restores network connectivity for dependent containers after a master event.
func (h *Healer) Heal(ctx context.Context, classification detector.Classification, masterID string, masterName string, dependents []detector.Dependent) error {
	if len(dependents) == 0 {
		h.logger.Info("no dependents to heal", "master", masterName)
		return nil
	}

	h.logger.Info("waiting for master to stabilize",
		"master", masterName,
		"wait", h.stabilizeWait,
	)
	select {
	case <-time.After(h.stabilizeWait):
	case <-ctx.Done():
		return ctx.Err()
	}

	var errs []error
	for _, dep := range dependents {
		var err error
		switch classification {
		case detector.RestartCase:
			err = h.withRetry(ctx, dep.Name, func() error {
				return h.healRestart(ctx, dep)
			})
		case detector.RecreateCase:
			err = h.healRecreate(ctx, dep, masterID, masterName)
		default:
			err = fmt.Errorf("unknown classification: %d", classification)
		}
		if err != nil {
			errs = append(errs, fmt.Errorf("healing %s: %w", dep.Name, err))
		}
	}

	if len(errs) > 0 {
		return errors.Join(errs...)
	}
	return nil
}

func (h *Healer) healRestart(ctx context.Context, dep detector.Dependent) error {
	h.logger.Info("restarting dependent", "container", dep.Name)
	if _, err := h.client.ContainerRestart(ctx, dep.ContainerID, client.ContainerRestartOptions{}); err != nil {
		return err
	}
	h.logger.Info("healed dependent", "container", dep.Name)
	return nil
}

// healRecreate rebuilds a dependent so it joins masterID's network namespace.
//
// The teardown of the original container (inspect/stop/remove) happens
// exactly once and is NOT retried: once ContainerRemove succeeds, dep.ContainerID
// no longer exists, so retrying that step would only ever fail with
// "No such container". Only the recreate step (which can fail transiently,
// e.g. due to daemon validation errors) is retried, using the config
// captured before teardown.
func (h *Healer) healRecreate(ctx context.Context, dep detector.Dependent, masterID, masterName string) error {
	h.logger.Info("recreating dependent",
		"container", dep.Name,
		"new_master_id", masterID[:12],
	)

	inspect, err := h.client.ContainerInspect(ctx, dep.ContainerID, client.ContainerInspectOptions{})
	if err != nil {
		return fmt.Errorf("inspecting dependent %s: %w", dep.Name, err)
	}

	h.logger.Debug("stopping dependent", "container", dep.Name)
	if _, err := h.client.ContainerStop(ctx, dep.ContainerID, client.ContainerStopOptions{}); err != nil {
		return fmt.Errorf("stopping dependent %s: %w", dep.Name, err)
	}

	h.logger.Debug("removing dependent", "container", dep.Name)
	if _, err := h.client.ContainerRemove(ctx, dep.ContainerID, client.ContainerRemoveOptions{}); err != nil {
		return fmt.Errorf("removing dependent %s: %w", dep.Name, err)
	}

	hostConfig := inspect.Container.HostConfig
	hostConfig.NetworkMode = container.NetworkMode(fmt.Sprintf("container:%s", masterID))
	// A container joining another container's network namespace cannot also
	// publish its own ports; the daemon rejects the combination.
	hostConfig.PortBindings = nil
	hostConfig.PublishAllPorts = false

	cfg := inspect.Container.Config
	cfg.Hostname = ""
	cfg.Domainname = ""
	cfg.ExposedPorts = nil

	containerName := dep.Name

	return h.withRetry(ctx, dep.Name, func() error {
		return h.createAndStart(ctx, cfg, hostConfig, containerName, dep.WasRunning, masterName)
	})
}

func (h *Healer) createAndStart(ctx context.Context, cfg *container.Config, hostConfig *container.HostConfig, containerName string, wasRunning bool, masterName string) error {
	h.logger.Debug("creating dependent with new network mode",
		"container", containerName,
		"network_mode", string(hostConfig.NetworkMode),
	)
	createResp, err := h.client.ContainerCreate(ctx, client.ContainerCreateOptions{
		Config:     cfg,
		HostConfig: hostConfig,
		Name:       containerName,
	})
	if err != nil {
		return fmt.Errorf("creating dependent %s: %w", containerName, err)
	}

	if wasRunning {
		h.logger.Debug("starting dependent", "container", containerName)
		if _, err := h.client.ContainerStart(ctx, createResp.ID, client.ContainerStartOptions{}); err != nil {
			return fmt.Errorf("starting dependent %s: %w", containerName, err)
		}
	}

	h.logger.Info("healed dependent",
		"container", containerName,
		"was_running", wasRunning,
		"master", masterName,
	)
	return nil
}

func (h *Healer) withRetry(ctx context.Context, name string, fn func() error) error {
	var lastErr error
	for attempt := 0; attempt <= h.maxRetries; attempt++ {
		if attempt > 0 {
			backoff := h.retryBackoff * time.Duration(1<<(attempt-1))
			h.logger.Warn("retrying heal",
				"container", name,
				"attempt", attempt,
				"backoff", backoff,
				"error", lastErr,
			)
			select {
			case <-time.After(backoff):
			case <-ctx.Done():
				return ctx.Err()
			}
		}

		lastErr = fn()
		if lastErr == nil {
			return nil
		}
	}
	return fmt.Errorf("exhausted %d retries: %w", h.maxRetries, lastErr)
}
