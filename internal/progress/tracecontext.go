// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

package progress

// TraceContextProvider is implemented by reporters that can give the W3C trace context of the
// command or batch at path, so the command can pass it on to the processes it starts.
// Reporters that wrap others, adding to the path, implement it by delegating.
type TraceContextProvider interface {
	// TraceContext returns the traceparent and tracestate of the span open for path, or empty
	// strings when there is none. nodeIDs identifies the elements of path as Event.NodeIDs does.
	TraceContext(path []string, nodeIDs []uint64) (traceparent, tracestate string)
}

// TraceContextFor returns the trace context rep has for path, or empty strings when rep is nil
// or does not provide one.
func TraceContextFor(rep Reporter, path []string, nodeIDs []uint64) (traceparent, tracestate string) {
	if p, ok := rep.(TraceContextProvider); ok {
		return p.TraceContext(path, nodeIDs)
	}

	return "", ""
}
