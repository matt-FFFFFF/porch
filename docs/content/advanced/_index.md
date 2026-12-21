+++
title = "Advanced Topics"
weight = 5
+++

This section covers how porch checks and stops commands, how to trace a run, and how the TUI is built.

## Topics

- [Circular Dependency Detection](circular-dependency-detection/) - Cycles in command groups and graphs, and other checks made before a run
- [TUI Implementation](tui-implementation/) - How the TUI and the event store are built, for contributors
- [Timeouts and Cancellation](stopping-commands/) - Timeouts, fail-fast, concurrency limits and how commands are stopped
- [OpenTelemetry Tracing](opentelemetry/) - Send a trace of a run to an OpenTelemetry backend
