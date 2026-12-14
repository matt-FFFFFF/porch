// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

package schema

import (
	"errors"
	"fmt"
	"io"
	"slices"
	"sort"

	"github.com/goccy/go-yaml"
	"github.com/hashicorp/hcl/v2/hclwrite"
	"github.com/zclconf/go-cty/cty"
)

var (
	// ErrHCLExampleValue is returned when an example value cannot be represented in HCL.
	ErrHCLExampleValue = errors.New("cannot convert example value to HCL")
)

const (
	hclCommandBlockName = "command"
	yamlCommandsKey     = "commands"
)

// hclLeadingAttributes are written first, in this order, to keep examples readable.
var hclLeadingAttributes = []string{"type", "name"}

// WriteHCLExample writes an HCL `command` block example to the writer using the provided definition.
// The definition is converted via its YAML representation, so YAML field names become HCL
// attribute names and a nested `commands` list becomes repeated nested `command` blocks.
func (b *BaseSchemaGenerator) WriteHCLExample(w io.Writer, ex interface{}) error {
	f, err := hclExampleFile(ex)
	if err != nil {
		return errors.Join(ErrCreatingSchema, err)
	}

	if _, err := w.Write(f.Bytes()); err != nil {
		return errors.Join(ErrCreatingSchema, err)
	}

	return nil
}

func hclExampleFile(ex interface{}) (*hclwrite.File, error) {
	yamlBytes, err := yaml.Marshal(ex)
	if err != nil {
		return nil, fmt.Errorf("failed to marshal example definition: %w", err)
	}

	var m map[string]any
	if err := yaml.Unmarshal(yamlBytes, &m); err != nil {
		return nil, fmt.Errorf("failed to unmarshal example definition: %w", err)
	}

	f := hclwrite.NewEmptyFile()
	block := f.Body().AppendNewBlock(hclCommandBlockName, nil)

	if err := writeHCLBody(block.Body(), m); err != nil {
		return nil, err
	}

	return f, nil
}

// hclNestedBlocks are the YAML keys whose object value is written as a nested HCL block.
var hclNestedBlocks = []string{"ready"}

func writeHCLBody(body *hclwrite.Body, m map[string]any) error {
	keys := make([]string, 0, len(m))
	for k := range m {
		if k != yamlCommandsKey && !slices.Contains(hclLeadingAttributes, k) && !slices.Contains(hclNestedBlocks, k) {
			keys = append(keys, k)
		}
	}

	sort.Strings(keys)

	for _, k := range slices.Concat(hclLeadingAttributes, keys) {
		v, ok := m[k]
		if !ok {
			continue
		}

		val, err := toCtyValue(v)
		if err != nil {
			return fmt.Errorf("attribute %q: %w", k, err)
		}

		body.SetAttributeValue(k, val)
	}

	// Nested blocks, such as a service's ready block, are written as blocks, not object attributes.
	for _, k := range hclNestedBlocks {
		bm, ok := m[k].(map[string]any)
		if !ok {
			continue
		}

		if err := writeHCLBody(body.AppendNewBlock(k, nil).Body(), bm); err != nil {
			return err
		}
	}

	nested, ok := m[yamlCommandsKey].([]any)
	if !ok {
		return nil
	}

	for i, n := range nested {
		nm, ok := n.(map[string]any)
		if !ok {
			return fmt.Errorf("%w: %s[%d]: expected an object, got %T", ErrHCLExampleValue, yamlCommandsKey, i, n)
		}

		body.AppendNewline()

		if err := writeHCLBody(body.AppendNewBlock(hclCommandBlockName, nil).Body(), nm); err != nil {
			return err
		}
	}

	return nil
}

func toCtyValue(v any) (cty.Value, error) {
	switch t := v.(type) {
	case nil:
		return cty.NullVal(cty.DynamicPseudoType), nil
	case string:
		return cty.StringVal(t), nil
	case bool:
		return cty.BoolVal(t), nil
	case int:
		return cty.NumberIntVal(int64(t)), nil
	case int64:
		return cty.NumberIntVal(t), nil
	case uint64:
		return cty.NumberUIntVal(t), nil
	case float64:
		return cty.NumberFloatVal(t), nil
	case []any:
		vals := make([]cty.Value, 0, len(t))

		for _, e := range t {
			cv, err := toCtyValue(e)
			if err != nil {
				return cty.NilVal, err
			}

			vals = append(vals, cv)
		}

		return cty.TupleVal(vals), nil
	case map[string]any:
		vals := make(map[string]cty.Value, len(t))

		for k, e := range t {
			cv, err := toCtyValue(e)
			if err != nil {
				return cty.NilVal, err
			}

			vals[k] = cv
		}

		return cty.ObjectVal(vals), nil
	default:
		return cty.NilVal, fmt.Errorf("%w: unsupported value type %T", ErrHCLExampleValue, v)
	}
}
