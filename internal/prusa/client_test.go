package prusa

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/JamieSinn/otel-prusa-link/internal/config"
)

func newTestClient(t *testing.T, srv *httptest.Server) *Client {
	t.Helper()
	return New(config.Config{
		PrinterBaseURL: srv.URL,
		APIKey:         "test-key",
		HTTPTimeout:    2 * time.Second,
	})
}

func TestStatusDecode(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("X-Api-Key"); got != "test-key" {
			t.Errorf("missing/incorrect X-Api-Key header: %q", got)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"printer": {
				"state": "PRINTING",
				"temp_nozzle": 215.5, "target_nozzle": 220,
				"temp_bed": 59.8, "target_bed": 60,
				"axis_z": 1.2, "flow": 100, "speed": 95,
				"fan_hotend": 5400, "fan_print": 3200,
				"status_printer": {"ok": true, "message": ""},
				"status_connect": {"ok": true, "message": ""}
			},
			"job": {"id": 42, "progress": 37.5, "time_remaining": 1800, "time_printing": 600}
		}`))
	}))
	defer srv.Close()

	st, err := newTestClient(t, srv).Status(context.Background())
	if err != nil {
		t.Fatalf("Status: %v", err)
	}
	if st.Printer.State != StatePrinting {
		t.Errorf("state = %q, want PRINTING", st.Printer.State)
	}
	if st.Printer.TempNozzle != 215.5 || st.Printer.TargetBed != 60 {
		t.Errorf("temps decoded wrong: %+v", st.Printer)
	}
	if st.Job == nil || st.Job.ID != 42 || st.Job.Progress != 37.5 {
		t.Errorf("job decoded wrong: %+v", st.Job)
	}
}

func TestJobNoContent(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()

	job, err := newTestClient(t, srv).Job(context.Background())
	if err != nil {
		t.Fatalf("Job: %v", err)
	}
	if job != nil {
		t.Errorf("expected nil job on 204, got %+v", job)
	}
}

func TestUnauthorizedIsAuthError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer srv.Close()

	_, err := newTestClient(t, srv).Status(context.Background())
	if err == nil {
		t.Fatal("expected error on 401")
	}
	if !IsAuth(err) {
		t.Errorf("IsAuth(%v) = false, want true", err)
	}
}
