// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

//go:build !windows

package runbatch

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/matt-FFFFFF/porch/internal/ctxlog"
	"github.com/matt-FFFFFF/porch/internal/progress"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestOSCommand_LogDirKeepsFullOutputAndTail(t *testing.T) {
	dir := t.TempDir()

	// 10 MiB of stdout, more than is ever kept in memory, and a little stderr.
	cmd := shCmd("big output", "head -c 10485760 /dev/zero | tr '\\0' a; echo done; echo oops >&2")
	cmd.Timeout = 30 * time.Second

	res := cmd.Run(testCtx(t, RunOptions{LogDir: dir, LogTailSize: 1024}))[0]

	require.NoError(t, res.Error)
	assert.Equal(t, ResultStatusSuccess, res.Status)
	assert.Equal(t, filepath.Join(dir, "big_output.log"), res.LogFile)

	fi, err := os.Stat(res.LogFile)
	require.NoError(t, err)
	assert.Equal(t, int64(10485760+len("done\n")+len("oops\n")), fi.Size(), "the log file has the full output")

	assert.True(t, res.Truncated)
	assert.LessOrEqual(t, len(res.StdOut), 1024+64, "only the tail is kept in the result")
	assert.True(t, strings.HasSuffix(string(res.StdOut), "aaaadone\n"))
	assert.Contains(t, string(res.StdOut), "bytes truncated")
	assert.Equal(t, "oops\n", string(res.StdErr), "a stream under the tail size is kept whole")
}

func TestOSCommand_NoLogFileByDefault(t *testing.T) {
	res := shCmd("quiet", "echo hi").Run(testCtx(t, RunOptions{}))[0]

	require.NoError(t, res.Error)
	assert.Empty(t, res.LogFile)
	assert.False(t, res.Truncated)
	assert.Equal(t, "hi\n", string(res.StdOut))
}

func TestOSCommand_OutputFile(t *testing.T) {
	dir := t.TempDir()

	t.Run("relative to log dir", func(t *testing.T) {
		cmd := shCmd("custom", "echo hello")
		cmd.OutputFile = "sub/custom-name.txt"

		res := cmd.Run(testCtx(t, RunOptions{LogDir: dir}))[0]
		require.NoError(t, res.Error)
		assert.Equal(t, filepath.Join(dir, "sub", "custom-name.txt"), res.LogFile)
		assertFileContent(t, res.LogFile, "hello\n")
	})

	t.Run("absolute without log dir", func(t *testing.T) {
		cmd := shCmd("custom", "echo hello")
		cmd.OutputFile = filepath.Join(dir, "abs.log")

		res := cmd.Run(testCtx(t, RunOptions{}))[0]
		require.NoError(t, res.Error)
		assert.Equal(t, cmd.OutputFile, res.LogFile)
		assertFileContent(t, res.LogFile, "hello\n")
		assert.Equal(t, "hello\n", string(res.StdOut))
	})
}

func TestOSCommand_LogFileCannotBeCreated(t *testing.T) {
	dir := t.TempDir()
	blocker := filepath.Join(dir, "not-a-dir")
	require.NoError(t, os.WriteFile(blocker, nil, 0o600))

	marker := filepath.Join(dir, "ran")
	cmd := shCmd("x", "touch "+marker)

	res := cmd.Run(testCtx(t, RunOptions{LogDir: blocker}))[0]

	assert.Equal(t, ResultStatusError, res.Status)
	require.ErrorIs(t, res.Error, ErrLogFile)
	assert.NoFileExists(t, marker, "the command does not run when its log file can't be created")
}

func TestLogFilePath_NestedSanitisedAndUnique(t *testing.T) {
	dir := t.TempDir()
	ctx := testCtx(t, RunOptions{LogDir: dir})

	parent := &SerialBatch{BaseCommand: NewBaseCommand("Build & Test", "", RunOnAlways, nil, nil)}
	a := shCmd("unit/tests", "echo a")

	b := shCmd("unit/tests", "echo b")
	parent.Commands = []Runnable{a, b}
	SetLabelPaths(parent)

	ra := a.Run(ctx)[0]
	rb := b.Run(ctx)[0]

	assert.Equal(t, filepath.Join(dir, "Build___Test", "unit_tests.log"), ra.LogFile)
	assert.Equal(t, filepath.Join(dir, "Build___Test", "unit_tests-2.log"), rb.LogFile)
	assertFileContent(t, ra.LogFile, "a\n")
	assertFileContent(t, rb.LogFile, "b\n")
}

func TestLogPathClaims_RelativeAndAbsoluteClash(t *testing.T) {
	t.Chdir(t.TempDir())

	l := newLogPathClaims()
	abs, err := filepath.Abs(filepath.Join("logs", "shared.log"))
	require.NoError(t, err)

	assert.Equal(t, filepath.Join("logs", "shared.log"), l.claim(filepath.Join("logs", "shared.log")))
	assert.Equal(t, strings.TrimSuffix(abs, ".log")+"-2.log", l.claim(abs))
}

func TestOSCommand_LogFileFailureDoesNotPrepare(t *testing.T) {
	dir := t.TempDir()
	blocker := filepath.Join(dir, "not-a-dir")
	require.NoError(t, os.WriteFile(blocker, nil, 0o600))

	prepared := false
	cmd := shCmd("x", "true")
	cmd.SetPrepare(func(context.Context) ([]string, func(), error) {
		prepared = true

		return nil, nil, nil
	})
	cmd.SetProgressReporter(&recordingReporter{})

	res := cmd.Run(testCtx(t, RunOptions{LogDir: blocker}))[0]

	require.ErrorIs(t, res.Error, ErrLogFile)
	assert.False(t, prepared, "a command that fails before its process starts needs no preparation")
}

func TestOSCommand_PrepareAddsArgsAndCleansUp(t *testing.T) {
	cleaned := 0
	cmd := shCmd("x", `echo "$0"`)
	cmd.SetPrepare(func(context.Context) ([]string, func(), error) {
		return []string{"prepared-arg"}, func() { cleaned++ }, nil
	})

	res := cmd.Run(testCtx(t, RunOptions{}))[0]

	require.NoError(t, res.Error)
	assert.Equal(t, "prepared-arg\n", string(res.StdOut))
	assert.Equal(t, 1, cleaned)
	assert.Equal(t, []string{"-c", `echo "$0"`}, cmd.Args, "prepared args must not be kept for the next run")
}

func TestOSCommand_PrepareCleanupRunsWhenStartFails(t *testing.T) {
	cleaned := false
	cmd := shCmd("x", "true")
	cmd.Path = filepath.Join(t.TempDir(), "does-not-exist")
	cmd.SetPrepare(func(context.Context) ([]string, func(), error) {
		return nil, func() { cleaned = true }, nil
	})

	res := cmd.Run(testCtx(t, RunOptions{}))[0]

	require.ErrorIs(t, res.Error, ErrCouldNotStartProcess)
	assert.True(t, cleaned)
}

func TestOSCommand_PrepareErrorFailsCommand(t *testing.T) {
	errBoom := errors.New("boom")
	cleaned := false
	cmd := shCmd("x", "true")
	cmd.SetPrepare(func(context.Context) ([]string, func(), error) {
		return nil, func() { cleaned = true }, errBoom
	})

	res := cmd.Run(testCtx(t, RunOptions{}))[0]

	require.ErrorIs(t, res.Error, ErrPrepareFailed)
	require.ErrorIs(t, res.Error, errBoom)
	assert.Equal(t, ResultStatusError, res.Status)
	assert.True(t, cleaned, "a cleanup returned with an error still runs")
}

func TestOSCommand_StoppedWhilePreparingDoesNotStart(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "started")
	cleaned := false

	ctx, cancel := context.WithCancelCause(testCtx(t, RunOptions{}))
	defer cancel(nil)

	cmd := shCmd("x", "touch "+marker)
	cmd.SetPrepare(func(context.Context) ([]string, func(), error) {
		cancel(ErrCancelled) // the run is stopped while it is being prepared

		return nil, func() { cleaned = true }, nil
	})

	res := cmd.Run(ctx)[0]

	require.ErrorIs(t, res.Error, ErrCancelled)
	assert.Equal(t, ResultStatusCancelled, res.Status)
	assert.NoFileExists(t, marker, "the process must not start after the run was stopped")
	assert.True(t, cleaned)
}

func TestOSCommand_StoppedBeforeStartDoesNotPrepare(t *testing.T) {
	prepared := false
	cmd := shCmd("x", "true")
	cmd.SetPrepare(func(context.Context) ([]string, func(), error) {
		prepared = true

		return nil, nil, nil
	})

	ctx, cancel := context.WithCancel(testCtx(t, RunOptions{}))
	cancel()

	res := cmd.Run(ctx)[0]

	require.Error(t, res.Error)
	assert.False(t, prepared)
}

func TestOSCommand_RunsWithoutOptionsDoNotShareMasks(t *testing.T) {
	ctx := context.Background()

	first := shCmd("registers", "echo '::add-mask::isolated-value-55'")
	require.NoError(t, first.Run(ctx)[0].Error)

	res := shCmd("prints", "echo isolated-value-55").Run(ctx)[0]
	assert.Equal(t, "isolated-value-55\n", string(res.StdOut), "a separate top-level run has its own masks")
}

func TestOSCommand_MaskedInDebugLogs(t *testing.T) {
	const secret = "debug-log-secret-77"

	t.Setenv("PORCH_DEBUG_SECRET", secret)

	var logs bytes.Buffer

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	t.Cleanup(cancel)

	ctx = ctxlog.New(ctx, slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	ctx = WithRunOptions(ctx, RunOptions{MaskEnv: []string{"PORCH_DEBUG_SECRET", "BATCH_SECRET"}})

	cmd := shCmd("child", "echo "+secret)
	batch := &SerialBatch{
		BaseCommand: NewBaseCommand("batch", "", RunOnAlways, nil, map[string]string{"BATCH_SECRET": "batch-secret-88"}),
		Commands:    []Runnable{cmd},
	}

	res := batch.Run(ctx)
	require.False(t, res.HasError())
	assert.NotEmpty(t, logs.String())
	assert.NotContains(t, logs.String(), secret)
	assert.NotContains(t, logs.String(), "batch-secret-88")
}

func TestLabelSegments_DirectoryNeverEndsInLog(t *testing.T) {
	parent := &SerialBatch{BaseCommand: NewBaseCommand("build.log", "", RunOnAlways, nil, nil)}
	child := shCmd("child", "true")
	parent.Commands = []Runnable{child}
	SetLabelPaths(parent)

	assert.Equal(t, []string{"build.log_", "child"}, labelSegments(child))
	assert.Equal(t, []string{"build.log"}, labelSegments(shCmd("build.log", "true")))
}

func TestOSCommand_LogFilePathMasked(t *testing.T) {
	t.Setenv("PORCH_PATH_SECRET", "path-secret-321")

	dir := t.TempDir()
	cmd := shCmd("x", "echo hi")
	cmd.OutputFile = "path-secret-321.log"

	res := cmd.Run(testCtx(t, RunOptions{LogDir: dir, MaskEnv: []string{"PORCH_PATH_SECRET"}}))[0]

	require.NoError(t, res.Error)
	assert.Equal(t, filepath.Join(dir, "***.log"), res.LogFile)
	assert.FileExists(t, filepath.Join(dir, "path-secret-321.log"), "the real path is used on disk")
}

func TestLogPathClaims_CaseInsensitive(t *testing.T) {
	l := newLogPathClaims()
	dir := t.TempDir()

	assert.Equal(t, filepath.Join(dir, "Build.log"), l.claim(filepath.Join(dir, "Build.log")))
	assert.Equal(t, filepath.Join(dir, "build-2.log"), l.claim(filepath.Join(dir, "build.log")))
}

func TestOSCommand_LogFilePathMaskedWithRuntimeMask(t *testing.T) {
	dir := t.TempDir()
	cmd := shCmd("x", "echo '::add-mask::generated-path-token'")
	cmd.OutputFile = "generated-path-token.log"

	res := cmd.Run(testCtx(t, RunOptions{LogDir: dir}))[0]

	require.NoError(t, res.Error)
	assert.Equal(t, filepath.Join(dir, "***.log"), res.LogFile)
	assert.FileExists(t, filepath.Join(dir, "generated-path-token.log"))
}

func TestSanitiseLogSegment(t *testing.T) {
	assert.Equal(t, "Command", sanitiseLogSegment(""))
	assert.Equal(t, "Command", sanitiseLogSegment(".."))
	assert.Equal(t, "a_b_c", sanitiseLogSegment("a/b\\c"))
	assert.Equal(t, "v1.2-x_y", sanitiseLogSegment("v1.2-x_y"))
	assert.Len(t, sanitiseLogSegment(strings.Repeat("x", 500)), maxLogSegment)

	for _, reserved := range []string{"NUL", "con", "Com1", "lpt9", "aux.tar"} {
		assert.Equal(t, "_"+reserved, sanitiseLogSegment(reserved))
	}

	for _, ok := range []string{"CONSOLE", "COM", "COM10", "nullable"} {
		assert.Equal(t, ok, sanitiseLogSegment(ok))
	}
}

func TestOSCommand_MaskEnv(t *testing.T) {
	const (
		fromPorch   = "porch-env-secret-1234"
		fromCommand = "command-env-secret-5678"
	)

	t.Setenv("PORCH_TEST_SECRET", fromPorch)

	dir := t.TempDir()

	// The secret is printed in pieces, in separate writes, to stdout and stderr.
	cmd := shCmd("leaky", `printf 'a porch-env-'; sleep 0.1; printf 'secret-1234 b\n'; `+
		`echo "c $CMD_SECRET d" >&2; echo "${PORCH_TEST_SECRET}${CMD_SECRET}"; exit 3`)
	cmd.Env = map[string]string{"CMD_SECRET": fromCommand}

	res := cmd.Run(testCtx(t, RunOptions{LogDir: dir, MaskEnv: []string{"PORCH_TEST_SECRET", "CMD_SECRET"}}))[0]

	assert.Equal(t, 3, res.ExitCode)
	assert.Equal(t, "a *** b\n******\n", string(res.StdOut))
	assert.Equal(t, "c *** d\n", string(res.StdErr))

	logData, err := os.ReadFile(res.LogFile)
	require.NoError(t, err)
	assertNoSecrets(t, logData, fromPorch, fromCommand)
	// stdout and stderr share the log file in the order porch reads them, which may interleave.
	assert.Contains(t, string(logData), "***")

	var gob bytes.Buffer
	require.NoError(t, Results{res}.WriteBinary(&gob))
	assertNoSecrets(t, gob.Bytes(), fromPorch, fromCommand)

	var text bytes.Buffer

	opts := DefaultOutputOptions()
	opts.IncludeStdOut = true
	require.NoError(t, Results{res}.WriteTextWithOptions(&text, opts))
	assertNoSecrets(t, text.Bytes(), fromPorch, fromCommand)
	assert.Contains(t, text.String(), "Log file: "+res.LogFile)
}

func TestOSCommand_AddMaskAppliesToTheRestOfTheRun(t *testing.T) {
	const token = "generated-token-0042"

	dir := t.TempDir()
	ctx := testCtx(t, RunOptions{LogDir: dir})

	first := shCmd("makes token", "echo before; echo '::add-mask::"+token+"'; echo 'token is "+token+"'")
	second := shCmd("uses token", "echo 'still "+token+"' >&2")

	r1 := first.Run(ctx)[0]
	r2 := second.Run(ctx)[0]

	require.NoError(t, r1.Error)
	assert.Equal(t, "before\ntoken is ***\n", string(r1.StdOut), "the directive line is removed")
	assert.Equal(t, "still ***\n", string(r2.StdErr))

	for _, f := range []string{r1.LogFile, r2.LogFile} {
		data, err := os.ReadFile(f)
		require.NoError(t, err)
		assertNoSecrets(t, data, token)
	}
}

func TestOSCommand_MaskedInProgressEvents(t *testing.T) {
	const secret = "progress-secret-9999"

	t.Setenv("PORCH_PROGRESS_SECRET", secret)

	rep := &recordingReporter{}
	cmd := shCmd("slow", "echo \"value $PORCH_PROGRESS_SECRET\"; sleep 1.5; echo \"$PORCH_PROGRESS_SECRET\" >&2; exit 1")
	cmd.SetProgressReporter(rep)

	res := cmd.Run(testCtx(t, RunOptions{MaskEnv: []string{"PORCH_PROGRESS_SECRET"}}))[0]
	assert.Equal(t, 1, res.ExitCode)

	events := rep.Events()
	require.NotEmpty(t, events)

	sawOutput := false

	for _, e := range events {
		assert.NotContains(t, e.Chunk, secret)
		assert.NotContains(t, e.Reason, secret)

		if e.Kind == progress.KindOutput && e.Chunk == "value ***\n" {
			sawOutput = true
		}
	}

	assert.True(t, sawOutput, "the masked output line is reported")
}

// TestOSCommand_OutputEvents checks that output is reported per stream as it is written, masked,
// and before the command's finished event, including a last line that does not end.
func TestOSCommand_OutputEvents(t *testing.T) {
	const secret = "output-secret-4242"

	t.Setenv("PORCH_OUTPUT_SECRET", secret)

	rep := &recordingReporter{}
	cmd := shCmd("talks", `echo "one $PORCH_OUTPUT_SECRET"; echo oops >&2; sleep 0.2; printf 'two'`)
	cmd.SetProgressReporter(rep)

	res := cmd.Run(testCtx(t, RunOptions{MaskEnv: []string{"PORCH_OUTPUT_SECRET"}}))[0]
	require.NoError(t, res.Error)

	events := rep.Events()
	require.NotEmpty(t, events)

	var stdout, stderr strings.Builder

	finished := -1

	for i, e := range events {
		assert.NotContains(t, e.Chunk, secret)

		switch e.Kind {
		case progress.KindOutput:
			assert.Equal(t, -1, finished, "output event %d after the finished event", i)
			assert.Equal(t, nodeIDOf(cmd), e.NodeID)
			assert.Equal(t, []string{"talks"}, e.LabelPath)

			if e.Stream == progress.Stderr {
				stderr.WriteString(e.Chunk)
			} else {
				stdout.WriteString(e.Chunk)
			}
		case progress.KindFinished:
			finished = i
		}
	}

	assert.Equal(t, len(events)-1, finished, "the finished event is the last one")
	assert.Equal(t, "one ***\ntwo", stdout.String())
	assert.Equal(t, "oops\n", stderr.String())
}

// TestOSCommand_NoOutputEventsWithoutReporter checks that a command without a reporter, which gets
// no output event sinks, still captures its output.
func TestOSCommand_NoOutputEventsWithoutReporter(t *testing.T) {
	cmd := shCmd("quiet", "echo hello")

	res := cmd.Run(testCtx(t, RunOptions{}))[0]
	require.NoError(t, res.Error)
	assert.Equal(t, "hello\n", string(res.StdOut))
}

func assertNoSecrets(t *testing.T, data []byte, secrets ...string) {
	t.Helper()

	for _, s := range secrets {
		assert.NotContains(t, string(data), s)
	}
}

func assertFileContent(t *testing.T, path, want string) {
	t.Helper()

	data, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, want, string(data))
}

func TestOSCommand_FailureDiagnosticInEvent(t *testing.T) {
	rep := &recordingReporter{}
	cmd := shCmd("fails", "echo 'missing file' >&2; echo more >&2; exit 1")
	cmd.SetProgressReporter(rep)

	cmd.Run(testCtx(t, RunOptions{}))

	events := rep.Events()
	require.NotEmpty(t, events)

	last := events[len(events)-1]
	assert.Equal(t, progress.KindFinished, last.Kind)
	assert.Equal(t, "missing file", last.Diagnostic)
}
