// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

package plan

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestNode_Command(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		spec Spec
		want string
	}{
		{name: "shell", spec: &ShellSpec{CommandLine: "make"}, want: "make"},
		{name: "service", spec: &ServiceSpec{CommandLine: "serve", Ready: &ReadySpec{CommandLine: "curl"}}, want: "serve"},
		{name: "pwsh script", spec: &PwshSpec{Script: "Write-Host hi"}, want: "Write-Host hi"},
		{name: "pwsh script file", spec: &PwshSpec{ScriptFile: "build.ps1"}, want: "build.ps1"},
		{name: "batch", spec: &BatchSpec{}, want: ""},
		{name: "none", want: ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			n := Node{Spec: tt.spec}
			assert.Equal(t, tt.want, n.Command())
		})
	}
}

func TestPlan_EnvDiff(t *testing.T) {
	t.Parallel()

	p := &Plan{MaskEnv: []string{"TOKEN"}}
	parent := Node{Env: map[string]string{"SAME": "1", "CHANGED": "a", "GONE": "x", "TOKEN": "t1"}}
	n := Node{
		Env:     map[string]string{"SAME": "1", "CHANGED": "b", "NEW": "${{ outputs.v }}", "TOKEN": "t2"},
		EnvRefs: []string{"SECRET_REF"},
	}

	assert.Equal(t, []EnvChange{
		{Name: "CHANGED", Value: "b", Kind: EnvChanged},
		{Name: "GONE", Kind: EnvRemoved},
		{Name: "NEW", Value: "${{ outputs.v }}", Kind: EnvAdded},
		{Name: "SECRET_REF", Masked: true, Kind: EnvAdded},
		{Name: "TOKEN", Masked: true, Kind: EnvChanged},
	}, p.EnvDiff(n, parent))

	assert.Empty(t, p.EnvDiff(parent, parent))

	assert.Equal(t, []EnvChange{{Name: "A", Masked: true, Kind: EnvAdded}},
		p.EnvDiff(Node{Env: map[string]string{"A": "1"}}, Node{}, "A"), "masked by --mask-env")
}

func TestPlan_Hider(t *testing.T) {
	t.Setenv("PORCH_HIDER_TEST", "hunter22")

	p := &Plan{MaskEnv: []string{"PORCH_HIDER_TEST"}}

	assert.Equal(t, "pass=***", p.Hider()("pass=hunter22"))
}

func TestPlan_EnvDiffFoldsNames(t *testing.T) {
	t.Parallel()

	p := &Plan{MaskEnv: []string{"TOKEN"}}
	parent := Node{Env: map[string]string{"PATH": "/bin", "Home": "/root", "Gone": "x"}}
	n := Node{Env: map[string]string{"Path": "/bin", "HOME": "/home", "token": "t"}}

	assert.Equal(t, []EnvChange{
		{Name: "Gone", Kind: EnvRemoved},
		{Name: "HOME", Value: "/home", Kind: EnvChanged},
		{Name: "token", Masked: true, Kind: EnvAdded},
	}, p.envDiff(n, parent, true, nil), "as on Windows: PATH and Path are one variable")

	assert.Equal(t, []EnvChange{
		{Name: "Gone", Kind: EnvRemoved},
		{Name: "HOME", Value: "/home", Kind: EnvAdded},
		{Name: "Home", Kind: EnvRemoved},
		{Name: "PATH", Kind: EnvRemoved},
		{Name: "Path", Value: "/bin", Kind: EnvAdded},
		{Name: "token", Value: "t", Kind: EnvAdded},
	}, p.envDiff(n, parent, false, nil), "elsewhere names differ by case")
}
