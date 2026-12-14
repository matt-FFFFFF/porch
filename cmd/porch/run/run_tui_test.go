// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

package run

import (
	"bytes"
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/urfave/cli/v3"
)

//nolint:paralleltest // t.Setenv.
func TestWantTUI(t *testing.T) {
	for _, tc := range []struct {
		name     string
		args     []string
		ci       string
		toStdout bool
		want     bool
	}{
		{name: "auto, not a terminal", want: false},
		{name: "forced", args: []string{"--tui"}, want: true},
		{name: "forced in CI", args: []string{"--tui"}, ci: "true", want: true},
		{name: "off", args: []string{"--no-tui"}, want: false},
		{name: "--tui=false", args: []string{"--tui=false"}, ci: "", want: false},
		{name: "auto in CI", ci: "1", want: false},
		{name: "auto with events on stdout", toStdout: true, want: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("CI", tc.ci)

			var got bool

			cmd := &cli.Command{
				Name:   "run",
				Writer: new(bytes.Buffer),
				Flags: []cli.Flag{
					&cli.BoolFlag{Name: tuiFlag},
					&cli.BoolFlag{Name: noTUIFlag},
				},
				Action: func(_ context.Context, cmd *cli.Command) error {
					got = wantTUI(cmd, tc.toStdout)

					return nil
				},
			}

			require.NoError(t, cmd.Run(t.Context(), append([]string{"run"}, tc.args...)))
			assert.Equal(t, tc.want, got)
		})
	}
}

func TestHeldWriter(t *testing.T) {
	t.Parallel()

	var h heldWriter

	_, _ = h.Write([]byte("held\n"))

	var out bytes.Buffer

	h.release(&out)
	assert.Equal(t, "held\n", out.String())

	_, _ = h.Write([]byte("after\n"))

	assert.Equal(t, "held\nafter\n", out.String(), "written after release goes straight through")
}

//nolint:paralleltest // t.Setenv.
func TestInCI(t *testing.T) {
	for v, want := range map[string]bool{"": false, "0": false, "false": false, "FALSE": false, "true": true, "1": true} {
		t.Setenv("CI", v)
		assert.Equal(t, want, inCI(), "CI=%q", v)
	}
}
