// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

// Package telemetry sends an OpenTelemetry trace of a porch run when the standard OTEL_EXPORTER_OTLP_*
// environment variables ask for one. The trace has a root span for the run and one span per
// command and batch, nested as in the results tree. The spans are made from the same progress
// events as --events, by SpanReporter.
package telemetry
