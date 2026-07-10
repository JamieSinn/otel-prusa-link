package lifecycle

import (
	"context"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"

	"github.com/JamieSinn/otel-prusa-link/internal/prusa"
)

// hysteresis avoids span churn from sensor jitter around the target temperature.
const (
	heatHysteresisC = 2.0  // consider "heating" only when temp is this far below target
	coolNozzleFloor = 50.0 // above this nozzle temp after a print we may still be cooling
	coolBedFloor    = 40.0 // above this bed temp after a print we may still be cooling
)

type Phase int

const (
	PhaseNone Phase = iota
	PhaseHeating
	PhasePrinting
	PhaseCooling
)

func (p Phase) spanName() string {
	switch p {
	case PhaseHeating:
		return "heating_up"
	case PhasePrinting:
		return "printing"
	case PhaseCooling:
		return "cooling_down"
	default:
		return ""
	}
}

// Machine opens a parent span per print job and a child span per derived phase,
// reconciling them against each poll's status.
type Machine struct {
	tracer trace.Tracer

	jobSpan trace.Span
	jobCtx  context.Context
	jobID   int
	haveJob bool

	phaseSpan trace.Span
	phase     Phase

	lastState  prusa.PrinterState
	prevNozzle float64
	prevBed    float64
	havePrev   bool
}

func New(tp trace.TracerProvider) *Machine {
	return &Machine{tracer: tp.Tracer("otel-prusa-link")}
}

func (m *Machine) Observe(ctx context.Context, s prusa.Status, now time.Time) {
	ps := s.Printer

	m.reconcileJob(ctx, s)
	m.recordTransitionEvents(ps)

	want := derivePhase(ps, m.prevNozzle, m.prevBed, m.havePrev)
	if want != m.phase {
		m.endPhaseSpan(now)
		m.startPhaseSpan(want, ps, now)
		m.phase = want
	}

	m.lastState = ps.State
	m.prevNozzle = ps.TempNozzle
	m.prevBed = ps.TempBed
	m.havePrev = true
}

// reconcileJob opens a parent span when a new job appears and closes it when the
// print finishes/stops or the printer returns to idle.
func (m *Machine) reconcileJob(ctx context.Context, s prusa.Status) {
	ps := s.Printer

	// Open a job span on a new job id, or on entering PRINTING without one.
	if s.Job != nil && (!m.haveJob || s.Job.ID != m.jobID) {
		m.endJobSpan(s.Job, "superseded")
		m.jobCtx, m.jobSpan = m.tracer.Start(ctx, "print_job", trace.WithAttributes(
			attribute.Int("prusa.job.id", s.Job.ID),
		))
		m.jobID = s.Job.ID
		m.haveJob = true
		return
	}
	if !m.haveJob && ps.State == prusa.StatePrinting {
		m.jobCtx, m.jobSpan = m.tracer.Start(ctx, "print_job")
		m.haveJob = true
		return
	}

	// Close the job span once the print is no longer active.
	if m.haveJob && isTerminal(ps.State) {
		m.endJobSpan(s.Job, string(ps.State))
	}
}

func isTerminal(st prusa.PrinterState) bool {
	switch st {
	case prusa.StateFinished, prusa.StateStopped, prusa.StateError, prusa.StateIdle, prusa.StateReady:
		return true
	default:
		return false
	}
}

func (m *Machine) endJobSpan(job *prusa.JobStatus, reason string) {
	if !m.haveJob || m.jobSpan == nil {
		return
	}
	if job != nil {
		m.jobSpan.SetAttributes(
			attribute.Float64("prusa.job.final_progress", job.Progress),
			attribute.Int("prusa.job.time_printing.seconds", job.TimePrinting),
		)
	}
	m.jobSpan.SetAttributes(attribute.String("prusa.job.end_reason", reason))
	m.jobSpan.End()
	m.jobSpan = nil
	m.jobCtx = nil
	m.haveJob = false
	m.jobID = 0
}

func (m *Machine) startPhaseSpan(p Phase, ps prusa.PrinterStatus, now time.Time) {
	if p == PhaseNone {
		return
	}
	parent := context.Background()
	if m.jobCtx != nil {
		parent = m.jobCtx
	}
	_, span := m.tracer.Start(parent, p.spanName(), trace.WithTimestamp(now), trace.WithAttributes(
		attribute.Float64("prusa.temperature.nozzle.celsius", ps.TempNozzle),
		attribute.Float64("prusa.temperature.nozzle.target.celsius", ps.TargetNozzle),
		attribute.Float64("prusa.temperature.bed.celsius", ps.TempBed),
		attribute.Float64("prusa.temperature.bed.target.celsius", ps.TargetBed),
	))
	m.phaseSpan = span
}

func (m *Machine) endPhaseSpan(now time.Time) {
	if m.phaseSpan == nil {
		return
	}
	m.phaseSpan.End(trace.WithTimestamp(now))
	m.phaseSpan = nil
}

// recordTransitionEvents emits span events for instantaneous state changes that
// are worth surfacing within the current phase/job span.
func (m *Machine) recordTransitionEvents(ps prusa.PrinterStatus) {
	if ps.State == m.lastState {
		return
	}
	span := m.activeSpan()
	if span == nil {
		return
	}
	switch ps.State {
	case prusa.StatePaused:
		span.AddEvent("paused")
	case prusa.StateError, prusa.StateAttention:
		span.AddEvent(string(ps.State), trace.WithAttributes(
			attribute.String("message", ps.StatusPrinter.Message),
		))
		span.SetStatus(codes.Error, ps.StatusPrinter.Message)
	}
}

// activeSpan prefers the phase span, falling back to the job span.
func (m *Machine) activeSpan() trace.Span {
	if m.phaseSpan != nil {
		return m.phaseSpan
	}
	return m.jobSpan
}

// Close ends any open spans (phase first, then job) on shutdown so they are
// flushed by the batch processor rather than leaking.
func (m *Machine) Close() {
	if m.phaseSpan != nil {
		m.phaseSpan.SetStatus(codes.Error, "shutdown")
		m.phaseSpan.End()
		m.phaseSpan = nil
	}
	if m.jobSpan != nil {
		m.jobSpan.SetStatus(codes.Error, "shutdown")
		m.jobSpan.End()
		m.jobSpan = nil
		m.haveJob = false
	}
}

// derivePhase classifies the current snapshot into a lifecycle phase, with
// priority printing > heating > cooling > none.
func derivePhase(ps prusa.PrinterStatus, prevNozzle, prevBed float64, havePrev bool) Phase {
	if ps.State == prusa.StatePrinting {
		return PhasePrinting
	}

	heating := (ps.TargetNozzle > 0 && ps.TempNozzle < ps.TargetNozzle-heatHysteresisC) ||
		(ps.TargetBed > 0 && ps.TempBed < ps.TargetBed-heatHysteresisC)
	if heating {
		return PhaseHeating
	}

	if ps.State == prusa.StateFinished || ps.State == prusa.StateStopped {
		elevated := ps.TempNozzle > coolNozzleFloor || ps.TempBed > coolBedFloor
		falling := !havePrev || ps.TempNozzle <= prevNozzle || ps.TempBed <= prevBed
		if elevated && falling {
			return PhaseCooling
		}
	}
	return PhaseNone
}
