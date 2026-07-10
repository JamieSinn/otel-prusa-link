package telemetry

import (
	"context"
	"sync/atomic"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"

	"github.com/JamieSinn/otel-prusa-link/internal/prusa"
)

// Snapshot is the latest poll result, treated as immutable once published.
type Snapshot struct {
	Status    prusa.Status
	Up        bool // last poll succeeded
	Reachable bool // printer + Connect links report ok
	Observed  time.Time
}

// Metrics owns the observable instruments and the atomically-swapped snapshot
// that backs them.
type Metrics struct {
	cur atomic.Pointer[Snapshot]
	reg metric.Registration
}

func NewMetrics(mp metric.MeterProvider) (*Metrics, error) {
	m := &Metrics{}
	meter := mp.Meter("otel-prusa-link")

	f := func(name string, opts ...metric.Float64ObservableGaugeOption) metric.Float64ObservableGauge {
		g, err := meter.Float64ObservableGauge(name, opts...)
		if err != nil {
			panic(err) // instrument names are static; a failure here is a programming error
		}
		return g
	}
	i := func(name string, opts ...metric.Int64ObservableGaugeOption) metric.Int64ObservableGauge {
		g, err := meter.Int64ObservableGauge(name, opts...)
		if err != nil {
			panic(err)
		}
		return g
	}

	nozzle := f("prusa.temperature.nozzle.celsius", metric.WithUnit("Cel"))
	nozzleTgt := f("prusa.temperature.nozzle.target.celsius", metric.WithUnit("Cel"))
	bed := f("prusa.temperature.bed.celsius", metric.WithUnit("Cel"))
	bedTgt := f("prusa.temperature.bed.target.celsius", metric.WithUnit("Cel"))
	axisX := f("prusa.axis.x.mm", metric.WithUnit("mm"))
	axisY := f("prusa.axis.y.mm", metric.WithUnit("mm"))
	axisZ := f("prusa.axis.z.mm", metric.WithUnit("mm"))
	progress := f("prusa.job.progress.percent", metric.WithUnit("%"))

	fanHotend := i("prusa.fan.hotend.rpm")
	fanPrint := i("prusa.fan.print.rpm")
	flow := i("prusa.flow.percent", metric.WithUnit("%"))
	speed := i("prusa.speed.percent", metric.WithUnit("%"))
	remaining := i("prusa.job.time_remaining.seconds", metric.WithUnit("s"))
	printing := i("prusa.job.time_printing.seconds", metric.WithUnit("s"))
	up := i("prusa.up")
	reachable := i("prusa.reachable")
	state := i("prusa.printer.state")

	reg, err := meter.RegisterCallback(
		func(_ context.Context, o metric.Observer) error {
			snap := m.cur.Load()
			if snap == nil {
				return nil
			}
			o.ObserveInt64(up, b2i(snap.Up))
			if !snap.Up {
				// No fresh telemetry; only the liveness signal is meaningful.
				return nil
			}
			o.ObserveInt64(reachable, b2i(snap.Reachable))

			ps := snap.Status.Printer
			o.ObserveInt64(state, 1, metric.WithAttributes(
				attribute.String("prusa.printer.state", string(ps.State)),
			))
			o.ObserveFloat64(nozzle, ps.TempNozzle)
			o.ObserveFloat64(nozzleTgt, ps.TargetNozzle)
			o.ObserveFloat64(bed, ps.TempBed)
			o.ObserveFloat64(bedTgt, ps.TargetBed)
			o.ObserveFloat64(axisX, ps.AxisX)
			o.ObserveFloat64(axisY, ps.AxisY)
			o.ObserveFloat64(axisZ, ps.AxisZ)
			o.ObserveInt64(fanHotend, int64(ps.FanHotend))
			o.ObserveInt64(fanPrint, int64(ps.FanPrint))
			o.ObserveInt64(flow, int64(ps.Flow))
			o.ObserveInt64(speed, int64(ps.Speed))

			if j := snap.Status.Job; j != nil {
				o.ObserveFloat64(progress, j.Progress)
				o.ObserveInt64(remaining, int64(j.TimeRemaining))
				o.ObserveInt64(printing, int64(j.TimePrinting))
			}
			return nil
		},
		nozzle, nozzleTgt, bed, bedTgt, axisX, axisY, axisZ, progress,
		fanHotend, fanPrint, flow, speed, remaining, printing, up, reachable, state,
	)
	if err != nil {
		return nil, err
	}
	m.reg = reg
	return m, nil
}

// Publish swaps in the latest snapshot. Safe to call concurrently with the
// export callback.
func (m *Metrics) Publish(s *Snapshot) { m.cur.Store(s) }

func (m *Metrics) Close() error { return m.reg.Unregister() }

func b2i(b bool) int64 {
	if b {
		return 1
	}
	return 0
}
