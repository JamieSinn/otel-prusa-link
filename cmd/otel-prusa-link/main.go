package main

import (
	"context"
	"errors"
	"flag"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/JamieSinn/otel-prusa-link/internal/config"
	"github.com/JamieSinn/otel-prusa-link/internal/lifecycle"
	"github.com/JamieSinn/otel-prusa-link/internal/poller"
	"github.com/JamieSinn/otel-prusa-link/internal/prusa"
	"github.com/JamieSinn/otel-prusa-link/internal/telemetry"
)

func main() {
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))

	cfg, err := config.Load(os.Args[1:])
	if err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return
		}
		log.Error("invalid configuration", "error", err)
		os.Exit(2)
	}

	if err := run(cfg, log); err != nil && !errors.Is(err, context.Canceled) {
		log.Error("exited with error", "error", err)
		os.Exit(1)
	}
}

func run(cfg config.Config, log *slog.Logger) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	providers, err := telemetry.Setup(ctx, cfg)
	if err != nil {
		return err
	}
	metrics, err := telemetry.NewMetrics(providers.MeterProvider)
	if err != nil {
		return err
	}
	machine := lifecycle.New(providers.TracerProvider)
	client := prusa.New(cfg)

	log.Info("starting",
		"base_url", cfg.PrinterBaseURL,
		"otlp_endpoint", cfg.OTLPEndpoint,
		"poll_fast", cfg.FastInterval,
		"poll_slow", cfg.SlowInterval,
	)

	runErr := poller.New(cfg, client, metrics, machine, log).Run(ctx)

	// Shutdown needs a fresh context since ctx is already cancelled. Order
	// matters: end spans first so they enter the batch, then flush the providers.
	shCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	machine.Close()
	if err := metrics.Close(); err != nil {
		log.Warn("metric callback unregister failed", "error", err)
	}
	if err := providers.Shutdown(shCtx); err != nil {
		log.Warn("telemetry shutdown failed", "error", err)
	}

	return runErr
}
