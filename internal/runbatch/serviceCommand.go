// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

package runbatch

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/matt-FFFFFF/porch/internal/ctxlog"
	"github.com/matt-FFFFFF/porch/internal/outputpipe"
	"github.com/matt-FFFFFF/porch/internal/progress"
	"github.com/matt-FFFFFF/porch/internal/signalbroker"
)

const (
	// ServiceCommandType is the type identifier for ServiceCommand runnables.
	ServiceCommandType = "Service"
	// DefaultReadyInterval is the time between readiness checks when none is set.
	DefaultReadyInterval = time.Second
	// DefaultReadyTimeout is how long porch waits for a service to become ready when no timeout is set.
	DefaultReadyTimeout = 60 * time.Second

	probeOutputTail    = 4 * 1024        // bytes of the last readiness check's output kept for the error
	probeWaitDelay     = time.Second     // time to wait for a cancelled check's output to close
	serviceExitTimeout = 5 * time.Second // time to wait for a killed service to be reaped
	serviceDrainWait   = time.Second     // time to wait for a stopped service's output to close
)

var _ Runnable = (*ServiceCommand)(nil)

var (
	// ErrServiceNotReady is returned when a service's readiness check did not pass in time.
	ErrServiceNotReady = errors.New("service did not become ready")
	// ErrServiceExited is returned when a service exited before porch stopped it.
	ErrServiceExited = errors.New("service exited")
	// ErrServiceUnsupported is returned when a service is run on Windows, where porch can't yet stop
	// the processes a service starts.
	ErrServiceUnsupported = errors.New("service commands are not supported on Windows")
	// ErrServiceScopeClosed is the reason given for a service started after its batch had ended.
	ErrServiceScopeClosed = fmt.Errorf("%w: the service's batch had already ended", ErrCancelled)
)

// ReadinessCheck is the command porch runs, repeatedly, to find out whether a service is ready.
type ReadinessCheck struct {
	Path             string        // The command to run (e.g. executable full path).
	Args             []string      // Arguments to the command, not including the executable name.
	Interval         time.Duration // Time between checks. Zero means DefaultReadyInterval.
	Timeout          time.Duration // Time the service has to become ready. Zero means DefaultReadyTimeout.
	SuccessExitCodes []int         // Exit codes that mean ready. Nil means 0.
}

// ServiceCommand starts a long-running process, such as a daemon, and waits until it is ready.
// Its Run returns once the service is ready, and the process keeps running until the batch the
// service is in ends (or the run ends, outside a batch). Porch then stops it with SIGTERM, then
// SIGKILL after the grace period. A service that exits before it is stopped fails.
type ServiceCommand struct {
	*BaseCommand
	Path       string          // The command to run (e.g. executable full path).
	Args       []string        // Arguments to the command, do not include the executable name itself.
	OutputFile string          // File to write the full output to, see logFilePath.
	Ready      *ReadinessCheck // Optional; without one the service is ready once it has started.
}

// GetType returns the type of the runnable.
func (c *ServiceCommand) GetType() string {
	return ServiceCommandType
}

// Run implements the Runnable interface for ServiceCommand. It starts the service, waits until it
// is ready and returns, leaving the service running. Services don't take a --max-processes slot.
func (c *ServiceCommand) Run(ctx context.Context) Results {
	ctx = ensureRunOptions(ctx)

	fullLabel := FullLabel(c)
	logger := ctxlog.Logger(ctx).With("runnableType", "ServiceCommand").With("label", fullLabel)
	opts := runOptionsFrom(ctx)
	opts.maskEnv(c.Env)

	rep := c.GetProgressReporter()

	if runtime.GOOS == goosWindows {
		res := stoppedResultFor(ctx, c, ResultStatusError, ErrServiceUnsupported)
		ReportExecutionComplete(ctx, rep, c.GetLabel(), Results{res}, "", "Service failed: "+c.GetLabel())

		return Results{res}
	}

	if reason := notStartedReason(ctx); reason != nil {
		res := stoppedResultFor(ctx, c, statusForStopCause(reason), reason)
		ReportExecutionComplete(ctx, rep, c.GetLabel(), Results{res}, "", "Service stopped before it started")

		return Results{res}
	}

	if rep != nil {
		ReportCommandStarted(rep, c.GetLabel(), c.GetType())
	}

	res := &Result{
		Label: c.Label,
		Cwd:   cwdFor(ctx, c),
		Type:  c.GetType(),
	}

	failWithCode := func(err error, code int) Results {
		res.Error = err
		res.ExitCode = code
		res.Status = statusForStopCause(err)

		ReportExecutionComplete(ctx, rep, c.GetLabel(), Results{res}, "", "Service failed: "+c.GetLabel())

		return Results{res}
	}

	fail := func(err error) Results { return failWithCode(err, -1) }

	_, env, err := expandCommandEnv(ctx, c.Env)
	if err != nil {
		return fail(err)
	}

	// Let the service's own spans nest under the service's span.
	env = withTraceContext(env, rep, c.GetLabel())

	// StopServices waits for a service that is starting, so none can start unseen as porch exits.
	if !opts.allServices.beginStart() {
		return fail(ErrServiceScopeClosed)
	}

	svc, err := c.start(ctx, opts, env, res)
	if err != nil {
		opts.allServices.endStart()

		return fail(err)
	}

	opts.allServices.addStarted(svc)

	logger.Info("Started service " + fullLabel)
	logger.Debug("service started", "pid", svc.ps.Pid)

	// Register before the readiness check, so the service is stopped even if porch is
	// interrupted while it waits.
	if !serviceScopeFrom(ctx).add(svc) {
		svc.stop(ctx)
		svc.fill(res)
		res.markTimes(svc.startTime)

		return fail(ErrServiceScopeClosed)
	}

	if err := c.waitReady(ctx, svc, env, opts); err != nil {
		logger.Debug("service not ready, stopping it", "error", err)
		svc.stop(ctx)
		svc.fill(res)
		res.markTimes(svc.startTime)

		// Keep the exit code of a service that exited on its own, so runs_on_exit_codes can match it.
		code := -1
		if errors.Is(err, ErrServiceExited) && svc.exitCode() > 0 {
			code = svc.exitCode()
		}

		return failWithCode(maskError(opts, err), code)
	}

	logger.Info("Service ready " + fullLabel)

	res.Status = ResultStatusSuccess
	res.markTimes(svc.startTime)
	svc.setResult(res)

	ReportExecutionComplete(ctx, rep, c.GetLabel(), Results{res},
		"Service ready: "+c.GetLabel(), "Service failed: "+c.GetLabel())

	return Results{res}
}

// start creates the service's log file and output pipes, and starts its process in its own process tree.
func (c *ServiceCommand) start(
	ctx context.Context, opts *RunOptions, env []string, res *Result,
) (*runningService, error) {
	masks := opts.Masks

	svc := &runningService{
		label:    c.GetLabel(),
		reporter: c.GetProgressReporter(),
		masks:    masks,
		grace:    opts.killGracePeriod(),
		exited:   make(chan struct{}),
		drained:  make(chan struct{}),
	}

	var logW io.Writer

	if path := logFilePathFor(c, c.OutputFile, opts); path != "" {
		f, err := createLogFile(path, masks.Mask)
		if err != nil {
			return nil, err
		}

		svc.logFile = f
		svc.logSink = outputpipe.NewSyncWriter(f)
		svc.logPath = path
		logW = svc.logSink
		res.LogFile = masks.Mask(path)
	}

	head, tail := maxBufferSize/2, maxBufferSize/2 //nolint:mnd
	if svc.logFile != nil {
		head, tail = 0, opts.logTailSize()
	}

	svc.stdoutBuf = outputpipe.NewHeadTailBuffer(head, tail)
	svc.stderrBuf = outputpipe.NewHeadTailBuffer(head, tail)
	svc.stdoutPipe = outputpipe.New(masks, svc.stdoutBuf, logW)
	svc.stderrPipe = outputpipe.New(masks, svc.stderrBuf, logW)

	closeLog := func() {
		if svc.logFile != nil {
			_ = svc.logFile.Close()
		}
	}

	rOut, wOut, err := os.Pipe()
	if err != nil {
		closeLog()

		return nil, errors.Join(ErrFailedToCreatePipe, err)
	}

	rErr, wErr, err := os.Pipe()
	if err != nil {
		closeLog()

		_ = rOut.Close()
		_ = wOut.Close()

		return nil, errors.Join(ErrFailedToCreatePipe, err)
	}

	stdin, closeStdin := childStdin()

	ps, tree, err := startInTree(ctx, func(t *procTree) (*os.Process, error) {
		return os.StartProcess(c.Path, slices.Concat([]string{filepath.Base(c.Path)}, c.Args), &os.ProcAttr{ //nolint:wrapcheck,lll
			Dir:   cwdFor(ctx, c),
			Env:   env,
			Files: []*os.File{stdin, wOut, wErr},
			Sys:   t.sysProcAttr(),
		})
	})

	closeStdin()

	// The service has its own copies of the write ends; closing ours means the readers see EOF
	// once every process in the service has closed them.
	_ = wOut.Close()
	_ = wErr.Close()

	if err != nil {
		closeLog()

		_ = rOut.Close()
		_ = rErr.Close()

		return nil, errors.Join(ErrCouldNotStartProcess, err)
	}

	svc.ps = ps
	svc.tree = tree
	svc.startTime = time.Now()
	svc.readers = []*os.File{rOut, rErr}

	logger := ctxlog.Logger(ctx)

	var wg sync.WaitGroup

	for _, p := range []struct {
		r    *os.File
		pipe *outputpipe.AddMaskScanner
	}{{rOut, svc.stdoutPipe}, {rErr, svc.stderrPipe}} {
		wg.Go(func() {
			if _, err := io.Copy(p.pipe, p.r); err != nil {
				logger.Debug("error reading service output", "error", err)
			}

			_ = p.pipe.Close()
			_ = p.r.Close() // the service is kept until the run ends, so don't hold its descriptors
		})
	}

	go func() {
		wg.Wait()
		close(svc.drained)
	}()

	go func() {
		state, err := ps.Wait()
		svc.state = state
		svc.waitErr = err
		svc.unexpected = !svc.stopping.Load()
		close(svc.exited)
	}()

	return svc, nil
}

// waitReady runs the readiness check until it passes. It returns an error if the service exits,
// the check doesn't pass within the timeout, or the run is stopped or interrupted.
func (c *ServiceCommand) waitReady(ctx context.Context, svc *runningService, env []string, opts *RunOptions) error {
	if c.Ready == nil {
		select {
		case <-svc.exited:
			return svc.exitedError("before it became ready")
		default:
			return nil
		}
	}

	interval := c.Ready.Interval
	if interval <= 0 {
		interval = DefaultReadyInterval
	}

	timeout := c.Ready.Timeout
	if timeout <= 0 {
		timeout = DefaultReadyTimeout
	}

	codes := c.Ready.SuccessExitCodes
	if codes == nil {
		codes = []int{0}
	}

	readyCtx, cancelTimeout := context.WithTimeout(ctx, timeout)
	defer cancelTimeout()

	// A check that is running is stopped when the service exits or porch is interrupted.
	readyCtx, cancel := context.WithCancel(readyCtx)
	defer cancel()

	go func() {
		select {
		case <-svc.exited:
		case <-signalbroker.Interrupted(ctx):
		case <-readyCtx.Done():
		}

		cancel()
	}()

	logger := ctxlog.Logger(ctx)

	var (
		lastCode = -1
		lastOut  string
		lastErr  error
		checked  bool
	)

	for {
		code, out, err := c.probe(readyCtx, env, opts)
		if err == nil && slices.Contains(codes, code) && readyCtx.Err() == nil {
			// The service may have exited while the check ran.
			select {
			case <-svc.exited:
				return svc.exitedError("before it became ready")
			default:
				return nil
			}
		}

		// A check cut short by the timeout says less than the one before it, so keep that one.
		if !checked || readyCtx.Err() == nil {
			lastCode, lastOut, lastErr, checked = code, out, err, true
		}

		logger.Debug("service not ready yet", "exitCode", code, "error", err)

		timer := time.NewTimer(interval)

		select {
		case <-readyCtx.Done():
		case <-timer.C:
		}

		timer.Stop()

		if readyCtx.Err() != nil {
			break
		}
	}

	select {
	case <-svc.exited:
		return svc.exitedError("before it became ready")
	default:
	}

	if ctx.Err() != nil {
		return stopCause(ctx)
	}

	if signalbroker.IsInterrupted(ctx) {
		return ErrInterrupted
	}

	last := fmt.Sprintf("exit code %d", lastCode)
	if lastErr != nil {
		last = lastErr.Error()
	}

	if lastOut != "" {
		last += ": " + lastOut
	}

	return fmt.Errorf("%w: %w after %s; last check: %s", ErrServiceNotReady, ErrTimeoutExceeded, timeout, last)
}

// probe runs one readiness check, unless StopServices has run.
func (c *ServiceCommand) probe(ctx context.Context, env []string, opts *RunOptions) (int, string, error) {
	if !opts.allServices.beginProbe() {
		return -1, "", ErrServiceScopeClosed
	}

	defer opts.allServices.probes.Done()

	return runProbe(ctx, c.Ready, cwdFor(ctx, c), env, opts.Masks)
}

// runProbe runs one readiness check in its own process tree and returns its exit code and the
// end of its (masked) output. A check that is stopped returns exit code -1.
func runProbe(
	ctx context.Context, r *ReadinessCheck, dir string, env []string, masks *outputpipe.MaskRegistry,
) (int, string, error) {
	// Mask before truncating, so a secret cut by the tail boundary is still masked.
	buf := outputpipe.NewHeadTailBuffer(0, probeOutputTail)
	w := outputpipe.New(masks, buf)

	var (
		cmd  *exec.Cmd
		tree *procTree
	)

	// Cancel can be called as soon as the process has started, before startInTree has returned the
	// tree, so it waits until then.
	treeReady := make(chan struct{})
	cancel := func() error {
		<-treeReady

		if tree == nil {
			return nil
		}

		return tree.kill()
	}

	_, tree, err := startInTree(ctx, func(t *procTree) (*os.Process, error) {
		cmd = exec.CommandContext(ctx, r.Path, r.Args...)
		cmd.Dir = dir
		cmd.Env = env
		cmd.SysProcAttr = t.sysProcAttr()
		cmd.Stdout = w // the same writer, so only one goroutine writes at a time
		cmd.Stderr = w
		cmd.Cancel = cancel
		cmd.WaitDelay = probeWaitDelay

		if err := cmd.Start(); err != nil {
			return nil, err //nolint:wrapcheck // reported as the last check's outcome
		}

		return cmd.Process, nil
	})

	close(treeReady)

	if err == nil {
		err = cmd.Wait()

		// The check has exited; stop anything it left running in its tree, such as a
		// background child, which stopping the service would not reach.
		_ = tree.kill()
		tree.release(runOptionsFrom(ctx).trees)
	}

	_ = w.Close()
	out := masks.Mask(string(buf.Bytes()))

	if exitErr, ok := errors.AsType[*exec.ExitError](err); ok {
		return exitErr.ExitCode(), out, nil
	}

	// The check exited but something it started kept its output open past WaitDelay. That child
	// has been killed above; the check's own exit code still counts unless it was cancelled.
	if errors.Is(err, exec.ErrWaitDelay) && ctx.Err() == nil && cmd.ProcessState != nil {
		return cmd.ProcessState.ExitCode(), out, nil
	}

	if err != nil {
		return -1, out, err //nolint:wrapcheck // reported as the last check's outcome
	}

	return 0, out, nil
}

// runningService is a service process started by a ServiceCommand.
type runningService struct {
	label     string
	reporter  progress.Reporter
	masks     *outputpipe.MaskRegistry
	grace     time.Duration
	ps        *os.Process
	tree      *procTree
	startTime time.Time

	exited     chan struct{} // closed once the process has been waited for
	state      *os.ProcessState
	waitErr    error
	unexpected bool        // the process exited before porch stopped it; set before exited is closed
	stopping   atomic.Bool // set before porch signals the process

	drained                chan struct{} // closed once both output streams have ended
	readers                []*os.File
	stdoutBuf, stderrBuf   *outputpipe.HeadTailBuffer
	stdoutPipe, stderrPipe *outputpipe.AddMaskScanner
	logFile                *os.File
	logSink                *outputpipe.SyncWriter
	logPath                string

	stopOnce sync.Once
	mu       sync.Mutex
	result   *Result // set once the service is ready
	logErr   error
}

// setResult records the result returned when the service became ready, so it can be updated
// when the service is stopped.
func (s *runningService) setResult(r *Result) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.result = r
}

// exitCode returns the service's exit code, or -1 if it has not exited or has no exit code.
func (s *runningService) exitCode() int {
	select {
	case <-s.exited:
		if s.state != nil {
			return s.state.ExitCode()
		}
	default:
	}

	return -1
}

// exitedError describes the service exiting on its own.
func (s *runningService) exitedError(when string) error {
	err := fmt.Errorf("%w with exit code %d %s", ErrServiceExited, s.exitCode(), when)
	if s.waitErr != nil {
		err = errors.Join(err, s.waitErr)
	}

	return err
}

// stop stops the service and whatever is left in its process tree, and waits for its output to end.
// The tree gets SIGTERM, then SIGKILL after the grace period; a force stop (second interrupt) kills it
// straight away. Only the first call does anything.
func (s *runningService) stop(ctx context.Context) {
	s.stopOnce.Do(func() {
		logger := ctxlog.Logger(ctx)

		// A service that has already exited, but whose waiter has not recorded it yet, exited on its
		// own: let the waiter record that before the stop is marked as intentional.
		if processExited(s.ps.Pid) {
			select {
			case <-s.exited:
			case <-time.After(serviceDrainWait):
			}
		}

		s.stopping.Store(true)

		if signalbroker.IsForceStopped(ctx) {
			_ = s.tree.kill()
		} else {
			_ = s.tree.terminate()

			if !s.waitGroupExit(signalbroker.ForceStopped(ctx), s.grace) {
				logger.Debug("service still running after the grace period, killing it", "pid", s.ps.Pid)
				_ = s.tree.kill()
			}
		}

		select {
		case <-s.exited:
		case <-time.After(serviceExitTimeout):
			logger.Warn("service process did not exit after SIGKILL", "pid", s.ps.Pid)
		}

		select {
		case <-s.drained:
		case <-time.After(serviceDrainWait):
			// A process that left the group can keep the output open; keep what was captured.
			logger.Warn("service output still open after stopping it; closing it", "pid", s.ps.Pid)

			for _, r := range s.readers {
				_ = r.Close()
			}

			select {
			case <-s.drained:
			case <-time.After(serviceDrainWait):
			}
		}

		if s.logFile != nil {
			logErr := s.logSink.Err()
			if err := s.logFile.Close(); err != nil && logErr == nil {
				logErr = err
			}

			s.logErr = logErr
		}

		s.tree.release(runOptionsFrom(ctx).trees)

		logger.Debug("service stopped", "pid", s.ps.Pid)
	})
}

// waitGroupExit waits until the service has exited and nothing is left in its process tree,
// for at most d. It returns false on timeout or force stop.
func (s *runningService) waitGroupExit(force <-chan struct{}, d time.Duration) bool {
	timer := time.NewTimer(d)
	defer timer.Stop()

	poll := time.NewTicker(groupPollInterval)
	defer poll.Stop()

	exited := s.exited
	isExited := false

	for {
		if isExited && !s.tree.alive() {
			return true
		}

		select {
		case <-exited:
			isExited = true
			exited = nil
		case <-poll.C:
		case <-force:
			return false
		case <-timer.C:
			return false
		}
	}
}

// fill copies the service's captured output, log file and output errors into the result.
// Call it after stop.
func (s *runningService) fill(res *Result) {
	res.StdOut = s.stdoutBuf.Bytes()
	res.StdErr = s.stderrBuf.Bytes()
	res.Truncated = s.stdoutBuf.Truncated() || s.stderrBuf.Truncated()

	if s.logPath != "" {
		// The service may have registered masked values while it ran.
		res.LogFile = s.masks.Mask(s.logPath)
	}

	outErr := errors.Join(s.stdoutPipe.Err(), s.stderrPipe.Err())
	if s.logErr != nil {
		outErr = errors.Join(outErr,
			fmt.Errorf("%w %s: %s", ErrLogWrite, res.LogFile, s.masks.Mask(s.logErr.Error())))
	}

	if outErr != nil {
		res.Error = errors.Join(res.Error, outErr)

		if res.Status == ResultStatusSuccess {
			res.Status = ResultStatusError
			res.ExitCode = -1
		}
	}
}

// shutdown stops a service when its scope closes. A service that became ready has its result
// updated: the output it wrote and, if it exited before it was stopped, a failure.
func (s *runningService) shutdown(ctx context.Context) {
	s.stop(ctx)

	s.mu.Lock()
	defer s.mu.Unlock()

	res := s.result
	if res == nil {
		return // not ready yet: the Run that started it reports it
	}

	wasSuccess := res.Status == ResultStatusSuccess

	unexpected := false

	select {
	case <-s.exited:
		unexpected = s.unexpected
	default:
	}

	if unexpected {
		res.Status = ResultStatusError
		res.ExitCode = s.exitCode()

		if res.ExitCode == 0 {
			res.ExitCode = -1
		}

		res.Error = errors.Join(res.Error, s.exitedError("before its batch ended"))
	}

	s.fill(res)

	res.FinishedAt = time.Now()
	res.Duration = res.FinishedAt.Sub(res.StartedAt)

	if wasSuccess && res.Status != ResultStatusSuccess {
		ReportExecutionComplete(ctx, s.reporter, s.label, Results{res}, "", "Service failed: "+s.label)
	}
}
