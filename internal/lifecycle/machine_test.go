package lifecycle

import (
	"context"
	"testing"
	"time"

	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	"github.com/JamieSinn/otel-prusa-link/internal/prusa"
)

// feed drives the machine through a sequence of statuses, one poll apart, and
// returns the recorder of ended spans.
func feed(t *testing.T, statuses []prusa.Status, closeAtEnd bool) *tracetest.SpanRecorder {
	t.Helper()
	rec := tracetest.NewSpanRecorder()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(rec))
	m := New(tp)

	now := time.Unix(0, 0)
	for _, s := range statuses {
		m.Observe(context.Background(), s, now)
		now = now.Add(5 * time.Second)
	}
	if closeAtEnd {
		m.Close()
	}
	return rec
}

func st(state prusa.PrinterState, nozzleTemp, nozzleTgt, bedTemp, bedTgt float64, job *prusa.JobStatus) prusa.Status {
	return prusa.Status{
		Printer: prusa.PrinterStatus{
			State:        state,
			TempNozzle:   nozzleTemp,
			TargetNozzle: nozzleTgt,
			TempBed:      bedTemp,
			TargetBed:    bedTgt,
		},
		Job: job,
	}
}

func endedNames(rec *tracetest.SpanRecorder) []string {
	var names []string
	for _, s := range rec.Ended() {
		names = append(names, s.Name())
	}
	return names
}

func contains(names []string, want string) bool {
	for _, n := range names {
		if n == want {
			return true
		}
	}
	return false
}

func TestFullPrintLifecycle(t *testing.T) {
	job := &prusa.JobStatus{ID: 1, Progress: 0}
	done := &prusa.JobStatus{ID: 1, Progress: 100, TimePrinting: 3600}

	seq := []prusa.Status{
		st(prusa.StateIdle, 25, 0, 24, 0, nil),         // none
		st(prusa.StateIdle, 25, 220, 24, 60, job),      // heating (job appears)
		st(prusa.StateIdle, 120, 220, 45, 60, job),     // still heating
		st(prusa.StatePrinting, 220, 220, 60, 60, job), // printing
		st(prusa.StatePrinting, 219, 220, 60, 60, job), // printing
		st(prusa.StateFinished, 210, 0, 58, 0, done),   // cooling (terminal, elevated, falling)
		st(prusa.StateFinished, 180, 0, 50, 0, done),   // still cooling
		st(prusa.StateIdle, 30, 0, 25, 0, nil),         // none
	}
	rec := feed(t, seq, true)
	names := endedNames(rec)

	for _, want := range []string{"heating_up", "printing", "cooling_down", "print_job"} {
		if !contains(names, want) {
			t.Errorf("expected a %q span, got %v", want, names)
		}
	}
}

func TestAllSpansEndedAfterClose(t *testing.T) {
	job := &prusa.JobStatus{ID: 7}
	// Stop mid-print: an open job span and an open printing phase span remain.
	seq := []prusa.Status{
		st(prusa.StatePrinting, 220, 220, 60, 60, job),
		st(prusa.StatePrinting, 220, 220, 60, 60, job),
	}
	rec := feed(t, seq, true)

	// After Close, both the phase span and the job span must be ended.
	if !contains(endedNames(rec), "printing") {
		t.Errorf("printing phase span not ended after Close: %v", endedNames(rec))
	}
	if !contains(endedNames(rec), "print_job") {
		t.Errorf("print_job span not ended after Close: %v", endedNames(rec))
	}
}

func TestNoSpansWithoutClose(t *testing.T) {
	job := &prusa.JobStatus{ID: 9}
	seq := []prusa.Status{
		st(prusa.StatePrinting, 220, 220, 60, 60, job),
	}
	// Without Close, the still-open printing/job spans should NOT be ended.
	rec := feed(t, seq, false)
	if contains(endedNames(rec), "printing") {
		t.Errorf("printing span ended prematurely: %v", endedNames(rec))
	}
}

func TestDerivePhasePriority(t *testing.T) {
	// Printing wins even if temps suggest heating.
	ps := prusa.PrinterStatus{State: prusa.StatePrinting, TargetNozzle: 220, TempNozzle: 100}
	if got := derivePhase(ps, 0, 0, false); got != PhasePrinting {
		t.Errorf("got %v, want PhasePrinting", got)
	}
	// Finished + cool => none (not cooling).
	cool := prusa.PrinterStatus{State: prusa.StateFinished, TempNozzle: 30, TempBed: 25}
	if got := derivePhase(cool, 35, 28, true); got != PhaseNone {
		t.Errorf("got %v, want PhaseNone", got)
	}
}
