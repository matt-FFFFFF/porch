// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

package runbatch

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/matt-FFFFFF/porch/internal/color"
	"github.com/matt-FFFFFF/porch/internal/ctxlog"
	"github.com/matt-FFFFFF/porch/internal/outputpipe"
	"github.com/matt-FFFFFF/porch/internal/progress"
	"github.com/matt-FFFFFF/porch/internal/signalbroker"
	"github.com/matt-FFFFFF/porch/internal/teereader"
)

const (
	// OSCommandType is the type identifier for OSCommand runnables.
	OSCommandType                          = "OSCommand"
	maxBufferSize                          = 8 * 1024 * 1024 // 8MB kept in memory per stream without a log file
	maxLastLineLength                      = 120
	defaultTickerSeconds                   = 10 // Default ticker interval for process status updates
	defaultProgressiveLogChannelBufferSize = 10 // Size of the log channel buffer
	defaultProgressiveLogUpdateInterval    = 500 * time.Millisecond
)

var _ Runnable = (*OSCommand)(nil)

var (
	// ErrLogWrite is returned when a command's output could not be written to its log file in full.
	ErrLogWrite = errors.New("could not write output to log file")
	// ErrPrepareFailed is returned when the command's run could not be prepared, see PrepareFunc.
	ErrPrepareFailed = errors.New("could not prepare command")
	// ErrCouldNotStartProcess is returned when the process could not be started.
	ErrCouldNotStartProcess = errors.New("could not start process")
	// ErrCouldNotKillProcess is returned when the process could not be killed.
	ErrCouldNotKillProcess = errors.New("could not kill process after timeout")
	// ErrFailedToReadBuffer is returned when the buffer from the operating system pipe could not be read.
	ErrFailedToReadBuffer = errors.New("failed to read buffer")
	// ErrTimeoutExceeded is returned when the command exceeds the context deadline.
	ErrTimeoutExceeded = errors.New("timeout exceeded")
	// ErrFailedToCreatePipe is returned when the operating system pipe could not be created.
	ErrFailedToCreatePipe = errors.New("failed to create pipe")
	// ErrSignalReceived is returned when a operating system signal is received by the child process.
	ErrSignalReceived = errors.New("signal received")
	// ErrDuplicateSignalReceived is returned when a duplicate signal is received, forcing process termination.
	ErrDuplicateSignalReceived = errors.New("duplicate signal received, process forcefully terminated")
)

// OSCommand represents a single command to be run in the batch.
type OSCommand struct {
	*BaseCommand
	Args             []string       // Arguments to the command, do not include the executable name itself.
	Path             string         // The command to run (e.g. executable full path).
	SuccessExitCodes []int          // Exit codes that indicate success, defaults to 0.
	SkipExitCodes    []int          // Exit codes that indicate skip remaining tasks, defaults to empty.
	OutputFile       string         // File to write the full output to, see logFilePath.
	prepare          PrepareFunc    // Called once per run, just before the process starts.
	sigCh            chan os.Signal // Channel to receive signals, allows mocking in test.
}

// PrepareFunc sets up what a single run of an OSCommand needs, such as a temporary file.
// It is called once per run, just before the process starts, so a command that is skipped or
// stopped before it starts never calls it. It returns arguments to append to Args for this run,
// and a cleanup function (may be nil) that is called when the run ends, whatever the outcome.
type PrepareFunc func(ctx context.Context) (extraArgs []string, cleanup func(), err error)

// SetPrepare sets the function that prepares each run of the command, see PrepareFunc.
// It is kept when the command is cloned, so every clone prepares (and cleans up) its own run.
func (c *OSCommand) SetPrepare(fn PrepareFunc) {
	if c == nil {
		return
	}

	c.prepare = fn
}

// Run implements the Runnable interface for OSCommand.
func (c *OSCommand) Run(ctx context.Context) (results Results) {
	ctx = ensureRunOptions(ctx)

	fullLabel := FullLabel(c)
	logger := ctxlog.Logger(ctx)
	logger = logger.With("runnableType", "OSCommand").
		With("label", fullLabel)

	opts := runOptionsFrom(ctx)
	masks := opts.Masks

	// Register the command's values of the masked variables before anything can print or log them.
	// porch's own values were registered when the run options were created.
	opts.maskEnv(c.Env)

	maskedArgs := make([]string, len(c.Args))
	for i, a := range c.Args {
		maskedArgs[i] = masks.Mask(a)
	}

	logger.Debug("command info", "path", masks.Mask(c.Path), "cwd", masks.Mask(cwdFor(ctx, c)), "args", maskedArgs)

	tickerInterval := defaultTickerSeconds * time.Second // Interval for the process watchdog ticker

	// Wait for a free process slot (--max-processes) before starting.
	// Time spent waiting does not count towards the command's own timeout.
	release, err := opts.acquireProcess(ctx)
	if err != nil {
		res := stoppedResultFor(ctx, c, statusForStopCause(err), err)
		logger.Debug("command not started while waiting for a process slot", "error", res.Error)
		ReportExecutionComplete(ctx, c.GetProgressReporter(), c.GetLabel(), Results{res},
			"", "Command stopped before it started")

		return Results{res}
	}

	defer release()

	// Record the outcome in the run state before the process slot is released (deferred calls run
	// last first), so a command that takes the slot next sees it in success() and failure().
	defer func() { recordOutcome(ctx, results) }()

	// An if that calls a status function is evaluated now that the command has a process slot,
	// since the status of the run may have changed while it waited (see checkRun).
	if opts.procSem != nil {
		if r := statusIfAfterSlot(ctx, c); r != nil {
			return Results{r}
		}
	}

	timeout := c.Timeout
	if timeout <= 0 {
		timeout = opts.CommandTimeout
	}

	ctx, cancelTimeout, _ := withTimeout(ctx, timeout)
	defer cancelTimeout()

	var logCh chan<- string

	// Report start and setup progress reporting if we have a reporter
	if rep := c.GetProgressReporter(); rep != nil {
		ReportCommandStarted(rep, c.GetLabel(), c.GetType())
		logCh = c.setupProgressReporting(ctx)
		tickerInterval = defaultProgressiveLogUpdateInterval
	}

	if c.SuccessExitCodes == nil {
		c.SuccessExitCodes = []int{0} // Default to success on exit code 0
	}

	if c.SkipExitCodes == nil {
		c.SkipExitCodes = []int{} // Default to no skip exit codes
	}

	sigCh := c.sigCh
	if sigCh == nil {
		sigCh = signalbroker.New(ctx)
		// Unregister the channel when the command finishes so that signal registrations
		// do not accumulate for every command that is run.
		defer signal.Stop(sigCh)
	}

	// An interrupt that arrived after the check in acquireProcess but before this subscription
	// would never reach the command, so check again now that later signals are forwarded.
	if reason := notStartedReason(ctx); reason != nil {
		res := stoppedResultFor(ctx, c, statusForStopCause(reason), reason)
		logger.Debug("command not started after a stop", "error", res.Error)
		ReportExecutionComplete(ctx, c.GetProgressReporter(), c.GetLabel(), Results{res},
			"", "Command stopped before it started")

		return Results{res}
	}

	res := &Result{
		Label:    c.Label,
		ExitCode: 0,
		Cwd:      cwdFor(ctx, c),
		Type:     c.GetType(),
	}

	// Expand placeholders in the command's env values, then layer porch's environment, what earlier
	// commands exported, and the command's own env.
	cmdEnv, env, err := expandCommandEnv(ctx, c.Env)
	if err != nil {
		return c.failBeforeStart(ctx, res, err, logCh)
	}

	// Let the process's own spans nest under the command's span.
	env = withTraceContext(env, c.GetProgressReporter(), c.GetLabel())

	envForLog := opts.maskEnv(cmdEnv)
	for k := range cmdEnv {
		logger.Debug("adding environment variable", "key", k, "value", envForLog[k])
	}

	// The log file, if any, is created before the process starts, so a command whose output
	// can't be kept doesn't run.
	var (
		logFile *os.File
		logSink *outputpipe.SyncWriter
		logPath string
	)

	if path := logFilePath(c, opts); path != "" {
		f, err := createLogFile(path, masks.Mask)
		if err != nil {
			return c.failBeforeStart(ctx, res, err, logCh)
		}

		defer f.Close() //nolint:errcheck

		logFile = f
		logSink = outputpipe.NewSyncWriter(f)
		logPath = path
		res.LogFile = masks.Mask(path) // the path may contain a masked value
	}

	// With a log file holding the full output, the result keeps only the end of each stream.
	// Without one, it keeps the start and the end, up to maxBufferSize in total.
	head, tail := maxBufferSize/2, maxBufferSize/2 //nolint:mnd
	if logFile != nil {
		head, tail = 0, opts.logTailSize()
	}

	stdoutBuf := outputpipe.NewHeadTailBuffer(head, tail)
	stderrBuf := outputpipe.NewHeadTailBuffer(head, tail)
	lastLine := teereader.NewLastLineWriter()

	var logW io.Writer
	if logSink != nil {
		logW = logSink
	}

	// Every sink gets masked output; see package outputpipe.
	stdoutPipe := outputpipe.New(masks, stdoutBuf, lastLine, logW)
	stderrPipe := outputpipe.New(masks, stderrBuf, logW)

	rOut, wOut, err := os.Pipe()
	if err != nil {
		return c.failBeforeStart(ctx, res, errors.Join(ErrFailedToCreatePipe, err), logCh)
	}

	// Release every pipe end whichever way we return, including when the process fails to start.
	// Closing an already closed *os.File is harmless.
	defer rOut.Close() //nolint:errcheck
	defer wOut.Close() //nolint:errcheck

	rErr, wErr, err := os.Pipe()
	if err != nil {
		return c.failBeforeStart(ctx, res, errors.Join(ErrFailedToCreatePipe, err), logCh)
	}

	defer rErr.Close() //nolint:errcheck
	defer wErr.Close() //nolint:errcheck

	runArgs := c.Args

	if c.prepare != nil {
		extraArgs, cleanup, err := c.prepare(ctx)
		if cleanup != nil {
			defer cleanup()
		}

		if err != nil {
			return c.failBeforeStart(ctx, res, errors.Join(ErrPrepareFailed, err), logCh)
		}

		runArgs = slices.Concat(c.Args, extraArgs)

		// The run may have been stopped while it was being prepared, so check again rather than
		// start a process that would only be stopped straight away.
		if reason := notStartedReason(ctx); reason != nil {
			return c.stoppedBeforeStart(ctx, res, reason, logCh)
		}
	}

	data, err := newDataPipes()
	if err != nil {
		return c.failBeforeStart(ctx, res, err, logCh)
	}

	defer data.closeAll()

	env = buildEnv(env, nil, data.envVars())

	execName := filepath.Base(c.Path)
	args := slices.Concat([]string{execName}, runArgs)

	logger.Debug("starting process")

	stdin, closeStdin := childStdin()

	ps, tree, err := startInTree(ctx, func(t *procTree) (*os.Process, error) {
		return os.StartProcess(c.Path, args, &os.ProcAttr{ //nolint:wrapcheck // joined below
			Dir:   cwdFor(ctx, c),
			Env:   env,
			Files: slices.Concat([]*os.File{stdin, wOut, wErr}, data.childFiles()),
			Sys:   t.sysProcAttr(),
		})
	})

	closeStdin()

	// store start time to display progress later
	startTime := time.Now()

	logger.Info(fmt.Sprintf("Starting %s", fullLabel))

	if err != nil {
		return c.failBeforeStart(ctx, res, errors.Join(ErrCouldNotStartProcess, err), logCh)
	}

	logger.Debug("process started", "pid", ps.Pid)

	// Release the tree once everything below is done with it. Processes the command left running
	// keep running.
	defer tree.release(opts.trees)

	data.start()

	// Read stdout and stderr at the same time, so a command that writes a lot to one can't block
	// on a full pipe. The pipelines never fail a write, so the pipes are always drained.
	stdoutDone := make(chan struct{})

	go func() {
		defer close(stdoutDone)

		if _, subErr := io.Copy(stdoutPipe, rOut); subErr != nil {
			logger.Debug("error reading stdout", "error", subErr)
		}

		_ = stdoutPipe.Close() // flush the bytes held back for masking
	}()

	stderrDone := make(chan struct{})

	go func() {
		defer close(stderrDone)

		if _, subErr := io.Copy(stderrPipe, rErr); subErr != nil {
			logger.Debug("error reading stderr", "error", subErr)
		}

		_ = stderrPipe.Close()
	}()

	// Simple buffered channel to track kill reasons
	killReason := make(chan error, 1)

	// Channel to signal watchdog to stop - prevents goroutine leak
	done := make(chan struct{})

	// The stop the watchdog starts on a timeout or cancellation; waited for before the tree is released.
	var stopping sync.WaitGroup

	// watchdog for process signals and context cancellation
	ctxDone := ctx.Done()
	watchdogDone := make(chan struct{})

	go func() {
		defer close(watchdogDone)

		signalCount := make(map[os.Signal]struct{})

		// The first interrupt can reach porch before this command subscribed to signals, so the
		// notifier is watched too. When it forwards a signal first, the command's own copy of that
		// signal (if it arrives) is the same interrupt and is absorbed rather than counted twice.
		interrupted := signalbroker.Interrupted(ctx)

		var absorb os.Signal

		// A second interrupt stops everything at once. It may not reach this command's own
		// channel (for example, absorbed above), so the force-stop notification is watched too.
		forceStopped := signalbroker.ForceStopped(ctx)

		ticker := time.NewTicker(tickerInterval)
		defer ticker.Stop()

		var lastLogSent string

		for {
			select {
			case <-done:
				return

			case <-ticker.C:
				diff := time.Since(startTime)
				diff = diff.Round(time.Second) // Round to the nearest second for display

				// Format the ticker status message
				lastLine := lastLine.GetLastLine(maxLastLineLength)
				sb := strings.Builder{}
				sb.WriteString("Running ")
				sb.WriteString(fullLabel)
				sb.WriteString(": [")
				sb.WriteString(diff.String())
				sb.WriteString("]")

				if lastLine != "" {
					sb.WriteString(". Last output...\n")
					sb.WriteString(color.Colorize("=> ", color.FgGreen))
					sb.WriteString(lastLine)
				}

				msg := sb.String()

				if logCh != nil && lastLine != lastLogSent {
					logger.Debug("sending last log message to log channel", "message", lastLine)

					// Never block: the consumer stops when the context is done, but the watchdog
					// keeps running through a stop's grace period.
					select {
					case logCh <- lastLine:
						lastLogSent = lastLine // Update last log sent to avoid duplicates
					default:
						logger.Debug("log channel full, dropping progress line")
					}
				}

				logger.Info(msg)

			case <-interrupted:
				interrupted = nil // handle once

				s := signalbroker.InterruptSignal(ctx)
				if s == nil {
					s = os.Interrupt
				}

				if _, ok := signalCount[s]; ok {
					continue // already forwarded from this command's own subscription
				}

				signalCount[s] = struct{}{}
				absorb = s

				logger.Debug("interrupted, forwarding signal", "signal", s.String())

				select {
				case killReason <- ErrSignalReceived:
				default:
				}

				if sigErr := tree.signal(s); sigErr != nil {
					logger.Debug("failed to send signal", "signal", s.String(), "error", sigErr)
				}

			case s := <-sigCh:
				if absorb != nil && s == absorb {
					absorb = nil // the interrupt already forwarded from the notifier

					continue
				}

				// is this the second signal received of this type?
				if _, ok := signalCount[s]; ok {
					logger.Debug("received duplicate signal, killing process", "signal", s.String())
					fmt.Fprintf(wErr, "received duplicate signal, killing process: %s\n", s.String()) //nolint:errcheck

					// Send reason before killing to ensure it's available when ps.Wait() returns
					select {
					case killReason <- ErrDuplicateSignalReceived:
					default: // Channel full, that's fine
					}

					if killErr := tree.kill(); killErr != nil && !errors.Is(killErr, os.ErrProcessDone) {
						logger.Error("process kill error", "pid", ps.Pid, "error", killErr)
					}

					return
				}

				signalCount[s] = struct{}{}

				logger.Debug("received signal", "signal", s.String())
				fmt.Fprintf(wErr, "received signal: %s\n", s.String()) //nolint:errcheck

				// Send reason before signaling to ensure it's available if process terminates
				select {
				case killReason <- ErrSignalReceived:
				default: // Channel full, that's fine
				}

				if sigErr := tree.signal(s); sigErr != nil {
					logger.Debug("failed to send signal", "signal", s.String(), "error", sigErr)
				}

			case <-forceStopped:
				forceStopped = nil

				logger.Debug("force stop requested, killing process")

				select {
				case killReason <- ErrDuplicateSignalReceived:
				default:
				}

				if killErr := tree.kill(); killErr != nil && !errors.Is(killErr, os.ErrProcessDone) {
					logger.Error("process kill error", "pid", ps.Pid, "error", killErr)
				}

			case <-ctxDone:
				cause := stopCause(ctx)
				logger.Debug("context done, stopping process", "cause", cause)

				// Send reason before stopping to ensure it's available when ps.Wait() returns
				select {
				case killReason <- cause:
				default: // Channel full, that's fine
				}

				// Stop in the background so signals are still handled during the grace period:
				// a second interrupt forces the kill straight away.
				stopping.Go(func() { stopPs(ctx, tree, opts.killGracePeriod(), done) })

				ctxDone = nil
			}
		}
	}()

	// Wait for the process to finish and close the pipes
	logger.Debug("waiting for process to finish")

	state, psErr := ps.Wait()

	executionTime := time.Since(startTime)
	executionTime = executionTime.Round(time.Second)
	logger.Info(fmt.Sprintf("Finished %s in %s", fullLabel, executionTime))

	// Signal watchdog to stop and wait for it, so it can't send on logCh after it is closed below.
	close(done)
	<-watchdogDone
	stopping.Wait() // returns promptly: the stop ends once done is closed

	// Check if the process was stopped due to a timeout, cancellation or signal (non-blocking).
	// The watchdog sends the reason before it signals the process, so it is available by now.
	var killErr error

	select {
	case killErr = <-killReason:
		logger.Debug("received signal that process was killed", "reason", killErr)

		// The command has exited. Make sure nothing it started is left behind before draining
		// the output, otherwise a remaining process would hold the pipes open.
		if err := tree.kill(); err != nil && !errors.Is(err, os.ErrProcessDone) {
			logger.Debug("failed to kill remaining processes in group", "pid", ps.Pid, "error", err)
		}
	default: // No kill reason, process completed naturally
		logger.Debug("did not receive signal that process was killed")
	}

	// Process is now definitively done - safe to close pipes
	_ = wOut.Close()
	_ = wErr.Close()

	// Wait for the output to be drained. A process the command left running in the background can
	// keep the pipes open; if the command's deadline or cancellation fires meanwhile, stop the whole tree.
	drained := make(chan struct{})

	go func() {
		<-stdoutDone
		<-stderrDone
		data.finish(dataDrainGrace)
		<-data.doneCh()
		close(drained)
	}()

	// If the command was stopped, its tree has already been killed above. Otherwise this is the
	// first stop for whatever is left in the tree, so it gets SIGTERM and the grace period first.
	graceful := killErr == nil

	select {
	case <-drained:
	case <-ctx.Done():
		logger.Debug("context done while draining output, stopping remaining processes in group", "pid", ps.Pid)

		if killErr == nil {
			killErr = stopCause(ctx)
		}

		waitForDrain(ctx, tree, drained, opts.killGracePeriod(), graceful,
			slices.Concat([]*os.File{rOut, rErr}, data.readerFiles())...)
	case <-signalbroker.Interrupted(ctx):
		logger.Debug("interrupted while draining output, stopping remaining processes in group", "pid", ps.Pid)

		if killErr == nil {
			killErr = ErrSignalReceived
		}

		waitForDrain(ctx, tree, drained, opts.killGracePeriod(), graceful,
			slices.Concat([]*os.File{rOut, rErr}, data.readerFiles())...)
	}

	res.markTimes(startTime)
	res.ExitCode = state.ExitCode()
	res.Error = psErr
	res.Status = ResultStatusUnknown

	logger.Debug("process finished", "exitCode", res.ExitCode)

	stopped := killErr != nil
	if stopped {
		res.Error = errors.Join(res.Error, killErr)
		res.ExitCode = -1
		res.Status = statusForStopCause(killErr)
	}

	switch {
	case stopped:
		// Status already set from the stop reason.
	// Exit code is success and error is nil or intentional skip. Return success.
	case slices.Contains(c.SuccessExitCodes, res.ExitCode) && res.Error == nil:
		logger.Debug("process exit code indicates success", "exitCode", res.ExitCode, "successCodes", c.SuccessExitCodes)
		res.Status = ResultStatusSuccess
	// Exit code is skippable and error is nil. Return success.
	case slices.Contains(c.SkipExitCodes, res.ExitCode) && res.Error == nil:
		logger.Debug("process exit code indicates skip remaining tasks",
			"exitCode", res.ExitCode, "skipCodes", c.SkipExitCodes)

		res.Error = ErrSkipIntentional
		res.Status = ResultStatusSuccess
	// The command marked itself as skipped. The rest of its batch still runs.
	case res.ExitCode == SelfSkipExitCode && res.Error == nil:
		logger.Debug("process exit code marks the command as skipped", "exitCode", res.ExitCode)

		res.Error = ErrSelfSkipped
		res.Status = ResultStatusSkipped
	// Exit code is not successful or process error is not nil. Return error.
	// A non-zero exit code does not generate an error, so this needs to be an OR.
	case res.Error != nil || !slices.Contains(c.SuccessExitCodes, res.ExitCode):
		logger.Debug("process error", "error", res.Error, "exitCode", res.ExitCode, "successCodes", c.SuccessExitCodes)

		if res.ExitCode == 0 {
			res.ExitCode = -1 // If exit code is 0 but there is an error, set exit code to -1
		}

		res.Status = ResultStatusError
	}

	c.collectExports(res, data, opts)

	res.StdOut = stdoutBuf.Bytes()
	res.StdErr = stderrBuf.Bytes()

	// Mask the log path again: the command may have registered values while it ran.
	if logPath != "" {
		res.LogFile = masks.Mask(logPath)
	}

	// A value the command asked to mask but that could not be registered may be in its output,
	// so the command fails, keeping a timed-out or cancelled status.
	if maskErr := errors.Join(stdoutPipe.Err(), stderrPipe.Err()); maskErr != nil {
		res.Error = errors.Join(res.Error, maskErr)

		if res.Status == ResultStatusSuccess || res.Status == ResultStatusSkipped {
			res.Status = ResultStatusError
			res.ExitCode = -1
		}
	}

	res.Truncated = stdoutBuf.Truncated() || stderrBuf.Truncated()

	logger.Debug("output captured",
		"stdoutBytes", stdoutBuf.Total(), "stderrBytes", stderrBuf.Total(), "truncated", res.Truncated)

	// A log file that could not be written in full fails a command that otherwise succeeded,
	// since its output is lost. A timed-out or cancelled status is kept.
	if logFile != nil {
		logErr := logSink.Err()
		if err := logFile.Close(); err != nil && logErr == nil {
			logErr = err
		}

		if logErr != nil {
			res.Error = errors.Join(res.Error, fmt.Errorf("%w %s: %s", ErrLogWrite, res.LogFile, masks.Mask(logErr.Error())))

			if res.Status == ResultStatusSuccess || res.Status == ResultStatusSkipped {
				res.Status = ResultStatusError
				res.ExitCode = -1
			}
		}
	}

	// Close the log channel if we created it
	if logCh != nil {
		close(logCh)
	}

	// Report completion if we have a reporter
	if rep := c.GetProgressReporter(); rep != nil {
		ReportExecutionComplete(ctx, rep, c.GetLabel(), Results{res},
			fmt.Sprintf("Command completed: %s", c.GetLabel()),
			fmt.Sprintf("Command failed: %s", c.GetLabel()))
	}

	return Results{res}
}

// collectExports parses what the command wrote to PORCH_OUTPUT, PORCH_ENV and PORCH_PATH into
// the result. Malformed or oversized data fails a command that otherwise succeeded or skipped itself.
func (c *OSCommand) collectExports(res *Result, data *dataPipes, opts *RunOptions) {
	exports, outputs, err := data.exports(c.ID)
	if err != nil {
		// What the command wrote, such as a heredoc delimiter, may hold a masked value.
		res.Error = errors.Join(res.Error, maskError(opts, err))

		if res.Status == ResultStatusSuccess || res.Status == ResultStatusSkipped {
			res.Status = ResultStatusError
			res.ExitCode = -1
		}

		return
	}

	if exports != nil {
		opts.maskEnv(exports.Env) // registers the values of masked variables
	}

	res.exports = exports

	if len(outputs) > 0 {
		res.Outputs = make(map[string]string, len(outputs))
		for k, v := range outputs {
			res.Outputs[k] = opts.Masks.Mask(v)
		}
	}
}

// failBeforeStart completes a command that failed before its process started: it runs the
// closes the progress log channel (if any) and reports the failure.
func (c *OSCommand) failBeforeStart(ctx context.Context, res *Result, err error, logCh chan<- string) Results {
	res.Error = err
	res.ExitCode = -1
	res.Status = ResultStatusError

	if logCh != nil {
		close(logCh)
	}

	ReportExecutionComplete(ctx, c.GetProgressReporter(), c.GetLabel(), Results{res},
		"", "Command failed: "+c.GetLabel())

	return Results{res}
}

// stoppedBeforeStart completes a command that was stopped (cancelled or timed out) after its
// setup began but before its process started: it closes the progress log channel (if any) and
// reports the stop.
func (c *OSCommand) stoppedBeforeStart(ctx context.Context, res *Result, reason error, logCh chan<- string) Results {
	stopped := stoppedResultFor(ctx, c, statusForStopCause(reason), reason)
	stopped.LogFile = res.LogFile

	ctxlog.Logger(ctx).Debug("command not started after a stop", "error", stopped.Error)

	if logCh != nil {
		close(logCh)
	}

	ReportExecutionComplete(ctx, c.GetProgressReporter(), c.GetLabel(), Results{stopped},
		"", "Command stopped before it started")

	return Results{stopped}
}

// waitForDrain stops what is left of the process tree and waits for the output readers to finish.
// When graceful, the tree first gets SIGTERM and up to grace to exit before SIGKILL; otherwise
// (the tree was already sent a stop) it is killed straight away. A descendant that escaped the
// tree (possible when it is tracked by process group) can keep the pipes open, so after grace the
// read ends are closed; output captured so far is kept. A force stop (second interrupt) skips the
// remaining waits.
func waitForDrain(
	ctx context.Context, tree *procTree, drained <-chan struct{}, grace time.Duration, graceful bool,
	readers ...*os.File,
) {
	ps := tree.ps
	logger := ctxlog.Logger(ctx)
	force := signalbroker.ForceStopped(ctx)

	// wait returns true when the output has drained, false on timeout or force stop.
	wait := func(d time.Duration) bool {
		timer := time.NewTimer(d)
		defer timer.Stop()

		select {
		case <-drained:
			return true
		case <-force:
			force = nil // don't skip later waits again

			return false
		case <-timer.C:
			return false
		}
	}

	if graceful {
		_ = tree.terminate()

		// Output reaching EOF doesn't mean the tree has exited: a process can close its output
		// in a SIGTERM handler and keep running. Wait for both, and escalate if either is left.
		if waitStopped(drained, force, tree, grace) {
			return
		}

		logger.Debug("grace period ended while draining output, killing remaining processes", "pid", tree.ps.Pid)
		_ = tree.kill()

		// Give killed processes a moment to release the pipes, unless a force stop came in.
		if !signalbroker.IsForceStopped(ctx) && wait(time.Second) {
			return
		}
	} else {
		_ = tree.kill()

		if wait(grace) {
			return
		}
	}

	logger.Warn("output still open after stopping the command; closing it", "pid", ps.Pid)

	for _, r := range readers {
		_ = r.Close()
	}

	// Closing the read ends unblocks pollable pipes. Don't wait forever if the platform can't.
	select {
	case <-drained:
	case <-time.After(time.Second):
	}
}

// waitStopped waits until the output has drained and the process tree has exited, for at most d.
// It returns false on timeout or force stop.
func waitStopped(drained <-chan struct{}, force <-chan struct{}, tree *procTree, d time.Duration) bool {
	timer := time.NewTimer(d)
	defer timer.Stop()

	poll := time.NewTicker(groupPollInterval)
	defer poll.Stop()

	isDrained := false

	for {
		if isDrained && !tree.alive() {
			return true
		}

		select {
		case <-drained:
			isDrained = true
			drained = nil
		case <-poll.C:
		case <-force:
			return false
		case <-timer.C:
			return false
		}
	}
}

// groupPollInterval is how often waitStopped checks whether the process tree has exited.
const groupPollInterval = 25 * time.Millisecond

// stopPs stops the process and its process tree: it sends SIGTERM, waits for up to the
// grace period for the process to exit (signalled by exited being closed), then sends SIGKILL.
func stopPs(ctx context.Context, tree *procTree, grace time.Duration, exited <-chan struct{}) {
	logger := ctxlog.Logger(ctx)
	ps := tree.ps

	if err := tree.terminate(); err != nil {
		if errors.Is(err, os.ErrProcessDone) {
			logger.Debug("process already done", "pid", ps.Pid)
			return
		}

		logger.Debug("failed to send SIGTERM", "pid", ps.Pid, "error", err)
	}

	timer := time.NewTimer(grace)
	defer timer.Stop()

	select {
	case <-exited:
		logger.Debug("process exited within grace period", "pid", ps.Pid)
		return
	case <-timer.C:
	}

	logger.Debug("grace period expired, killing process", "pid", ps.Pid, "grace", grace)

	if err := tree.kill(); err != nil && !errors.Is(err, os.ErrProcessDone) {
		logger.Error("process kill error", "pid", ps.Pid, "error", err)

		return
	}

	logger.Info("process killed", "pid", ps.Pid)
}

// reportProgressFromLogChannel reads from the log channel and reports progress events.
func (c *OSCommand) reportProgressFromLogChannel(ctx context.Context, ch <-chan string) {
	for {
		select {
		case <-ctx.Done():
			return
		case logMsg, ok := <-ch:
			if !ok {
				return
			}

			c.GetProgressReporter().Report(progress.Event{
				CommandPath: []string{c.GetLabel()},
				Type:        progress.EventProgress,
				Message:     fmt.Sprintf("Output from %s", c.GetLabel()),
				Timestamp:   time.Now(),
				Data: progress.EventData{
					OutputLine:      logMsg,
					ProgressMessage: fmt.Sprintf("Output from %s", c.GetLabel()),
				},
			})
		}
	}
}

// setupProgressReporting sets up progress reporting channel for real-time output.
// Returns the log channel which the caller is responsible for closing.
func (c *OSCommand) setupProgressReporting(ctx context.Context) chan<- string {
	ch := make(chan string, defaultProgressiveLogChannelBufferSize)

	// Start goroutine to read from log channel and report progress events
	go c.reportProgressFromLogChannel(ctx, ch)

	return ch
}

// GetType returns the type of the runnable (e.g., "Command", "SerialBatch", "ParallelBatch", etc.).
func (c *OSCommand) GetType() string {
	return OSCommandType
}
