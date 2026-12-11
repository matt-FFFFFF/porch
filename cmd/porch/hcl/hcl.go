// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

package hcl

import (
	"context"
	"fmt"

	"github.com/matt-FFFFFF/porch/internal/config/hcl"
	"github.com/urfave/cli/v3"
)

const (
	dirFlag     = "dir"
	varFlag     = "var"
	varFileFlag = "var-file"
)

// HclCmd is the parent command for HCL configuration tooling.
var HclCmd = &cli.Command{
	Name:  "hcl",
	Usage: "Tools for working with HCL (*.porch.hcl) configurations",
	Commands: []*cli.Command{
		consoleCmd,
	},
}

var consoleCmd = &cli.Command{
	Name:  "console",
	Usage: "Interactively evaluate HCL expressions against a configuration",
	Description: `Load the *.porch.hcl files in a directory and start an interactive console.
Enter an expression (for example var.environment, local.build_env or
upper(var.environment)) to see its value. Type quit or exit, or press Ctrl+C, to leave.`,
	Flags: []cli.Flag{
		&cli.StringFlag{
			Name:      dirFlag,
			Aliases:   []string{"d"},
			Usage:     "Directory containing the *.porch.hcl files",
			Value:     ".",
			TakesFile: true,
		},
		&cli.StringSliceFlag{
			Name:  varFlag,
			Usage: "Set an HCL variable, in the form name=value. Specify multiple times to set multiple variables.",
		},
		&cli.StringSliceFlag{
			Name:      varFileFlag,
			Usage:     "Load HCL variable values from a .tfvars or .tfvars.json file. Specify multiple times as needed.",
			TakesFile: true,
		},
	},
	Action: consoleAction,
}

func consoleAction(ctx context.Context, cmd *cli.Command) error {
	vars, err := hcl.ParseVarFlags(cmd.StringSlice(varFlag), cmd.StringSlice(varFileFlag))
	if err != nil {
		return cli.Exit(err.Error(), 1)
	}

	dir := cmd.String(dirFlag)

	cfg, err := hcl.BuildPorchConfig(ctx, dir, dir, vars)
	if err != nil {
		return cli.Exit(fmt.Sprintf("failed to load HCL configuration from %s: %s", dir, err), 1)
	}

	if _, err := hcl.RunPorchPlan(cfg); err != nil {
		return cli.Exit(fmt.Sprintf("failed to evaluate HCL configuration: %s", err), 1)
	}

	hcl.EnterDebugMode(cfg)

	return nil
}
