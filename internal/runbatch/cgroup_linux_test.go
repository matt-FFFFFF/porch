// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

//go:build linux

package runbatch

import (
	"context"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// requireCgroups skips the test unless porch can create cgroups, as root or in a delegated cgroup.
// With PORCH_TEST_REQUIRE_CGROUPS set, it fails instead.
func requireCgroups(t *testing.T) {
	t.Helper()

	if cgroups.parentDir(context.Background()) != "" {
		return
	}

	// CI runs these tests as root, where they must not be skipped.
	if os.Getenv("PORCH_TEST_REQUIRE_CGROUPS") != "" {
		t.Fatal("cgroups are required (PORCH_TEST_REQUIRE_CGROUPS) but not available")
	}

	t.Skip("no writable cgroup v2: run as root or in a delegated cgroup to test cgroup tracking")
}

// withoutCgroups makes porch find no cgroup v2 hierarchy for the rest of the test.
func withoutCgroups(t *testing.T) {
	t.Helper()

	oldSupport, oldRoot := cgroups, cgroupRoot
	cgroups, cgroupRoot = &cgroupSupport{}, t.TempDir()

	t.Cleanup(func() { cgroups, cgroupRoot = oldSupport, oldRoot })
}

// setsidCmd returns a command in dir whose background descendant starts its own session (so it
// leaves the command's process group), writes its pid to dir/pid and keeps stdout open.
func setsidCmd(t *testing.T, dir string) *OSCommand {
	t.Helper()

	const perl = "/usr/bin/perl"
	if _, err := os.Stat(perl); err != nil {
		t.Skip("perl not available")
	}

	script := perl + ` -e 'use POSIX; POSIX::setsid(); open(my $f, ">", "pid.tmp") or die; print $f $$; ` +
		`close $f; rename "pid.tmp", "pid"; sleep 30' & while [ ! -s pid ]; do sleep 0.01; done; sleep 30`

	return &OSCommand{
		BaseCommand: NewBaseCommand("escaper", dir, RunOnSuccess, nil, nil),
		Path:        testShell,
		Args:        []string{"-c", script},
		sigCh:       make(chan os.Signal, 1),
	}
}

func TestCgroup_TimeoutStopsSetsidDescendant(t *testing.T) {
	requireCgroups(t)

	dir := t.TempDir()
	cmd := setsidCmd(t, dir)
	cmd.Timeout = time.Second

	res := cmd.Run(testCtx(t, RunOptions{KillGracePeriod: 500 * time.Millisecond}))[0]

	assert.Equal(t, ResultStatusTimedOut, res.Status)
	assertGone(t, readPid(t, dir))
}

func TestCgroup_InterruptStopsSetsidDescendant(t *testing.T) {
	requireCgroups(t)

	dir := t.TempDir()
	cmd := setsidCmd(t, dir)

	go func() {
		deadline := time.Now().Add(10 * time.Second)

		for time.Now().Before(deadline) {
			if _, err := os.Stat(filepath.Join(dir, "pid")); err == nil {
				break
			}

			time.Sleep(10 * time.Millisecond)
		}

		cmd.sigCh <- os.Interrupt
	}()

	res := cmd.Run(testCtx(t, RunOptions{KillGracePeriod: 500 * time.Millisecond}))[0]

	require.ErrorIs(t, res.Error, ErrSignalReceived)
	assertGone(t, readPid(t, dir))
}

// startSh starts /bin/sh -c script in a new tree.
func startSh(t *testing.T, script string) (*os.Process, *procTree) {
	t.Helper()

	ps, tree, err := startInTree(testCtx(t, RunOptions{}), func(pt *procTree) (*os.Process, error) {
		return os.StartProcess(testShell, []string{"sh", "-c", script}, &os.ProcAttr{Sys: pt.sysProcAttr()})
	})
	require.NoError(t, err)

	return ps, tree
}

func TestCgroup_RemovedAfterCleanExit(t *testing.T) {
	requireCgroups(t)

	ps, tree := startSh(t, "exit 0")
	require.NotNil(t, tree.cg, "the command should be in its own cgroup")

	dir := tree.cg.dir

	_, err := ps.Wait()
	require.NoError(t, err)
	assert.Eventually(t, func() bool { return !tree.alive() }, 5*time.Second, 10*time.Millisecond)

	r := &procTreeRegistry{}
	tree.release(r)

	assert.NoDirExists(t, dir)
	assert.Empty(t, r.trees)
}

func TestCgroup_LeftoverKeptUntilRunEnds(t *testing.T) {
	requireCgroups(t)

	ps, tree := startSh(t, "sleep 30 & exit 0")
	require.NotNil(t, tree.cg)

	dir := tree.cg.dir

	_, err := ps.Wait()
	require.NoError(t, err)
	assert.True(t, tree.alive(), "the background sleep is still in the cgroup")

	r := &procTreeRegistry{}
	tree.release(r)

	assert.DirExists(t, dir, "a cgroup with processes in it can't be removed")
	require.Len(t, r.trees, 1)

	require.NoError(t, tree.kill())
	assert.Eventually(t, func() bool { return !tree.alive() }, 5*time.Second, 10*time.Millisecond)

	r.releaseAll()

	assert.NoDirExists(t, dir)
}

func TestCgroup_NestedCgroupIsStopped(t *testing.T) {
	requireCgroups(t)

	// The command creates a cgroup in its own and moves into it, which empties its own cgroup.procs.
	ps, tree := startSh(t, `cg=/sys/fs/cgroup$(sed -n 's/^0:://p' /proc/self/cgroup); `+
		`mkdir "$cg/sub" && echo $$ > "$cg/sub/cgroup.procs" && exec sleep 30`)
	require.NotNil(t, tree.cg)

	dir := tree.cg.dir

	require.Eventually(t, func() bool {
		_, err := os.Stat(filepath.Join(dir, "sub"))
		pids, _ := tree.cg.procs()

		return err == nil && len(pids) == 1
	}, 5*time.Second, 10*time.Millisecond, "the command should have moved into its nested cgroup")

	require.NoError(t, tree.terminate(), "the nested process is signalled")

	_, _ = ps.Wait()

	assert.Eventually(t, func() bool { return !tree.alive() }, 5*time.Second, 10*time.Millisecond)

	tree.release(&procTreeRegistry{})

	assert.NoDirExists(t, dir, "the nested cgroup is removed too")
}

func TestCgroup_ThreadedChildIsSkipped(t *testing.T) {
	requireCgroups(t)

	ps, tree := startSh(t, "exec sleep 30")
	require.NotNil(t, tree.cg)

	t.Cleanup(func() { _ = tree.kill(); _, _ = ps.Wait(); tree.release(&procTreeRegistry{}) })

	// The cgroup.procs of a threaded cgroup can't be read; its processes are listed by its parent.
	sub := filepath.Join(tree.cg.dir, "sub")
	require.NoError(t, os.Mkdir(sub, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(sub, "cgroup.type"), []byte("threaded"), 0o600))

	_, err := os.ReadFile(filepath.Join(sub, "cgroup.procs"))
	require.ErrorIs(t, err, syscall.EOPNOTSUPP, "a threaded cgroup's process list can't be read")

	pids, err := tree.cg.procs()
	require.NoError(t, err)
	assert.Equal(t, []int{ps.Pid}, pids)
}

func TestCgroup_StartFallsBackWhenRefused(t *testing.T) {
	requireCgroups(t)

	t.Cleanup(func() { cgroups.disabled.Store(false) })

	calls := 0

	ps, tree, err := startInTree(testCtx(t, RunOptions{}), func(pt *procTree) (*os.Process, error) {
		calls++

		if pt.cg != nil {
			return nil, syscall.EPERM // as clone3 blocked by a seccomp profile
		}

		return os.StartProcess("/bin/true", []string{"true"}, &os.ProcAttr{Sys: pt.sysProcAttr()})
	})
	require.NoError(t, err)

	_, _ = ps.Wait()

	assert.Equal(t, 2, calls)
	assert.Nil(t, tree.cg, "the process is tracked by its process group")
	assert.True(t, cgroups.disabled.Load(), "later commands are not put in cgroups")
	assert.Nil(t, newCgroup(context.Background()))
}

func TestCgroup_FallbackWithoutCgroupV2(t *testing.T) {
	withoutCgroups(t)

	assert.Nil(t, newProcTree(context.Background()).cg)

	// As before cgroups: the stop is bounded, but a descendant that left the group is not stopped.
	dir := t.TempDir()
	cmd := setsidCmd(t, dir)
	cmd.Timeout = time.Second

	start := time.Now()
	res := cmd.Run(testCtx(t, RunOptions{KillGracePeriod: 300 * time.Millisecond}))[0]

	assert.Equal(t, ResultStatusTimedOut, res.Status)
	assert.Less(t, time.Since(start), 5*time.Second, "draining is bounded after a stop")

	_ = syscall.Kill(readPid(t, dir), syscall.SIGKILL)
}

func TestCgroup_Files(t *testing.T) {
	dir := t.TempDir()
	c := &cgroup{dir: dir, fd: -1}

	write := func(name, s string) {
		require.NoError(t, os.WriteFile(filepath.Join(dir, name), []byte(s), 0o600))
	}

	_, err := c.populated()
	require.Error(t, err, "no cgroup.events")

	write("cgroup.events", "populated 0\nfrozen 0\n")

	populated, err := c.populated()
	require.NoError(t, err)
	assert.False(t, populated)

	write("cgroup.events", "populated 1\nfrozen 0\n")

	populated, err = c.populated()
	require.NoError(t, err)
	assert.True(t, populated)

	write("cgroup.procs", "")
	require.NoError(t, c.signal(syscall.SIGTERM), "nothing listed but still populated: not done")

	write("cgroup.events", "populated 0\nfrozen 0\n")
	require.ErrorIs(t, c.signal(syscall.SIGTERM), os.ErrProcessDone)

	// No cgroup.kill (before Linux 5.14): each process is killed instead.
	require.NoError(t, c.kill())

	write("cgroup.procs", "12 34\n56\n")

	pids, err := c.procs()
	require.NoError(t, err)
	assert.Equal(t, []int{12, 34, 56}, pids)
}
