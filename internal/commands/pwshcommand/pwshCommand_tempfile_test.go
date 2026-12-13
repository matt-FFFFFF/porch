// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

package pwshcommand

import (
	"context"
	"errors"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/matt-FFFFFF/porch/internal/ctxlog"
	"github.com/matt-FFFFFF/porch/internal/runbatch"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// isolateTempDir points the system temp directory at a new empty directory for the test,
// so temporary script files can be counted.
func isolateTempDir(t *testing.T) string {
	t.Helper()

	dir := t.TempDir()

	if runtime.GOOS == goOSWindows {
		t.Setenv("TMP", dir)
		t.Setenv("TEMP", dir)
	} else {
		t.Setenv("TMPDIR", dir)
	}

	return dir
}

// tempScripts returns the temporary script files in dir.
func tempScripts(t *testing.T, dir string) []string {
	t.Helper()

	matches, err := filepath.Glob(filepath.Join(dir, tempScriptPattern))
	require.NoError(t, err)

	return matches
}

// newInlineCommand builds a pwsh command for an inline script, skipping the test if pwsh is missing.
func newInlineCommand(t *testing.T, label, script string, cond runbatch.RunCondition) *runbatch.OSCommand {
	t.Helper()

	base := runbatch.NewBaseCommand(label, t.TempDir(), cond, nil, nil)

	cmd, err := New(context.Background(), base, script, "", nil, nil)
	if errors.Is(err, ErrCannotFindPwsh) {
		t.Skip("pwsh not found in PATH, skipping test")
	}

	require.NoError(t, err)

	osCmd, ok := cmd.(*runbatch.OSCommand)
	require.True(t, ok)

	return osCmd
}

func testContext(t *testing.T) context.Context {
	t.Helper()

	return ctxlog.New(t.Context(), ctxlog.DefaultLogger)
}

// collectStdOut returns the trimmed stdout of every leaf result.
func collectStdOut(results runbatch.Results) []string {
	var out []string

	for _, r := range results {
		if len(r.Children) > 0 {
			out = append(out, collectStdOut(r.Children)...)

			continue
		}

		out = append(out, strings.TrimSpace(string(r.StdOut)))
	}

	return out
}

func TestNew_InlineScriptCreatesNoTempFile(t *testing.T) {
	dir := isolateTempDir(t)

	cmd := newInlineCommand(t, "build only", "Write-Output 'secret'", runbatch.RunOnAlways)

	assert.Empty(t, tempScripts(t, dir), "building a command must not write the script to disk")
	assert.NotContains(t, strings.Join(cmd.Args, " "), dir)
}

func TestRun_InlineScriptRemovesItsTempFile(t *testing.T) {
	dir := isolateTempDir(t)

	cmd := newInlineCommand(t, "run", "Write-Output $PSCommandPath", runbatch.RunOnAlways)

	res := cmd.Run(testContext(t))
	require.Len(t, res, 1)
	require.NoError(t, res[0].Error)

	scriptPath := strings.TrimSpace(string(res[0].StdOut))
	assert.True(t, strings.HasPrefix(filepath.Base(scriptPath), "script-"), "script ran from %q", scriptPath)
	assert.NoFileExists(t, scriptPath)
	assert.Empty(t, tempScripts(t, dir))
}

func TestRun_FailingInlineScriptRemovesItsTempFile(t *testing.T) {
	dir := isolateTempDir(t)

	cmd := newInlineCommand(t, "fails", "exit 3", runbatch.RunOnAlways)

	res := cmd.Run(testContext(t))
	require.Len(t, res, 1)
	assert.Equal(t, 3, res[0].ExitCode)
	assert.Empty(t, tempScripts(t, dir))
}

func TestRun_SkippedInlineScriptLeavesNoTempFile(t *testing.T) {
	dir := isolateTempDir(t)

	failing := &runbatch.FunctionCommand{
		BaseCommand: runbatch.NewBaseCommand("fails", "", runbatch.RunOnAlways, nil, nil),
		Func: func(context.Context, string, ...string) runbatch.FunctionCommandReturn {
			return runbatch.FunctionCommandReturn{Err: errors.New("boom")}
		},
	}
	skipped := newInlineCommand(t, "skipped", "Write-Output 'secret'", runbatch.RunOnSuccess)

	batch := &runbatch.SerialBatch{
		BaseCommand: runbatch.NewBaseCommand("batch", "", runbatch.RunOnAlways, nil, nil),
		Commands:    []runbatch.Runnable{failing, skipped},
	}
	failing.SetParent(batch)
	skipped.SetParent(batch)

	res := batch.Run(testContext(t))
	require.Len(t, res, 1)
	require.Len(t, res[0].Children, 2)
	assert.Equal(t, runbatch.ResultStatusSkipped, res[0].Children[1].Status)
	assert.Empty(t, tempScripts(t, dir))
}

func TestRun_CancelledInlineScriptLeavesNoTempFile(t *testing.T) {
	dir := isolateTempDir(t)

	cmd := newInlineCommand(t, "cancelled", "Write-Output 'secret'", runbatch.RunOnAlways)

	ctx, cancel := context.WithCancel(testContext(t))
	cancel()

	res := cmd.Run(ctx)
	require.Len(t, res, 1)
	require.Error(t, res[0].Error)
	assert.Empty(t, tempScripts(t, dir))
}

func TestRun_InlineScriptCancelledWhileRunningRemovesItsTempFile(t *testing.T) {
	dir := isolateTempDir(t)

	cmd := newInlineCommand(t, "long", "Start-Sleep -Seconds 30", runbatch.RunOnAlways)

	ctx, cancel := context.WithCancel(testContext(t))
	defer cancel()

	go func() {
		// Cancel once the script file exists, that is once the run has been prepared.
		for {
			if m, _ := filepath.Glob(filepath.Join(dir, tempScriptPattern)); len(m) > 0 {
				break
			}

			if ctx.Err() != nil {
				return
			}

			time.Sleep(10 * time.Millisecond)
		}

		time.Sleep(200 * time.Millisecond) //nolint:mnd
		cancel()
	}()

	res := cmd.Run(ctx)
	require.Len(t, res, 1)
	require.Error(t, res[0].Error, "the script was stopped before it finished")
	assert.Empty(t, tempScripts(t, dir))
}

func TestRun_InlineScriptTimedOutRemovesItsTempFile(t *testing.T) {
	dir := isolateTempDir(t)

	cmd := newInlineCommand(t, "long", "Start-Sleep -Seconds 30", runbatch.RunOnAlways)
	cmd.Timeout = time.Second

	res := cmd.Run(testContext(t))
	require.Len(t, res, 1)
	assert.Equal(t, runbatch.ResultStatusTimedOut, res[0].Status)
	assert.Empty(t, tempScripts(t, dir))
}

func TestRun_TempFileCreateFailureFailsCommand(t *testing.T) {
	cmd := newInlineCommand(t, "no temp dir", "Write-Output 'secret'", runbatch.RunOnAlways)

	missing := filepath.Join(t.TempDir(), "missing")
	if runtime.GOOS == goOSWindows {
		t.Setenv("TMP", missing)
		t.Setenv("TEMP", missing)
	} else {
		t.Setenv("TMPDIR", missing)
	}

	res := cmd.Run(testContext(t))
	require.Len(t, res, 1)
	require.ErrorIs(t, res[0].Error, runbatch.ErrPrepareFailed)
	require.ErrorIs(t, res[0].Error, ErrCannotCreateTempFile)
	assert.Equal(t, runbatch.ResultStatusError, res[0].Status)
}

func TestRun_ForEachIterationsUseTheirOwnTempFile(t *testing.T) {
	dir := isolateTempDir(t)

	for _, mode := range []runbatch.ForEachMode{runbatch.ForEachSerial, runbatch.ForEachParallel} {
		t.Run(mode.String(), func(t *testing.T) {
			leaf := newInlineCommand(t, "print path", "Write-Output $PSCommandPath", runbatch.RunOnAlways)

			foreach := &runbatch.ForEachCommand{
				BaseCommand: runbatch.NewBaseCommand("foreach", t.TempDir(), runbatch.RunOnAlways, nil, nil),
				ItemsProvider: func(context.Context, string) ([]string, error) {
					return []string{"a", "b", "c"}, nil
				},
				Commands: []runbatch.Runnable{leaf},
				Mode:     mode,
			}
			leaf.SetParent(foreach)

			res := foreach.Run(testContext(t))
			require.Len(t, res, 1)
			require.NoError(t, res[0].Error)

			paths := collectStdOut(res)
			require.Len(t, paths, 3)

			seen := make(map[string]struct{}, len(paths))
			for _, p := range paths {
				require.NotEmpty(t, p)
				assert.NoFileExists(t, p)

				seen[p] = struct{}{}
			}

			assert.Len(t, seen, 3, "each iteration must get its own temp file: %v", paths)
			assert.Empty(t, tempScripts(t, dir))
		})
	}
}
