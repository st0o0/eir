package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/moby/moby/client"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"

	"github.com/st0o0/eir/internal/config"
	"github.com/st0o0/eir/internal/detector"
	"github.com/st0o0/eir/internal/healer"
	"github.com/st0o0/eir/internal/metrics"
	"github.com/st0o0/eir/internal/watcher"
)

var version = "dev"

func main() {
	if len(os.Args) > 1 && os.Args[1] == "healthcheck" {
		os.Exit(runHealthcheck())
	}

	if len(os.Args) > 1 && os.Args[1] == "version" {
		fmt.Println(version)
		os.Exit(0)
	}

	cfg, err := config.Load()
	if err != nil {
		fmt.Fprintf(os.Stderr, "configuration error: %v\n", err)
		os.Exit(1)
	}

	logger := newLogger(cfg)

	dockerClient, err := client.New(client.FromEnv)
	if err != nil {
		logger.Error("failed to create docker client", "error", err)
		os.Exit(1)
	}
	defer dockerClient.Close()

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	startTime := time.Now()

	registry := prometheus.NewRegistry()
	registry.MustRegister(collectors.NewGoCollector())
	m := metrics.New(registry)

	ping := func(ctx context.Context) error {
		_, err := dockerClient.Ping(ctx, client.PingOptions{})
		return err
	}
	srv := metrics.NewServer(cfg.MetricsAddr, registry, version, startTime, cfg.Masters, ping, logger)
	srv.Start(ctx)

	logger.Info("eir starting",
		"version", version,
		"masters", cfg.Masters,
		"discovery_mode", cfg.DiscoveryMode,
		"metrics_addr", cfg.MetricsAddr,
	)

	w := watcher.New(dockerClient, cfg.Masters, logger)
	det := detector.New(dockerClient, cfg.DiscoveryMode, logger)
	h := healer.New(dockerClient, cfg.StabilizeWait, cfg.MaxRetries, cfg.RetryBackoff, logger)

	eventCh, errCh := w.Watch(ctx)

	a := &app{
		detector: det,
		healer:   h,
		metrics:  m,
		logger:   logger,
	}
	if err := a.run(ctx, eventCh, errCh); err != nil {
		logger.Error("event loop error", "error", err)
		if errors.Is(err, os.ErrPermission) || strings.Contains(err.Error(), "permission denied") {
			logger.Error("no access to the Docker socket: when the container runs with a non-root user, add the socket's group with group_add (see README, Docker socket access)")
		}
		// A non-zero exit code lets restart policies such as on-failure bring eir back.
		stop()
		_ = dockerClient.Close()
		os.Exit(1)
	}
}

type app struct {
	detector *detector.Detector
	healer   *healer.Healer
	metrics  *metrics.Metrics
	logger   *slog.Logger
}

func (a *app) run(ctx context.Context, events <-chan watcher.Event, errs <-chan error) error {
	for {
		select {
		case <-ctx.Done():
			a.logger.Info("shutting down")
			return nil
		case err, ok := <-errs:
			if !ok {
				a.logger.Error("event stream closed unexpectedly")
				return fmt.Errorf("event stream closed unexpectedly")
			}
			a.logger.Error("watcher error", "error", err)
			return err
		case event, ok := <-events:
			if !ok {
				a.logger.Info("event channel closed")
				return nil
			}

			a.metrics.RecordEvent(event.Action)

			classification, dependents, shouldHeal := a.detector.Classify(ctx, event)
			if !shouldHeal {
				continue
			}

			a.logger.Info("healing dependents",
				"master", event.MasterName,
				"classification", classification.String(),
				"dependents", len(dependents),
			)

			healStart := time.Now()
			healErr := a.healer.Heal(ctx, classification, event.ContainerID, event.MasterName, dependents)
			a.metrics.RecordHeal(event.MasterName, healErr, time.Since(healStart))

			if healErr != nil {
				a.logger.Error("healing failed",
					"master", event.MasterName,
					"error", healErr,
				)
			}
		}
	}
}

func newLogger(cfg *config.Config) *slog.Logger {
	opts := &slog.HandlerOptions{Level: cfg.LogLevel}
	var handler slog.Handler
	if cfg.LogFormat == "json" {
		handler = slog.NewJSONHandler(os.Stdout, opts)
	} else {
		handler = slog.NewTextHandler(os.Stdout, opts)
	}
	return slog.New(handler)
}
