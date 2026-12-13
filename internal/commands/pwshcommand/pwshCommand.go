// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

package pwshcommand

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"runtime"

	"github.com/matt-FFFFFF/porch/internal/ctxlog"
	"github.com/matt-FFFFFF/porch/internal/runbatch"
)

const (
	// goOSWindows is the constant for Windows operating system.
	goOSWindows       = "windows"
	pwshExecName      = "pwsh"
	tempScriptPattern = "script-*.ps1"
)

var (
	// 	ErrCannotFindPwsh is returned when the pwsh executable cannot be found in the system PATH.
	ErrCannotFindPwsh = errors.New("cannot find pwsh executable in PATH")
	// ErrBothScriptAndScriptFileSpecified is returned when both Script and
	// ScriptFile are specified in the command definition.
	ErrBothScriptAndScriptFileSpecified = errors.New("cannot specify both script and scriptFile in the same command")
	// ErrCannotCreateTempFile is returned when a temporary file cannot be created for the script.
	ErrCannotCreateTempFile = errors.New("cannot create temporary file for script")
	// ErrCannotWriteTempFile is returned when the script cannot be written to the temporary file.
	ErrCannotWriteTempFile = errors.New("cannot write script to temporary file")
)

// New creates a new runbatch.OSCommand for PowerShell scripts.
func New(_ context.Context,
	base *runbatch.BaseCommand,
	script, scriptFile string,
	successExitCodes, skipExitCodes []int,
) (runbatch.Runnable, error) {
	// Check for conflicting script definitions first
	if script != "" && scriptFile != "" {
		return nil, ErrBothScriptAndScriptFileSpecified
	}

	execName := pwshExecName
	if runtime.GOOS == goOSWindows {
		execName = pwshExecName + ".exe" // On Windows, pwsh is typically pwsh.exe
	}

	execPath, err := exec.LookPath(execName)
	if err != nil && !errors.Is(err, exec.ErrDot) {
		return nil, errors.Join(ErrCannotFindPwsh, err)
	}

	cmd := &runbatch.OSCommand{
		BaseCommand:      base,
		Path:             execPath,
		Args:             nil, // Arguments will be set below
		SuccessExitCodes: successExitCodes,
		SkipExitCodes:    skipExitCodes,
	}

	cmd.Args = []string{
		"-NonInteractive",
		"-NoProfile",
		"-ExecutionPolicy",
		"Bypass", // Bypass execution policy for the script, Windows only
		"-File",
	}

	if script == "" {
		cmd.Args = append(cmd.Args, scriptFile)

		return cmd, nil
	}

	// An inline script is written to a temporary file when the command runs, not here, so
	// building a config has no side effects. Each run (including each foreach clone) gets its
	// own file, which is removed when that run ends, whatever the outcome.
	cmd.SetPrepare(func(ctx context.Context) ([]string, func(), error) {
		path, err := writeTempScript(script)
		if err != nil {
			return nil, nil, err
		}

		cleanup := func() {
			ctxlog.Logger(ctx).Debug("cleaning up temporary script file", "file", path)
			os.Remove(path) //nolint:errcheck
		}

		return []string{path}, cleanup, nil
	})

	return cmd, nil
}

// writeTempScript writes script to a new temporary file and returns its path.
// The file is removed again if it cannot be written in full.
func writeTempScript(script string) (string, error) {
	tmpFile, err := os.CreateTemp("", tempScriptPattern)
	if err != nil {
		return "", errors.Join(ErrCannotCreateTempFile, err)
	}

	path := tmpFile.Name()

	_, err = tmpFile.WriteString(script)
	if closeErr := tmpFile.Close(); err == nil {
		err = closeErr
	}

	if err != nil {
		os.Remove(path) //nolint:errcheck

		return "", errors.Join(ErrCannotWriteTempFile, err)
	}

	return path, nil
}
