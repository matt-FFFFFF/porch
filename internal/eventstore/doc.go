// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

// Package eventstore holds the progress events of a run and hands them to the consumers that
// subscribe to it: the TUI, the JSON Lines events, OpenTelemetry spans.
//
// The store is the single place where secrets are masked in events: labels, working directories,
// skip reasons, errors and output pass through the run's mask registry before any consumer sees
// them. Lifecycle events are never dropped. Output is kept per node in a bounded ring.
package eventstore
