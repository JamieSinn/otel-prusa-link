package config

import (
	"flag"
	"fmt"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

// Config holds all runtime settings for the service. Every field can be set
// via a command-line flag, each of which is backed by an environment-variable
// default so the binary is container-friendly.
type Config struct {
	// Printer connection.
	PrinterBaseURL string // PRUSA_BASE_URL, e.g. http://192.168.1.50
	APIKey         string // PRUSA_API_KEY (X-Api-Key header); preferred when set
	DigestUser     string // PRUSA_DIGEST_USER (e.g. "maker")
	DigestPass     string // PRUSA_DIGEST_PASS
	PrinterName    string // PRUSA_PRINTER_NAME, attribute on every signal

	// OTLP export.
	OTLPEndpoint      string            // OTEL_EXPORTER_OTLP_ENDPOINT
	OTLPProtocol      string            // OTEL_EXPORTER_OTLP_PROTOCOL: "grpc" | "http/protobuf"
	OTLPInsecure      bool              // OTLP_INSECURE: send plaintext (no TLS); implied by an http:// endpoint
	OTLPTLSSkipVerify bool              // OTLP_TLS_SKIP_VERIFY: skip server cert verification (self-signed ActiveGate)
	OTLPHeaders       map[string]string // OTEL_EXPORTER_OTLP_HEADERS: extra request headers (e.g. Authorization)
	ServiceName       string            // OTEL_SERVICE_NAME

	// Cadence.
	FastInterval   time.Duration // POLL_FAST, active polling (printing/heating)
	SlowInterval   time.Duration // POLL_SLOW, idle polling
	InfoInterval   time.Duration // POLL_INFO, static /info + /version refresh
	HTTPTimeout    time.Duration // HTTP_TIMEOUT, must be < FastInterval
	ExportInterval time.Duration // OTLP metric reader interval
}

// Load parses configuration from flags (each defaulting to an env var) and
// validates it. It is intended to be called once at startup.
func Load(args []string) (Config, error) {
	fs := flag.NewFlagSet("otel-prusa-link", flag.ContinueOnError)

	var c Config
	fs.StringVar(&c.PrinterBaseURL, "base-url", envStr("PRUSA_BASE_URL", ""), "PrusaLink base URL, e.g. http://192.168.1.50")
	fs.StringVar(&c.APIKey, "api-key", envStr("PRUSA_API_KEY", ""), "PrusaLink X-Api-Key (legacy)")
	fs.StringVar(&c.DigestUser, "digest-user", envStr("PRUSA_DIGEST_USER", "maker"), "PrusaLink digest username (plaintext)")
	fs.StringVar(&c.DigestPass, "digest-pass", envStr("PRUSA_DIGEST_PASS", ""), "PrusaLink digest password (plaintext)")
	fs.StringVar(&c.PrinterName, "printer-name", envStr("PRUSA_PRINTER_NAME", "prusa"), "logical printer name (telemetry attribute)")

	fs.StringVar(&c.OTLPEndpoint, "otlp-endpoint", envStr("OTEL_EXPORTER_OTLP_ENDPOINT", ""), "OTLP endpoint; may include a root path (e.g. Dynatrace's /e/<env>/api/v2/otlp), to which /v1/metrics and /v1/traces are appended. The https/http scheme selects TLS")
	fs.StringVar(&c.OTLPProtocol, "otlp-protocol", envStr("OTEL_EXPORTER_OTLP_PROTOCOL", "http/protobuf"), "OTLP protocol: grpc | http/protobuf")
	fs.BoolVar(&c.OTLPInsecure, "otlp-insecure", envBool("OTLP_INSECURE", false), "send plaintext OTLP (no TLS); also implied by an http:// endpoint")
	fs.BoolVar(&c.OTLPTLSSkipVerify, "otlp-tls-skip-verify", envBool("OTLP_TLS_SKIP_VERIFY", false), "skip TLS certificate verification (e.g. self-signed ActiveGate cert)")
	var otlpHeaders string
	fs.StringVar(&otlpHeaders, "otlp-headers", envStr("OTEL_EXPORTER_OTLP_HEADERS", ""), `extra OTLP request headers as comma-separated key=value pairs, e.g. "Authorization=Api-Token dt0c01.XXX"`)
	fs.StringVar(&c.ServiceName, "service-name", envStr("OTEL_SERVICE_NAME", "otel-prusa-link"), "service.name resource attribute")

	fs.DurationVar(&c.FastInterval, "poll-fast", envDur("POLL_FAST", 5*time.Second), "poll interval while printing/heating")
	fs.DurationVar(&c.SlowInterval, "poll-slow", envDur("POLL_SLOW", 30*time.Second), "poll interval while idle")
	fs.DurationVar(&c.InfoInterval, "poll-info", envDur("POLL_INFO", 10*time.Minute), "refresh interval for static info/version")
	fs.DurationVar(&c.HTTPTimeout, "http-timeout", envDur("HTTP_TIMEOUT", 4*time.Second), "per-request HTTP timeout (must be < poll-fast)")
	fs.DurationVar(&c.ExportInterval, "export-interval", envDur("EXPORT_INTERVAL", 10*time.Second), "OTLP metric export interval")

	if err := fs.Parse(args); err != nil {
		return Config{}, err
	}
	headers, err := parseHeaders(otlpHeaders)
	if err != nil {
		return Config{}, err
	}
	c.OTLPHeaders = headers
	c.normalizeOTLPEndpoint()
	if err := c.validate(); err != nil {
		return Config{}, err
	}
	return c, nil
}

// parseHeaders parses comma-separated key=value pairs (the
// OTEL_EXPORTER_OTLP_HEADERS convention). Values may contain '=' (e.g. base64
// tokens); empty input yields a nil map.
func parseHeaders(raw string) (map[string]string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, nil
	}
	headers := make(map[string]string)
	for _, pair := range strings.Split(raw, ",") {
		if strings.TrimSpace(pair) == "" {
			continue
		}
		key, val, ok := strings.Cut(pair, "=")
		key = strings.TrimSpace(key)
		if !ok || key == "" {
			return nil, fmt.Errorf("otlp-headers: %q is not a key=value pair", pair)
		}
		headers[key] = strings.TrimSpace(val)
	}
	return headers, nil
}

// normalizeOTLPEndpoint reconciles the endpoint scheme with OTLPInsecure so the
// two can never disagree. An explicit http/https scheme is authoritative and
// sets OTLPInsecure; a schemeless endpoint is given one based on OTLPInsecure.
func (c *Config) normalizeOTLPEndpoint() {
	switch {
	case strings.HasPrefix(c.OTLPEndpoint, "https://"):
		c.OTLPInsecure = false
	case strings.HasPrefix(c.OTLPEndpoint, "http://"):
		c.OTLPInsecure = true
	case c.OTLPInsecure:
		c.OTLPEndpoint = "http://" + c.OTLPEndpoint
	default:
		c.OTLPEndpoint = "https://" + c.OTLPEndpoint
	}
}

func (c *Config) validate() error {
	if c.PrinterBaseURL == "" {
		return fmt.Errorf("base-url is required (PRUSA_BASE_URL)")
	}
	u, err := url.Parse(c.PrinterBaseURL)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return fmt.Errorf("base-url %q is not a valid absolute URL", c.PrinterBaseURL)
	}
	if c.APIKey == "" && (c.DigestUser == "" || c.DigestPass == "") {
		return fmt.Errorf("authentication required: set api-key (PRUSA_API_KEY) or both digest-user and digest-pass")
	}
	if c.OTLPEndpoint == "" {
		return fmt.Errorf("otlp-endpoint is required (OTEL_EXPORTER_OTLP_ENDPOINT)")
	}
	// A missing scheme is tolerated; parsing catches a host mangled by an
	// unescaped path or bad port.
	epForParse := c.OTLPEndpoint
	if !strings.Contains(epForParse, "://") {
		epForParse = "http://" + epForParse
	}
	if u, err := url.Parse(epForParse); err != nil || u.Host == "" {
		return fmt.Errorf("otlp-endpoint %q is not a valid host:port or URL", c.OTLPEndpoint)
	}
	switch c.OTLPProtocol {
	case "grpc", "http/protobuf":
	default:
		return fmt.Errorf("otlp-protocol %q must be grpc or http/protobuf", c.OTLPProtocol)
	}
	if c.HTTPTimeout >= c.FastInterval {
		return fmt.Errorf("http-timeout (%s) must be less than poll-fast (%s) to avoid overlapping requests", c.HTTPTimeout, c.FastInterval)
	}
	if c.FastInterval <= 0 || c.SlowInterval <= 0 {
		return fmt.Errorf("poll intervals must be positive")
	}
	return nil
}

func envStr(key, def string) string {
	if v, ok := os.LookupEnv(key); ok {
		return v
	}
	return def
}

func envBool(key string, def bool) bool {
	if v, ok := os.LookupEnv(key); ok {
		if b, err := strconv.ParseBool(v); err == nil {
			return b
		}
	}
	return def
}

func envDur(key string, def time.Duration) time.Duration {
	if v, ok := os.LookupEnv(key); ok {
		if d, err := time.ParseDuration(v); err == nil {
			return d
		}
	}
	return def
}
