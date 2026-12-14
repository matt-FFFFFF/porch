// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

package runbatch

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
)

const (
	logFileExt      = ".log"
	logDirPerm      = 0o755
	logFilePerm     = 0o644
	maxLogSegment   = 100
	emptyLogSegment = "Command"
)

// ErrLogFile is returned when a command's log file cannot be created.
var ErrLogFile = errors.New("could not create log file")

// logPathClaims records the log files already used in a run, so that commands with the same
// label path (parallel siblings, foreach iterations) do not overwrite each other's logs.
type logPathClaims struct {
	mu    sync.Mutex
	paths map[string]struct{}
}

func newLogPathClaims() *logPathClaims {
	return &logPathClaims{paths: make(map[string]struct{})}
}

// claim returns path, or path with -2, -3... before the extension if it is already taken.
// Paths are compared as absolute paths, so a relative and an absolute path to the same file clash,
// and without regard to case, since the file system may not distinguish case (macOS, Windows).
func (l *logPathClaims) claim(path string) string {
	l.mu.Lock()
	defer l.mu.Unlock()

	ext := filepath.Ext(path)
	stem := strings.TrimSuffix(path, ext)

	candidate := path
	for i := 2; ; i++ {
		key, err := filepath.Abs(candidate)
		if err != nil {
			key = candidate
		}

		key = strings.ToLower(key)

		if _, taken := l.paths[key]; !taken {
			l.paths[key] = struct{}{}

			return candidate
		}

		candidate = fmt.Sprintf("%s-%d%s", stem, i, ext)
	}
}

// logFilePath returns the path of the log file for c, or "" if its output is not logged.
// An output_file set on the command wins; a relative one is resolved against the log directory
// when there is one, otherwise against porch's working directory. Without output_file, the
// path is the command's label path under the log directory.
func logFilePath(c *OSCommand, o *RunOptions) string {
	return logFilePathFor(c, c.OutputFile, o)
}

// logFilePathFor returns the log file path for the runnable r with the given output_file, see logFilePath.
func logFilePathFor(c Runnable, outputFile string, o *RunOptions) string {
	switch {
	case outputFile != "":
		p := outputFile
		if !filepath.IsAbs(p) && o.LogDir != "" {
			p = filepath.Join(o.LogDir, p)
		}

		return o.logPaths.claim(filepath.Clean(p))
	case o.LogDir != "":
		segs := labelSegments(c)
		segs[len(segs)-1] += logFileExt

		return o.logPaths.claim(filepath.Join(append([]string{o.LogDir}, segs...)...))
	default:
		return ""
	}
}

// labelSegments returns the sanitised labels from the root runnable down to r.
func labelSegments(r Runnable) []string {
	var segs []string

	for cur := r; cur != nil; cur = cur.GetParent() {
		segs = append(segs, sanitiseLogSegment(cur.GetLabel()))
	}

	slices.Reverse(segs)

	// Log files end in .log, so a directory never does; otherwise a batch labelled "x.log"
	// would need a directory where a sibling command labelled "x" has its log file.
	for i := range len(segs) - 1 {
		if strings.HasSuffix(strings.ToLower(segs[i]), logFileExt) {
			segs[i] += "_"
		}
	}

	return segs
}

// sanitiseLogSegment makes a label safe to use as one path segment on every platform.
func sanitiseLogSegment(s string) string {
	var sb strings.Builder

	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_', r == '.':
			sb.WriteRune(r)
		default:
			sb.WriteRune('_')
		}
	}

	out := strings.Trim(sb.String(), ".")
	if len(out) > maxLogSegment {
		out = out[:maxLogSegment]
	}

	if out == "" {
		return emptyLogSegment
	}

	if isReservedWindowsName(out) {
		return "_" + out
	}

	return out
}

// isReservedWindowsName reports whether Windows treats a file named s as a device,
// whatever its extension: CON, PRN, AUX, NUL, COM0-9 and LPT0-9, in any case.
func isReservedWindowsName(s string) bool {
	base, _, _ := strings.Cut(strings.ToUpper(s), ".")

	switch base {
	case "CON", "PRN", "AUX", "NUL":
		return true
	}

	return len(base) == 4 && (strings.HasPrefix(base, "COM") || strings.HasPrefix(base, "LPT")) &&
		base[3] >= '0' && base[3] <= '9'
}

// createLogFile creates (or truncates) the log file at path, creating its directory.
// Errors name the file as mask returns it, since the path may contain a masked value.
func createLogFile(path string, mask func(string) string) (*os.File, error) {
	if err := os.MkdirAll(filepath.Dir(path), logDirPerm); err != nil {
		return nil, fmt.Errorf("%w %s: %s", ErrLogFile, mask(path), mask(err.Error()))
	}

	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, logFilePerm)
	if err != nil {
		return nil, fmt.Errorf("%w %s: %s", ErrLogFile, mask(path), mask(err.Error()))
	}

	return f, nil
}
