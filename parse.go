package goat

import (
	"errors"

	"github.com/taigrr/goat/cfg"
	"github.com/taigrr/goat/internal/run"
	"github.com/taigrr/goat/tla/ast"
	"github.com/taigrr/goat/tla/eval"
	"github.com/taigrr/goat/tla/parser"
)

// Definition is an operator or function defined in a module.
type Definition struct {
	Name  string `json:"name"`
	Arity int    `json:"arity"`
	Line  int    `json:"line"`
}

// Position is a location in a source file.
type Position struct {
	Line int `json:"line"`
	Col  int `json:"col"`
}

// SyntaxError is a parse error.
type SyntaxError struct {
	Position
	Message string `json:"message"`
}

func (e *SyntaxError) Error() string { return e.Message }

// ModuleInfo summarizes a parsed module.
type ModuleInfo struct {
	Name        string       `json:"name"`
	Extends     []string     `json:"extends,omitempty"`
	Constants   []string     `json:"constants,omitempty"`
	Variables   []string     `json:"variables,omitempty"`
	Definitions []Definition `json:"definitions,omitempty"`
	Instances   []string     `json:"instances,omitempty"`
}

// Parse parses one module's source.
func Parse(src string) (*ModuleInfo, error) {
	m, err := parser.ParseModule(src)
	if err != nil {
		var pe *parser.Error
		if errors.As(err, &pe) {
			return nil, &SyntaxError{Position{pe.Pos.Line, pe.Pos.Col}, pe.Msg}
		}
		return nil, err
	}
	info := &ModuleInfo{Name: m.Name, Extends: m.Extends}
	for _, u := range m.Units {
		switch x := u.(type) {
		case *ast.Constants:
			for _, d := range x.Decls {
				info.Constants = append(info.Constants, d.Name)
			}
		case *ast.Variables:
			for _, v := range x.Names {
				info.Variables = append(info.Variables, v.Name)
			}
		case *ast.OpDef:
			info.Definitions = append(info.Definitions, Definition{x.Name, len(x.Params), x.Span.Start.Line})
		case *ast.FuncDef:
			info.Definitions = append(info.Definitions, Definition{x.Name, 0, x.Span.Start.Line})
		case *ast.Instance:
			if x.Name != "" {
				info.Instances = append(info.Instances, x.Name+" == INSTANCE "+x.Module)
			} else {
				info.Instances = append(info.Instances, "INSTANCE "+x.Module)
			}
		}
	}
	return info, nil
}

// Validation is the outcome of loading a specification with its configuration, without
// checking it.
type Validation struct {
	OK bool `json:"ok"`
	// Kind (parse, semantic, config) and Message describe the error when not OK.
	Kind      string   `json:"kind,omitempty"`
	Message   string   `json:"message,omitempty"`
	Variables []string `json:"variables,omitempty"`
	// Actions are the disjuncts of the next-state relation, as traces name them.
	Actions    []string `json:"actions,omitempty"`
	Invariants []string `json:"invariants,omitempty"`
	Properties []string `json:"properties,omitempty"`
}

// Validate parses a specification and binds its configuration.
func Validate(src Source) (*Validation, error) {
	m := moduleName.FindStringSubmatch(src.Module)
	if m == nil {
		return &Validation{Kind: "parse", Message: "the module has no ---- MODULE Name ---- header"}, nil
	}
	if _, err := cfg.Parse(src.Config); err != nil {
		return &Validation{Kind: "config", Message: err.Error()}, nil
	}
	var v *Validation
	err := withSource(src, func(spec, _ string) error {
		run.Locked(func() { v = load(spec, src.Config) })
		return nil
	})
	return v, err
}

func load(spec, config string) *Validation {
	s, err := eval.Load(spec, config)
	if err != nil {
		var le *eval.LoadError
		if errors.As(err, &le) {
			return &Validation{Kind: le.Kind, Message: le.Msg}
		}
		return &Validation{Kind: "error", Message: err.Error()}
	}
	v := &Validation{OK: true, Variables: s.Vars, Invariants: s.Cfg.Invariants, Properties: s.Cfg.Properties}
	seen := map[string]bool{}
	for _, a := range s.Actions {
		if !seen[a.Name] {
			seen[a.Name] = true
			v.Actions = append(v.Actions, a.Name)
		}
	}
	return v
}
