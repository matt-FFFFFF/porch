// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

package runbatch

import (
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/matt-FFFFFF/porch/internal/color"
)

// OutputOptions controls what is included in the output.
type OutputOptions struct {
	IncludeStdOut      bool // Whether to include stdout in the output
	IncludeStdErr      bool // Whether to include stderr in the output
	ShowSuccessDetails bool // Whether to show details for successful commands
	ShowDetails        bool // Whether to show the working directory in the output
}

// DefaultOutputOptions returns a default set of output options.
func DefaultOutputOptions() *OutputOptions {
	return &OutputOptions{
		IncludeStdOut:      false,
		IncludeStdErr:      true,
		ShowSuccessDetails: false,
		ShowDetails:        false,
	}
}

// writeTextResults formatted results to the provided writer.
func writeTextResults(w io.Writer, results Results, options *OutputOptions) error {
	if options == nil {
		options = DefaultOutputOptions()
	}

	// Process each top-level result
	for _, r := range results {
		if err := writeResultWithIndent(w, r, "", options); err != nil {
			return err
		}
	}

	return nil
}

func writeResultWithIndent(w io.Writer, r *Result, indent string, options *OutputOptions) error {
	// Format the status indicator
	var statusStr, labelPrefix string

	switch r.Status {
	case ResultStatusSkipped:
		statusStr = color.Colorize("~", color.FgYellow)               // Yellow tilde
		labelPrefix = color.ControlString(color.Bold, color.FgYellow) // Bold yellow
	case ResultStatusError:
		statusStr = color.Colorize("✗", color.FgRed)               // Red X
		labelPrefix = color.ControlString(color.Bold, color.FgRed) // Bold red
	case ResultStatusSuccess:
		statusStr = color.Colorize("✓", color.FgGreen)               // Green checkmark
		labelPrefix = color.ControlString(color.Bold, color.FgGreen) // Bold green
	case ResultStatusTimedOut:
		statusStr = color.Colorize("⏱", color.FgRed)               // Red stopwatch
		labelPrefix = color.ControlString(color.Bold, color.FgRed) // Bold red
	case ResultStatusCancelled:
		statusStr = color.Colorize("⊘", color.FgYellow)               // Yellow circled slash
		labelPrefix = color.ControlString(color.Bold, color.FgYellow) // Bold yellow
	default:
		statusStr = color.Colorize("?", color.FgWhite) // White question mark for unknown status
	}

	// Format the label
	label := r.Label
	if label == "" {
		label = "[unnamed]"
	}

	// Print the status line
	fmt.Fprintf( // nolint:errcheck
		w,
		"%s%s %s%s%s",
		indent,
		statusStr,
		labelPrefix,
		label,
		color.ControlString(color.Reset),
	)

	if r.Duration > 0 {
		fmt.Fprintf(w, " (%s)", formatDuration(r.Duration)) // nolint:errcheck
	}

	if options.ShowDetails && r.Type != "" {
		fmt.Fprintf( // nolint:errcheck
			w,
			" %s(type: %s)%s",
			color.ControlString(color.FgYellow),
			r.Type,
			color.ControlString(color.Reset),
		)
	}

	if options.ShowDetails && r.newCwd != "" {
		fmt.Fprintf( // nolint:errcheck
			w,
			" %s(newCwd: %s)%s",
			color.ControlString(color.FgCyan),
			r.newCwd,
			color.ControlString(color.Reset),
		)
	}

	if options.ShowDetails && r.Cwd != "" {
		fmt.Fprintf( // nolint:errcheck
			w,
			" %s(cwd: %s)%s",
			color.ControlString(color.FgMagenta),
			r.Cwd,
			color.ControlString(color.Reset),
		)
	}

	// Add exit code if non-zero
	if r.ExitCode != 0 {
		fmt.Fprintf(w, " (exit code: %d)", r.ExitCode) // nolint:errcheck
	}

	fmt.Fprintln(w) // nolint:errcheck

	// Add error message if there is one
	if r.Error != nil {
		var errColor color.Code

		switch r.Status {
		case ResultStatusSkipped, ResultStatusCancelled:
			errColor = color.FgYellow // Yellow for skipped or cancelled
		case ResultStatusError, ResultStatusTimedOut:
			errColor = color.FgRed // Red for error or timeout
		default:
			errColor = color.FgWhite // Default to white for unknown status
		}
		// Skip printing ErrResultChildrenHasError since it's redundant with the actual errors
		if !errors.Is(r.Error, ErrResultChildrenHasError) {
			errMsg := r.Error.Error()

			heading := "➜ Error:"
			if r.Status == ResultStatusSkipped {
				heading = "➜ Reason:"
			}

			fmt.Fprintf( // nolint:errcheck
				w,
				"%s  %s %s%s\n",
				indent,
				color.ColorizeNoReset(heading, errColor),
				errMsg,
				color.ControlString(color.Reset),
			)
		}
	}

	// Show details only for failed commands or if explicitly asked to show success details
	shouldShowDetails := (r.Error != nil || r.ExitCode != 0 || options.ShowSuccessDetails) &&
		len(r.Children) == 0

	if shouldShowDetails && r.LogFile != "" {
		fmt.Fprintf(w, "%s  ➜ Log file: %s\n", indent, r.LogFile) // nolint:errcheck
	}

	if shouldShowDetails && r.Truncated &&
		((options.IncludeStdOut && len(r.StdOut) > 0) || (options.IncludeStdErr && len(r.StdErr) > 0)) {
		note := "Output truncated"
		if r.LogFile != "" {
			note += "; the full output is in the log file"
		}

		fmt.Fprintf(w, "%s  ➜ %s\n", indent, note) // nolint:errcheck
	}

	// Add stdout if requested and exists
	if shouldShowDetails && options.IncludeStdOut && len(r.StdOut) > 0 {
		fmt.Fprintf(w, "%s  ➜ Output:\n", indent)                    // nolint:errcheck
		fmt.Fprintf(w, "%s", formatOutput(r.StdOut, indent+"     ")) // nolint:errcheck
	}

	// Add stderr if requested and exists
	if shouldShowDetails && options.IncludeStdErr && len(r.StdErr) > 0 {
		fmt.Fprintf(w, "%s  %s\n", indent, color.Colorize("➜ Error Output:", color.FgHiRed)) // nolint:errcheck
		fmt.Fprintf(w, "%s", formatOutput(r.StdErr, indent+"     "))                         // nolint:errcheck
	}

	// Process child results if any, with increased indentation
	if len(r.Children) > 0 {
		childIndent := indent + "  "
		for _, child := range r.Children {
			if err := writeResultWithIndent(w, child, childIndent, options); err != nil {
				return err
			}
		}
	}

	return nil
}

// formatDuration formats a duration for the tree output: milliseconds under a second,
// otherwise rounded to a tenth of a second, e.g. 350ms, 1.2s or 1m3.4s.
func formatDuration(d time.Duration) string {
	switch {
	case d < time.Millisecond:
		return "<1ms"
	case d < time.Second:
		return d.Round(time.Millisecond).String()
	default:
		return d.Round(100 * time.Millisecond).String() //nolint:mnd
	}
}

// formatOutput formats multi-line output with proper indentation.
func formatOutput(output []byte, indent string) string {
	sb := strings.Builder{}
	lines := strings.Split(string(output), "\n")
	sb.Grow(len(output) + len(lines)*len(indent)) // Preallocate enough space
	// Add indentation to each line and join them back together
	for _, line := range lines {
		if line == "" {
			sb.WriteString("\n") // Preserve empty lines
			continue             // Skip empty lines
		}

		sb.WriteString(indent)
		sb.WriteString(line)
		sb.WriteString("\n")
	}

	return sb.String()
}
