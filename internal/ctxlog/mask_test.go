// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

package ctxlog

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMaskingHandler(t *testing.T) {
	t.Parallel()

	secrets := []string{}
	mask := func(s string) string {
		for _, v := range secrets {
			s = strings.ReplaceAll(s, v, "***")
		}

		return s
	}

	buf := &bytes.Buffer{}
	ctx := context.WithValue(context.Background(), loggerKey{}, slog.New(slog.NewJSONHandler(buf, nil)))
	ctx = WithMask(ctx, mask)

	// Bound before the value is registered, and containing a quote that JSON escapes.
	logger := Logger(ctx).With("label", `say "hi" s3cret`).WithGroup("g").With("cwd", "/tmp/s3cret")

	secrets = append(secrets, `"hi" s3cret`, "s3cret")

	logger.Info("using s3cret", "err", errors.New("bad s3cret"), "n", 3, slog.Group("inner", "v", "s3cret"))

	line := buf.String()
	assert.NotContains(t, line, "s3cret")

	var got map[string]any
	require.NoError(t, json.Unmarshal(buf.Bytes(), &got))
	assert.Equal(t, "using ***", got["msg"])
	assert.Equal(t, "say ***", got["label"], "attributes bound earlier are masked when the record is logged")

	g, ok := got["g"].(map[string]any)
	require.True(t, ok, "the group is kept: %s", line)
	assert.Equal(t, "/tmp/***", g["cwd"])
	assert.Equal(t, "bad ***", g["err"])
	assert.InDelta(t, 3, g["n"], 0)
	assert.Equal(t, map[string]any{"v": "***"}, g["inner"])
}
