// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

package runbatch

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"regexp"
	"runtime"
	"slices"
	"strings"

	"github.com/matt-FFFFFF/porch/internal/expression"
)

// The environment variables that name where a command writes its outputs, exported environment
// variables and PATH entries, as GITHUB_OUTPUT, GITHUB_ENV and GITHUB_PATH do in GitHub Actions.
const (
	EnvPorchOutput = "PORCH_OUTPUT"
	EnvPorchEnv    = "PORCH_ENV"
	EnvPorchPath   = "PORCH_PATH"
	envPath        = "PATH"
)

// maxDataBytes is the most porch keeps of what a command writes to each of PORCH_OUTPUT,
// PORCH_ENV and PORCH_PATH. A command that writes more fails.
const maxDataBytes = 1024 * 1024

var (
	// ErrDataTooLarge is returned when a command writes more than maxDataBytes to one of
	// PORCH_OUTPUT, PORCH_ENV or PORCH_PATH.
	ErrDataTooLarge = fmt.Errorf("more than %d bytes written", maxDataBytes)
	// ErrDataFormat is returned when what a command wrote to PORCH_OUTPUT or PORCH_ENV is malformed.
	ErrDataFormat = errors.New("invalid format")
	// ErrDataName is returned when an output or environment variable name is not allowed.
	ErrDataName = errors.New("invalid name")
	// ErrInterpolate is returned when a placeholder in an env value cannot be expanded.
	ErrInterpolate = errors.New("could not expand env value")
)

var (
	envNameRe    = regexp.MustCompile("^[A-Za-z_][A-Za-z0-9_]*$")
	outputNameRe = regexp.MustCompile("^[A-Za-z_][A-Za-z0-9_-]*$")
)

// reservedEnvNames may not be set through PORCH_ENV.
var reservedEnvNames = []string{EnvPorchOutput, EnvPorchEnv, EnvPorchPath, envPath}

// Exports holds what one command, or all the commands in a batch, passed on to the commands
// that run after it.
type Exports struct {
	// Env holds the environment variables exported through PORCH_ENV.
	Env map[string]string
	// Path holds the directories added through PORCH_PATH, in the order they were written.
	Path []string
	// Outputs holds the outputs set through PORCH_OUTPUT, by command id and output name.
	Outputs map[string]map[string]string
}

// empty reports whether e exports nothing.
func (e *Exports) empty() bool {
	return e == nil || (len(e.Env) == 0 && len(e.Path) == 0 && len(e.Outputs) == 0)
}

// mergeExports combines exports in order: a later value replaces an earlier one with the same name.
// It returns nil when there is nothing to export.
func mergeExports(all ...*Exports) *Exports {
	out := &Exports{}

	for _, e := range all {
		if e.empty() {
			continue
		}

		for k, v := range e.Env {
			if out.Env == nil {
				out.Env = map[string]string{}
			}

			setEnvName(out.Env, k, v)
		}

		out.Path = append(out.Path, e.Path...)

		for id, outs := range e.Outputs {
			if out.Outputs == nil {
				out.Outputs = map[string]map[string]string{}
			}

			if out.Outputs[id] == nil {
				out.Outputs[id] = map[string]string{}
			}

			maps.Copy(out.Outputs[id], outs)
		}
	}

	if out.empty() {
		return nil
	}

	return out
}

// Scope holds what a command can see of the commands that finished before it started.
// A Scope is never changed once made, so it can be shared between goroutines.
type Scope struct {
	// Env holds the environment variables exported so far.
	Env map[string]string
	// Path holds the directories added so far, the most recent first.
	Path []string
	// Outputs holds the outputs set so far, by command id and output name.
	Outputs map[string]map[string]string
}

// With returns a new scope with the exports applied on top of s.
func (s *Scope) With(e *Exports) *Scope {
	if s == nil {
		s = &Scope{}
	}

	if e.empty() {
		return s
	}

	n := &Scope{
		Env:     maps.Clone(s.Env),
		Outputs: maps.Clone(s.Outputs),
	}

	for k, v := range e.Env {
		if n.Env == nil {
			n.Env = map[string]string{}
		}

		setEnvName(n.Env, k, v)
	}

	// Each directory written is put in front of those before it, as GITHUB_PATH does.
	added := slices.Clone(e.Path)
	slices.Reverse(added)
	n.Path = slices.Concat(added, s.Path)

	for id, outs := range e.Outputs {
		if n.Outputs == nil {
			n.Outputs = map[string]map[string]string{}
		}

		merged := maps.Clone(n.Outputs[id])
		if merged == nil {
			merged = map[string]string{}
		}

		maps.Copy(merged, outs)
		n.Outputs[id] = merged
	}

	return n
}

type scopeKey struct{}

// withScope returns a context carrying the scope.
func withScope(ctx context.Context, s *Scope) context.Context {
	return context.WithValue(ctx, scopeKey{}, s)
}

// scopeFrom returns the scope carried by the context, or an empty one.
func scopeFrom(ctx context.Context) *Scope {
	if s, ok := ctx.Value(scopeKey{}).(*Scope); ok && s != nil {
		return s
	}

	return &Scope{}
}

// exportsOf returns the exports of the first result, if any.
func exportsOf(r Results) *Exports {
	if len(r) == 0 {
		return nil
	}

	return r[0].exports
}

// mergeChildExports merges the exports of each child's result, in definition order.
func mergeChildExports(childResults []Results) *Exports {
	all := make([]*Exports, len(childResults))
	for i, r := range childResults {
		all[i] = exportsOf(r)
	}

	return mergeExports(all...)
}

// setEnvName sets m[k] = v, replacing a key that names the same variable (case-insensitively on Windows).
func setEnvName(m map[string]string, k, v string) {
	if runtime.GOOS == goosWindows {
		for existing := range m {
			if existing != k && envNameEqual(existing, k) {
				delete(m, existing)
			}
		}
	}

	m[k] = v
}

// parseKeyValues parses what a command wrote to PORCH_OUTPUT or PORCH_ENV: one name=value per line,
// or name<<DELIMITER followed by the value's lines and a line holding only DELIMITER.
func parseKeyValues(data []byte, validName *regexp.Regexp) (map[string]string, error) {
	out := map[string]string{}

	// Some writers, such as Windows PowerShell, start a file with a UTF-8 byte order mark.
	data = bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))

	sc := bufio.NewScanner(bytes.NewReader(data))
	sc.Buffer(make([]byte, 0, 64*1024), maxDataBytes+1) //nolint:mnd

	line := 0

	next := func() (string, bool) {
		if !sc.Scan() {
			return "", false
		}

		line++

		return strings.TrimSuffix(sc.Text(), "\r"), true
	}

	for {
		l, ok := next()
		if !ok {
			break
		}

		if strings.TrimSpace(l) == "" {
			continue
		}

		eq := strings.Index(l, "=")
		hd := strings.Index(l, "<<")

		switch {
		case hd > 0 && (eq < 0 || hd < eq):
			name, delim := l[:hd], l[hd+2:]
			if delim == "" {
				return nil, fmt.Errorf("%w: line %d: empty delimiter after %q", ErrDataFormat, line, name+"<<")
			}

			if err := checkName(name, validName, line); err != nil {
				return nil, err
			}

			start := line

			var (
				lines  []string
				closed bool
			)

			for {
				v, ok := next()
				if !ok {
					break
				}

				if v == delim {
					closed = true

					break
				}

				lines = append(lines, v)
			}

			if !closed {
				return nil, fmt.Errorf("%w: line %d: no closing delimiter %q for %q", ErrDataFormat, start, delim, name)
			}

			out[name] = strings.Join(lines, "\n")
		case eq > 0:
			name := l[:eq]
			if err := checkName(name, validName, line); err != nil {
				return nil, err
			}

			out[name] = l[eq+1:]
		default:
			return nil, fmt.Errorf("%w: line %d: expected name=value or name<<DELIMITER", ErrDataFormat, line)
		}
	}

	if err := sc.Err(); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrDataFormat, err)
	}

	return out, nil
}

func checkName(name string, validName *regexp.Regexp, line int) error {
	if !validName.MatchString(name) {
		return fmt.Errorf("%w: line %d: %q", ErrDataName, line, name)
	}

	return nil
}

// parsePaths parses what a command wrote to PORCH_PATH: one directory per line.
func parsePaths(data []byte) []string {
	var out []string

	for l := range strings.Lines(string(data)) {
		l = strings.TrimRight(l, "\r\n")
		if strings.TrimSpace(l) != "" {
			out = append(out, l)
		}
	}

	return out
}

// parseExports turns what a command wrote into exports. Outputs are kept under id, and dropped
// when id is empty since no other command could refer to them; they are still returned.
func parseExports(id string, output, env, path []byte) (*Exports, map[string]string, error) {
	outs, err := parseKeyValues(output, outputNameRe)
	if err != nil {
		return nil, nil, fmt.Errorf("%s: %w", EnvPorchOutput, err)
	}

	envs, err := parseKeyValues(env, envNameRe)
	if err != nil {
		return nil, nil, fmt.Errorf("%s: %w", EnvPorchEnv, err)
	}

	for k := range envs {
		for _, r := range reservedEnvNames {
			if envNameEqual(k, r) {
				return nil, nil, fmt.Errorf("%s: %w: %q may not be set, use %s to add to PATH",
					EnvPorchEnv, ErrDataName, k, EnvPorchPath)
			}
		}
	}

	e := &Exports{Path: parsePaths(path)}

	if len(envs) > 0 {
		e.Env = envs
	}

	if id != "" && len(outs) > 0 {
		e.Outputs = map[string]map[string]string{id: outs}
	}

	if len(outs) == 0 {
		outs = nil
	}

	if e.empty() {
		e = nil
	}

	return e, outs, nil
}

// buildEnv returns the environment for a process: base (KEY=VALUE entries), with each layer
// applied in order, and the extra directories put at the front of PATH.
func buildEnv(base []string, prependPath []string, layers ...map[string]string) []string {
	type kv struct{ k, v string }

	var entries []kv

	index := map[string]int{}

	norm := func(k string) string {
		if runtime.GOOS == goosWindows {
			return strings.ToUpper(k)
		}

		return k
	}

	set := func(k, v string) {
		if i, ok := index[norm(k)]; ok {
			entries[i].v = v

			return
		}

		index[norm(k)] = len(entries)
		entries = append(entries, kv{k, v})
	}

	for _, e := range base {
		k, v, ok := splitEnvEntry(e)
		if !ok {
			continue
		}

		set(k, v)
	}

	for _, layer := range layers {
		for _, k := range slices.Sorted(maps.Keys(layer)) {
			set(k, layer[k])
		}
	}

	if len(prependPath) > 0 {
		sep := string(os.PathListSeparator)
		existing := ""

		if i, ok := index[norm(envPath)]; ok {
			existing = entries[i].v
		}

		p := strings.Join(prependPath, sep)
		if existing != "" {
			p += sep + existing
		}

		set(envPath, p)
	}

	out := make([]string, len(entries))
	for i, e := range entries {
		out[i] = e.k + "=" + e.v
	}

	return out
}

// expandCommandEnv expands the placeholders in a command's env values against the environment it
// inherits (porch's own and what earlier commands exported), in a fixed order. It returns the
// expanded values and the environment the command's process gets, with PATH entries from earlier
// commands in front. The values of masked variables are registered before anything can show them,
// and a returned error is masked.
func expandCommandEnv(ctx context.Context, env map[string]string) (map[string]string, []string, error) {
	opts := runOptionsFrom(ctx)
	opts.maskEnv(env)

	scope := scopeFrom(ctx)
	inherited := expression.Env{
		Vars:    exprVars(envToMap(buildEnv(os.Environ(), scope.Path, scope.Env)), runtime.GOOS == goosWindows),
		Outputs: scope.Outputs,
	}
	expanded := make(map[string]string, len(env))

	for _, k := range slices.Sorted(maps.Keys(env)) {
		v, err := expression.Interpolate(env[k], inherited)
		if err != nil {
			// Register what was expanded so far first: the error may show one of those values.
			opts.maskEnv(expanded)

			return nil, nil, maskError(opts, fmt.Errorf("%w %s: %w", ErrInterpolate, k, err))
		}

		expanded[k] = v
	}

	opts.maskEnv(expanded)

	return expanded, buildEnv(os.Environ(), scope.Path, scope.Env, expanded), nil
}

// maskedError is an error whose message has had masked values replaced. It keeps the original
// error in its chain, so errors.Is still matches.
type maskedError struct {
	err error
	msg string
}

// Error implements the error interface.
func (e *maskedError) Error() string { return e.msg }

// Unwrap returns the original error.
func (e *maskedError) Unwrap() error { return e.err }

// maskError returns err with the masked values in its message replaced.
func maskError(opts *RunOptions, err error) error {
	if err == nil {
		return nil
	}

	msg := opts.Masks.Mask(err.Error())
	if msg == err.Error() {
		return err
	}

	return &maskedError{err: err, msg: msg}
}

// exprVars returns the environment variables as expressions see them. Variable names are not case
// sensitive on Windows, where PATH is usually spelt Path, so there each variable can also be read
// by its upper-case name, such as env.PATH.
func exprVars(vars map[string]string, windows bool) map[string]string {
	if !windows {
		return vars
	}

	out := maps.Clone(vars)
	for k, v := range vars {
		if _, ok := out[strings.ToUpper(k)]; !ok {
			out[strings.ToUpper(k)] = v
		}
	}

	return out
}

// splitEnvEntry splits a KEY=VALUE environment entry. A key may start with "=": Windows keeps the
// working directory of each drive in entries such as "=D:=D:\\sources", which must be passed on.
func splitEnvEntry(e string) (string, string, bool) {
	i := strings.Index(e[min(1, len(e)):], "=")
	if i < 0 {
		return "", "", false
	}

	i += min(1, len(e))

	return e[:i], e[i+1:], true
}

// envToMap turns KEY=VALUE entries into a map; later entries win.
func envToMap(env []string) map[string]string {
	m := make(map[string]string, len(env))

	for _, e := range env {
		if k, v, ok := splitEnvEntry(e); ok {
			m[k] = v
		}
	}

	return m
}
