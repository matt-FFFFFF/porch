// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

package expression

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCompileAndEval(t *testing.T) {
	env := Env{
		Vars:    map[string]string{"X": "true"},
		Outputs: map[string]map[string]string{"build": {"version": "1.2.3"}},
		Exists:  func(p string) bool { return p == "go.mod" },
		Failure: func() bool { return true },
	}

	tests := []struct {
		name   string
		src    string
		want   bool
		status bool
	}{
		{name: "env equal", src: "env.X == 'true'", want: true},
		{name: "env unset", src: "env.MISSING == 'true'", want: false},
		{name: "env unset is empty", src: "env.MISSING == ''", want: true},
		{name: "exists and env", src: "env.X == 'true' && exists('go.mod')", want: true},
		{name: "exists false", src: "exists('nope')", want: false},
		{name: "output", src: "commands.build.outputs.version == '1.2.3'", want: true},
		{name: "unknown output", src: "commands.build.outputs.nope == ''", want: true},
		{name: "unknown command", src: "commands.nope.outputs.x == ''", want: true},
		{name: "placeholder form", src: "${{ env.X == 'true' }}", want: true},
		{name: "failure", src: "failure()", want: true, status: true},
		{name: "success", src: "success()", want: false, status: true},
		{name: "always", src: "always()", want: true, status: true},
		{name: "cancelled or env", src: "cancelled() || env.X == 'true'", want: true, status: true},
		{name: "status call not folded away", src: "true || failure()", want: true, status: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			p, err := Compile(tc.src)
			require.NoError(t, err)
			assert.Equal(t, tc.status, p.UsesStatusFunc())

			got, err := p.Eval(env)
			require.NoError(t, err)
			assert.Equal(t, tc.want, got)
		})
	}
}

func TestCompileErrors(t *testing.T) {
	for _, src := range []string{"env.X ==", "'a'", "nosuchfunc()", "exists(1)"} {
		t.Run(src, func(t *testing.T) {
			_, err := Compile(src)
			require.ErrorIs(t, err, ErrCompile)
		})
	}
}

func TestInterpolate(t *testing.T) {
	env := Env{
		Vars:    map[string]string{"A": "a"},
		Outputs: map[string]map[string]string{"b": {"v": "1"}},
	}

	tests := []struct {
		in, want string
		wantErr  error
	}{
		{in: "plain", want: "plain"},
		{in: "${{ env.A }}", want: "a"},
		{in: "x-${{ env.A }}-${{commands.b.outputs.v}}-y", want: "x-a-1-y"},
		{in: "${{ env.NONE }}", want: ""},
		{in: "${{ commands.none.outputs.v }}", want: ""},
		{in: "${{ env.A + '}}' }}", want: "a}}"},
		{in: "${{ env.A + \"}}\" }}", want: "a}}"},
		{in: "${{ {'k': 'v'}.k }}-x", want: "v-x"},
		{in: "${{ 'it\\'s' }}", want: "it's"},
		{in: "${{ `C:\\` }}", want: "C:\\"},
		{in: "${{ env.A", wantErr: ErrUnterminated},
		{in: "${{ env.A + '}}", wantErr: ErrUnterminated},
		{in: "${{ env.A == }}", wantErr: ErrCompile},
	}

	for _, tc := range tests {
		t.Run(tc.in, func(t *testing.T) {
			got, err := Interpolate(tc.in, env)
			if tc.wantErr != nil {
				require.ErrorIs(t, err, tc.wantErr)
				require.ErrorIs(t, CheckPlaceholders(tc.in), tc.wantErr)

				return
			}

			require.NoError(t, err)
			require.NoError(t, CheckPlaceholders(tc.in))
			assert.Equal(t, tc.want, got)
		})
	}
}
