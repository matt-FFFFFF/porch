// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

package progress

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestKind_String(t *testing.T) {
	tests := map[Kind]string{
		KindStarted:  "started",
		KindReady:    "ready",
		KindOutput:   "output",
		KindSkipped:  "skipped",
		KindFinished: "finished",
		KindExpanded: "expanded",
		Kind(999):    "unknown",
	}

	for k, want := range tests {
		assert.Equal(t, want, k.String())
	}
}

func TestStream_String(t *testing.T) {
	assert.Equal(t, "stdout", Stdout.String())
	assert.Equal(t, "stderr", Stderr.String())
}

func TestNullReporter(t *testing.T) {
	reporter := NewNullReporter()
	require.NotNil(t, reporter)

	// These should not panic
	reporter.Report(Event{
		Kind:      KindStarted,
		NodeID:    "test",
		LabelPath: []string{"test"},
		Time:      time.Now(),
	})

	reporter.Close()
}
