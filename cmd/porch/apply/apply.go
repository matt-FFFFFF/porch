// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

package apply

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"

	"github.com/matt-FFFFFF/porch/cmd/porch/run"
	"github.com/matt-FFFFFF/porch/internal/ctxlog"
	"github.com/matt-FFFFFF/porch/internal/plan"
	"github.com/urfave/cli/v3"
)

// configFlags are the configuration flags of porch run, which porch apply rejects:
// the plan has already been made from the configuration.
var configFlags = []string{"file", "var", "var-file"}

// ErrConfigFlag is returned when porch apply is given a configuration flag.
var ErrConfigFlag = errors.New("porch apply runs a saved plan and does not read a configuration")

// ErrPlanArg is returned when porch apply is not given exactly one plan file.
var ErrPlanArg = errors.New("porch apply needs one argument: the plan file written by porch plan --out")

// ApplyCmd is the command that runs a plan saved by porch plan.
var ApplyCmd = NewApplyCmd()

// NewApplyCmd returns a new instance of the apply command. Each instance has its own flags,
// so it can be run more than once (e.g. in tests).
func NewApplyCmd() *cli.Command {
	// The configuration flags are accepted only to reject them with a clear message.
	rejected := []cli.Flag{
		&cli.StringSliceFlag{Name: "file", Aliases: []string{"f"}, Hidden: true},
		&cli.StringSliceFlag{Name: "var", Hidden: true},
		&cli.StringSliceFlag{Name: "var-file", Hidden: true},
	}

	return &cli.Command{
		Name:      "apply",
		Usage:     "Run a plan saved by porch plan --out",
		ArgsUsage: "PLAN_FILE",
		Description: `Run the commands of a plan saved by porch plan --out, exactly as porch run would have run
them when the plan was made. The configuration is not read again, so -f, --var and --var-file
are not accepted.

porch apply refuses a plan that a different plan format version wrote, or that was changed after
it was written. The values of masked variables are not in the plan file: set them in the
environment before running porch apply.

The execution flags are those of porch run, for example --tui, --out, --events and --fail-fast.
`,
		Flags:  slices.Concat(run.ExecutionFlags(), rejected),
		Action: applyAction,
	}
}

func applyAction(ctx context.Context, cmd *cli.Command) error {
	logger := ctxlog.Logger(ctx).With("command", cmd.Name)

	for _, name := range configFlags {
		if cmd.IsSet(name) {
			logger.Error(fmt.Sprintf("%s: remove --%s, or use porch run", ErrConfigFlag.Error(), name))
			return cli.Exit("", 1)
		}
	}

	if cmd.Args().Len() != 1 {
		logger.Error(ErrPlanArg.Error())
		return cli.Exit("", 1)
	}

	//nolint:wrapcheck // a cli exit error, already logged
	return run.Apply(ctx, cmd, func() (*plan.Plan, error) {
		p, err := readPlan(cmd.Args().First())
		if err != nil {
			return nil, err
		}

		if err := p.ResolveEnvRefs(os.LookupEnv); err != nil {
			return nil, err //nolint:wrapcheck // names the node and the variable
		}

		return p, nil
	})
}

// readPlan reads and checks the plan file at path.
func readPlan(path string) (*plan.Plan, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("opening plan file: %w", err)
	}

	defer f.Close() //nolint:errcheck // read only

	p, err := plan.Read(f)
	if err != nil {
		return nil, fmt.Errorf("plan file %s: %w", path, err)
	}

	return p, nil
}
