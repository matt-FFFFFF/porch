// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

package progress

// TraceContextProvider is implemented by reporters that can give the W3C trace context of a
// command or batch, so the command can pass it on to the processes it starts.
// Reporters that wrap others implement it by delegating.
type TraceContextProvider interface {
	// TraceContext returns the traceparent and tracestate of the span open for the node with the
	// given ID, or empty strings when there is none.
	TraceContext(nodeID string) (traceparent, tracestate string)
}

// TraceContextFor returns the trace context rep has for the node, or empty strings when rep is nil
// or does not provide one.
func TraceContextFor(rep Reporter, nodeID string) (traceparent, tracestate string) {
	if p, ok := rep.(TraceContextProvider); ok {
		return p.TraceContext(nodeID)
	}

	return "", ""
}
