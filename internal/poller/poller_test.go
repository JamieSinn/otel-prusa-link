package poller

import (
	"testing"
	"time"

	"github.com/JamieSinn/otel-prusa-link/internal/config"
	"github.com/JamieSinn/otel-prusa-link/internal/prusa"
)

func TestChooseInterval(t *testing.T) {
	cfg := config.Config{FastInterval: 5 * time.Second, SlowInterval: 30 * time.Second}
	p := &Poller{cfg: cfg}

	cases := []struct {
		name string
		ps   prusa.PrinterStatus
		want time.Duration
	}{
		{"printing", prusa.PrinterStatus{State: prusa.StatePrinting}, cfg.FastInterval},
		{"busy", prusa.PrinterStatus{State: prusa.StateBusy}, cfg.FastInterval},
		{"paused", prusa.PrinterStatus{State: prusa.StatePaused}, cfg.FastInterval},
		{"attention", prusa.PrinterStatus{State: prusa.StateAttention}, cfg.FastInterval},
		{"idle settled", prusa.PrinterStatus{State: prusa.StateIdle}, cfg.SlowInterval},
		{
			"idle but heating",
			prusa.PrinterStatus{State: prusa.StateIdle, TargetNozzle: 220, TempNozzle: 100},
			cfg.FastInterval,
		},
		{
			"idle at temp",
			prusa.PrinterStatus{State: prusa.StateIdle, TargetNozzle: 220, TempNozzle: 219.5},
			cfg.SlowInterval,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := p.chooseInterval(tc.ps); got != tc.want {
				t.Errorf("chooseInterval = %s, want %s", got, tc.want)
			}
		})
	}
}
