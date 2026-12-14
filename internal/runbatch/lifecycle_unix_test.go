// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

//go:build !windows

package runbatch

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/matt-FFFFFF/porch/internal/ctxlog"
	"github.com/matt-FFFFFF/porch/internal/progress"
	"github.com/matt-FFFFFF/porch/internal/signalbroker"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func testCtx(t *testing.T, o RunOptions) context.Context {
	t.Helper()

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	t.Cleanup(cancel)

	return WithRunOptions(ctxlog.New(ctx, ctxlog.DefaultLogger), o)
}

func shCmd(label, script string) *OSCommand {
	return &OSCommand{
		BaseCommand: NewBaseCommand(label, "", RunOnSuccess, nil, nil),
		Path:        testShell,
		Args:        []string{"-c", script},
		sigCh:       make(chan os.Signal, 1),
	}
}

func TestOSCommand_Timeout(t *testing.T) {
	cmd := shCmd("sleeper", "sleep 5")
	cmd.Timeout = 200 * time.Millisecond

	start := time.Now()
	res := cmd.Run(testCtx(t, RunOptions{}))[0]

	assert.Less(t, time.Since(start), 3*time.Second)
	assert.Equal(t, ResultStatusTimedOut, res.Status)
	assert.Equal(t, -1, res.ExitCode)
	require.ErrorIs(t, res.Error, ErrTimeoutExceeded)
	assert.Contains(t, res.Error.Error(), "timed out after 200ms")
	assert.True(t, Results{res}.HasError(), "a timeout counts as a failure")
}

func TestOSCommand_DefaultCommandTimeout(t *testing.T) {
	cmd := shCmd("sleeper", "sleep 5")

	res := cmd.Run(testCtx(t, RunOptions{CommandTimeout: 200 * time.Millisecond}))[0]

	assert.Equal(t, ResultStatusTimedOut, res.Status)
}

func TestOSCommand_TimeoutSendsSIGTERMFirst(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "term")
	// The trap writes the marker and exits, proving the command got SIGTERM rather than SIGKILL.
	cmd := shCmd("trapper", "trap 'echo got >"+marker+"; exit 0' TERM; while true; do sleep 0.05; done")
	cmd.Timeout = 300 * time.Millisecond

	res := cmd.Run(testCtx(t, RunOptions{KillGracePeriod: 5 * time.Second}))[0]

	assert.Equal(t, ResultStatusTimedOut, res.Status, "still a timeout even though the command exited 0")
	assert.FileExists(t, marker)
}

func TestOSCommand_TimeoutKillsAfterGracePeriod(t *testing.T) {
	cmd := shCmd("stubborn", "trap '' TERM; while true; do sleep 0.05; done")
	cmd.Timeout = 200 * time.Millisecond

	start := time.Now()
	res := cmd.Run(testCtx(t, RunOptions{KillGracePeriod: 300 * time.Millisecond}))[0]

	assert.Less(t, time.Since(start), 5*time.Second)
	assert.Equal(t, ResultStatusTimedOut, res.Status)
}

func TestOSCommand_TimeoutStopsProcessGroup(t *testing.T) {
	// The background sleep inherits the stdout pipe. If only the shell were stopped,
	// porch would wait for the sleep to close the pipe.
	cmd := shCmd("group", "sleep 30 & wait")
	cmd.Timeout = 200 * time.Millisecond

	start := time.Now()
	res := cmd.Run(testCtx(t, RunOptions{KillGracePeriod: time.Second}))[0]

	assert.Less(t, time.Since(start), 5*time.Second)
	assert.Equal(t, ResultStatusTimedOut, res.Status)
}

func TestOSCommand_InterruptStopsLeftoverGroupMembers(t *testing.T) {
	// A non-interactive shell runs background jobs with SIGINT ignored, so after an interrupt
	// the shell exits but the sleep would keep the output pipe open without the group kill.
	cmd := shCmd("interrupted", "sleep 30 & wait")

	go func() {
		time.Sleep(300 * time.Millisecond)

		cmd.sigCh <- os.Interrupt
	}()

	start := time.Now()
	res := cmd.Run(testCtx(t, RunOptions{}))[0]

	assert.Less(t, time.Since(start), 5*time.Second)
	assert.Equal(t, ResultStatusError, res.Status)
	require.ErrorIs(t, res.Error, ErrSignalReceived)
}

func TestOSCommand_TimeoutWhileDrainingOutput(t *testing.T) {
	// The shell exits straight away, but the background sleep keeps stdout open.
	cmd := shCmd("leaves child", "sleep 30 & exit 0")
	cmd.Timeout = 300 * time.Millisecond

	start := time.Now()
	res := cmd.Run(testCtx(t, RunOptions{}))[0]

	assert.Less(t, time.Since(start), 5*time.Second)
	assert.Equal(t, ResultStatusTimedOut, res.Status)
}

func TestOSCommand_LargeStderr(t *testing.T) {
	// More than a pipe buffer of stderr; stderr must be read while the command runs.
	cmd := shCmd("noisy", "head -c 300000 /dev/zero | tr '\\0' x >&2")
	cmd.Timeout = 10 * time.Second

	res := cmd.Run(testCtx(t, RunOptions{}))[0]

	assert.Equal(t, ResultStatusSuccess, res.Status)
	assert.Len(t, res.StdErr, 300000)
}

func TestOSCommand_SecondInterruptDuringGracePeriod(t *testing.T) {
	// Ignores SIGTERM and SIGINT, so only SIGKILL stops it.
	cmd := shCmd("stubborn", "trap '' TERM INT; while true; do sleep 0.05; done")
	cmd.Timeout = 200 * time.Millisecond

	go func() {
		time.Sleep(500 * time.Millisecond) // inside the 30s grace period

		cmd.sigCh <- os.Interrupt

		time.Sleep(100 * time.Millisecond)

		cmd.sigCh <- os.Interrupt
	}()

	start := time.Now()
	res := cmd.Run(testCtx(t, RunOptions{KillGracePeriod: 30 * time.Second}))[0]

	assert.Less(t, time.Since(start), 10*time.Second, "the second interrupt must not wait for the grace period")
	assert.NotEqual(t, ResultStatusSuccess, res.Status)
}

func TestOSCommand_InterruptWhileDrainingOutput(t *testing.T) {
	ctx, interrupt := interruptibleCtx(t)
	ctx = WithRunOptions(ctxlog.New(ctx, ctxlog.DefaultLogger), RunOptions{KillGracePeriod: time.Second})

	// The shell exits straight away, but the background sleep keeps stdout open.
	cmd := shCmd("leaves child", "sleep 30 & exit 0")

	go func() {
		time.Sleep(300 * time.Millisecond)
		interrupt()
	}()

	start := time.Now()
	res := cmd.Run(ctx)[0]

	assert.Less(t, time.Since(start), 5*time.Second)
	require.ErrorIs(t, res.Error, ErrSignalReceived)
}

func TestOSCommand_TimeoutWithEscapedDescendant(t *testing.T) {
	// An absolute path avoids version-manager shims on PATH that may exit straight away.
	const perl = "/usr/bin/perl"
	if _, err := os.Stat(perl); err != nil {
		t.Skip("perl not available")
	}

	// The descendant starts its own session, so killing the process group doesn't reach it,
	// and it keeps stdout open.
	cmd := shCmd("escaped", perl+" -e 'use POSIX; POSIX::setsid(); sleep 5' & exit 0")
	cmd.Timeout = 200 * time.Millisecond

	start := time.Now()
	res := cmd.Run(testCtx(t, RunOptions{KillGracePeriod: 300 * time.Millisecond}))[0]

	assert.Less(t, time.Since(start), 4*time.Second, "draining is bounded after a stop")
	assert.Equal(t, ResultStatusTimedOut, res.Status)
}

func TestOSCommand_LargeOutputTruncatedNotFailed(t *testing.T) {
	// 9 MiB of stdout and stderr, more than the 8 MiB kept per stream; the command itself exits 0.
	cmd := shCmd("very noisy", "head -c 9437184 /dev/zero; head -c 9437184 /dev/zero >&2")
	cmd.Timeout = 30 * time.Second

	res := cmd.Run(testCtx(t, RunOptions{}))[0]

	assert.Equal(t, ResultStatusSuccess, res.Status)
	require.NoError(t, res.Error)
	assert.True(t, res.Truncated)
	assert.Contains(t, string(res.StdErr), "bytes truncated")
	assert.LessOrEqual(t, len(res.StdOut), maxBufferSize+100)
	assert.LessOrEqual(t, len(res.StdErr), maxBufferSize+100)
	assert.False(t, Results{res}.HasError())
}

type discardReporter struct{}

func (discardReporter) Report(progress.Event) {}
func (discardReporter) Close()                {}

func TestOSCommand_ProgressDuringGracePeriod(t *testing.T) {
	// Ignores SIGTERM and keeps printing new lines through the grace period, with a reporter attached.
	cmd := shCmd("chatty", "trap '' TERM; i=0; while true; do i=$((i+1)); echo line $i; sleep 0.01; done")
	cmd.Timeout = 200 * time.Millisecond
	cmd.SetProgressReporter(discardReporter{})

	res := cmd.Run(testCtx(t, RunOptions{KillGracePeriod: 2 * time.Second}))[0]

	assert.Equal(t, ResultStatusTimedOut, res.Status)
}

func TestSignalGroup_FallsBackToProcessWhenGroupIsGone(t *testing.T) {
	// Not started with Setpgid, so its pid is not a process group id and kill(-pid) gives ESRCH,
	// as for a command that has moved itself to another group.
	cmd := exec.Command("/bin/sleep", "30")
	require.NoError(t, cmd.Start())

	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })

	require.NoError(t, (&procTree{ps: cmd.Process}).kill())

	done := make(chan error, 1)

	go func() { done <- cmd.Wait() }()

	select {
	case err := <-done:
		require.Error(t, err, "sleep should have been killed")
	case <-time.After(5 * time.Second):
		t.Fatal("process was not signalled when its group did not exist")
	}

	require.ErrorIs(t, (&procTree{ps: cmd.Process}).kill(), os.ErrProcessDone)
}

func TestOSCommand_TimeoutWhenCommandLeavesItsGroup(t *testing.T) {
	const perl = "/usr/bin/perl"
	if _, err := os.Stat(perl); err != nil {
		t.Skip("perl not available")
	}

	// The command leaves a child (sleep, ignoring SIGTERM so the group still exists at SIGKILL)
	// in its original group and moves itself into a new group, so signalling the original group
	// succeeds but doesn't reach the command.
	script := `use POSIX;
my $a = fork(); if ($a == 0) { $SIG{TERM} = "IGNORE"; exec "sleep", "30" }
my $b = fork();
if ($b == 0) { setpgid(0, 0); open STDOUT, ">", "/dev/null"; open STDERR, ">", "/dev/null"; sleep 3; exit 0 }
setpgid($b, $b);
setpgid(0, $b) or die "setpgid: $!";
sleep 1 for 1 .. 20;`

	cmd := &OSCommand{
		BaseCommand: NewBaseCommand("group hopper", t.TempDir(), RunOnSuccess, nil, nil),
		Path:        perl,
		Args:        []string{"-e", script},
	}
	cmd.Timeout = 300 * time.Millisecond

	start := time.Now()
	res := cmd.Run(testCtx(t, RunOptions{KillGracePeriod: 300 * time.Millisecond}))[0]

	assert.Equal(t, ResultStatusTimedOut, res.Status)
	assert.Less(t, time.Since(start), 10*time.Second, "the command itself must be stopped")
}

func TestRunOptions_NoStartAfterInterrupt(t *testing.T) {
	// No process limit is set, so this goes through the path without a semaphore.
	ctx, interrupt := interruptibleCtx(t)
	ctx = WithRunOptions(ctxlog.New(ctx, ctxlog.DefaultLogger), RunOptions{})

	interrupt()
	require.Eventually(t, func() bool { return signalbroker.IsInterrupted(ctx) }, 5*time.Second, 10*time.Millisecond)

	// Started after the interrupt, it would never be sent the signal and would run for 30s.
	cmd := shCmd("late", "sleep 30")

	start := time.Now()
	res := cmd.Run(ctx)[0]

	assert.Less(t, time.Since(start), 5*time.Second)
	assert.NotEqual(t, ResultStatusSuccess, res.Status)
	require.Error(t, res.Error)
}

func TestOSCommand_InterruptMissedBySubscription(t *testing.T) {
	// The interrupt reaches porch but not the command's own signal channel, as when Ctrl-C
	// arrives before the command subscribes. The notifier must still stop the command.
	ctx, interrupt := interruptibleCtx(t)
	ctx = WithRunOptions(ctxlog.New(ctx, ctxlog.DefaultLogger), RunOptions{})

	cmd := shCmd("missed", "sleep 30")

	go func() {
		time.Sleep(200 * time.Millisecond)
		interrupt()
	}()

	start := time.Now()
	res := cmd.Run(ctx)[0]

	assert.Less(t, time.Since(start), 10*time.Second)
	assert.NotEqual(t, ResultStatusSuccess, res.Status)
}

func TestOSCommand_InterruptNotCountedTwice(t *testing.T) {
	// The interrupt reaches both the notifier and the command's own channel: that is one
	// interrupt, so the command is not force-killed as if it were a second one.
	ctx, interrupt := interruptibleCtx(t)
	ctx = WithRunOptions(ctxlog.New(ctx, ctxlog.DefaultLogger), RunOptions{})

	cmd := shCmd("once", "trap 'echo got INT; exit 0' INT; while true; do sleep 0.05; done")

	go func() {
		time.Sleep(200 * time.Millisecond)
		interrupt()

		cmd.sigCh <- os.Interrupt
	}()

	res := cmd.Run(ctx)[0]

	assert.NotContains(t, string(res.StdErr), "duplicate signal")
	assert.Contains(t, string(res.StdOut), "got INT")
}

func TestOSCommand_SecondInterruptAfterMissedFirst(t *testing.T) {
	// Neither interrupt reaches the command's own channel; the command ignores SIGINT and SIGTERM.
	// The second interrupt must still kill it at once, not after the 10s grace period.
	base := signalbroker.WithInterruptNotifier(context.Background())
	base, cancel := context.WithCancel(base)
	t.Cleanup(cancel)

	sigCh := make(chan os.Signal, 2)
	watchDone := make(chan struct{})

	go func() {
		defer close(watchDone)

		signalbroker.Watch(base, sigCh, cancel) // closes sigCh on the second signal
	}()

	t.Cleanup(func() { <-watchDone })

	ctx := WithRunOptions(ctxlog.New(base, ctxlog.DefaultLogger), RunOptions{KillGracePeriod: 10 * time.Second})
	cmd := shCmd("stubborn", "trap '' INT TERM; sleep 30")

	go func() {
		time.Sleep(200 * time.Millisecond)

		sigCh <- os.Interrupt

		time.Sleep(200 * time.Millisecond)

		sigCh <- os.Interrupt
	}()

	start := time.Now()
	res := cmd.Run(ctx)[0]

	assert.Less(t, time.Since(start), 5*time.Second, "second interrupt must kill at once")
	assert.NotEqual(t, ResultStatusSuccess, res.Status)
}

func TestOSCommand_DrainTimeoutIsGraceful(t *testing.T) {
	// The command exits at once, leaving a background child holding stdout. The timeout then
	// fires while porch drains the output: the child must get SIGTERM before any SIGKILL.
	marker := filepath.Join(t.TempDir(), "term")
	cmd := shCmd("leaves child",
		"( trap 'echo TERM > "+marker+"; exit 0' TERM; while :; do sleep 0.05; done ) & exit 0")
	cmd.Timeout = 300 * time.Millisecond

	res := cmd.Run(testCtx(t, RunOptions{KillGracePeriod: 5 * time.Second}))[0]

	assert.Equal(t, ResultStatusTimedOut, res.Status)

	got, err := os.ReadFile(marker)
	require.NoError(t, err, "background child was killed without SIGTERM")
	assert.Equal(t, "TERM\n", string(got))
}

func TestOSCommand_DrainKillsChildThatClosesOutputOnTerm(t *testing.T) {
	// The background child closes its output when it gets SIGTERM and keeps running. The output
	// drains, but the child is still alive, so it must be killed after the grace period.
	pidFile := filepath.Join(t.TempDir(), "pid")
	cmd := shCmd("sneaky child",
		"( trap 'exec >/dev/null 2>&1' TERM; while :; do sleep 0.05; done ) & echo $! > "+pidFile+"; exit 0")
	cmd.Timeout = 300 * time.Millisecond

	res := cmd.Run(testCtx(t, RunOptions{KillGracePeriod: 500 * time.Millisecond}))[0]

	assert.Equal(t, ResultStatusTimedOut, res.Status)

	b, err := os.ReadFile(pidFile)
	require.NoError(t, err)

	pid, err := strconv.Atoi(strings.TrimSpace(string(b)))
	require.NoError(t, err)

	t.Cleanup(func() { _ = syscall.Kill(pid, syscall.SIGKILL) })

	// A killed orphan can stay a zombie until its adopter reaps it, so check for a live process.
	assert.Eventually(t, func() bool { return !processLive(pid) }, 2*time.Second, 20*time.Millisecond,
		"background child still running after the grace period")
}

func TestOSCommand_ForceStopDuringDrain(t *testing.T) {
	const perl = "/usr/bin/perl"
	if _, err := os.Stat(perl); err != nil {
		t.Skip("perl not available")
	}

	// An escaped descendant holds stdout open, and the grace period is long. The first interrupt
	// starts a graceful drain; the second must end it at once.
	base := signalbroker.WithInterruptNotifier(context.Background())
	base, cancel := context.WithCancel(base)
	t.Cleanup(cancel)

	sigCh := make(chan os.Signal, 2)
	watchDone := make(chan struct{})

	go func() {
		defer close(watchDone)

		signalbroker.Watch(base, sigCh, cancel)
	}()

	t.Cleanup(func() { <-watchDone })

	ctx := WithRunOptions(ctxlog.New(base, ctxlog.DefaultLogger), RunOptions{KillGracePeriod: 30 * time.Second})
	cmd := shCmd("escaped", perl+" -e 'use POSIX; POSIX::setsid(); sleep 20' & exit 0")

	go func() {
		time.Sleep(300 * time.Millisecond)

		sigCh <- os.Interrupt

		time.Sleep(300 * time.Millisecond)

		sigCh <- os.Interrupt
	}()

	start := time.Now()
	_ = cmd.Run(ctx)

	assert.Less(t, time.Since(start), 5*time.Second, "second interrupt must end the drain at once")
}

func TestOSCommand_MaxProcesses(t *testing.T) {
	dir := t.TempDir()
	// Each command fails if another one is running at the same time.
	script := "if ! mkdir " + filepath.Join(dir, "lock") + " 2>/dev/null; then exit 3; fi; " +
		"sleep 0.2; rmdir " + filepath.Join(dir, "lock")

	batch := &ParallelBatch{
		BaseCommand: NewBaseCommand("batch", "", RunOnAlways, nil, nil),
	}

	for _, l := range []string{"a", "b", "c"} {
		c := shCmd(l, script)
		batch.Commands = append(batch.Commands, c)
	}

	res := batch.Run(testCtx(t, RunOptions{MaxProcesses: 1}))[0]

	require.Equal(t, ResultStatusSuccess, res.Status)

	for _, c := range res.Children {
		assert.Equal(t, 0, c.ExitCode, c.Label)
	}
}

func TestParallelBatch_FailFastStopsOSCommands(t *testing.T) {
	failFast := true
	batch := &ParallelBatch{
		BaseCommand: NewBaseCommand("batch", "", RunOnAlways, nil, nil),
		FailFast:    &failFast,
		Commands: []Runnable{
			shCmd("fail", "sleep 0.1; exit 1"),
			shCmd("slow1", "sleep 30"),
			shCmd("slow2", "sleep 30"),
		},
	}

	start := time.Now()
	res := batch.Run(testCtx(t, RunOptions{KillGracePeriod: time.Second}))[0]

	assert.Less(t, time.Since(start), 10*time.Second)
	assert.Equal(t, ResultStatusError, res.Status)
	require.Len(t, res.Children, 3)
	assert.Equal(t, ResultStatusError, res.Children[0].Status)
	assert.Equal(t, ResultStatusCancelled, res.Children[1].Status)
	assert.Equal(t, ResultStatusCancelled, res.Children[2].Status)
	require.ErrorIs(t, res.Children[1].Error, ErrFailFast)
}
