// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

package runbatch

import (
	"bytes"
	"encoding/gob"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"time"
)

const (
	resultStatusUnknownStr   = "unknown"
	resultStatusSuccessStr   = "success"
	resultStatusSkippedStr   = "skipped"
	resultStatusWarningStr   = "warning"
	resultStatusErrorStr     = "error"
	resultStatusTimedOutStr  = "timed-out"
	resultStatusCancelledStr = "cancelled"
)

// ErrResultChildrenHasError is the error returned when a result has children with at least one error.
var ErrResultChildrenHasError = fmt.Errorf("result has children with errors")

// ErrGobDecode is the base error for gob decoding operations.
var ErrGobDecode = errors.New("gob decode error")

// Results is a slice of Result pointers, used to represent multiple results.
type Results []*Result

// gobResult is a helper struct for gob encoding/decoding that handles the error interface
// and unexported fields.
type gobResult struct {
	ExitCode  int          `json:"exit_code"`       // Exit code of the command or batch
	ErrorMsg  string       `json:"error,omitempty"` // Store error message as string instead of reflect.Value
	HasError  bool         `json:"has_error"`       // Track whether there was an error
	Status    ResultStatus `json:"status"`          // Track whether the command was skipped
	StdOut    []byte       `json:"stdout"`
	StdErr    []byte       `json:"stderr"`
	Label     string       `json:"label"`
	Children  Results      `json:"children,omitempty"` // Nested results for tree output
	NewCwd    string       `json:"new_cwd,omitempty"`  // Exported version of newCwd
	Cwd       string       `json:"cwd,omitempty"`      // Exported version of Cwd
	Type      string       `json:"type,omitempty"`     // Exported version of Type
	LogFile   string       `json:"log_file,omitempty"`
	Truncated bool         `json:"truncated,omitempty"`
	// Timing, added after the other fields. Results saved before they existed decode with zero times.
	StartedAt  time.Time     `json:"started_at,omitzero"`
	FinishedAt time.Time     `json:"finished_at,omitzero"`
	Duration   time.Duration `json:"duration,omitempty"`
	// Outputs, added after the timing fields.
	Outputs map[string]string `json:"outputs,omitempty"`
	// ErrorKind names the sentinel error the error wraps, so decoding keeps errors.Is working.
	ErrorKind string `json:"error_kind,omitempty"`
}

// Result represents the outcome of running a command or batch.
type Result struct {
	// Exit code of the command or batch.
	ExitCode int
	// Error, if any.
	Error error
	// The status of the result, e.g. success, error, skipped.
	// The Default is ResultStatusUnknown, so always ensure to set this to something meaningful.
	Status ResultStatus
	// Output from the command(s).
	StdOut []byte
	// Error output from the command(s).
	StdErr []byte
	// Label of the command or batch.
	Label string
	// Nested results for tree output.
	Children Results
	// New working directory, if changed. Only processed by serial batches.
	newCwd string
	// exports holds what the command or batch passes on to the commands that run after it.
	exports *Exports
	// Outputs holds the outputs the command set through PORCH_OUTPUT.
	Outputs map[string]string
	// The working directory at the time of execution
	Cwd string
	// The type of the runnable that produced this result
	Type string
	// LogFile is the file the command's full output was written to, if any.
	LogFile string
	// Truncated is true when StdOut or StdErr holds only part of the output.
	Truncated bool
	// StartedAt is when the command or batch started. It is zero if it never started,
	// for example when it was skipped.
	StartedAt time.Time
	// FinishedAt is when the command or batch finished. It is zero if it never started.
	FinishedAt time.Time
	// Duration is how long the command or batch ran.
	Duration time.Duration
}

// NewCwd returns the working directory the command or batch set for the commands after it in its
// batch, if any; see newCwd.
func (r *Result) NewCwd() string {
	return r.newCwd
}

// markTimes records that the command or batch started at start and has just finished.
func (r *Result) markTimes(start time.Time) {
	r.StartedAt = start
	r.FinishedAt = time.Now()
	r.Duration = r.FinishedAt.Sub(start)
}

// ResultStatus summarizes the status of a command or batch result.
type ResultStatus int

const (
	// ResultStatusUnknown indicates the result status is unknown.
	ResultStatusUnknown ResultStatus = iota
	// ResultStatusSuccess indicates the command or batch completed successfully.
	ResultStatusSuccess
	// ResultStatusSkipped indicates the command or batch was skipped.
	ResultStatusSkipped
	// ResultStatusWarning indicates the command or batch completed with warnings.
	ResultStatusWarning
	// ResultStatusError indicates the command or batch failed.
	ResultStatusError
	// ResultStatusTimedOut indicates the command or batch was stopped because it exceeded its timeout.
	// It counts as a failure.
	ResultStatusTimedOut
	// ResultStatusCancelled indicates the command or batch was stopped, or never started,
	// because porch cancelled it, for example a fail-fast parallel batch after a sibling failed.
	// It does not count as a failure on its own.
	ResultStatusCancelled
)

// String implements the Stringer interface for ResultStatus.
func (rs ResultStatus) String() string {
	switch rs {
	case ResultStatusSuccess:
		return resultStatusSuccessStr
	case ResultStatusSkipped:
		return resultStatusSkippedStr
	case ResultStatusWarning:
		return resultStatusWarningStr
	case ResultStatusError:
		return resultStatusErrorStr
	case ResultStatusTimedOut:
		return resultStatusTimedOutStr
	case ResultStatusCancelled:
		return resultStatusCancelledStr
	}

	return resultStatusUnknownStr
}

// IsFailure reports whether the status counts as a failure.
func (rs ResultStatus) IsFailure() bool {
	return rs == ResultStatusError || rs == ResultStatusTimedOut
}

// GobEncode implements the gob.GobEncoder interface for Result.
func (r *Result) GobEncode() ([]byte, error) {
	gr := gobResult{
		ExitCode:  r.ExitCode,
		StdOut:    r.StdOut,
		StdErr:    r.StdErr,
		Status:    r.Status,
		Label:     r.Label,
		Children:  r.Children,
		NewCwd:    r.newCwd,
		Cwd:       r.Cwd,
		Type:      r.Type,
		LogFile:   r.LogFile,
		Truncated: r.Truncated,

		StartedAt:  r.StartedAt,
		FinishedAt: r.FinishedAt,
		Duration:   r.Duration,
		Outputs:    r.Outputs,
	}

	// Convert error to string
	if r.Error != nil {
		gr.HasError = true
		gr.ErrorMsg = r.Error.Error()
		gr.ErrorKind = errorKind(r.Error)
	}

	var buf bytes.Buffer

	enc := gob.NewEncoder(&buf)
	if err := enc.Encode(gr); err != nil {
		return nil, fmt.Errorf("failed to encode Result: %w", err)
	}

	return buf.Bytes(), nil
}

// GobDecode implements the gob.GobDecoder interface for Result.
func (r *Result) GobDecode(data []byte) error {
	var gr gobResult

	buf := bytes.NewReader(data)

	dec := gob.NewDecoder(buf)
	if err := dec.Decode(&gr); err != nil {
		return fmt.Errorf("failed to decode Result: %w", err)
	}

	r.ExitCode = gr.ExitCode
	r.StdOut = gr.StdOut
	r.StdErr = gr.StdErr
	r.Label = gr.Label
	r.Children = gr.Children
	r.newCwd = gr.NewCwd
	r.Status = gr.Status
	r.Cwd = gr.Cwd
	r.Type = gr.Type
	r.LogFile = gr.LogFile
	r.Truncated = gr.Truncated
	r.StartedAt = gr.StartedAt
	r.FinishedAt = gr.FinishedAt
	r.Duration = gr.Duration
	r.Outputs = gr.Outputs

	// Convert error message back to error
	if gr.HasError {
		r.Error = decodeError(gr.ErrorKind, gr.ErrorMsg)
	}

	return nil
}

// sentinelErrors are the errors whose identity a decoded result keeps, so errors.Is works on results
// read back from the binary format. The kinds are written to the file, so they must not change.
var sentinelErrors = []struct {
	kind string
	err  error
}{
	{"children_have_errors", ErrResultChildrenHasError},
	{"skip_intentional", ErrSkipIntentional},
	{"skip_on_error", ErrSkipOnError},
}

// errorKind returns the kind of the sentinel error err wraps, or "" when it wraps none.
func errorKind(err error) string {
	for _, s := range sentinelErrors {
		if errors.Is(err, s.err) {
			return s.kind
		}
	}

	return ""
}

// decodeError returns the error of a decoded result. When kind names a sentinel error, the error is
// that sentinel, or wraps it when the message differs. A result saved without a kind gets the
// sentinel whose message matches, or a new error with the message.
func decodeError(kind, msg string) error {
	for _, s := range sentinelErrors {
		if kind == s.kind || (kind == "" && msg == s.err.Error()) {
			if msg == s.err.Error() {
				return s.err
			}

			return &reasonError{err: s.err, reason: msg}
		}
	}

	return errors.New(msg) //nolint:err113
}

// statusSeverity orders statuses from least to most severe, to find the overall status of several results.
var statusSeverity = map[ResultStatus]int{
	ResultStatusUnknown:   0,
	ResultStatusSkipped:   1,
	ResultStatusSuccess:   2, //nolint:mnd
	ResultStatusWarning:   3, //nolint:mnd
	ResultStatusCancelled: 4, //nolint:mnd
	ResultStatusTimedOut:  5, //nolint:mnd
	ResultStatusError:     6, //nolint:mnd
}

// OverallStatus returns the status of the run that produced the results: the status of the
// single top-level result, or the most severe status of several.
func (r Results) OverallStatus() ResultStatus {
	overall := ResultStatusUnknown

	for _, v := range r {
		if statusSeverity[v.Status] > statusSeverity[overall] {
			overall = v.Status
		}
	}

	return overall
}

// HasError if any of the results in the hierarchy has an error or non-zero exit code.
func (r Results) HasError() bool {
	for v := range slices.Values(r) {
		if v.Status.IsFailure() {
			return true
		}

		if v.Children != nil {
			if v.Children.HasError() {
				return true
			}
		}
	}

	return false
}

// Print outputs the results to stdout with default options.
func (r Results) Print() error {
	return writeTextResults(os.Stdout, r, nil)
}

// PrintWithOptions outputs the results to stdout with the specified options.
func (r Results) PrintWithOptions(options *OutputOptions) error {
	return writeTextResults(os.Stdout, r, options)
}

// WriteText outputs the results to the specified writer with default options.
func (r Results) WriteText(w io.Writer) error {
	return writeTextResults(w, r, nil)
}

// WriteTextWithOptions outputs the results to the specified writer with the specified options.
func (r Results) WriteTextWithOptions(w io.Writer, options *OutputOptions) error {
	return writeTextResults(w, r, options)
}

// WriteBinary outputs the results to the specified writer in binary format using gob encoding.
func (r Results) WriteBinary(w io.Writer) error {
	return writeResultGob(w, r)
}

// Mask replaces masked values, using mask, in what the results show of every result in the tree:
// labels, working directories and error messages. Errors keep their chain for errors.Is. Call it
// once the run is over: the commands ran in the real directories.
func (r Results) Mask(mask func(string) string) {
	for _, res := range r {
		if res == nil {
			continue
		}

		res.Label = mask(res.Label)
		res.Cwd = mask(res.Cwd)
		res.newCwd = mask(res.newCwd)

		if res.Error != nil {
			if msg := mask(res.Error.Error()); msg != res.Error.Error() {
				res.Error = &maskedError{err: res.Error, msg: msg}
			}
		}

		res.Children.Mask(mask)
	}
}
