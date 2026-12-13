// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

package progress

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestEventType_String(t *testing.T) {
	tests := []struct {
		name      string
		eventType EventType
		expected  string
	}{
		{
			name:      "EventStarted",
			eventType: EventStarted,
			expected:  "started",
		},
		{
			name:      "EventProgress",
			eventType: EventProgress,
			expected:  "progress",
		},
		{
			name:      "EventCompleted",
			eventType: EventCompleted,
			expected:  "completed",
		},
		{
			name:      "EventFailed",
			eventType: EventFailed,
			expected:  "failed",
		},
		{
			name:      "EventSkipped",
			eventType: EventSkipped,
			expected:  "skipped",
		},
		{
			name:      "Unknown event type",
			eventType: EventType(999),
			expected:  "unknown",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.expected, tt.eventType.String())
		})
	}
}

func TestNullReporter(t *testing.T) {
	reporter := NewNullReporter()
	require.NotNil(t, reporter)

	// These should not panic
	reporter.Report(Event{
		CommandPath: []string{"test"},
		Type:        EventStarted,
		Message:     "test message",
		Timestamp:   time.Now(),
	})

	reporter.Close()
}
