// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

//go:build !windows

package runbatch

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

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
	a.SetParent(parent)

	b := shCmd("unit/tests", "echo b")
	b.SetParent(parent)

	ra := a.Run(ctx)[0]
	rb := b.Run(ctx)[0]

	assert.Equal(t, filepath.Join(dir, "Build___Test", "unit_tests.log"), ra.LogFile)
	assert.Equal(t, filepath.Join(dir, "Build___Test", "unit_tests-2.log"), rb.LogFile)
	assertFileContent(t, ra.LogFile, "a\n")
	assertFileContent(t, rb.LogFile, "b\n")
}

func TestSanitiseLogSegment(t *testing.T) {
	assert.Equal(t, "Command", sanitiseLogSegment(""))
	assert.Equal(t, "Command", sanitiseLogSegment(".."))
	assert.Equal(t, "a_b_c", sanitiseLogSegment("a/b\\c"))
	assert.Equal(t, "v1.2-x_y", sanitiseLogSegment("v1.2-x_y"))
	assert.Len(t, sanitiseLogSegment(strings.Repeat("x", 500)), maxLogSegment)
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
	assert.Contains(t, string(logData), "a *** b")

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
		for _, s := range []string{e.Message, e.Data.OutputLine, e.Data.ProgressMessage} {
			assert.NotContains(t, s, secret)
		}

		if e.Data.OutputLine == "value ***" {
			sawOutput = true
		}
	}

	assert.True(t, sawOutput, "the masked output line is reported")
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
