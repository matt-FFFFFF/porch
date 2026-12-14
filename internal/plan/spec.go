// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

package plan

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"
)

// Spec holds the settings of a command type. The concrete type depends on Node.Type.
type Spec interface {
	clone() Spec
}

// ShellSpec is the spec of a shell command.
type ShellSpec struct {
	CommandLine      string `json:"command_line"`
	SuccessExitCodes []int  `json:"success_exit_codes,omitempty"`
	SkipExitCodes    []int  `json:"skip_exit_codes,omitempty"`
	OutputFile       string `json:"output_file,omitempty"`
}

func (s *ShellSpec) clone() Spec {
	c := *s
	c.SuccessExitCodes = slices.Clone(s.SuccessExitCodes)
	c.SkipExitCodes = slices.Clone(s.SkipExitCodes)

	return &c
}

// PwshSpec is the spec of a pwsh command.
type PwshSpec struct {
	Script           string `json:"script,omitempty"`
	ScriptFile       string `json:"script_file,omitempty"`
	SuccessExitCodes []int  `json:"success_exit_codes,omitempty"`
	SkipExitCodes    []int  `json:"skip_exit_codes,omitempty"`
	OutputFile       string `json:"output_file,omitempty"`
}

func (s *PwshSpec) clone() Spec {
	c := *s
	c.SuccessExitCodes = slices.Clone(s.SuccessExitCodes)
	c.SkipExitCodes = slices.Clone(s.SkipExitCodes)

	return &c
}

// ReadySpec is the readiness check of a service.
type ReadySpec struct {
	CommandLine      string `json:"command_line"`
	Interval         string `json:"interval,omitempty"`
	Timeout          string `json:"timeout,omitempty"`
	SuccessExitCodes []int  `json:"success_exit_codes,omitempty"`
}

// ServiceSpec is the spec of a service command.
type ServiceSpec struct {
	CommandLine string     `json:"command_line"`
	Ready       *ReadySpec `json:"ready,omitempty"`
	OutputFile  string     `json:"output_file,omitempty"`
}

func (s *ServiceSpec) clone() Spec {
	c := *s

	if s.Ready != nil {
		r := *s.Ready
		r.SuccessExitCodes = slices.Clone(s.Ready.SuccessExitCodes)
		c.Ready = &r
	}

	return &c
}

// BatchSpec is the spec of a serial, parallel or graph batch.
type BatchSpec struct {
	MaxParallel int   `json:"max_parallel,omitempty"`
	FailFast    *bool `json:"fail_fast,omitempty"`
}

func (s *BatchSpec) clone() Spec {
	c := *s
	c.FailFast = cloneBool(s.FailFast)

	return &c
}

// ForEachSpec is the spec of a foreachdirectory command.
type ForEachSpec struct {
	Mode           string `json:"mode"`
	Depth          int    `json:"depth,omitempty"`
	IncludeHidden  bool   `json:"include_hidden,omitempty"`
	CwdStrategy    string `json:"cwd_strategy,omitempty"`
	SkipOnNotExist bool   `json:"skip_on_not_exist,omitempty"`
	MaxParallel    int    `json:"max_parallel,omitempty"`
	FailFast       *bool  `json:"fail_fast,omitempty"`
}

func (s *ForEachSpec) clone() Spec {
	c := *s
	c.FailFast = cloneBool(s.FailFast)

	return &c
}

// CopyCwdSpec is the spec of a copycwdtotemp command. It has no settings.
type CopyCwdSpec struct{}

func (s *CopyCwdSpec) clone() Spec {
	return &CopyCwdSpec{}
}

// RawSpec is the spec of a command type this package does not know. It keeps the JSON as it is.
type RawSpec struct {
	JSON json.RawMessage
}

func (s *RawSpec) clone() Spec {
	return &RawSpec{JSON: bytes.Clone(s.JSON)}
}

// MarshalJSON implements json.Marshaler.
func (s *RawSpec) MarshalJSON() ([]byte, error) {
	if len(s.JSON) == 0 {
		return []byte("{}"), nil
	}

	return s.JSON, nil
}

func cloneBool(b *bool) *bool {
	if b == nil {
		return nil
	}

	v := *b

	return &v
}

// newSpec returns an empty spec for the command type, or nil for a type this package does not know.
func newSpec(typ string) Spec {
	switch typ {
	case TypeShell:
		return &ShellSpec{}
	case TypePwsh:
		return &PwshSpec{}
	case TypeService:
		return &ServiceSpec{}
	case TypeSerial, TypeParallel, TypeGraph:
		return &BatchSpec{}
	case TypeForEachDirectory:
		return &ForEachSpec{}
	case TypeCopyCwdToTemp:
		return &CopyCwdSpec{}
	}

	return nil
}

// nodeJSON is Node without its methods, so it can be decoded without recursing into UnmarshalJSON.
type nodeJSON Node

// UnmarshalJSON implements json.Unmarshaler, decoding spec according to type.
func (n *Node) UnmarshalJSON(data []byte) error {
	var raw struct {
		Type string          `json:"type"`
		Spec json.RawMessage `json:"spec"`
	}

	if err := json.Unmarshal(data, &raw); err != nil {
		return fmt.Errorf("plan node: %w", err)
	}

	// Decode everything but spec strictly, then spec into the type's struct.
	var tmp struct {
		nodeJSON
		Spec json.RawMessage `json:"spec"`
	}

	if err := strictUnmarshal(data, &tmp); err != nil {
		return fmt.Errorf("plan node: %w", err)
	}

	*n = Node(tmp.nodeJSON)

	spec := newSpec(raw.Type)
	if spec == nil {
		n.Spec = &RawSpec{JSON: bytes.Clone(raw.Spec)}

		return nil
	}

	if len(raw.Spec) > 0 && !bytes.Equal(raw.Spec, []byte("null")) {
		if err := strictUnmarshal(raw.Spec, spec); err != nil {
			return fmt.Errorf("plan node %q spec: %w", n.ID, err)
		}
	}

	n.Spec = spec

	return nil
}

func strictUnmarshal(data []byte, v any) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()

	return dec.Decode(v) //nolint:wrapcheck // callers wrap
}
