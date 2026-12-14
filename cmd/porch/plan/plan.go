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
	"github.com/matt-FFFFFF/porch/internal/plan"
	"github.com/matt-FFFFFF/porch/internal/tui"
	"github.com/urfave/cli/v3"
	"golang.org/x/term"
)

const (
	outFlag  = "out"
	jsonFlag = "json"
	tuiFlag  = "tui"

	// printWidth is the width of the tree porch plan --tui prints when it does not write to a terminal.
	printWidth = 100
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

With --tui, browse the plan in the same tree porch run shows, with what each command runs. Press q
to exit. When stdout is not a terminal, the tree is printed once instead.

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
			&cli.BoolFlag{
				Name:  tuiFlag,
				Usage: "Browse the plan in the terminal user interface (TUI); printed once when stdout is not a terminal",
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

	if cmd.Bool(jsonFlag) && cmd.Bool(tuiFlag) {
		logger.Error(fmt.Sprintf("--%s cannot be used with --%s", jsonFlag, tuiFlag))
		return cli.Exit("", 1)
	}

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

	if cmd.Bool(tuiFlag) {
		if err := showPlan(ctx, cmd, p); err != nil {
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

// showPlan shows the plan in the TUI when porch writes to a terminal, and prints its tree otherwise.
// The values of masked variables are hidden, as in the text the plan command prints.
func showPlan(ctx context.Context, cmd *cli.Command, p *plan.Plan) error {
	w := cmd.Writer
	if w == nil {
		w = cmd.Root().Writer
	}

	if f, ok := w.(*os.File); ok && term.IsTerminal(int(f.Fd())) {
		return tui.ShowPlan(ctx, p, p.Hider()) //nolint:wrapcheck // the tui package wraps its errors
	}

	return tui.WritePlan(w, p, p.Hider(), printWidth) //nolint:wrapcheck // the tui package wraps its errors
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
