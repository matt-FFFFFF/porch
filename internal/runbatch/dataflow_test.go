// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

package runbatch

import (
	"bytes"
	"context"
	"os"
	"testing"
	"time"

	"github.com/matt-FFFFFF/porch/internal/expression"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseKeyValues(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		in      string
		want    map[string]string
		wantErr error
	}{
		{name: "empty", in: "", want: map[string]string{}},
		{name: "simple", in: "a=1\nb=two=2\n", want: map[string]string{"a": "1", "b": "two=2"}},
		{name: "empty value", in: "a=\n", want: map[string]string{"a": ""}},
		{name: "blank lines and crlf", in: "\r\na=1\r\n\nb=2\r\n", want: map[string]string{"a": "1", "b": "2"}},
		{name: "no trailing newline", in: "a=1", want: map[string]string{"a": "1"}},
		{name: "later wins", in: "a=1\na=2\n", want: map[string]string{"a": "2"}},
		{
			name: "heredoc",
			in:   "msg<<EOF\nline 1\nx=y\n\nline 3\nEOF\nb=2\n",
			want: map[string]string{"msg": "line 1\nx=y\n\nline 3", "b": "2"},
		},
		{name: "heredoc empty", in: "a<<E\nE\n", want: map[string]string{"a": ""}},
		{name: "heredoc unterminated", in: "a<<EOF\nvalue\n", wantErr: ErrDataFormat},
		{name: "heredoc empty delimiter", in: "a<<\nx\n", wantErr: ErrDataFormat},
		{name: "no separator", in: "just text\n", wantErr: ErrDataFormat},
		{name: "bad name", in: "1a=1\n", wantErr: ErrDataName},
		{name: "empty name", in: "=1\n", wantErr: ErrDataFormat},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			got, err := parseKeyValues([]byte(tc.in), envNameRe)
			if tc.wantErr != nil {
				require.ErrorIs(t, err, tc.wantErr)

				return
			}

			require.NoError(t, err)
			assert.Equal(t, tc.want, got)
		})
	}
}

func TestParseKeyValues_OutputNamesMayHaveHyphens(t *testing.T) {
	t.Parallel()

	got, err := parseKeyValues([]byte("my-output=1\n"), outputNameRe)
	require.NoError(t, err)
	assert.Equal(t, map[string]string{"my-output": "1"}, got)

	_, err = parseKeyValues([]byte("my-var=1\n"), envNameRe)
	require.ErrorIs(t, err, ErrDataName)
}

func TestParseExports(t *testing.T) {
	t.Parallel()

	e, outs, err := parseExports("build", []byte("v=1\n"), []byte("A=b\n"), []byte("/x\n\n/y\n"))
	require.NoError(t, err)
	assert.Equal(t, map[string]string{"v": "1"}, outs)
	assert.Equal(t, &Exports{
		Env:     map[string]string{"A": "b"},
		Path:    []string{"/x", "/y"},
		Outputs: map[string]map[string]string{"build": {"v": "1"}},
	}, e)

	e, outs, err = parseExports("", []byte("v=1\n"), nil, nil)
	require.NoError(t, err)
	assert.Nil(t, e, "outputs of a command without an id can't be referred to")
	assert.Equal(t, map[string]string{"v": "1"}, outs)

	for _, reserved := range []string{"PATH", "PORCH_OUTPUT", "PORCH_ENV", "PORCH_PATH"} {
		_, _, err = parseExports("", nil, []byte(reserved+"=x\n"), nil)
		require.ErrorIs(t, err, ErrDataName, reserved)
	}
}

func TestScopeWith(t *testing.T) {
	t.Parallel()

	s0 := &Scope{}
	s1 := s0.With(&Exports{
		Env:     map[string]string{"A": "1"},
		Path:    []string{"/a", "/b"},
		Outputs: map[string]map[string]string{"x": {"o": "1"}},
	})
	s2 := s1.With(&Exports{
		Env:     map[string]string{"A": "2", "B": "1"},
		Path:    []string{"/c"},
		Outputs: map[string]map[string]string{"x": {"p": "2"}},
	})

	assert.Empty(t, s0.Env, "a scope is never changed")
	assert.Equal(t, map[string]string{"A": "1"}, s1.Env, "a scope is never changed")
	assert.Equal(t, map[string]string{"A": "2", "B": "1"}, s2.Env)
	assert.Equal(t, []string{"/c", "/b", "/a"}, s2.Path, "the latest directory comes first")
	assert.Equal(t, map[string]string{"o": "1", "p": "2"}, s2.Outputs["x"])
	assert.Equal(t, map[string]string{"o": "1"}, s1.Outputs["x"])
	assert.Same(t, s2, s2.With(nil))
}

func TestMergeExports(t *testing.T) {
	t.Parallel()

	assert.Nil(t, mergeExports(nil, &Exports{}))

	got := mergeExports(
		&Exports{Env: map[string]string{"A": "1"}, Path: []string{"/a"}},
		nil,
		&Exports{
			Env:     map[string]string{"A": "2"},
			Path:    []string{"/b"},
			Outputs: map[string]map[string]string{"x": {"o": "1"}},
		},
	)
	assert.Equal(t, &Exports{
		Env:     map[string]string{"A": "2"},
		Path:    []string{"/a", "/b"},
		Outputs: map[string]map[string]string{"x": {"o": "1"}},
	}, got)
}

func TestBuildEnv(t *testing.T) {
	t.Parallel()

	got := buildEnv(
		[]string{"PATH=/usr/bin", "A=base", "B=base"},
		[]string{"/new2", "/new1"},
		map[string]string{"A": "scope"},
		map[string]string{"B": "cmd"},
	)
	sep := string(os.PathListSeparator)
	assert.Equal(t, []string{"PATH=/new2" + sep + "/new1" + sep + "/usr/bin", "A=scope", "B=cmd"}, got)
}

func TestBuildEnv_KeepsDriveDirectoryEntries(t *testing.T) {
	t.Parallel()

	got := buildEnv([]string{"=D:=D:\\sources", "A=1", "=", "NOEQUALS"}, nil, map[string]string{"B": "2"})
	assert.Equal(t, []string{"=D:=D:\\sources", "A=1", "B=2"}, got)
	assert.Equal(t, map[string]string{"=D:": "D:\\sources", "A": "1", "B": "2"}, envToMap(got))
}

func TestExprVars(t *testing.T) {
	t.Parallel()

	vars := map[string]string{"Path": "/bin", "lower": "x"}
	assert.Equal(t, vars, exprVars(vars, false))
	assert.Equal(t, map[string]string{"Path": "/bin", "PATH": "/bin", "lower": "x", "LOWER": "x"}, exprVars(vars, true))
}

func TestBoundedBuffer(t *testing.T) {
	t.Parallel()

	b := &boundedBuffer{limit: 4}
	n, err := b.Write([]byte("abc"))
	require.NoError(t, err)
	assert.Equal(t, 3, n)

	n, err = b.Write([]byte("def"))
	require.NoError(t, err)
	assert.Equal(t, 3, n, "a write never fails, so the pipe keeps draining")

	got, overflow := b.bytes()
	assert.True(t, overflow)
	assert.True(t, bytes.Equal([]byte("abcd"), got))
}

func setParents(parent Runnable, children []Runnable) {
	for _, c := range children {
		c.SetParent(parent)
	}
}

// ifCmd is a function command with an if expression.
func ifCmd(t *testing.T, tl *timeline, name, expr string, opts ...nodeOpt) *FunctionCommand {
	t.Helper()

	f := tl.node(name, 0, opts...)
	require.NoError(t, f.SetIf(expr))

	return f
}

func TestIf_SkippedWithReason(t *testing.T) {
	t.Parallel()

	tl := newTimeline()
	serial := &SerialBatch{BaseCommand: NewBaseCommand("serial", "", RunOnAlways, nil, nil)}
	serial.Commands = []Runnable{
		ifCmd(t, tl, "skipped", "env.PORCH_TEST_UNSET == 'yes'"),
		ifCmd(t, tl, "runs", "!exists('no-such-file')"),
		tl.node("after", 0),
	}

	for _, c := range serial.Commands {
		c.SetParent(serial)
	}

	res, events := runWithEvents(t, serial)

	require.Equal(t, ResultStatusSuccess, res[0].Status)

	skipped := resultByLabel(t, res[0].Children, "skipped")
	assert.Equal(t, ResultStatusSkipped, skipped.Status)
	require.ErrorIs(t, skipped.Error, ErrConditionFalse)
	assert.Contains(t, skipped.Error.Error(), "env.PORCH_TEST_UNSET == 'yes'")
	assert.False(t, tl.ran("skipped"))
	assert.True(t, tl.ran("runs"))
	assert.True(t, tl.ran("after"), "a command skipped by if does not skip the rest of the batch")

	// Events
	require.Equal(t, []string{"skipped"}, eventNames(events["serial/skipped"]))
	assert.Contains(t, events["serial/skipped"][0].Error, "evaluated to false")

	// JSON results
	var jr *JSONResult

	for _, c := range res.ToJSON().Results[0].Children {
		if c.Label == "skipped" {
			jr = c
		}
	}

	require.NotNil(t, jr)
	assert.Equal(t, "skipped", jr.Status)
	assert.Contains(t, jr.Error, "evaluated to false")

	// Tree text
	var buf bytes.Buffer
	require.NoError(t, res.WriteTextWithOptions(&buf, &OutputOptions{}))
	assert.Contains(t, buf.String(), "Reason:")
	assert.Contains(t, buf.String(), "evaluated to false")
}

func TestIf_EvalErrorFails(t *testing.T) {
	t.Parallel()

	tl := newTimeline()
	serial := &SerialBatch{BaseCommand: NewBaseCommand("serial", "", RunOnAlways, nil, nil)}
	serial.Commands = []Runnable{ifCmd(t, tl, "bad", "int(env.X) > 1")}
	serial.Commands[0].SetParent(serial)

	res := serial.Run(context.Background())
	assert.Equal(t, ResultStatusError, res[0].Children[0].Status)
	assert.False(t, tl.ran("bad"))
}

func TestIf_StatusFunctionsSeeTheWholeRun(t *testing.T) {
	t.Parallel()

	tl := newTimeline()

	failing := &SerialBatch{BaseCommand: NewBaseCommand("failing", "", RunOnAlways, nil, nil)}
	failing.Commands = []Runnable{tl.node("fails", 0, withErr(errGraphTestFailure))}

	cleanup := &SerialBatch{BaseCommand: NewBaseCommand("cleanup", "", RunOnAlways, nil, nil)}
	cleanup.Commands = []Runnable{
		ifCmd(t, tl, "on-failure", "failure()"),
		ifCmd(t, tl, "on-success", "success()"),
		ifCmd(t, tl, "always", "always()"),
	}

	top := &ParallelBatch{BaseCommand: NewBaseCommand("top", "", RunOnAlways, nil, nil)}
	top.Commands = []Runnable{failing}

	// The cleanup batch runs after the failing one, in a different batch.
	outer := &SerialBatch{BaseCommand: NewBaseCommand("outer", "", RunOnAlways, nil, nil)}
	outer.Commands = []Runnable{top, cleanup}

	for _, b := range []*SerialBatch{failing, cleanup} {
		for _, c := range b.Commands {
			c.SetParent(b)
		}
	}

	failing.SetParent(top)
	top.SetParent(outer)
	cleanup.SetParent(outer)

	// The cleanup batch would be skipped after the failure by runs_on_condition: success,
	// so run it on always.
	cleanup.RunsOnCondition = RunOnAlways

	outer.Run(context.Background())

	assert.True(t, tl.ran("on-failure"), "failure() sees a failure elsewhere in the run")
	assert.False(t, tl.ran("on-success"))
	assert.True(t, tl.ran("always"))
}

func TestIf_StatusFunctionReplacesRunsOnCondition(t *testing.T) {
	t.Parallel()

	tl := newTimeline()
	serial := &SerialBatch{BaseCommand: NewBaseCommand("serial", "", RunOnAlways, nil, nil)}
	serial.Commands = []Runnable{
		tl.node("fails", 0, withErr(errGraphTestFailure)),
		tl.node("default", 0),
		ifCmd(t, tl, "plain-if", "true"),
		ifCmd(t, tl, "cleanup", "failure()"),
	}

	for _, c := range serial.Commands {
		c.SetParent(serial)
	}

	serial.Run(context.Background())

	assert.False(t, tl.ran("default"))
	assert.True(t, tl.ran("cleanup"), "an if calling failure() replaces runs_on_condition: success")
	assert.False(t, tl.ran("plain-if"), "an if without a status function also needs runs_on_condition")
}

func TestIf_ParallelChildren(t *testing.T) {
	t.Parallel()

	tl := newTimeline()
	par := &ParallelBatch{BaseCommand: NewBaseCommand("par", "", RunOnAlways, nil, nil)}
	par.Commands = []Runnable{ifCmd(t, tl, "no", "false"), ifCmd(t, tl, "yes", "true")}

	for _, c := range par.Commands {
		c.SetParent(par)
	}

	res := par.Run(context.Background())
	assert.Equal(t, ResultStatusSuccess, res[0].Status)
	assert.Equal(t, ResultStatusSkipped, resultByLabel(t, res[0].Children, "no").Status)
	assert.True(t, tl.ran("yes"))
}

func TestIf_GraphDependentsOfSkipped(t *testing.T) {
	t.Parallel()

	tl := newTimeline()
	g := newGraph("g",
		ifCmd(t, tl, "a", "false"),
		tl.node("b", 0, withDeps("a")),
		ifCmd(t, tl, "c", "always()", withDeps("a")),
	)

	res := g.Run(context.Background())
	assert.Equal(t, ResultStatusSkipped, resultByLabel(t, res[0].Children, "b").Status,
		"dependents of a skipped command are skipped")
	assert.True(t, tl.ran("c"), "unless their if calls a status function")
}

func TestIf_EvalErrorUpdatesPreviousState(t *testing.T) {
	t.Parallel()

	tl := newTimeline()
	serial := &SerialBatch{BaseCommand: NewBaseCommand("serial", "", RunOnAlways, nil, nil)}
	serial.Commands = []Runnable{
		ifCmd(t, tl, "bad", "int(env.PORCH_TEST_UNSET) > 1"),
		tl.node("default", 0),
		tl.node("on-error", 0, withCondition(RunOnError)),
	}

	for _, c := range serial.Commands {
		c.SetParent(serial)
	}

	serial.Run(context.Background())

	assert.False(t, tl.ran("default"), "the failed if is the previous result")
	assert.True(t, tl.ran("on-error"))
}

func TestIf_ConditionEnvMatchesProcessEnv(t *testing.T) {
	t.Parallel()

	// B expands env.A against the inherited environment, as the process env does, never
	// against the command's own A, whatever the map iteration order.
	for range 20 {
		tl := newTimeline()
		f := ifCmd(t, tl, "c", "env.B == 'base' && env.A == 'own'")
		f.Env = map[string]string{"A": "own", "B": "${{ env.A }}"}

		serial := &SerialBatch{BaseCommand: NewBaseCommand("serial", "", RunOnAlways, nil, nil)}
		serial.Commands = []Runnable{f}
		f.SetParent(serial)

		ctx := withScope(context.Background(), &Scope{Env: map[string]string{"A": "base"}})
		serial.Run(ctx)

		require.True(t, tl.ran("c"))
	}
}

func TestIf_EnvInterpolationErrorFails(t *testing.T) {
	t.Parallel()

	tl := newTimeline()
	f := ifCmd(t, tl, "c", "env.X == '1'")
	f.Env = map[string]string{"X": "${{ int(env.PORCH_TEST_UNSET) }}"}

	serial := &SerialBatch{BaseCommand: NewBaseCommand("serial", "", RunOnAlways, nil, nil)}
	serial.Commands = []Runnable{f}
	f.SetParent(serial)

	res := serial.Run(context.Background())
	assert.Equal(t, ResultStatusError, res[0].Children[0].Status)
	require.ErrorIs(t, res[0].Children[0].Error, ErrInterpolate)
}

func TestIf_EvalErrorTriggersFailFast(t *testing.T) {
	t.Parallel()

	failFast := true

	t.Run("parallel", func(t *testing.T) {
		t.Parallel()

		tl := newTimeline()
		par := &ParallelBatch{BaseCommand: NewBaseCommand("par", "", RunOnAlways, nil, nil), FailFast: &failFast}
		par.Commands = []Runnable{ifCmd(t, tl, "bad", "int(env.PORCH_TEST_UNSET) > 1"), tl.node("slow", 5*time.Second)}
		setParents(par, par.Commands)

		start := time.Now()
		res := par.Run(context.Background())

		assert.Less(t, time.Since(start), 4*time.Second)
		assert.Equal(t, ResultStatusCancelled, resultByLabel(t, res[0].Children, "slow").Status)
	})

	t.Run("graph", func(t *testing.T) {
		t.Parallel()

		tl := newTimeline()
		g := newGraph("g", ifCmd(t, tl, "bad", "int(env.PORCH_TEST_UNSET) > 1"), tl.node("slow", 5*time.Second))
		g.FailFast = &failFast

		start := time.Now()
		res := g.Run(context.Background())

		assert.Less(t, time.Since(start), 4*time.Second)
		assert.Equal(t, ResultStatusCancelled, resultByLabel(t, res[0].Children, "slow").Status)
	})
}

func TestIf_MasksSecretsInReasonsAndErrors(t *testing.T) {
	t.Parallel()

	ctx := WithRunOptions(context.Background(), RunOptions{MaskEnv: []string{"PORCH_TEST_SECRET"}})

	run := func(t *testing.T, expr string, env map[string]string) *Result {
		t.Helper()

		tl := newTimeline()
		f := ifCmd(t, tl, "c", expr)
		f.Env = env

		serial := &SerialBatch{BaseCommand: NewBaseCommand("serial", "", RunOnAlways, nil, nil)}
		serial.Commands = []Runnable{f}
		f.SetParent(serial)

		return serial.Run(ctx)[0].Children[0]
	}

	secret := map[string]string{"PORCH_TEST_SECRET": "the-secret"}

	r := run(t, "int(env.PORCH_TEST_SECRET) > 1", secret)
	assert.Equal(t, ResultStatusError, r.Status)
	assert.NotContains(t, r.Error.Error(), "the-secret")
	require.ErrorIs(t, r.Error, expression.ErrEval, "the error chain is kept")

	r = run(t, "env.PORCH_TEST_SECRET == 'the-secret' && false", secret)
	assert.Equal(t, ResultStatusSkipped, r.Status)
	assert.NotContains(t, r.Error.Error(), "the-secret")

	r = run(t, "true", map[string]string{"PORCH_TEST_SECRET": "the-secret", "X": "${{ int(env.PORCH_TEST_SECRET) }}"})
	assert.Equal(t, ResultStatusError, r.Status)
	assert.NotContains(t, r.Error.Error(), "the-secret")
	require.ErrorIs(t, r.Error, ErrInterpolate)
}

func TestExpandCommandEnv_MasksValuesExpandedBeforeAnError(t *testing.T) {
	t.Parallel()

	ctx := WithRunOptions(context.Background(), RunOptions{MaskEnv: []string{"PORCH_TEST_SECRET"}})
	ctx = withScope(ctx, &Scope{Outputs: map[string]map[string]string{"p": {"token": "the-secret"}}})

	// PORCH_TEST_SECRET sorts before Z, so it is expanded before Z fails.
	_, _, err := expandCommandEnv(ctx, map[string]string{
		"PORCH_TEST_SECRET": "${{ commands.p.outputs.token }}",
		"Z":                 "${{ int('the-secret') }}",
	})
	require.ErrorIs(t, err, ErrInterpolate)
	assert.NotContains(t, err.Error(), "the-secret")
}

func TestIf_SeesProcessPath(t *testing.T) {
	t.Parallel()

	sep := string(os.PathListSeparator)
	tl := newTimeline()
	f := ifCmd(t, tl, "c", "env.PATH == '/tools"+sep+"/usr/bin'")
	f.Env = map[string]string{"PATH": "/usr/bin"}

	serial := &SerialBatch{BaseCommand: NewBaseCommand("serial", "", RunOnAlways, nil, nil)}
	serial.Commands = []Runnable{f}
	f.SetParent(serial)

	serial.Run(withScope(context.Background(), &Scope{Path: []string{"/tools"}}))
	assert.True(t, tl.ran("c"), "PATH entries from earlier commands go in front of the command's own PATH")
}

func TestIf_GraphChecksConditionAfterTakingSlot(t *testing.T) {
	t.Parallel()

	for range 10 {
		tl := newTimeline()
		g := newGraph("g",
			tl.node("a", 50*time.Millisecond, withErr(errGraphTestFailure)),
			ifCmd(t, tl, "b", "success()"),
		)
		g.MaxParallel = 1

		g.Run(context.Background())

		// With one slot, b either ran before a started, or saw a's failure and was skipped.
		if tl.ran("b") {
			_, bEnd := tl.times("b")
			aStart, _ := tl.times("a")
			assert.False(t, bEnd.After(aStart), "b ran after a failed")
		}
	}
}

func TestTopoOrderAndAncestors(t *testing.T) {
	t.Parallel()

	// 0 depends on 1, 2 depends on 0, 3 is independent.
	deps := [][]int{{1}, nil, {0}, nil}
	order := topoOrder(deps)
	assert.Equal(t, []int{1, 0, 2, 3}, order)
	assert.Equal(t, [][]int{{1}, {}, {1, 0}, {}}, ancestorsOf(deps, order))
}

func TestCloneKeepsIf(t *testing.T) {
	t.Parallel()

	tl := newTimeline()
	f := ifCmd(t, tl, "a", "false")
	c, ok := cloneRunnable(f).(*FunctionCommand)
	require.True(t, ok)
	require.NotNil(t, c.GetIf())
	assert.Equal(t, "false", c.GetIf().String())
}
