// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

package expression

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/expr-lang/expr"
	"github.com/expr-lang/expr/ast"
	"github.com/expr-lang/expr/parser"
	"github.com/expr-lang/expr/vm"
)

// Names of the values and functions an expression can use.
const (
	EnvKey        = "env"
	CommandsKey   = "commands"
	OutputsKey    = "outputs"
	FuncExists    = "exists"
	FuncSuccess   = "success"
	FuncFailure   = "failure"
	FuncCancelled = "cancelled"
	FuncAlways    = "always"

	placeholderOpen  = "${{"
	placeholderClose = "}}"
)

// statusFuncs are the functions that read the status of the run.
var statusFuncs = []string{FuncSuccess, FuncFailure, FuncCancelled, FuncAlways}

var (
	// ErrCompile is returned when an expression cannot be compiled.
	ErrCompile = errors.New("invalid expression")
	// ErrEval is returned when an expression cannot be evaluated.
	ErrEval = errors.New("could not evaluate expression")
	// ErrUnterminated is returned when a placeholder has no closing braces.
	ErrUnterminated = errors.New("unterminated " + placeholderOpen + " placeholder")
)

// Env holds what an expression can read when it is evaluated.
type Env struct {
	// Vars are the environment variables the command will see.
	Vars map[string]string
	// Outputs are the outputs of earlier commands, by command id and output name.
	Outputs map[string]map[string]string
	// Exists reports whether a path exists. Nil means it always reports false.
	Exists func(path string) bool
	// Success, Failure and Cancelled report the status of the run so far. Nil means false.
	Success   func() bool
	Failure   func() bool
	Cancelled func() bool
}

// toMap returns the map an expression is run against.
func (e Env) toMap() map[string]any {
	vars := e.Vars
	if vars == nil {
		vars = map[string]string{}
	}

	commands := make(map[string]map[string]map[string]string, len(e.Outputs))
	for id, outs := range e.Outputs {
		commands[id] = map[string]map[string]string{OutputsKey: outs}
	}

	return map[string]any{
		EnvKey:        vars,
		CommandsKey:   commands,
		FuncExists:    orFalse1(e.Exists),
		FuncSuccess:   orFalse(e.Success),
		FuncFailure:   orFalse(e.Failure),
		FuncCancelled: orFalse(e.Cancelled),
		FuncAlways:    func() bool { return true },
	}
}

func orFalse(f func() bool) func() bool {
	if f == nil {
		return func() bool { return false }
	}

	return f
}

func orFalse1(f func(string) bool) func(string) bool {
	if f == nil {
		return func(string) bool { return false }
	}

	return f
}

// compileOptions are the options every expression is compiled with. The prototype env gives the
// compiler the function signatures; members of env and commands are looked up at run time.
// Optimization is off: it folds expressions such as true || failure() to true, which would hide
// a call to a status function from UsesStatusFunc.
func compileOptions() []expr.Option {
	return []expr.Option{expr.Env(Env{}.toMap()), expr.Optimize(false)}
}

// Program is a compiled if expression.
type Program struct {
	src     string
	program *vm.Program
	status  bool
}

// Compile compiles an if expression, which must evaluate to a boolean.
// The expression may also be written as a single placeholder, as in GitHub Actions.
func Compile(src string) (*Program, error) {
	src = trimPlaceholder(src)

	p, err := expr.Compile(src, append(compileOptions(), expr.AsBool())...)
	if err != nil {
		return nil, fmt.Errorf("%w %q: %w", ErrCompile, src, err)
	}

	return &Program{src: src, program: p, status: callsAny(p, statusFuncs)}, nil
}

func trimPlaceholder(src string) string {
	s := strings.TrimSpace(src)
	if strings.HasPrefix(s, placeholderOpen) && strings.HasSuffix(s, placeholderClose) &&
		strings.Count(s, placeholderOpen) == 1 {
		return strings.TrimSpace(s[len(placeholderOpen) : len(s)-len(placeholderClose)])
	}

	return s
}

// String returns the source of the expression.
func (p *Program) String() string {
	return p.src
}

// IsStatic reports whether the expression reads nothing that is only known when the command runs:
// no env, commands, $env, exists(), status function or clock (now(), date() with no arguments). A static
// expression can be evaluated when the plan is made.
func (p *Program) IsStatic() bool {
	return !readsRun(p.program.Node())
}

// readsRun reports whether an expression reads something that is only known when the command runs.
func readsRun(node ast.Node) bool {
	// $env is expr's name for the whole environment the expression runs with.
	v := &identFinder{names: append([]string{EnvKey, CommandsKey, FuncExists, "$env"}, statusFuncs...)}
	ast.Walk(&node, v)

	return v.found
}

type identFinder struct {
	names []string
	found bool
}

// Visit implements ast.Visitor.
func (v *identFinder) Visit(node *ast.Node) {
	switch n := (*node).(type) {
	case *ast.IdentifierNode:
		if slices.Contains(v.names, n.Value) {
			v.found = true
		}
	case *ast.BuiltinNode:
		// The clock is read when the expression runs.
		if n.Name == "now" || (n.Name == "date" && len(n.Arguments) == 0) {
			v.found = true
		}
	}
}

// UsesStatusFunc reports whether the expression calls success(), failure(), cancelled() or always().
func (p *Program) UsesStatusFunc() bool {
	return p.status
}

// Eval evaluates the expression.
func (p *Program) Eval(env Env) (bool, error) {
	out, err := expr.Run(p.program, env.toMap())
	if err != nil {
		return false, fmt.Errorf("%w %q: %w", ErrEval, p.src, err)
	}

	b, _ := out.(bool)

	return b, nil
}

type callFinder struct {
	names []string
	found bool
}

// Visit implements ast.Visitor.
func (v *callFinder) Visit(node *ast.Node) {
	call, ok := (*node).(*ast.CallNode)
	if !ok {
		return
	}

	if id, ok := call.Callee.(*ast.IdentifierNode); ok && slices.Contains(v.names, id.Value) {
		v.found = true
	}
}

func callsAny(p *vm.Program, names []string) bool {
	node := p.Node()
	v := &callFinder{names: names}
	ast.Walk(&node, v)

	return v.found
}

// HasPlaceholder reports whether s contains a placeholder.
func HasPlaceholder(s string) bool {
	return strings.Contains(s, placeholderOpen)
}

// forEachPlaceholder calls fn with the source of each placeholder in s, and builds s with each
// placeholder replaced by what fn returns.
func forEachPlaceholder(s string, fn func(src string) (string, error)) (string, error) {
	var sb strings.Builder

	rest := s

	for {
		i := strings.Index(rest, placeholderOpen)
		if i < 0 {
			sb.WriteString(rest)

			return sb.String(), nil
		}

		sb.WriteString(rest[:i])
		rest = rest[i+len(placeholderOpen):]

		end := findClose(rest)
		if end < 0 {
			return "", fmt.Errorf("%w in %q", ErrUnterminated, s)
		}

		v, err := fn(strings.TrimSpace(rest[:end]))
		if err != nil {
			return "", err
		}

		sb.WriteString(v)

		rest = rest[end+len(placeholderClose):]
	}
}

// Literals returns the literal text in s: each segment outside its placeholders, each string
// literal in their expressions, except member names such as the 'token' in
// commands.x.outputs['token'], and the value of each placeholder that reads nothing from the run,
// such as ${{ 12345678 }}. Placeholders may span lines. It returns an error for an unterminated
// placeholder or an expression that does not parse. dynamic reports whether every placeholder
// reads something from the run.
func Literals(s string) (literals []string, dynamic bool, err error) {
	dynamic = true
	rest := s

	for {
		i := strings.Index(rest, placeholderOpen)
		if i < 0 {
			return append(literals, rest), dynamic, nil
		}

		literals = append(literals, rest[:i])
		rest = rest[i+len(placeholderOpen):]

		end := findClose(rest)
		if end < 0 {
			return nil, false, fmt.Errorf("%w in %q", ErrUnterminated, s)
		}

		src := strings.TrimSpace(rest[:end])

		tree, err := parser.Parse(src)
		if err != nil {
			return nil, false, fmt.Errorf("%w %q: %w", ErrCompile, src, err)
		}

		v := &stringFinder{}
		ast.Walk(&tree.Node, v)
		literals = append(literals, v.strings...)

		if !readsRun(tree.Node) {
			dynamic = false

			if out, err := Interpolate(placeholderOpen+src+placeholderClose, Env{}); err == nil {
				literals = append(literals, out)
			}
		}

		rest = rest[end+len(placeholderClose):]
	}
}

// stringFinder collects the string and number literals of an expression that are not member names
// or indices, such as the 'token' in outputs['token'] or the 0 in list[0].
type stringFinder struct {
	strings []string
}

// Visit implements ast.Visitor. Children are visited before their parent, so a member name is
// collected before its member node is seen; it is removed again then.
func (v *stringFinder) Visit(node *ast.Node) {
	switch n := (*node).(type) {
	case *ast.StringNode:
		v.strings = append(v.strings, n.Value)
	case *ast.IntegerNode:
		v.strings = append(v.strings, strconv.Itoa(n.Value))
	case *ast.FloatNode:
		v.strings = append(v.strings, strconv.FormatFloat(n.Value, 'f', -1, 64))
	case *ast.MemberNode:
		if lit := literalText(n.Property); lit != "" {
			if i := slices.Index(v.strings, lit); i >= 0 {
				v.strings = slices.Delete(v.strings, i, i+1)
			}
		}
	}
}

// literalText returns the text stringFinder collects for a literal node, or "".
func literalText(n ast.Node) string {
	switch l := n.(type) {
	case *ast.StringNode:
		return l.Value
	case *ast.IntegerNode:
		return strconv.Itoa(l.Value)
	}

	return ""
}

// findClose returns the index of the }} that ends a placeholder whose expression starts s, or -1.
// A }} inside a quoted string, or one that closes a map literal in the expression, does not count.
func findClose(s string) int {
	var (
		quote byte
		depth int
	)

	for i := 0; i < len(s); i++ {
		ch := s[i]

		switch {
		case quote != 0:
			switch {
			case ch == '\\' && quote != '`':
				i++ // skip the escaped character; a backtick string is raw and has no escapes
			case ch == quote:
				quote = 0
			}
		case ch == '\'' || ch == '"' || ch == '`':
			quote = ch
		case ch == '{':
			depth++
		case ch == '}' && depth > 0:
			depth--
		case ch == '}' && strings.HasPrefix(s[i:], placeholderClose):
			return i
		}
	}

	return -1
}

func compileValue(src string) (*vm.Program, error) {
	p, err := expr.Compile(src, compileOptions()...)
	if err != nil {
		return nil, fmt.Errorf("%w %q: %w", ErrCompile, src, err)
	}

	return p, nil
}

// Interpolate replaces each placeholder in s with the value of its expression. A nil value
// becomes "". A string without placeholders is returned unchanged.
func Interpolate(s string, env Env) (string, error) {
	if !HasPlaceholder(s) {
		return s, nil
	}

	vars := env.toMap()

	return forEachPlaceholder(s, func(src string) (string, error) {
		p, err := compileValue(src)
		if err != nil {
			return "", err
		}

		out, err := expr.Run(p, vars)
		if err != nil {
			return "", fmt.Errorf("%w %q: %w", ErrEval, src, err)
		}

		if out == nil {
			return "", nil
		}

		return fmt.Sprint(out), nil
	})
}

// CheckPlaceholders compiles every placeholder in s without evaluating it, so a mistake is
// reported when the configuration is loaded.
func CheckPlaceholders(s string) error {
	_, err := forEachPlaceholder(s, func(src string) (string, error) {
		_, err := compileValue(src)

		return "", err
	})

	return err
}
