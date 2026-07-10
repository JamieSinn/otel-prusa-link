package poller

import (
	"context"
	"log/slog"
	"time"

	"github.com/cenkalti/backoff/v5"

	"github.com/JamieSinn/otel-prusa-link/internal/config"
	"github.com/JamieSinn/otel-prusa-link/internal/lifecycle"
	"github.com/JamieSinn/otel-prusa-link/internal/prusa"
	"github.com/JamieSinn/otel-prusa-link/internal/telemetry"
)

type Poller struct {
	cfg     config.Config
	client  *prusa.Client
	metrics *telemetry.Metrics
	machine *lifecycle.Machine
	log     *slog.Logger

	backoff *backoff.ExponentialBackOff
}

func New(cfg config.Config, c *prusa.Client, m *telemetry.Metrics, lc *lifecycle.Machine, log *slog.Logger) *Poller {
	bo := backoff.NewExponentialBackOff()
	bo.InitialInterval = 1 * time.Second
	bo.MaxInterval = 60 * time.Second
	bo.Reset() // required before use; picks up the configured InitialInterval

	return &Poller{
		cfg:     cfg,
		client:  c,
		metrics: m,
		machine: lc,
		log:     log,
		backoff: bo,
	}
}

// Run polls until ctx is cancelled. The timer is reset only after each request
// completes, guaranteeing a minimum gap between requests regardless of latency.
func (p *Poller) Run(ctx context.Context) error {
	timer := time.NewTimer(0)
	defer timer.Stop()

	var lastInfo time.Time

	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-timer.C:
		}

		st, err := p.client.Status(ctx)
		now := time.Now()

		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			p.metrics.Publish(&telemetry.Snapshot{Up: false, Observed: now})
			d := p.backoff.NextBackOff()
			if prusa.IsAuth(err) && d < 30*time.Second {
				d = 30 * time.Second // auth failures are config errors; back off hard
			}
			p.log.Warn("status poll failed", "error", err, "retry_in", d)
			timer.Reset(d)
			continue
		}
		p.backoff.Reset()

		p.metrics.Publish(&telemetry.Snapshot{
			Status:    st,
			Up:        true,
			Reachable: st.Printer.StatusConnect.OK && st.Printer.StatusPrinter.OK,
			Observed:  now,
		})
		p.machine.Observe(ctx, st, now)

		if now.Sub(lastInfo) >= p.cfg.InfoInterval {
			p.refreshInfo(ctx)
			lastInfo = now
		}

		timer.Reset(p.chooseInterval(st.Printer))
	}
}

// refreshInfo logs static info/version occasionally; failures are non-fatal.
func (p *Poller) refreshInfo(ctx context.Context) {
	if v, err := p.client.Version(ctx); err == nil {
		p.log.Info("printer version", "firmware", v.Firmware, "api", v.API, "printer", v.Printer)
	}
	if i, err := p.client.Info(ctx); err == nil {
		p.log.Info("printer info", "name", i.Name, "serial", i.Serial, "nozzle_mm", i.NozzleDiameter)
	}
}

// chooseInterval returns the fast cadence while the printer is active or heating,
// and the slow cadence when settled.
func (p *Poller) chooseInterval(ps prusa.PrinterStatus) time.Duration {
	switch ps.State {
	case prusa.StatePrinting, prusa.StateBusy, prusa.StatePaused, prusa.StateAttention:
		return p.cfg.FastInterval
	}
	heating := (ps.TargetNozzle > 0 && ps.TempNozzle < ps.TargetNozzle-2) ||
		(ps.TargetBed > 0 && ps.TempBed < ps.TargetBed-2)
	if heating {
		return p.cfg.FastInterval
	}
	return p.cfg.SlowInterval
}
