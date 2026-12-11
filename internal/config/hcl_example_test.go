// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

package config_test

import (
	"bytes"
	"context"
	"testing"

	"github.com/matt-FFFFFF/porch/internal/commandregistry"
	"github.com/matt-FFFFFF/porch/internal/commands/copycwdtotemp"
	"github.com/matt-FFFFFF/porch/internal/commands/foreachdirectory"
	"github.com/matt-FFFFFF/porch/internal/commands/parallelcommand"
	"github.com/matt-FFFFFF/porch/internal/commands/pwshcommand"
	"github.com/matt-FFFFFF/porch/internal/commands/serialcommand"
	"github.com/matt-FFFFFF/porch/internal/commands/shellcommand"
	"github.com/matt-FFFFFF/porch/internal/config"
	"github.com/matt-FFFFFF/porch/internal/schema"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestHCLExamplesRoundTrip checks that the HCL example of every command type parses, plans
// and builds. This catches drift between YAML field names and HCL attribute names.
func TestHCLExamplesRoundTrip(t *testing.T) {
	registry := commandregistry.New(
		serialcommand.Register,
		parallelcommand.Register,
		copycwdtotemp.Register,
		foreachdirectory.Register,
		shellcommand.Register,
		pwshcommand.Register,
	)

	count := 0

	for name, cmdr := range registry.Iter() {
		count++

		t.Run(name, func(t *testing.T) {
			sw, ok := cmdr.(schema.Writer)
			require.True(t, ok)

			buf := new(bytes.Buffer)
			require.NoError(t, sw.WriteHCLExample(buf))
			assert.Regexp(t, `(?m)^\s*type\s+= "`+name+`"$`, buf.String())

			content := "workflow \"example\" {\n  name = \"example\"\n" + buf.String() + "}\n"
			dir := writeHclFiles(t, map[string]string{mainHclFile: content})

			rb, err := config.BuildFromHCL(context.Background(), registry, dir, nil)
			require.NoError(t, err, content)
			assert.NotNil(t, rb)
		})
	}

	assert.Equal(t, 6, count)
}
