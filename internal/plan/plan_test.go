// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

package plan

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/matt-FFFFFF/porch/internal/expression"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func shell(id, label, cmd string, deps ...string) *Node {
	return &Node{
		LocalID: id, DependsOn: deps, Type: TypeShell, Label: label, Cwd: ".", RunsOn: "success",
		Spec: &ShellSpec{CommandLine: cmd},
	}
}

func batch(typ, label string, kids ...*Node) *Node {
	n := &Node{Type: typ, Label: label, Cwd: ".", RunsOn: "always", Spec: &BatchSpec{}}
	for _, k := range kids {
		n.AddChild(k)
	}

	return n
}

// sampleRoot is a serial root holding a shell command, a graph and a parallel batch.
func sampleRoot(rootLabel, firstLabel string) *Node {
	return batch(TypeSerial, rootLabel,
		shell("", firstLabel, "echo 1"),
		batch(TypeGraph, "g",
			shell("a", "A", "echo a"),
			shell("b", "B", "echo b", "a"),
			shell("", "C", "echo c", "a", "b"),
		),
		batch(TypeParallel, "p", shell("", "x", "echo x"), shell("", "y", "echo y")),
	)
}

func samplePlan(t *testing.T) *Plan {
	t.Helper()

	p, err := Finalize("sample", nil, sampleRoot("root", "first"))
	require.NoError(t, err)

	return p
}

func ids(p *Plan) []string {
	out := make([]string, len(p.Nodes))
	for i, n := range p.Nodes {
		out[i] = n.ID
	}

	return out
}

func TestFinalize_StableIDsAndEdges(t *testing.T) {
	p := samplePlan(t)

	assert.Equal(t, []string{".", "0", "1", "1/a", "1/b", "1/2", "2", "2/0", "2/1"}, ids(p))

	needs := map[string][]string{}
	for _, n := range p.Nodes {
		needs[n.ID] = n.Needs
	}

	assert.Empty(t, needs["0"], "the first child of a serial batch needs nothing")
	assert.Equal(t, []string{"0"}, needs["1"], "a serial child needs the sibling before it")
	assert.Equal(t, []string{"1"}, needs["2"])
	assert.Empty(t, needs["1/a"])
	assert.Equal(t, []string{"1/a"}, needs["1/b"], "a graph child needs its depends_on siblings")
	assert.Equal(t, []string{"1/a", "1/b"}, needs["1/2"])
	assert.Empty(t, needs["2/0"], "parallel children need nothing")
	assert.Empty(t, needs["2/1"])

	n, ok := p.Node("1/b")
	require.True(t, ok)
	assert.Equal(t, []string{"root", "g", "B"}, n.LabelPath)
	assert.Equal(t, "1", n.Parent)
}

func TestFinalize_IDsDoNotDependOnLabels(t *testing.T) {
	renamed, err := Finalize("sample", nil, sampleRoot("root renamed", "first renamed"))
	require.NoError(t, err)

	assert.Equal(t, ids(samplePlan(t)), ids(renamed))
}

func TestFinalize_Errors(t *testing.T) {
	tests := map[string]struct {
		root *Node
		err  error
		msg  string
	}{
		"duplicate id in graph": {
			root: batch(TypeGraph, "g", shell("a", "A", "echo"), shell("a", "B", "echo")),
			err:  ErrDuplicateID,
			msg:  "\"a\" is used by both \"A\" and \"B\"",
		},
		"duplicate id in serial": {
			root: batch(TypeSerial, "s", shell("a", "A", "echo"), shell("a", "B", "echo")),
			err:  ErrDuplicateID,
		},
		"unknown id": {
			root: batch(TypeGraph, "g", shell("a", "A", "echo", "nope")),
			err:  ErrUnknownDependency,
			msg:  "\"nope\"",
		},
		"cycle": {
			root: batch(TypeGraph, "g", shell("a", "A", "echo", "b"), shell("b", "B", "echo", "a")),
			err:  ErrDependencyCycle,
			msg:  "a → b → a",
		},
		"id with slash": {root: batch(TypeSerial, "s", shell("a/b", "A", "echo")), err: ErrInvalidID},
		"all-digit id":  {root: batch(TypeSerial, "s", shell("12", "A", "echo")), err: ErrInvalidID},
		"dot id":        {root: batch(TypeSerial, "s", shell(".", "A", "echo")), err: ErrInvalidID},
		"no root":       {root: nil, err: ErrNoRoot},
		"nested": {
			root: batch(TypeSerial, "s", batch(TypeGraph, "g", shell("a", "A", "echo", "a"))),
			err:  ErrDependencyCycle,
		},
	}

	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			_, err := Finalize("x", nil, tc.root)
			require.ErrorIs(t, err, tc.err)

			if tc.msg != "" {
				assert.Contains(t, err.Error(), tc.msg)
			}
		})
	}
}

func TestWriteRead_RoundTrip(t *testing.T) {
	p := samplePlan(t)
	p.PorchVersion = "test"

	var buf bytes.Buffer
	require.NoError(t, p.Write(&buf))

	got, err := Read(bytes.NewReader(buf.Bytes()))
	require.NoError(t, err)

	assert.Equal(t, FormatVersion, got.FormatVersion)
	assert.True(t, strings.HasPrefix(got.Checksum, "sha256:"))
	assert.Equal(t, ids(p), ids(got))

	for i := range p.Nodes {
		want, have := p.Nodes[i], got.Nodes[i]
		assert.Equal(t, want.Spec, have.Spec, want.ID)
		assert.Equal(t, want.Needs, have.Needs, want.ID)
		assert.Equal(t, want.LabelPath, have.LabelPath, want.ID)
	}

	// Writing what was read gives the same file.
	var again bytes.Buffer
	require.NoError(t, got.Write(&again))
	assert.Equal(t, buf.String(), again.String())
}

func writePlan(t *testing.T, p *Plan) string {
	t.Helper()

	var buf bytes.Buffer
	require.NoError(t, p.Write(&buf))

	return buf.String()
}

func TestRead_Checksum(t *testing.T) {
	tampered := strings.Replace(writePlan(t, samplePlan(t)), "echo a", "rm -rf a", 1)

	_, err := Read(strings.NewReader(tampered))
	require.ErrorIs(t, err, ErrPlanChecksum)
}

func TestRead_Version(t *testing.T) {
	other := strings.Replace(writePlan(t, samplePlan(t)), "\"format_version\": 1", "\"format_version\": 2", 1)

	_, err := Read(strings.NewReader(other))
	require.ErrorIs(t, err, ErrPlanVersion)
}

func TestRead_UnknownField(t *testing.T) {
	doc := writePlan(t, samplePlan(t))
	extra := strings.Replace(doc, "\"name\": \"sample\",", "\"name\": \"sample\", \"extra\": 1,", 1)

	_, err := Read(strings.NewReader(extra))
	require.ErrorIs(t, err, ErrPlanInvalid)
}

func maskedPlan(t *testing.T, cmd string) *Plan {
	t.Helper()

	c := shell("", "c", cmd)
	c.Env = map[string]string{"TOKEN": "s3cr3t-value", "PLAIN": "visible"}

	p, err := Finalize("masked", []string{"TOKEN"}, batch(TypeSerial, "root", c))
	require.NoError(t, err)

	return p
}

func TestWrite_MaskedEnvBecomesEnvRef(t *testing.T) {
	p := maskedPlan(t, "echo $TOKEN")

	doc := writePlan(t, p)
	assert.NotContains(t, doc, "s3cr3t-value")

	got, err := Read(strings.NewReader(doc))
	require.NoError(t, err)

	n, _ := got.Node("0")
	assert.Equal(t, []string{"TOKEN"}, n.EnvRefs)
	assert.Equal(t, map[string]string{"PLAIN": "visible"}, n.Env)

	// The text output does not show the value either.
	var text bytes.Buffer
	require.NoError(t, p.WriteText(&text))
	assert.Contains(t, text.String(), "TOKEN="+Masked)
	assert.NotContains(t, text.String(), "s3cr3t-value")

	// porch apply reads the value from the environment, and fails when it is not set.
	unset := got.Clone()
	require.ErrorIs(t, unset.ResolveEnvRefs(func(string) (string, bool) { return "", false }), ErrEnvRefUnset)

	require.NoError(t, got.ResolveEnvRefs(func(k string) (string, bool) { return "from-env-" + k, true }))

	n, _ = got.Node("0")
	assert.Equal(t, "from-env-TOKEN", n.Env["TOKEN"])
	assert.Empty(t, n.EnvRefs)
}

func TestWrite_RefusesSecretElsewhere(t *testing.T) {
	p := maskedPlan(t, "curl -H 'Authorization: s3cr3t-value' https://example.com")

	var buf bytes.Buffer

	err := p.Write(&buf)
	require.ErrorIs(t, err, ErrSecretInPlan)
	assert.Contains(t, err.Error(), "node 0 contains the value of masked variable TOKEN; reference $TOKEN instead")
	assert.Zero(t, buf.Len(), "nothing is written")
}

func TestWrite_RefusesSecretFromEnvironment(t *testing.T) {
	t.Setenv("TOKEN", "value-from-the-environment")

	c := shell("", "c", "echo value-from-the-environment")
	p, err := Finalize("masked", []string{"TOKEN"}, batch(TypeSerial, "root", c))
	require.NoError(t, err)

	require.ErrorIs(t, p.Write(new(bytes.Buffer)), ErrSecretInPlan)
}

func TestWrite_ShortMaskedValuesAreNotLookedFor(t *testing.T) {
	// A one-letter value appears in any plan by chance; refusing to write would help no one.
	t.Setenv("TOKEN", "v")

	p, err := Finalize("masked", []string{"TOKEN"}, batch(TypeSerial, "root", shell("", "c", "echo v")))
	require.NoError(t, err)

	require.NoError(t, p.Write(new(bytes.Buffer)))
}

func TestWriteText_HidesSecretsElsewhere(t *testing.T) {
	p := maskedPlan(t, "curl -H 'Authorization: s3cr3t-value' https://example.com")

	var buf bytes.Buffer
	require.NoError(t, p.WriteText(&buf))
	assert.NotContains(t, buf.String(), "s3cr3t-value")
	assert.Contains(t, buf.String(), "Authorization: "+secretMask)
}

func TestRead_RejectsRootWithParent(t *testing.T) {
	// A root that lists itself as its child would make building the plan loop.
	p := samplePlan(t)
	p.Nodes[0].Parent = RootID
	p.Nodes[0].Children = append(p.Nodes[0].Children, RootID)

	doc, err := p.Document()
	require.NoError(t, err)

	b, err := json.Marshal(doc)
	require.NoError(t, err)

	_, err = Read(bytes.NewReader(b))
	require.ErrorIs(t, err, ErrPlanInvalid)
}

func TestWrite_MaskedPlaceholderStaysInPlan(t *testing.T) {
	// A masked variable set from another command's output is set at run time, not read from the
	// environment by porch apply.
	c := shell("", "c", "deploy")
	c.Env = map[string]string{
		"TOKEN": "${{ commands.login.outputs.token }}",
		"AUTH":  "Bearer ${{ commands.login.outputs.token }} literal-secret",
	}

	p, err := Finalize("masked", []string{"TOKEN", "AUTH"}, batch(TypeSerial, "root", c))
	require.NoError(t, err)

	got, err := Read(strings.NewReader(writePlan(t, p)))
	require.NoError(t, err)

	n, _ := got.Node("0")
	assert.Equal(t, map[string]string{"TOKEN": "${{ commands.login.outputs.token }}"}, n.Env)
	assert.Equal(t, []string{"AUTH"}, n.EnvRefs, "a value with a literal part is still withheld")
}

func TestWrite_MaskedLiteralExpressions(t *testing.T) {
	tests := map[string]struct {
		value    string
		cmd      string
		inPlan   bool
		writeErr bool
	}{
		"output reference":         {value: "${{ commands.login.outputs.token }}", inPlan: true},
		"indexed output reference": {value: "${{ commands.login.outputs['token'] }}", inPlan: true},
		"multi-line reference":     {value: "${{\n commands.login.outputs.token\n}}", inPlan: true},
		"literal expression":       {value: "${{ 's3cr3t-value' }}"},
		"literal expression used elsewhere": {
			value: "${{ 's3cr3t-value' }}", cmd: "echo s3cr3t-value", writeErr: true,
		},
		"one of two literal segments used elsewhere": {
			value: "Bearer ${{ commands.login.outputs.token }} literal-secret", cmd: "echo literal-secret", writeErr: true,
		},
	}

	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			c := shell("", "c", "echo hi "+tc.cmd)
			c.Env = map[string]string{"TOKEN": tc.value}

			p, err := Finalize("masked", []string{"TOKEN"}, batch(TypeSerial, "root", c))
			require.NoError(t, err)

			var buf bytes.Buffer

			err = p.Write(&buf)
			if tc.writeErr {
				require.ErrorIs(t, err, ErrSecretInPlan)

				var text bytes.Buffer
				require.NoError(t, p.WriteText(&text))
				assert.NotContains(t, text.String(), strings.TrimPrefix(tc.cmd, "echo "))

				return
			}

			require.NoError(t, err)
			assert.NotContains(t, buf.String(), "s3cr3t-value")

			got, err := Read(&buf)
			require.NoError(t, err)

			n, _ := got.Node("0")
			if tc.inPlan {
				assert.Equal(t, tc.value, n.Env["TOKEN"])
				assert.Empty(t, n.EnvRefs)
			} else {
				assert.Equal(t, []string{"TOKEN"}, n.EnvRefs)
			}
		})
	}
}

func TestWriteText_HidesMultiLineSecrets(t *testing.T) {
	c := shell("", "c", "printf '%s' 's3cr3t-first\ns3cr3t-second' | login")
	c.Env = map[string]string{"TOKEN": "s3cr3t-first\ns3cr3t-second"}

	p, err := Finalize("masked", []string{"TOKEN"}, batch(TypeSerial, "root", c))
	require.NoError(t, err)

	var buf bytes.Buffer
	require.NoError(t, p.WriteText(&buf))
	assert.NotContains(t, buf.String(), "s3cr3t-first")
	assert.NotContains(t, buf.String(), "s3cr3t-second")
}

func TestWrite_SecretInIDIsNotInTheError(t *testing.T) {
	c := shell("s3cr3t-value", "c", "echo hi")
	c.Env = map[string]string{"TOKEN": "s3cr3t-value"}

	// IDs are not masked where they appear, such as in --events, so the plan is refused.
	_, err := Finalize("masked", []string{"TOKEN"}, batch(TypeSerial, "root", c))
	require.ErrorIs(t, err, ErrSecretInPlan)
	assert.NotContains(t, err.Error(), "s3cr3t-value")
}

func TestWriteRead_KeepsEmptyExitCodeLists(t *testing.T) {
	// An empty list means no exit code succeeds; nil means the default, 0.
	c := shell("", "c", "true")
	c.Spec = &ShellSpec{CommandLine: "true", SuccessExitCodes: []int{}}
	c.RunsOn, c.RunsOnExitCodes = "exit-codes", []int{}

	p, err := Finalize("codes", nil, batch(TypeSerial, "root", c, shell("", "d", "true")))
	require.NoError(t, err)

	got, err := Read(strings.NewReader(writePlan(t, p)))
	require.NoError(t, err)

	n, _ := got.Node("0")
	assert.NotNil(t, n.Spec.(*ShellSpec).SuccessExitCodes)
	assert.Empty(t, n.Spec.(*ShellSpec).SuccessExitCodes)
	assert.NotNil(t, n.RunsOnExitCodes)

	d, _ := got.Node("1")
	assert.Nil(t, d.Spec.(*ShellSpec).SuccessExitCodes)
}

func TestWrite_ProcessEnvValueIsLookedForWhole(t *testing.T) {
	// porch's own environment is not interpolated, so a value that looks like a placeholder is a literal.
	t.Setenv("TOKEN", "${{secret}}")

	p, err := Finalize("masked", []string{"TOKEN"}, batch(TypeSerial, "root", shell("", "c", "echo '${{secret}}'")))
	require.NoError(t, err)

	require.ErrorIs(t, p.Write(new(bytes.Buffer)), ErrSecretInPlan)

	var text bytes.Buffer
	require.NoError(t, p.WriteText(&text))
	assert.NotContains(t, text.String(), "${{secret}}")
}

func TestFinalize_SecretIDCheckedFirst(t *testing.T) {
	// An id that is invalid and holds a secret must not be quoted by the invalid-id error.
	c := shell("s3cr3t/value", "c", "echo hi")
	c.Env = map[string]string{"TOKEN": "s3cr3t/value"}

	_, err := Finalize("masked", []string{"TOKEN"}, batch(TypeSerial, "root", c))
	require.ErrorIs(t, err, ErrSecretInPlan)
	assert.NotContains(t, err.Error(), "s3cr3t")
}

func TestCheckIDs_EffectiveMask(t *testing.T) {
	// Not masked by the configuration, but by --mask-env when the plan runs.
	c := shell("s3cr3t-value", "c", "echo hi")
	c.Env = map[string]string{"TOKEN": "s3cr3t-value"}

	p, err := Finalize("unmasked", nil, batch(TypeSerial, "root", c))
	require.NoError(t, err)

	require.NoError(t, p.CheckIDs(nil))
	require.ErrorIs(t, p.CheckIDs([]string{"TOKEN"}), ErrSecretInPlan)
}

func TestResolveEnvRefs_ValuesStayLiteral(t *testing.T) {
	p := maskedPlan(t, "echo $TOKEN")

	got, err := Read(strings.NewReader(writePlan(t, p)))
	require.NoError(t, err)

	for _, v := range []string{"${{ 1 + 1 }}", "plain", "a \"quoted\" ${{ x }} with\nnewline and \\ backslash"} {
		c := got.Clone()
		require.NoError(t, c.ResolveEnvRefs(func(string) (string, bool) { return v, true }))

		n, _ := c.Node("0")
		out, err := expression.Interpolate(n.Env["TOKEN"], expression.Env{})
		require.NoError(t, err)
		assert.Equal(t, v, out, "the command gets the value from the environment as it is")
	}
}

func TestFinalize_SecretSpanningIDs(t *testing.T) {
	inner := shell("build", "b", "echo")
	inner.Env = map[string]string{"TOKEN": "deploy/build"}

	g := batch(TypeGraph, "g", inner)
	g.LocalID = "deploy"

	_, err := Finalize("masked", []string{"TOKEN"}, batch(TypeSerial, "root", g))
	require.ErrorIs(t, err, ErrSecretInPlan)
}

func TestCombine(t *testing.T) {
	a := samplePlan(t)
	b := maskedPlan(t, "echo $TOKEN")

	one, err := Combine("Aggregate", a)
	require.NoError(t, err)
	assert.Same(t, a, one)

	both, err := Combine("Aggregate", a, b)
	require.NoError(t, err)

	assert.Equal(t, []string{"TOKEN"}, both.MaskEnv)

	kids := both.Children(both.Root)
	require.Len(t, kids, 2)
	assert.Equal(t, "0", kids[0].ID)
	assert.Equal(t, "1", kids[1].ID)
	assert.Equal(t, []string{"0"}, kids[1].Needs)

	n, ok := both.Node("0/1/b")
	require.True(t, ok)
	assert.Equal(t, []string{"Aggregate", "root", "g", "B"}, n.LabelPath)
}

func TestWriteText(t *testing.T) {
	c := shell("", "Copy", "")
	c.Type, c.Spec = TypeCopyCwdToTemp, &CopyCwdSpec{}

	after := shell("", "after copy", "echo ${{ commands.x.outputs.v }}")
	after.CwdKnownAfterApply = true

	yes, no := true, false
	runs := shell("", "runs", "echo")
	runs.If, runs.IfStatic = "true", &yes
	skips := shell("", "skips", "echo")
	skips.If, skips.IfStatic = "false", &no
	later := shell("", "later", "echo")
	later.If = "success()"

	p, err := Finalize("text", nil, batch(TypeSerial, "root", c, after, runs, skips, later))
	require.NoError(t, err)

	var buf bytes.Buffer
	require.NoError(t, p.WriteText(&buf))

	out := buf.String()
	assert.Contains(t, out, "1  shell  after copy\n      needs: 0\n      cwd: "+KnownAfterApply)
	assert.Contains(t, out, "command: echo ${{ commands.x.outputs.v }}\n", "command lines are not interpolated")
	assert.Contains(t, out, "if: true → will run")
	assert.Contains(t, out, "if: false → will skip")
	assert.Contains(t, out, "if: success() → "+KnownAfterApply)
}

// jsonFields returns the JSON field names of a struct type.
func jsonFields(t reflect.Type) []string {
	var out []string

	for f := range t.Fields() {
		tag := f.Tag.Get("json")
		if tag == "" || tag == "-" {
			continue
		}

		out = append(out, strings.Split(tag, ",")[0])
	}

	return out
}

type schemaDoc struct {
	Properties map[string]json.RawMessage `json:"properties"`
	Defs       map[string]struct {
		Properties map[string]json.RawMessage `json:"properties"`
	} `json:"$defs"`
}

func TestSchema_CoversEveryField(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "schema", "porch.plan.schema-1.json"))
	require.NoError(t, err)

	var schema schemaDoc
	require.NoError(t, json.Unmarshal(data, &schema))

	check := func(def string, props map[string]json.RawMessage, typ reflect.Type) {
		fields := jsonFields(typ)
		for _, f := range fields {
			assert.Contains(t, props, f, "%s: field %s of %s is not in the schema", def, f, typ.Name())
		}

		for p := range props {
			assert.Contains(t, fields, p, "%s: schema property %s is not a field of %s", def, p, typ.Name())
		}
	}

	check("plan", schema.Properties, reflect.TypeFor[Plan]())

	for def, typ := range map[string]reflect.Type{
		"node":        reflect.TypeFor[Node](),
		"shellSpec":   reflect.TypeFor[ShellSpec](),
		"pwshSpec":    reflect.TypeFor[PwshSpec](),
		"readySpec":   reflect.TypeFor[ReadySpec](),
		"serviceSpec": reflect.TypeFor[ServiceSpec](),
		"batchSpec":   reflect.TypeFor[BatchSpec](),
		"forEachSpec": reflect.TypeFor[ForEachSpec](),
		"copyCwdSpec": reflect.TypeFor[CopyCwdSpec](),
	} {
		d, ok := schema.Defs[def]
		require.True(t, ok, "schema has no $defs/%s", def)
		check(def, d.Properties, typ)
	}
}
