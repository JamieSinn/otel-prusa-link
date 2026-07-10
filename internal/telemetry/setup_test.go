package telemetry

import "testing"

func TestSplitEndpoint(t *testing.T) {
	tests := []struct {
		name       string
		raw        string
		signalPath string
		wantHost   string
		wantPath   string
	}{
		{
			name:       "dynatrace activegate root path",
			raw:        "http://activegate.sinn.dev:9999/e/qtr1392d/api/v2/otlp",
			signalPath: "/v1/metrics",
			wantHost:   "activegate.sinn.dev:9999",
			wantPath:   "/e/qtr1392d/api/v2/otlp/v1/metrics",
		},
		{
			name:       "trailing slash on root path",
			raw:        "https://activegate.sinn.dev:9999/e/qtr1392d/api/v2/otlp/",
			signalPath: "/v1/traces",
			wantHost:   "activegate.sinn.dev:9999",
			wantPath:   "/e/qtr1392d/api/v2/otlp/v1/traces",
		},
		{
			name:       "bare host:port without scheme",
			raw:        "collector:4318",
			signalPath: "/v1/metrics",
			wantHost:   "collector:4318",
			wantPath:   "/v1/metrics",
		},
		{
			name:       "host with root path but no scheme",
			raw:        "activegate.sinn.dev:9999/e/qtr1392d/api/v2/otlp",
			signalPath: "/v1/traces",
			wantHost:   "activegate.sinn.dev:9999",
			wantPath:   "/e/qtr1392d/api/v2/otlp/v1/traces",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			host, urlPath, err := splitEndpoint(tt.raw, tt.signalPath)
			if err != nil {
				t.Fatalf("splitEndpoint(%q) error: %v", tt.raw, err)
			}
			if host != tt.wantHost {
				t.Errorf("host = %q, want %q", host, tt.wantHost)
			}
			if urlPath != tt.wantPath {
				t.Errorf("path = %q, want %q", urlPath, tt.wantPath)
			}
		})
	}
}
