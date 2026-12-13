// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

package runbatch

import (
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"time"
)

// JSONResults is the document written by WriteJSON.
type JSONResults struct {
	// Status is the overall status of the run, see Results.OverallStatus.
	Status  string        `json:"status"`
	Results []*JSONResult `json:"results"`
}

// JSONResult is the JSON form of a Result. Its field names and status strings are the same as
// those of the progress events, see progress.JSONEvent.
type JSONResult struct {
	Label      string            `json:"label"`
	Path       []string          `json:"path"`
	Type       string            `json:"type,omitempty"`
	Status     string            `json:"status"`
	ExitCode   int               `json:"exitCode"`
	Error      string            `json:"error,omitempty"`
	StartedAt  *time.Time        `json:"startedAt,omitempty"`
	FinishedAt *time.Time        `json:"finishedAt,omitempty"`
	DurationMs int64             `json:"durationMs"`
	Cwd        string            `json:"cwd,omitempty"`
	StdOut     string            `json:"stdout,omitempty"`
	StdErr     string            `json:"stderr,omitempty"`
	LogFile    string            `json:"logFile,omitempty"`
	Truncated  bool              `json:"truncated,omitempty"`
	Outputs    map[string]string `json:"outputs,omitempty"`
	Children   []*JSONResult     `json:"children,omitempty"`
}

// ToJSON converts the results to their JSON form.
func (r Results) ToJSON() *JSONResults {
	return &JSONResults{
		Status:  r.OverallStatus().String(),
		Results: toJSONResults(r, nil),
	}
}

// WriteJSON writes the results to w as indented JSON.
func (r Results) WriteJSON(w io.Writer) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")

	if err := enc.Encode(r.ToJSON()); err != nil {
		return fmt.Errorf("failed to write JSON results: %w", err)
	}

	return nil
}

func toJSONResults(results Results, parentPath []string) []*JSONResult {
	out := make([]*JSONResult, 0, len(results))

	for _, r := range results {
		path := append(slices.Clone(parentPath), r.Label)

		jr := &JSONResult{
			Label:      r.Label,
			Path:       path,
			Type:       r.Type,
			Status:     r.Status.String(),
			ExitCode:   r.ExitCode,
			DurationMs: r.Duration.Milliseconds(),
			Cwd:        r.Cwd,
			StdOut:     string(r.StdOut),
			StdErr:     string(r.StdErr),
			LogFile:    r.LogFile,
			Truncated:  r.Truncated,
			Outputs:    r.Outputs,
		}

		if r.Error != nil {
			jr.Error = r.Error.Error()
		}

		if !r.StartedAt.IsZero() {
			t := r.StartedAt.UTC()
			jr.StartedAt = &t
		}

		if !r.FinishedAt.IsZero() {
			t := r.FinishedAt.UTC()
			jr.FinishedAt = &t
		}

		if len(r.Children) > 0 {
			jr.Children = toJSONResults(r.Children, path)
		}

		out = append(out, jr)
	}

	return out
}
