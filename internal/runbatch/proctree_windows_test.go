// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

//go:build windows

package runbatch

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/matt-FFFFFF/porch/internal/ctxlog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/sys/windows"
)

// The tests start this test binary as the command: with PORCH_TEST_HELPER=parent it starts itself
// again as a child (which inherits its output and writes its pid to PORCH_TEST_PIDFILE), then both
// sleep. With parent-exit, the child's output is closed and the parent exits straight away.
const (
	helperModeEnv = "PORCH_TEST_HELPER"
	helperPidEnv  = "PORCH_TEST_PIDFILE"

	helperParent     = "parent"
	helperParentExit = "parent-exit"
)

func TestWindowsHelperProcess(_ *testing.T) {
	switch mode := os.Getenv(helperModeEnv); mode {
	case helperParent, helperParentExit:
		// porch passes only the file name as argv[0], so os.Args[0] can't be run again.
		self, err := os.Executable()
		if err != nil {
			fmt.Fprintln(os.Stderr, "finding the helper:", err)
			os.Exit(3)
		}

		child := exec.Command(self, "-test.run=^TestWindowsHelperProcess$")

		child.Env = append(os.Environ(), helperModeEnv+"=child")

		if mode == helperParent {
			child.Stdout = os.Stdout
			child.Stderr = os.Stderr
		}

		if err := child.Start(); err != nil {
			fmt.Fprintln(os.Stderr, "starting the helper's child:", err)
			os.Exit(3)
		}

		if mode == helperParentExit {
			os.Exit(0)
		}
	case "child":
		_ = os.WriteFile(os.Getenv(helperPidEnv), []byte(strconv.Itoa(os.Getpid())), 0o600)
	default:
		return
	}

	time.Sleep(30 * time.Second)
	os.Exit(0)
}

func winCtx(t *testing.T, o RunOptions) context.Context {
	t.Helper()

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	t.Cleanup(cancel)

	return WithRunOptions(ctxlog.New(ctx, ctxlog.DefaultLogger), o)
}

func describe(res *Result) string {
	return fmt.Sprintf("error: %v, exit code: %d\nstdout: %s\nstderr: %s", res.Error, res.ExitCode, res.StdOut, res.StdErr)
}

func helperEnv(pidFile string) map[string]string {
	return map[string]string{helperModeEnv: helperParent, helperPidEnv: pidFile}
}

// waitForPid reads the pid the helper's child wrote.
func waitForPid(t *testing.T, pidFile string) int {
	t.Helper()

	var pid int

	require.Eventually(t, func() bool {
		b, err := os.ReadFile(pidFile)
		if err != nil {
			return false
		}

		pid, err = strconv.Atoi(strings.TrimSpace(string(b)))

		return err == nil
	}, 10*time.Second, 20*time.Millisecond, "the helper's child did not start")

	return pid
}

// processGone reports whether pid has exited.
func processGone(pid int) bool {
	h, err := windows.OpenProcess(windows.SYNCHRONIZE, false, uint32(pid))
	if err != nil {
		return true
	}

	defer windows.CloseHandle(h) //nolint:errcheck

	ev, err := windows.WaitForSingleObject(h, 0)

	return err == nil && ev == windows.WAIT_OBJECT_0
}

func TestProcTreeWindows_KillStopsGrandchild(t *testing.T) {
	pidFile := filepath.Join(t.TempDir(), "pid")
	ctx := winCtx(t, RunOptions{})

	env := os.Environ()
	for k, v := range helperEnv(pidFile) {
		env = append(env, k+"="+v)
	}

	ps, tree, err := startInTree(ctx, func(pt *procTree) (*os.Process, error) {
		return os.StartProcess(os.Args[0], []string{os.Args[0], "-test.run=^TestWindowsHelperProcess$"},
			&os.ProcAttr{Env: env, Files: []*os.File{os.Stdin, os.Stdout, os.Stderr}, Sys: pt.sysProcAttr()})
	})
	require.NoError(t, err)
	t.Cleanup(tree.finalRelease)

	require.NotZero(t, tree.job, "the command should be in a job object")

	child := waitForPid(t, pidFile)

	assert.GreaterOrEqual(t, tree.activeProcesses(), uint32(2), "the child is in the job too")

	require.NoError(t, tree.kill())

	_, _ = ps.Wait()

	assert.Eventually(t, func() bool { return !tree.alive() }, 5*time.Second, 20*time.Millisecond)
	assert.Eventually(t, func() bool { return processGone(child) }, 5*time.Second, 20*time.Millisecond)
}

func TestOSCommandWindows_TimeoutStopsTree(t *testing.T) {
	pidFile := filepath.Join(t.TempDir(), "pid")

	// The child inherits the output, so before job objects porch waited for it, then gave up on it.
	cmd := &OSCommand{
		BaseCommand: NewBaseCommand("tree", "", RunOnSuccess, nil, helperEnv(pidFile)),
		Path:        os.Args[0],
		Args:        []string{"-test.run=^TestWindowsHelperProcess$"},
	}
	cmd.Timeout = 3 * time.Second

	res := cmd.Run(winCtx(t, RunOptions{KillGracePeriod: 2 * time.Second}))[0]

	require.Equal(t, ResultStatusTimedOut, res.Status, describe(res))

	child := waitForPid(t, pidFile)
	assert.Eventually(t, func() bool { return processGone(child) }, 5*time.Second, 20*time.Millisecond,
		"the command's child should have been stopped with it")
}

func TestOSCommandWindows_LeftoverLivesUntilRunEnds(t *testing.T) {
	pidFile := filepath.Join(t.TempDir(), "pid")

	// The parent exits straight away, leaving its child running with the output closed.
	env := helperEnv(pidFile)
	env[helperModeEnv] = helperParentExit

	cmd := &OSCommand{
		BaseCommand: NewBaseCommand("leftover", "", RunOnSuccess, nil, env),
		Path:        os.Args[0],
		Args:        []string{"-test.run=^TestWindowsHelperProcess$"},
	}

	ctx := winCtx(t, RunOptions{})
	res := cmd.Run(ctx)[0]

	require.Equal(t, ResultStatusSuccess, res.Status, describe(res))

	child := waitForPid(t, pidFile)
	assert.False(t, processGone(child), "a leftover keeps running until the run ends")

	StopServices(ctx)

	assert.Eventually(t, func() bool { return processGone(child) }, 5*time.Second, 20*time.Millisecond,
		"closing the job at the end of the run stops the leftover")
}
