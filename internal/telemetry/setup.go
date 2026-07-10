package telemetry

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net/url"
	"path"
	"strings"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/exporters/otlp/otlpmetric/otlpmetricgrpc"
	"go.opentelemetry.io/otel/exporters/otlp/otlpmetric/otlpmetrichttp"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracegrpc"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	semconv "go.opentelemetry.io/otel/semconv/v1.26.0"
	"google.golang.org/grpc/credentials"

	"github.com/JamieSinn/otel-prusa-link/internal/config"
)

type Providers struct {
	MeterProvider  *sdkmetric.MeterProvider
	TracerProvider *sdktrace.TracerProvider
}

// Setup builds the OTLP exporters, meter/tracer providers, and installs them as
// the global OTEL providers.
func Setup(ctx context.Context, cfg config.Config) (*Providers, error) {
	res, err := resource.Merge(
		resource.Default(),
		resource.NewSchemaless(
			semconv.ServiceName(cfg.ServiceName),
			attribute.String("prusa.printer.name", cfg.PrinterName),
		),
	)
	if err != nil {
		return nil, fmt.Errorf("telemetry: build resource: %w", err)
	}

	metricExp, err := newMetricExporter(ctx, cfg)
	if err != nil {
		return nil, err
	}
	reader := sdkmetric.NewPeriodicReader(metricExp, sdkmetric.WithInterval(cfg.ExportInterval))
	mp := sdkmetric.NewMeterProvider(
		sdkmetric.WithReader(reader),
		sdkmetric.WithResource(res),
	)

	traceExp, err := newTraceExporter(ctx, cfg)
	if err != nil {
		_ = mp.Shutdown(ctx)
		return nil, err
	}
	tp := sdktrace.NewTracerProvider(
		sdktrace.WithBatcher(traceExp),
		sdktrace.WithResource(res),
	)

	otel.SetMeterProvider(mp)
	otel.SetTracerProvider(tp)

	return &Providers{MeterProvider: mp, TracerProvider: tp}, nil
}

// Shutdown must be called with a fresh (non-cancelled) context.
func (p *Providers) Shutdown(ctx context.Context) error {
	return errors.Join(
		p.TracerProvider.Shutdown(ctx),
		p.MeterProvider.Shutdown(ctx),
	)
}

// splitEndpoint splits the endpoint into host:port and the request path for the
// given signal. Any root path in the endpoint (e.g. Dynatrace's
// "/e/<env>/api/v2/otlp") is treated as a prefix onto which signalPath is
// joined; a missing scheme is tolerated so bare "host:port" endpoints work.
func splitEndpoint(raw, signalPath string) (host, urlPath string, err error) {
	r := raw
	if !strings.Contains(r, "://") {
		r = "http://" + r
	}
	u, err := url.Parse(r)
	if err != nil {
		return "", "", fmt.Errorf("telemetry: parse otlp endpoint %q: %w", raw, err)
	}
	return u.Host, path.Join(strings.TrimSuffix(u.Path, "/"), signalPath), nil
}

func newMetricExporter(ctx context.Context, cfg config.Config) (sdkmetric.Exporter, error) {
	host, urlPath, err := splitEndpoint(cfg.OTLPEndpoint, "/v1/metrics")
	if err != nil {
		return nil, err
	}
	switch cfg.OTLPProtocol {
	case "http/protobuf":
		opts := []otlpmetrichttp.Option{
			otlpmetrichttp.WithEndpoint(host),
			otlpmetrichttp.WithURLPath(urlPath),
		}
		if len(cfg.OTLPHeaders) > 0 {
			opts = append(opts, otlpmetrichttp.WithHeaders(cfg.OTLPHeaders))
		}
		switch {
		case cfg.OTLPInsecure:
			opts = append(opts, otlpmetrichttp.WithInsecure())
		case cfg.OTLPTLSSkipVerify:
			opts = append(opts, otlpmetrichttp.WithTLSClientConfig(skipVerifyTLS()))
		}
		return otlpmetrichttp.New(ctx, opts...)
	default:
		opts := []otlpmetricgrpc.Option{otlpmetricgrpc.WithEndpoint(host)} // gRPC ignores URL paths
		if len(cfg.OTLPHeaders) > 0 {
			opts = append(opts, otlpmetricgrpc.WithHeaders(cfg.OTLPHeaders))
		}
		switch {
		case cfg.OTLPInsecure:
			opts = append(opts, otlpmetricgrpc.WithInsecure())
		case cfg.OTLPTLSSkipVerify:
			opts = append(opts, otlpmetricgrpc.WithTLSCredentials(credentials.NewTLS(skipVerifyTLS())))
		}
		return otlpmetricgrpc.New(ctx, opts...)
	}
}

func newTraceExporter(ctx context.Context, cfg config.Config) (*otlptrace.Exporter, error) {
	host, urlPath, err := splitEndpoint(cfg.OTLPEndpoint, "/v1/traces")
	if err != nil {
		return nil, err
	}
	switch cfg.OTLPProtocol {
	case "http/protobuf":
		opts := []otlptracehttp.Option{
			otlptracehttp.WithEndpoint(host),
			otlptracehttp.WithURLPath(urlPath),
		}
		if len(cfg.OTLPHeaders) > 0 {
			opts = append(opts, otlptracehttp.WithHeaders(cfg.OTLPHeaders))
		}
		switch {
		case cfg.OTLPInsecure:
			opts = append(opts, otlptracehttp.WithInsecure())
		case cfg.OTLPTLSSkipVerify:
			opts = append(opts, otlptracehttp.WithTLSClientConfig(skipVerifyTLS()))
		}
		return otlptracehttp.New(ctx, opts...)
	default:
		opts := []otlptracegrpc.Option{otlptracegrpc.WithEndpoint(host)} // gRPC ignores URL paths
		if len(cfg.OTLPHeaders) > 0 {
			opts = append(opts, otlptracegrpc.WithHeaders(cfg.OTLPHeaders))
		}
		switch {
		case cfg.OTLPInsecure:
			opts = append(opts, otlptracegrpc.WithInsecure())
		case cfg.OTLPTLSSkipVerify:
			opts = append(opts, otlptracegrpc.WithTLSCredentials(credentials.NewTLS(skipVerifyTLS())))
		}
		return otlptracegrpc.New(ctx, opts...)
	}
}

func skipVerifyTLS() *tls.Config {
	return &tls.Config{InsecureSkipVerify: true} //nolint:gosec // opt-in via OTLP_TLS_SKIP_VERIFY
}
