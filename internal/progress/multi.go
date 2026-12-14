// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

package progress

// MultiReporter sends every event to several reporters.
type MultiReporter struct {
	reporters []Reporter
}

// NewMultiReporter returns a reporter that sends every event to each of the given reporters.
// Nil reporters are ignored.
func NewMultiReporter(reporters ...Reporter) *MultiReporter {
	mr := &MultiReporter{reporters: make([]Reporter, 0, len(reporters))}

	for _, r := range reporters {
		if r != nil {
			mr.reporters = append(mr.reporters, r)
		}
	}

	return mr
}

// Report implements Reporter.Report by sending the event to each reporter in turn.
func (mr *MultiReporter) Report(event Event) {
	for _, r := range mr.reporters {
		r.Report(event)
	}
}

// TraceContext implements TraceContextProvider with the first reporter that has a trace context
// for path.
func (mr *MultiReporter) TraceContext(path []string, nodeIDs []uint64) (traceparent, tracestate string) {
	for _, r := range mr.reporters {
		if tp, ts := TraceContextFor(r, path, nodeIDs); tp != "" {
			return tp, ts
		}
	}

	return "", ""
}

// Close implements Reporter.Close by closing each reporter.
func (mr *MultiReporter) Close() {
	for _, r := range mr.reporters {
		r.Close()
	}
}
