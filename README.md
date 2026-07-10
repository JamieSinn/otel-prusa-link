# otel-prusa-link

I was a bit disappointed in the long term heuristics of the Prusa Connect/Link telemetry, and I wanted to connect it to
something a bit more long-lived (in my case Dynatrace).

This was intended to run on a spare RPi CM4 I had, but this is also very portable.


A small standalone service that polls a [PrusaLink](https://github.com/prusa3d/Prusa-Link)
3D printer's HTTP API and exports its telemetry as **OpenTelemetry metrics and
lifecycle spans** over OTLP.

It is a *consumer* of the printer API: it reads `/api/v1/status` on an adaptive
interval and turns the readings into gauges (temperatures, fan speeds, axes,
job progress, connectivity) plus spans tracking the print lifecycle
(`heating_up` → `printing` → `cooling_down`, parented under a `print_job` span).

## Design notes

- **Gentle on the printer.** A single-goroutine loop with no overlapping requests;
  the per-request HTTP timeout is always less than the poll interval. Polling is
  adaptive: ~5s while printing/heating, ~30s while idle. Errors trigger capped
  exponential backoff (and a hard ≥30s floor on auth failures).
- **Metrics are observable gauges.** The poller swaps an atomic snapshot; the OTLP
  reader's callback reads it. Export cadence is therefore decoupled from poll
  cadence and never adds load to the printer.
- **Spans are derived across polls.** A stateful machine opens/closes phase spans
  on transitions and always ends open spans on shutdown so nothing leaks.

## Telemetry

### Metrics (prefix `prusa.`)

| Metric                                                        | Unit | Notes                                                            |
|---------------------------------------------------------------|------|------------------------------------------------------------------|
| `prusa.temperature.nozzle.celsius` / `.target.celsius`        | Cel  |                                                                  |
| `prusa.temperature.bed.celsius` / `.target.celsius`           | Cel  |                                                                  |
| `prusa.fan.hotend.rpm` / `prusa.fan.print.rpm`                |      |                                                                  |
| `prusa.flow.percent` / `prusa.speed.percent`                  | %    |                                                                  |
| `prusa.axis.{x,y,z}.mm`                                       | mm   |                                                                  |
| `prusa.job.progress.percent`                                  | %    | only while a job is active                                       |
| `prusa.job.time_remaining.seconds` / `.time_printing.seconds` | s    |                                                                  |
| `prusa.up`                                                    |      | 1 if the last poll succeeded, else 0                             |
| `prusa.reachable`                                             |      | 1 if printer + Connect links report ok                           |
| `prusa.printer.state`                                         |      | value 1 with a `prusa.printer.state` attribute (IDLE/PRINTING/…) |

> **Note:** the public `/api/v1/status` schema exposes nozzle and bed temps but
> **not** enclosure/chamber temperature, so that is not currently emitted.

### Spans

- `print_job` — one per print, parent of the phase spans; carries final progress
  and print duration.
- `heating_up`, `printing`, `cooling_down` — phase children, with entry temps.
- Span events for `paused`, `ERROR`, and `ATTENTION` transitions.

## Configuration

Every flag has an environment-variable default.

| Flag                            | Env                                       | Default           | Notes                                                                     |
|---------------------------------|-------------------------------------------|-------------------|---------------------------------------------------------------------------|
| `-base-url`                     | `PRUSA_BASE_URL`                          | _(required)_      | e.g. `http://192.168.1.50`                                                |
| `-api-key`                      | `PRUSA_API_KEY`                           |                   | preferred auth (`X-Api-Key`)                                              |
| `-digest-user` / `-digest-pass` | `PRUSA_DIGEST_USER` / `PRUSA_DIGEST_PASS` |                   | digest auth fallback                                                      |
| `-printer-name`                 | `PRUSA_PRINTER_NAME`                      | `prusa`           | telemetry attribute                                                       |
| `-otlp-endpoint`                | `OTEL_EXPORTER_OTLP_ENDPOINT`             | _(required)_      | host:port or URL, may include a root path (see below)                     |
| `-otlp-protocol`                | `OTEL_EXPORTER_OTLP_PROTOCOL`             | `http/protobuf`   | `grpc` or `http/protobuf`                                                 |
| `-otlp-insecure`                | `OTLP_INSECURE`                           | `false`           | send plaintext (no TLS); implied by an `http://` endpoint                 |
| `-otlp-tls-skip-verify`         | `OTLP_TLS_SKIP_VERIFY`                    | `false`           | skip TLS cert verification (self-signed ingest cert)                      |
| `-otlp-headers`                 | `OTEL_EXPORTER_OTLP_HEADERS`              |                   | extra request headers, `key=value` comma-separated (e.g. `Authorization`) |
| `-service-name`                 | `OTEL_SERVICE_NAME`                       | `prusa-link-otel` |                                                                           |
| `-poll-fast`                    | `POLL_FAST`                               | `5s`              | active cadence                                                            |
| `-poll-slow`                    | `POLL_SLOW`                               | `30s`             | idle cadence                                                              |
| `-poll-info`                    | `POLL_INFO`                               | `10m`             | static info/version refresh                                               |
| `-http-timeout`                 | `HTTP_TIMEOUT`                            | `4s`              | must be `< poll-fast`                                                     |
| `-export-interval`              | `EXPORT_INTERVAL`                         | `10s`             | OTLP metric export cadence                                                |

Authentication requires **either** an API key **or** both digest credentials.
The API key is sent on every request; digest auth (if configured) engages only
when the printer issues a 401 challenge.

### OTLP endpoint, TLS, and headers

The endpoint may be a bare `host:port` or a full URL, and **may carry a root
path** — useful for gateways like Dynatrace that ingest under a path.
The root path is treated as a prefix: `/v1/metrics` and
`/v1/traces` are appended to it (the standard `OTEL_EXPORTER_OTLP_ENDPOINT`
convention). For example, an endpoint of
`https://activegate.example:9999/e/<env>/api/v2/otlp` posts metrics to
`…/api/v2/otlp/v1/metrics`. Root paths apply to `http/protobuf` only; gRPC uses
host:port and ignores the path.

TLS is selected by the endpoint scheme: `https://` uses TLS, `http://` sends
plaintext. A schemeless endpoint falls back to `-otlp-insecure`. Use
`-otlp-tls-skip-verify` when the collector presents a self-signed certificate.

Arbitrary headers (auth tokens, tenant IDs) go through `-otlp-headers` as
comma-separated `key=value` pairs; values may contain `=`. Prefer the env var
over the flag for secrets, since flag values are visible in `ps`.

For Dynatrace, supply the API token (scopes `metrics.ingest` + `traces.ingest`)
as an `Authorization` header:

```sh
export OTEL_EXPORTER_OTLP_ENDPOINT="https://activegate.example:9999/e/<env>/api/v2/otlp"
export OTEL_EXPORTER_OTLP_HEADERS="Authorization=Api-Token dt0c01.XXXXXXXX"
export OTLP_TLS_SKIP_VERIFY=true   # if the ActiveGate cert is self-signed
```

## Run

```sh
go build ./...

PRUSA_BASE_URL=http://192.168.1.50 \
PRUSA_API_KEY=xxxxxxxx \
OTEL_EXPORTER_OTLP_ENDPOINT=localhost:4317 \
go run ./cmd/otel-prusa-link
```

### Local test against a collector

Run `otel/opentelemetry-collector-contrib` with a `debug` exporter on
`localhost:4317`, then point this service at a stub printer (or a real one) and
watch the collector's debug output for `prusa.*` metrics and `print_job` spans.

## Test

```sh
go test ./...
```
