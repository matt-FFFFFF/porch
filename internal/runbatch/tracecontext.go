// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

package runbatch

import (
	"runtime"
	"strings"

	"github.com/matt-FFFFFF/porch/internal/progress"
)

// Environment variables that carry the W3C trace context to a process.
const (
	envTraceParent = "TRACEPARENT"
	envTraceState  = "TRACESTATE"
)

// withTraceContext sets TRACEPARENT, and TRACESTATE, in env to the trace context the reporter has
// for the command with the given label, so the spans the process makes nest under the command's.
// They replace any inherited from porch's own environment. env is returned as it is when the
// reporter has no trace context.
func withTraceContext(env []string, rep progress.Reporter, label string) []string {
	if rep == nil {
		return env
	}

	traceparent, tracestate := progress.TraceContextFor(rep, []string{label}, nil)
	if traceparent == "" {
		return env
	}

	layer := map[string]string{envTraceParent: traceparent}
	if tracestate != "" {
		layer[envTraceState] = tracestate
	}

	out := buildEnv(env, nil, layer)

	if tracestate == "" {
		// An inherited TRACESTATE belongs to the outer trace's span, not this one.
		out = deleteEnv(out, envTraceState)
	}

	return out
}

// deleteEnv removes the entries for name from env. Names are case-insensitive on Windows.
func deleteEnv(env []string, name string) []string {
	out := make([]string, 0, len(env))

	for _, e := range env {
		k, _, ok := splitEnvEntry(e)
		if ok && (k == name || (runtime.GOOS == goosWindows && strings.EqualFold(k, name))) {
			continue
		}

		out = append(out, e)
	}

	return out
}
