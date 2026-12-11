// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

package hcl

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/Azure/golden"
)

// ErrInvalidVarFlag is returned when a variable flag is not in the form name=value.
var ErrInvalidVarFlag = errors.New("invalid variable assignment, expected name=value")

// ParseVarFlags converts command line variable files and name=value assignments into
// golden variable assignments. Variable files are applied first, followed by the individual
// assignments, so that an explicit assignment takes precedence over a value from a file.
// Variable file paths are made absolute so that they resolve against the working directory.
func ParseVarFlags(vars, varFiles []string) ([]golden.CliFlagAssignedVariables, error) {
	res := make([]golden.CliFlagAssignedVariables, 0, len(vars)+len(varFiles))

	for _, f := range varFiles {
		if f == "" {
			continue
		}

		abs, err := filepath.Abs(f)
		if err != nil {
			return nil, fmt.Errorf("invalid variable file %q: %w", f, err)
		}

		res = append(res, golden.NewCliFlagAssignedVariableFile(abs))
	}

	for _, v := range vars {
		name, value, ok := strings.Cut(v, "=")
		name = strings.TrimSpace(name)

		if !ok || name == "" {
			return nil, fmt.Errorf("%w: %q", ErrInvalidVarFlag, v)
		}

		res = append(res, golden.NewCliFlagAssignedVariable(name, value))
	}

	return res, nil
}
