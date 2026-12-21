+++
title = "OpenTelemetry Tracing"
weight = 4
+++

porch can send a trace of each `porch run` or `porch apply` to an OpenTelemetry backend, such as Jaeger, Grafana Tempo or Honeycomb. The trace has a span for the run, and one for each command and batch, nested as they are in the configuration.

## Turning it on

Tracing is set up with the standard OpenTelemetry environment variables; porch has no flags for it. It is on when one of these is set:

- `OTEL_EXPORTER_OTLP_ENDPOINT` or `OTEL_EXPORTER_OTLP_TRACES_ENDPOINT`
- `OTEL_TRACES_EXPORTER=otlp` (the endpoint then defaults to `http://localhost:4318`)

It is off when `OTEL_TRACES_EXPORTER=none` or `OTEL_SDK_DISABLED=true`, whatever else is set.

```bash
export OTEL_EXPORTER_OTLP_ENDPOINT=http://localhost:4318
export OTEL_SERVICE_NAME=nightly-build
porch run -f workflow.yaml
```

porch sends spans with OTLP over HTTP (`http/protobuf`). If `OTEL_EXPORTER_OTLP_PROTOCOL` or `OTEL_EXPORTER_OTLP_TRACES_PROTOCOL` asks for another protocol, such as `grpc`, porch logs a warning, `OpenTelemetry tracing is off`, and runs without tracing. The other `OTEL_EXPORTER_OTLP_*` variables, for example `OTEL_EXPORTER_OTLP_HEADERS` for an API key, and `OTEL_TRACES_SAMPLER` work as the OpenTelemetry specification describes.

When the run is over, porch waits up to 5 seconds to send the spans it has left. If they can't be sent, porch logs a warning; the run's exit code doesn't change.

## Spans

| Span | Name | When it ends |
| ---- | ---- | ------------ |
| The run | `porch run` | When the run is over |
| A command or batch | Its label | When it finishes. A `service` span lasts until the service stops, and has a `ready` event when it became ready |
| A skipped command, or one cancelled before it started | Its label | At once: it has no duration |

Each command's span is a child of the span of the batch it is in. A span still open when porch stops, for example after Ctrl-C, ends with the status `cancelled`.

The resource has `service.name` `porch` and `service.version` porch's version, unless `OTEL_SERVICE_NAME` or `OTEL_RESOURCE_ATTRIBUTES` set them.

### Attributes

| Attribute | Value |
| --------- | ----- |
| `porch.label` | The label of the command or batch |
| `porch.path` | The labels from the top of the run down to this one |
| `porch.node_id` | The node ID, as `porch plan` and the progress events show it |
| `porch.type` | The type, such as `OSCommand` or `SerialBatch` |
| `porch.status` | `success`, `error`, `timed-out`, `skipped` or `cancelled`; on the run span, the overall status |
| `porch.exit_code` | The exit code |
| `porch.cwd` | The working directory |
| `porch.skip_reason` | Why it was skipped |
| `porch.error` | The error, if it failed |

A span whose status is `error` or `timed-out` has the OpenTelemetry status `Error`, with the error recorded on it. The run span has it too when the run failed.

Labels, paths, working directories and errors are masked before they go into spans, like every other output (see [Secret Masking](../../output/#secret-masking)).

## Trace context

porch joins an existing trace: when `TRACEPARENT` (and optionally `TRACESTATE`) is set in its environment, in the [W3C Trace Context](https://www.w3.org/TR/trace-context/) format, the `porch run` span is a child of that span. A CI system or a script that traces its own work can start porch inside its trace this way.

While tracing is on, porch sets `TRACEPARENT` (and `TRACESTATE`, if there is one) in the environment of each command to the command's own span. A command that is traced itself, for example a Go program instrumented with OpenTelemetry or another porch run, can read it so its spans nest under the command's span.

## Related

- [Output Control](../../output/) - Results, progress events and masking
- [Timeouts and Cancellation](../stopping-commands/) - The `timed-out` and `cancelled` statuses
