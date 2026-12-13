// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

//go:build !windows

package runbatch

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// idCmd is a shell command with an id.
func idCmd(id, script string, deps ...string) *OSCommand {
	c := shCmd(id, script)
	c.ID = id
	c.DependsOn = deps

	return c
}

func newSerial(label string, cmds ...Runnable) *SerialBatch {
	b := &SerialBatch{BaseCommand: NewBaseCommand(label, "", RunOnAlways, nil, nil), Commands: cmds}
	setParents(b, cmds)

	return b
}

func newParallel(label string, cmds ...Runnable) *ParallelBatch {
	b := &ParallelBatch{BaseCommand: NewBaseCommand(label, "", RunOnAlways, nil, nil), Commands: cmds}
	setParents(b, cmds)

	return b
}

func TestDataFlow_SerialOutputsEnvAndPath(t *testing.T) {
	bin := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(bin, "porch-test-tool"), []byte("#!/bin/sh\necho tool ran\n"), 0o700)) //nolint:gosec,lll

	first := idCmd("first", `
echo "version=1.2.3" >> "$PORCH_OUTPUT"
printf 'notes<<EOF\nline 1\nline 2\nEOF\n' >> "$PORCH_OUTPUT"
echo "EXPORTED=from-first" >> "$PORCH_ENV"
echo "`+bin+`" >> "$PORCH_PATH"
`)

	second := shCmd("second", `printf '%s|%s|%s|' "$VERSION" "$NOTES" "$EXPORTED"; porch-test-tool`)
	second.Env = map[string]string{
		"VERSION": "${{ commands.first.outputs.version }}",
		"NOTES":   "${{ commands.first.outputs.notes }}",
	}

	res := newSerial("s", first, second).Run(testCtx(t, RunOptions{}))

	require.Equal(t, ResultStatusSuccess, res[0].Status, "%v", res[0].Children)
	assert.Equal(t, map[string]string{"version": "1.2.3", "notes": "line 1\nline 2"}, res[0].Children[0].Outputs)
	assert.Equal(t, "1.2.3|line 1\nline 2|from-first|tool ran\n", string(res[0].Children[1].StdOut))
}

func TestDataFlow_CommandEnvWinsOverExported(t *testing.T) {
	first := shCmd("first", `echo "X=exported" >> "$PORCH_ENV"`)
	second := shCmd("second", `printf %s "$X"`)
	second.Env = map[string]string{"X": "own"}

	res := newSerial("s", first, second).Run(testCtx(t, RunOptions{}))
	require.Equal(t, ResultStatusSuccess, res[0].Status)
	assert.Equal(t, "own", string(res[0].Children[1].StdOut))
}

// TestDataFlow_GraphDependentSeesOutputSiblingDoesNot is the acceptance test of issue #63:
// an output is visible to a dependent command and not to a parallel sibling.
func TestDataFlow_GraphDependentSeesOutputSiblingDoesNot(t *testing.T) {
	producer := idCmd("producer", `echo "v=hello" >> "$PORCH_OUTPUT"; echo "E=hello" >> "$PORCH_ENV"`)

	// The sibling starts at the same time and is still running after the producer has finished,
	// but does not depend on it.
	sibling := idCmd("sibling", `sleep 0.5; printf '[%s][%s]' "$V" "$E"`)
	sibling.Env = map[string]string{"V": "${{ commands.producer.outputs.v }}"}

	dependent := idCmd("dependent", `printf '[%s][%s]' "$V" "$E"`, "producer")
	dependent.Env = map[string]string{"V": "${{ commands.producer.outputs.v }}"}

	// A dependent of the dependent sees the producer's values too.
	grandchild := idCmd("grandchild", `printf '[%s]' "$E"`, "dependent")

	res := newGraph("g", producer, sibling, dependent, grandchild).Run(testCtx(t, RunOptions{}))

	require.Equal(t, ResultStatusSuccess, res[0].Status)
	assert.Equal(t, "[hello][hello]", string(resultByLabel(t, res[0].Children, "dependent").StdOut))
	assert.Equal(t, "[][]", string(resultByLabel(t, res[0].Children, "sibling").StdOut))
	assert.Equal(t, "[hello]", string(resultByLabel(t, res[0].Children, "grandchild").StdOut))
}

func TestDataFlow_ParallelSiblingsIsolatedAndBubbleUp(t *testing.T) {
	a := idCmd("a", `echo "v=a" >> "$PORCH_OUTPUT"`)
	b := idCmd("b", `sleep 0.3; printf '[%s]' "$V"`)
	b.Env = map[string]string{"V": "${{ commands.a.outputs.v }}"}

	after := shCmd("after", `printf '[%s]' "$V"`)
	after.Env = map[string]string{"V": "${{ commands.a.outputs.v }}"}

	res := newSerial("s", newSerial("inner", newParallel("par", a, b)), after).Run(testCtx(t, RunOptions{}))

	require.Equal(t, ResultStatusSuccess, res[0].Status)
	par := res[0].Children[0].Children[0]
	assert.Equal(t, "[]", string(resultByLabel(t, par.Children, "b").StdOut), "a parallel sibling never sees the output")
	assert.Equal(t, "[a]", string(res[0].Children[1].StdOut), "outputs bubble out of nested batches")
}

func TestDataFlow_GraphExportsDependenciesFirst(t *testing.T) {
	// Defined B, A, C: B depends on A and C on B. B's value replaces A's for C and for the
	// command after the graph, whatever the definition order.
	b := idCmd("b", `echo "X=new" >> "$PORCH_ENV"`, "a")
	a := idCmd("a", `echo "X=old" >> "$PORCH_ENV"`)
	c := idCmd("c", `printf %s "$X"`, "b")
	after := shCmd("after", `printf %s "$X"`)

	res := newSerial("s", newGraph("g", b, a, c), after).Run(testCtx(t, RunOptions{}))

	require.Equal(t, ResultStatusSuccess, res[0].Status)
	assert.Equal(t, "new", string(resultByLabel(t, res[0].Children[0].Children, "c").StdOut))
	assert.Equal(t, "new", string(res[0].Children[1].StdOut))
}

func TestSelfSkip_WithBadDataFails(t *testing.T) {
	res := newSerial("s",
		shCmd("bad", `echo "not valid" >> "$PORCH_OUTPUT"; exit 78`),
		shCmd("after", "echo ran"),
	).Run(testCtx(t, RunOptions{}))

	assert.Equal(t, ResultStatusError, res[0].Children[0].Status)
	assert.Equal(t, ResultStatusSkipped, res[0].Children[1].Status, "a failed self-skip is a failure for the next command")
}

func TestSelfSkip_LaterFailureWins(t *testing.T) {
	// An ::add-mask:: line too long to register fails the command, even though it exited 78.
	c := shCmd("c", `printf '::add-mask::%s\n' "$(head -c 70000 /dev/zero | tr '\0' a)"; exit 78`)

	res := c.Run(testCtx(t, RunOptions{}))[0]
	assert.Equal(t, ResultStatusError, res.Status)
}

func TestIf_RecheckedAfterWaitingForProcessSlot(t *testing.T) {
	for range 5 {
		a := shCmd("a", "sleep 0.2; exit 1")
		b := shCmd("b", "echo ran")
		require.NoError(t, b.SetIf("success()"))

		after := shCmd("after", "echo after")
		require.NoError(t, after.SetIf("always()"))

		res := newSerial("s", newParallel("par", a, b), after).Run(testCtx(t, RunOptions{MaxProcesses: 1}))

		par := res[0].Children[0]
		ra, rb := resultByLabel(t, par.Children, "a"), resultByLabel(t, par.Children, "b")

		// With one process slot, b either ran before a started, or saw a's failure and was skipped.
		if rb.Status == ResultStatusSuccess {
			assert.False(t, rb.FinishedAt.After(ra.StartedAt), "b ran after a failed")
		} else {
			assert.Equal(t, ResultStatusSkipped, rb.Status)
			require.ErrorIs(t, rb.Error, ErrConditionFalse)
		}

		assert.Equal(t, ResultStatusSuccess, res[0].Children[1].Status)
	}
}

func TestIf_StatusConditionWaitsForProcessSlot(t *testing.T) {
	// checkRun leaves a status condition of an OS command to OSCommand.Run when processes are
	// limited, even when it is false now.
	cleanup := shCmd("cleanup", "echo cleanup")
	require.NoError(t, cleanup.SetIf("failure()"))
	newSerial("s", cleanup)

	ctx := testCtx(t, RunOptions{MaxProcesses: 1})
	assert.Nil(t, checkRun(ctx, cleanup, CommandStatus{State: ResultStatusSuccess}, true, ""))
	assert.NotNil(t, checkRun(testCtx(t, RunOptions{}), cleanup, CommandStatus{State: ResultStatusSuccess}, true, ""),
		"without a process limit it is evaluated straight away")

	for range 5 {
		a := shCmd("a", "sleep 0.2; exit 1")
		c := shCmd("cleanup", "echo cleanup")
		require.NoError(t, c.SetIf("failure()"))

		res := newParallel("par", a, c).Run(testCtx(t, RunOptions{MaxProcesses: 1}))

		ra, rc := resultByLabel(t, res[0].Children, "a"), resultByLabel(t, res[0].Children, "cleanup")

		// With one slot, the cleanup either took it first and saw no failure, or ran after a failed.
		if rc.Status == ResultStatusSuccess {
			assert.False(t, rc.StartedAt.Before(ra.FinishedAt), "cleanup ran before a failed")
		} else {
			assert.Equal(t, ResultStatusSkipped, rc.Status)
		}
	}
}

func TestDataFlow_ParseErrorIsMasked(t *testing.T) {
	c := shCmd("c", `printf 'x<<the-secret-delim\nvalue\n' >> "$PORCH_OUTPUT"`)
	c.Env = map[string]string{"PORCH_TEST_SECRET": "the-secret-delim"}

	res := c.Run(testCtx(t, RunOptions{MaskEnv: []string{"PORCH_TEST_SECRET"}}))[0]
	assert.Equal(t, ResultStatusError, res.Status)
	require.ErrorIs(t, res.Error, ErrDataFormat)
	assert.NotContains(t, res.Error.Error(), "the-secret-delim")
}

func TestDataFlow_Errors(t *testing.T) {
	tests := []struct {
		name   string
		script string
		want   error
	}{
		{name: "malformed", script: `echo "not valid" >> "$PORCH_OUTPUT"`, want: ErrDataFormat},
		{name: "reserved", script: `echo "PATH=/x" >> "$PORCH_ENV"`, want: ErrDataName},
		{name: "too large", script: `head -c 2000000 /dev/zero | tr '\0' a >> "$PORCH_OUTPUT"`, want: ErrDataTooLarge},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			res := shCmd(tc.name, tc.script).Run(testCtx(t, RunOptions{}))[0]
			assert.Equal(t, ResultStatusError, res.Status)
			require.ErrorIs(t, res.Error, tc.want)
		})
	}
}

func TestDataFlow_InterpolationErrorFailsBeforeStart(t *testing.T) {
	c := shCmd("c", "echo ran")
	c.Env = map[string]string{"X": "${{ env.A == }}"}

	res := c.Run(testCtx(t, RunOptions{}))[0]
	assert.Equal(t, ResultStatusError, res.Status)
	require.ErrorIs(t, res.Error, ErrInterpolate)
	assert.Empty(t, res.StdOut)
}

func TestDataFlow_BackgroundHolderDoesNotHang(t *testing.T) {
	// A background process with its output redirected inherits the data pipes too. porch does not
	// wait for it, and ignores what it writes later.
	c := shCmd("bg", `echo "v=1" >> "$PORCH_OUTPUT"; (sleep 2; echo "late=1" >> "$PORCH_OUTPUT") >/dev/null 2>&1 & exit 0`)
	c.ID = "bg"

	start := time.Now()
	res := c.Run(testCtx(t, RunOptions{}))[0]

	assert.Less(t, time.Since(start), 1500*time.Millisecond)
	require.Equal(t, ResultStatusSuccess, res.Status)
	assert.Equal(t, map[string]string{"v": "1"}, res.Outputs)
}

func TestDataFlow_MaskedExportedEnv(t *testing.T) {
	first := shCmd("first", `echo "SECRET=hunter2-value" >> "$PORCH_ENV"`)
	second := shCmd("second", `echo "secret is $SECRET"`)

	res := newSerial("s", first, second).Run(testCtx(t, RunOptions{MaskEnv: []string{"SECRET"}}))
	require.Equal(t, ResultStatusSuccess, res[0].Status)
	assert.NotContains(t, string(res[0].Children[1].StdOut), "hunter2-value")
}

func TestSelfSkip(t *testing.T) {
	t.Run("serial", func(t *testing.T) {
		res := newSerial("s",
			shCmd("skips", "exit 78"),
			shCmd("after", "echo ran"),
		).Run(testCtx(t, RunOptions{}))

		require.Equal(t, ResultStatusSuccess, res[0].Status)
		assert.Equal(t, ResultStatusSkipped, res[0].Children[0].Status)
		require.ErrorIs(t, res[0].Children[0].Error, ErrSelfSkipped)
		assert.Equal(t, ResultStatusSuccess, res[0].Children[1].Status, "the rest of the batch runs")
		assert.Equal(t, "ran\n", string(res[0].Children[1].StdOut))
	})

	t.Run("graph dependents run", func(t *testing.T) {
		res := newGraph("g", idCmd("a", "exit 78"), idCmd("b", "echo ran", "a")).Run(testCtx(t, RunOptions{}))

		require.Equal(t, ResultStatusSuccess, res[0].Status)
		assert.Equal(t, ResultStatusSuccess, resultByLabel(t, res[0].Children, "b").Status)
	})

	t.Run("success_exit_codes wins", func(t *testing.T) {
		c := shCmd("c", "exit 78")
		c.SuccessExitCodes = []int{0, 78}

		assert.Equal(t, ResultStatusSuccess, c.Run(testCtx(t, RunOptions{}))[0].Status)
	})

	t.Run("event", func(t *testing.T) {
		res, events := runWithEvents(t, newSerial("s", shCmd("skips", "exit 78")))
		require.Equal(t, ResultStatusSuccess, res[0].Status)

		names := eventNames(events["s/skips"])
		require.NotEmpty(t, names)
		assert.Equal(t, "skipped", names[len(names)-1])
		assert.Contains(t, events["s/skips"][len(names)-1].Error, "skipped itself")
	})
}

func TestDataFlow_Pwsh(t *testing.T) {
	pwsh, err := exec.LookPath("pwsh")
	if err != nil {
		t.Skip("pwsh not installed")
	}

	first := &OSCommand{
		BaseCommand: NewBaseCommand("first", "", RunOnSuccess, nil, nil),
		Path:        pwsh,
		Args: []string{"-NoProfile", "-NonInteractive", "-Command",
			`"a=1" >> $env:PORCH_OUTPUT; "b=2" | Out-File -Append -FilePath $env:PORCH_OUTPUT`},
	}
	first.ID = "first"

	res := first.Run(testCtx(t, RunOptions{}))[0]
	require.Equal(t, ResultStatusSuccess, res.Status, "%v %s", res.Error, res.StdErr)
	assert.Equal(t, map[string]string{"a": "1", "b": "2"}, res.Outputs)
}
