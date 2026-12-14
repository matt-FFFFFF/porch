// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

package plan

import (
	"context"
	"fmt"
	"os"
	"slices"

	"github.com/matt-FFFFFF/porch/cmd/porch/run"
	"github.com/matt-FFFFFF/porch/internal/ctxlog"
	"github.com/urfave/cli/v3"
)

const (
	outFlag  = "out"
	jsonFlag = "json"
)

// PlanCmd is the command that compiles a configuration into a plan and shows it.
var PlanCmd = NewPlanCmd()

// ValidateCmd is the command that checks a configuration compiles into a plan.
var ValidateCmd = NewValidateCmd()

// NewPlanCmd returns a new instance of the plan command. Each instance has its own flags,
// so it can be run more than once (e.g. in tests).
func NewPlanCmd() *cli.Command {
	return &cli.Command{
		Name:  "plan",
		Usage: "Show what porch run would do, without running anything",
		Description: `Compile a configuration into a plan and show it: every command, the batch it is in,
the commands it waits for, its working directory, environment and command line, and whether its
if expression lets it run. Nothing runs, and no command is looked up.

What porch only knows once it runs is shown as (known after apply): values that read the outputs
of earlier commands, the working directory after a copycwdtotemp command, and the commands that
a foreachdirectory command runs for each directory.

To run the plan later, save it with --out and run it with porch apply. The plan file is JSON. The
values of masked variables are not written to it; porch apply reads them from the environment.

The configuration flags are those of porch run: -f, --var, --var-file and --config-timeout.
`,
		Flags: slices.Concat(run.ConfigFlags(), []cli.Flag{
			&cli.StringFlag{
				Name:      outFlag,
				Aliases:   []string{"o"},
				Usage:     "Write the plan to this file, for porch apply",
				TakesFile: true,
			},
			&cli.BoolFlag{
				Name:  jsonFlag,
				Usage: "Print the plan as JSON, as it is written by --out, instead of a tree",
			},
		}),
		Action: planAction,
	}
}

// NewValidateCmd returns a new instance of the validate command.
func NewValidateCmd() *cli.Command {
	return &cli.Command{
		Name:  "validate",
		Usage: "Check that a configuration is valid, without running anything",
		Description: `Compile a configuration into a plan, as porch plan does, and report whether it is valid:
unknown fields, unknown command types and groups, dependency cycles, unknown and duplicate ids.
Nothing runs. Exits 1 when the configuration is not valid.
`,
		Flags:  run.ConfigFlags(),
		Action: validateAction,
	}
}

func planAction(ctx context.Context, cmd *cli.Command) error {
	if cmd.Bool(jsonFlag) {
		// With the plan on stdout, logs go to stderr, so the output can be saved as a plan file.
		errW := cmd.Root().ErrWriter
		if errW == nil {
			errW = os.Stderr
		}

		ctxlog.SetOutput(errW)
	}

	logger := ctxlog.Logger(ctx).With("command", cmd.Name)

	p, cleanup, err := run.CompileSources(ctx, cmd)
	defer cleanup()

	if err != nil {
		return err //nolint:wrapcheck // a cli exit error, already logged
	}

	if out := cmd.String(outFlag); out != "" {
		f, err := os.Create(out)
		if err != nil {
			logger.Error(fmt.Sprintf("Failed to create plan file %s: %s", out, err.Error()))
			return cli.Exit("", 1)
		}

		werr := p.Write(f)
		cerr := f.Close()

		if werr != nil || cerr != nil {
			_ = os.Remove(out)

			if werr == nil {
				werr = cerr
			}

			logger.Error(fmt.Sprintf("Failed to write plan file %s: %s", out, werr.Error()))

			return cli.Exit("", 1)
		}

		logger.Info(fmt.Sprintf("Plan written to %s; run it with: porch apply %s", out, out))
	}

	if cmd.Bool(jsonFlag) {
		if err := p.Write(cmd.Writer); err != nil {
			logger.Error(err.Error())
			return cli.Exit("", 1)
		}

		return nil
	}

	if err := p.WriteText(cmd.Writer); err != nil {
		logger.Error(err.Error())
		return cli.Exit("", 1)
	}

	return nil
}

func validateAction(ctx context.Context, cmd *cli.Command) error {
	_, cleanup, err := run.CompileSources(ctx, cmd)
	defer cleanup()

	if err != nil {
		return err //nolint:wrapcheck // a cli exit error, already logged
	}

	_, err = fmt.Fprintln(cmd.Writer, "The configuration is valid.")

	return err //nolint:wrapcheck // writing to the command's output
}
