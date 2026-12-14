// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

//go:build !windows

package runbatch

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/matt-FFFFFF/porch/internal/progress"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// svcCmd returns a service that runs script; ready, when set, is its readiness check.
// Both run in dir, which is also in $DIR.
func svcCmd(label, dir, script, ready string) *ServiceCommand {
	c := &ServiceCommand{
		BaseCommand: NewBaseCommand(label, dir, RunOnSuccess, nil, map[string]string{"DIR": dir}),
		Path:        testShell,
		Args:        []string{"-c", script},
	}

	if ready != "" {
		c.Ready = &ReadinessCheck{
			Path:     testShell,
			Args:     []string{"-c", ready},
			Interval: 20 * time.Millisecond,
			Timeout:  5 * time.Second,
		}
	}

	return c
}

// readPid reads the pid a service wrote to $DIR/pid.
func readPid(t *testing.T, dir string) int {
	t.Helper()

	b, err := os.ReadFile(filepath.Join(dir, "pid"))
	require.NoError(t, err)

	pid, err := strconv.Atoi(strings.TrimSpace(string(b)))
	require.NoError(t, err)

	return pid
}

// assertServiceGone checks that the service in dir is not running. A service stopped before it
// wrote its pid file was never far enough to leave anything behind.
func assertServiceGone(t *testing.T, dir string) {
	t.Helper()

	if _, err := os.Stat(filepath.Join(dir, "pid")); os.IsNotExist(err) {
		return
	}

	assertGone(t, readPid(t, dir))
}

func assertGone(t *testing.T, pid int) {
	t.Helper()

	assert.Eventually(t, func() bool { return !processLive(pid) }, 2*time.Second, 20*time.Millisecond,
		"service process %d is still running", pid)
}

// serialOf returns a serial batch running cmds.
func serialOf(cmds ...Runnable) *SerialBatch {
	b := &SerialBatch{BaseCommand: NewBaseCommand("batch", "", RunOnSuccess, nil, nil), Commands: cmds}

	return b
}

const daemonScript = `echo $$ > "$DIR/pid"; sleep 0.1; touch "$DIR/ready"; echo started; exec sleep 30`

func TestService_ReadyThenStoppedWhenBatchEnds(t *testing.T) {
	dir := t.TempDir()
	svc := svcCmd("daemon", dir, daemonScript, `test -f ready`)
	check := shCmd("check", `test -f "$DIR/ready" && kill -0 "$(cat "$DIR/pid")"`)
	check.Env = map[string]string{"DIR": dir}

	batch := serialOf(svc, check)

	res := batch.Run(testCtx(t, RunOptions{}))[0]

	require.Equal(t, ResultStatusSuccess, res.Status, res.Error)
	require.Len(t, res.Children, 2)
	assert.Equal(t, ResultStatusSuccess, res.Children[0].Status)
	assert.Equal(t, ServiceCommandType, res.Children[0].Type)
	assert.Contains(t, string(res.Children[0].StdOut), "started")
	assert.Equal(t, ResultStatusSuccess, res.Children[1].Status, "the service was running for the next step")
	assertGone(t, readPid(t, dir))
}

func TestService_NoReadinessCheck(t *testing.T) {
	dir := t.TempDir()
	svc := svcCmd("daemon", dir, `echo $$ > "$DIR/pid"; exec sleep 30`, "")
	// Without a check the next step starts straight away, so it waits for the service itself.
	step := shCmd("step", `while [ ! -s "$DIR/pid" ]; do sleep 0.02; done`)
	step.Env = map[string]string{"DIR": dir}
	batch := serialOf(svc, step)

	res := batch.Run(testCtx(t, RunOptions{}))[0]

	require.Equal(t, ResultStatusSuccess, res.Status, res.Error)
	assertGone(t, readPid(t, dir))
}

func TestService_ReadyTimeout(t *testing.T) {
	dir := t.TempDir()
	svc := svcCmd("daemon", dir, `echo $$ > "$DIR/pid"; exec sleep 30`, `echo not yet; exit 1`)
	svc.Ready.Timeout = 300 * time.Millisecond

	start := time.Now()
	res := svc.Run(testCtx(t, RunOptions{}))[0]

	assert.Less(t, time.Since(start), 5*time.Second)
	assert.Equal(t, ResultStatusTimedOut, res.Status)
	require.ErrorIs(t, res.Error, ErrServiceNotReady)
	require.ErrorIs(t, res.Error, ErrTimeoutExceeded)
	assert.Contains(t, res.Error.Error(), "exit code 1: not yet")
	assertServiceGone(t, dir)
}

func TestService_ExitsBeforeReady(t *testing.T) {
	dir := t.TempDir()
	svc := svcCmd("daemon", dir, `echo boom >&2; exit 3`, `false`)

	res := svc.Run(testCtx(t, RunOptions{}))[0]

	assert.Equal(t, ResultStatusError, res.Status)
	require.ErrorIs(t, res.Error, ErrServiceExited)
	assert.Contains(t, res.Error.Error(), "exit code 3 before it became ready")
	assert.Equal(t, 3, res.ExitCode, "the service's own exit code is kept")
	assert.Contains(t, string(res.StdErr), "boom")
}

func TestService_ExitsAfterReadyFailsBatchAtEnd(t *testing.T) {
	dir := t.TempDir()
	svc := svcCmd("daemon", dir, `sleep 0.2; exit 4`, "")
	step := shCmd("step", "sleep 0.6")

	batch := serialOf(svc, step)

	res := batch.Run(testCtx(t, RunOptions{}))[0]

	assert.Equal(t, ResultStatusError, res.Status)
	require.Len(t, res.Children, 2)
	assert.Equal(t, ResultStatusSuccess, res.Children[1].Status, "the rest of the batch keeps running")
	assert.Equal(t, ResultStatusError, res.Children[0].Status)
	assert.Equal(t, 4, res.Children[0].ExitCode)
	require.ErrorIs(t, res.Children[0].Error, ErrServiceExited)
	assert.Contains(t, res.Children[0].Error.Error(), "before its batch ended")
}

func TestService_KilledAfterGracePeriodWhenIgnoringSIGTERM(t *testing.T) {
	dir := t.TempDir()
	svc := svcCmd("daemon", dir, `trap '' TERM; echo $$ > "$DIR/pid"; while :; do sleep 0.05; done`,
		`test -f pid`)
	batch := serialOf(svc)

	start := time.Now()
	res := batch.Run(testCtx(t, RunOptions{KillGracePeriod: 300 * time.Millisecond}))[0]

	assert.Less(t, time.Since(start), 5*time.Second)
	assert.Equal(t, ResultStatusSuccess, res.Status, "a service stopped by porch has not failed")
	assertGone(t, readPid(t, dir))
}

func TestService_GraphDependentWaitsForReady(t *testing.T) {
	dir := t.TempDir()
	svc := svcCmd("daemon", dir, daemonScript, `test -f ready`)
	svc.ID = "svc"
	check := shCmd("check", `test -f "$DIR/ready"`)
	check.Env = map[string]string{"DIR": dir}
	check.DependsOn = []string{"svc"}

	g := &GraphBatch{BaseCommand: NewBaseCommand("graph", "", RunOnSuccess, nil, nil), Commands: []Runnable{svc, check}}

	res := g.Run(testCtx(t, RunOptions{}))[0]

	require.Equal(t, ResultStatusSuccess, res.Status, res.Error)
	assertGone(t, readPid(t, dir))
}

func TestService_ParallelBatch(t *testing.T) {
	dir := t.TempDir()
	svc := svcCmd("daemon", dir, daemonScript, `test -f ready`)
	waiter := shCmd("waiter", `while [ ! -f "$DIR/ready" ]; do sleep 0.02; done`)
	waiter.Env = map[string]string{"DIR": dir}

	p := &ParallelBatch{BaseCommand: NewBaseCommand("par", "", RunOnSuccess, nil, nil), Commands: []Runnable{svc, waiter}}

	res := p.Run(testCtx(t, RunOptions{}))[0]

	require.Equal(t, ResultStatusSuccess, res.Status, res.Error)
	assertGone(t, readPid(t, dir))
}

func TestService_NotCountedByMaxProcesses(t *testing.T) {
	dir := t.TempDir()
	svc := svcCmd("daemon", dir, daemonScript, `test -f ready`)
	step := shCmd("step", "true")

	batch := serialOf(svc, step)

	res := batch.Run(testCtx(t, RunOptions{MaxProcesses: 1}))[0]

	require.Equal(t, ResultStatusSuccess, res.Status, res.Error)
	assertGone(t, readPid(t, dir))
}

func TestService_BatchTimeoutStopsService(t *testing.T) {
	dir := t.TempDir()
	svc := svcCmd("daemon", dir, daemonScript, `test -f ready`)
	step := shCmd("step", "sleep 10")

	batch := serialOf(svc, step)
	batch.Timeout = time.Second

	res := batch.Run(testCtx(t, RunOptions{}))[0]

	assert.Equal(t, ResultStatusTimedOut, res.Status)
	assert.Equal(t, ResultStatusSuccess, res.Children[0].Status)
	assertGone(t, readPid(t, dir))
}

func TestService_InterruptStopsService(t *testing.T) {
	dir := t.TempDir()
	svc := svcCmd("daemon", dir, daemonScript, `test -f ready`)
	step := shCmd("step", "sleep 10")

	batch := serialOf(svc, step)

	ctx, interrupt := interruptibleCtx(t)
	ctx = WithRunOptions(ctx, RunOptions{KillGracePeriod: time.Second})

	go func() {
		for {
			if _, err := os.Stat(filepath.Join(dir, "ready")); err == nil {
				time.Sleep(100 * time.Millisecond)
				interrupt()

				return
			}

			time.Sleep(10 * time.Millisecond)
		}
	}()

	start := time.Now()
	res := batch.Run(ctx)[0]

	assert.Less(t, time.Since(start), 5*time.Second)
	assert.NotEqual(t, ResultStatusSuccess, res.Status)
	assertGone(t, readPid(t, dir))
}

func TestService_InterruptWhileWaitingForReady(t *testing.T) {
	dir := t.TempDir()
	svc := svcCmd("daemon", dir, `echo $$ > "$DIR/pid"; exec sleep 30`, `false`)

	ctx, interrupt := interruptibleCtx(t)
	ctx = WithRunOptions(ctx, RunOptions{})

	go func() {
		time.Sleep(200 * time.Millisecond)
		interrupt()
	}()

	res := svc.Run(ctx)[0]

	require.ErrorIs(t, res.Error, ErrInterrupted)
	assertServiceGone(t, dir)
}

func TestStopServices_StopsServiceOutsideBatch(t *testing.T) {
	dir := t.TempDir()
	svc := svcCmd("daemon", dir, daemonScript, `test -f ready`)
	ctx := testCtx(t, RunOptions{})

	res := svc.Run(ctx)[0]
	require.Equal(t, ResultStatusSuccess, res.Status, res.Error)

	pid := readPid(t, dir)
	assert.True(t, processLive(pid), "the service keeps running after Run returns")

	StopServices(ctx)
	assertGone(t, pid)

	// A service started after StopServices is stopped straight away.
	dir2 := t.TempDir()
	res = svcCmd("late", dir2, daemonScript, "").Run(ctx)[0]
	require.ErrorIs(t, res.Error, ErrServiceScopeClosed)
	assert.Equal(t, ResultStatusCancelled, res.Status)
}

func TestService_SuccessExitCodes(t *testing.T) {
	dir := t.TempDir()
	svc := svcCmd("daemon", dir, `echo $$ > "$DIR/pid"; exec sleep 30`, `if [ -f pid ]; then exit 7; fi; exit 1`)
	svc.Ready.SuccessExitCodes = []int{7}
	ctx := testCtx(t, RunOptions{})

	res := svc.Run(ctx)[0]
	require.Equal(t, ResultStatusSuccess, res.Status, res.Error)

	StopServices(ctx)
	assertGone(t, readPid(t, dir))
}

func TestService_ForEachClonesService(t *testing.T) {
	dir := t.TempDir()
	svc := svcCmd("daemon", dir, `echo $$ >> "$DIR/pids"; touch "$DIR/ready-$ITEM"; exec sleep 30`,
		`test -f "ready-$ITEM"`)
	fe := &ForEachCommand{
		BaseCommand:   NewBaseCommand("each", "", RunOnSuccess, nil, nil),
		ItemsProvider: func(_ context.Context, _ string) ([]string, error) { return []string{"a", "b"}, nil },
		Commands:      []Runnable{svc},
		Mode:          ForEachSerial,
	}

	res := fe.Run(testCtx(t, RunOptions{}))[0]
	require.Equal(t, ResultStatusSuccess, res.Status, res.Error)

	b, err := os.ReadFile(filepath.Join(dir, "pids"))
	require.NoError(t, err)

	pids := strings.Fields(string(b))
	require.Len(t, pids, 2, "each item starts its own service")

	for _, p := range pids {
		pid, err := strconv.Atoi(p)
		require.NoError(t, err)
		assertGone(t, pid)
	}
}

func TestService_SuccessfulCheckLeavesNothingRunning(t *testing.T) {
	dir := t.TempDir()
	svc := svcCmd("daemon", dir, `echo $$ > "$DIR/pid"; exec sleep 30`,
		`sleep 30 >/dev/null 2>&1 & echo $! > child; exit 0`)
	ctx := testCtx(t, RunOptions{})

	res := svc.Run(ctx)[0]
	require.Equal(t, ResultStatusSuccess, res.Status, res.Error)

	b, err := os.ReadFile(filepath.Join(dir, "child"))
	require.NoError(t, err)

	child, err := strconv.Atoi(strings.TrimSpace(string(b)))
	require.NoError(t, err)
	assertGone(t, child)

	StopServices(ctx)
	assertServiceGone(t, dir)
}

func TestService_CheckOutputIsMasked(t *testing.T) {
	t.Setenv("SVC_SECRET", "hunter2-very-secret")

	dir := t.TempDir()
	svc := svcCmd("daemon", dir, `exec sleep 30`, `head -c 5000 /dev/zero | tr '\\0' x; echo "$SVC_SECRET"; exit 1`)
	svc.Ready.Timeout = 300 * time.Millisecond

	res := svc.Run(testCtx(t, RunOptions{MaskEnv: []string{"SVC_SECRET"}}))[0]

	require.ErrorIs(t, res.Error, ErrServiceNotReady)
	assert.NotContains(t, res.Error.Error(), "very-secret")
	assert.Contains(t, res.Error.Error(), "***")
}

func TestService_CheckWhoseChildHoldsOutputStillPasses(t *testing.T) {
	dir := t.TempDir()
	svc := svcCmd("daemon", dir, `echo $$ > "$DIR/pid"; exec sleep 30`, `sleep 10 & exit 0`)
	svc.Ready.Timeout = 10 * time.Second
	ctx := testCtx(t, RunOptions{})

	start := time.Now()
	res := svc.Run(ctx)[0]

	require.Equal(t, ResultStatusSuccess, res.Status, res.Error)
	assert.Less(t, time.Since(start), 5*time.Second)

	StopServices(ctx)
	assertServiceGone(t, dir)
}

func TestStopServices_WaitsForRunningCheck(t *testing.T) {
	dir := t.TempDir()
	svc := svcCmd("daemon", dir, `echo $$ > "$DIR/pid"; exec sleep 30`,
		`echo $$ > check; exec sleep 30`)
	svc.Ready.Timeout = 20 * time.Second
	ctx := testCtx(t, RunOptions{})

	done := make(chan Results, 1)

	go func() { done <- svc.Run(ctx) }()

	require.Eventually(t, func() bool {
		b, err := os.ReadFile(filepath.Join(dir, "check"))
		return err == nil && len(strings.TrimSpace(string(b))) > 0
	}, 5*time.Second, 10*time.Millisecond)

	b, err := os.ReadFile(filepath.Join(dir, "check"))
	require.NoError(t, err)

	check, err := strconv.Atoi(strings.TrimSpace(string(b)))
	require.NoError(t, err)

	StopServices(ctx)
	assert.False(t, processLive(check), "the check is stopped before StopServices returns")
	assertServiceGone(t, dir)

	res := (<-done)[0]
	assert.NotEqual(t, ResultStatusSuccess, res.Status)
}

// TestService_ReadyThenFinishedEvents checks that a service reports ready when it is ready, and
// finished when its batch stops it, before the batch finishes.
func TestService_ReadyThenFinishedEvents(t *testing.T) {
	dir := t.TempDir()
	svc := svcCmd("daemon", dir, `echo $$ > "$DIR/pid"; exec sleep 30`, "")
	b := serialOf(svc, shCmd("after", "true"))

	rep := &recordingReporter{}
	b.SetProgressReporter(rep)

	res := b.Run(testCtx(t, RunOptions{}))
	require.Equal(t, ResultStatusSuccess, res[0].Status)

	var seq []string

	for _, e := range rep.Events() {
		switch e.NodeID {
		case svc.NodeID:
			seq = append(seq, "svc "+e.Kind.String()+" "+e.Status)
		case b.NodeID:
			if e.Kind == progress.KindFinished {
				seq = append(seq, "batch finished")
			}
		}
	}

	assert.Equal(t, []string{"svc started ", "svc ready ", "svc finished success", "batch finished"}, seq)
}

// TestService_OutputEvents checks that a service's output is reported per stream while it runs,
// and that what is still held back when it stops comes before its finished event.
func TestService_OutputEvents(t *testing.T) {
	dir := t.TempDir()
	// Ready only once the output is written, so the batch cannot stop the service before it.
	svc := svcCmd("daemon", dir,
		`echo $$ > "$DIR/pid"; echo up; echo warm >&2; printf 'bye'; touch "$DIR/ready"; exec sleep 30`,
		`test -f ready`)
	b := serialOf(svc, shCmd("after", "true"))

	rep := &recordingReporter{}
	b.SetProgressReporter(rep)

	res := b.Run(testCtx(t, RunOptions{}))
	require.Equal(t, ResultStatusSuccess, res[0].Status)

	var stdout, stderr strings.Builder

	finished := false

	for _, e := range rep.Events() {
		if e.NodeID != svc.NodeID {
			continue
		}

		switch e.Kind {
		case progress.KindOutput:
			assert.False(t, finished, "output after the service finished")

			if e.Stream == progress.Stderr {
				stderr.WriteString(e.Chunk)
			} else {
				stdout.WriteString(e.Chunk)
			}
		case progress.KindFinished:
			finished = true
		}
	}

	assert.True(t, finished)
	assert.Equal(t, "up\nbye", stdout.String())
	assert.Equal(t, "warm\n", stderr.String())
}
