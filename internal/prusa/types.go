package prusa

type PrinterState string

const (
	StateIdle      PrinterState = "IDLE"
	StateBusy      PrinterState = "BUSY"
	StatePrinting  PrinterState = "PRINTING"
	StatePaused    PrinterState = "PAUSED"
	StateFinished  PrinterState = "FINISHED"
	StateStopped   PrinterState = "STOPPED"
	StateError     PrinterState = "ERROR"
	StateAttention PrinterState = "ATTENTION"
	StateReady     PrinterState = "READY"
)

// Status is the response of GET /api/v1/status.
type Status struct {
	Printer PrinterStatus `json:"printer"`
	Job     *JobStatus    `json:"job,omitempty"` // present only while a print is active
}

type PrinterStatus struct {
	State        PrinterState `json:"state"`
	TempNozzle   float64      `json:"temp_nozzle"`
	TargetNozzle float64      `json:"target_nozzle"`
	TempBed      float64      `json:"temp_bed"`
	TargetBed    float64      `json:"target_bed"`
	AxisX        float64      `json:"axis_x"`
	AxisY        float64      `json:"axis_y"`
	AxisZ        float64      `json:"axis_z"`
	Flow         int          `json:"flow"`
	Speed        int          `json:"speed"`
	FanHotend    int          `json:"fan_hotend"`
	FanPrint     int          `json:"fan_print"`

	StatusPrinter SubStatus `json:"status_printer"`
	StatusConnect SubStatus `json:"status_connect"`
}

// SubStatus is a health sub-object (printer link / Connect link).
type SubStatus struct {
	OK      bool   `json:"ok"`
	Message string `json:"message"`
}

// JobStatus is the print-job subset embedded in Status and returned by GET /api/v1/job.
type JobStatus struct {
	ID            int     `json:"id"`
	Progress      float64 `json:"progress"`
	TimeRemaining int     `json:"time_remaining"`
	TimePrinting  int     `json:"time_printing"`
}

// Version is the response of GET /api/version.
type Version struct {
	API      string `json:"api"`
	Version  string `json:"version"`
	Printer  string `json:"printer"`
	Firmware string `json:"firmware"`
	SDK      string `json:"sdk"`
}

// Info is the static configuration from GET /api/v1/info.
type Info struct {
	Name           string  `json:"name"`
	Location       string  `json:"location"`
	Serial         string  `json:"serial"`
	Hostname       string  `json:"hostname"`
	NozzleDiameter float64 `json:"nozzle_diameter"`
}
