package eval

import (
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/taigrr/goat/cfg"
	"github.com/taigrr/goat/stdlib"
	"github.com/taigrr/goat/tla/ast"
	"github.com/taigrr/goat/tla/lexer"
	"github.com/taigrr/goat/tla/parser"
	"github.com/taigrr/goat/tla/value"
)

// Pred is a named predicate from the configuration (invariant, constraint, property).
type Pred struct {
	Name string
	Node Node
	Def  *Def
}

func (s *Spec) denyIO(op string) {
	if s.Sandbox {
		value.Fail("%s is disabled: the model checker runs sandboxed (no commands, no file writes).", op)
	}
}

// NotBoolean raises the error for a predicate whose value v is not a boolean; TLC locates
// it at the whole definition, in an unnamed module.
func (p Pred) NotBoolean(v value.Value) {
	loc := nodeLoc(p.Node)
	if p.Def != nil && p.Def.opDef != nil {
		loc = SpanString(p.Def.opDef.Span, "?")
	}
	panic(&value.Error{Msg: "Attempted to evaluate an expression as a boolean, but it was the non-boolean value:\n" + value.String(v), Loc: loc})
}

// Spec is a loaded specification with its model configuration.
type Spec struct {
	Name     string
	Path     string
	Dir      string
	Cfg      *cfg.Config
	Vars     []string
	VarOrder []int // the order TLC prints variables in

	root      *modScope
	embedded  map[string]bool
	modules   map[string]*ast.Module
	readOrder []string

	Init    Node
	Next    Node
	Actions []*Action

	Invariants        []Pred
	Constraints       []Pred
	ActionConstraints []Pred
	Properties        []Pred
	ImpliedInvariants []Pred
	ImpliedActions    []Pred
	Temporal          []Pred
	InitPredicates    []Pred
	Perms             []map[value.Model]value.Model
	Fairness          []Node
	Assumes           []AssumeInfo

	CheckDeadlock bool
	// Sandbox disables the operators that run commands or write files, and empties IOEnv.
	Sandbox  bool
	View     Node
	Alias    Node
	Symmetry Node

	out    *printer
	rng    *rand.Rand
	rngMu  sync.Mutex
	regsMu sync.Mutex
	regs   map[int64]value.Value
	// Stats is consulted by TLCGet("distinct") and friends.
	Stats func() Stats
}

// Stats are the search statistics TLCGet reports.
type Stats struct {
	Generated, Distinct, Queue, Diameter int64
}

// AssumeInfo is an ASSUME of the specification.
type AssumeInfo struct {
	Node Node
	Span ast.Span
	Mod  string
}

// Worker is the per-thread evaluation state.
type Worker struct {
	Level int64
	// NoCopy passes successor states to the callback in a buffer that is reused afterwards.
	NoCopy bool
	// Scratch is a buffer for the checker's use.
	Scratch []byte
	// Arena and StateBuf hold the decoded state being expanded (see value.Arena).
	Arena    value.Arena
	StateBuf []value.Value
	gen      *gen
}

// LoadError is an error found while loading a specification.
type LoadError struct {
	// Kind is "parse", "semantic" or "config".
	Kind string
	Msg  string
	Mod  string
	Err  error
}

func (e *LoadError) Error() string { return e.Msg }

// SetOutput directs Print/PrintT output.
func (s *Spec) SetOutput(p func(string)) { s.out = &printer{w: lineWriter(p)} }

type lineWriter func(string)

func (f lineWriter) Write(b []byte) (int, error) {
	f(strings.TrimSuffix(string(b), "\n"))
	return len(b), nil
}

func (s *Spec) rand(n int) int {
	s.rngMu.Lock()
	defer s.rngMu.Unlock()
	if s.rng == nil {
		s.rng = rand.New(rand.NewSource(0))
	}
	return s.rng.Intn(n)
}

func (s *Spec) tlcGet(c *Ctx, k value.Value) value.Value {
	switch x := k.(type) {
	case value.Int:
		s.regsMu.Lock()
		defer s.regsMu.Unlock()
		if v, ok := s.regs[int64(x)]; ok {
			return v
		}
		value.Fail("TLCGet(%d) was not set.", x)
	case value.Str:
		var st Stats
		if s.Stats != nil {
			st = s.Stats()
		}
		switch x.Text() {
		case "level":
			if c.W != nil {
				return value.Int(c.W.Level)
			}
			return value.Int(0)
		case "distinct":
			return value.Int(st.Distinct)
		case "generated":
			return value.Int(st.Generated)
		case "queue":
			return value.Int(st.Queue)
		case "diameter":
			return value.Int(st.Diameter)
		case "duration":
			return value.Int(0)
		}
	}
	value.Fail("TLCGet(%s) is not supported.", value.String(k))
	return nil
}

func (s *Spec) tlcSet(c *Ctx, k, v value.Value) {
	i, ok := k.(value.Int)
	if !ok {
		value.Fail("The first argument of TLCSet should be a positive integer, but instead it is:\n%s", value.String(k))
	}
	s.regsMu.Lock()
	if s.regs == nil {
		s.regs = map[int64]value.Value{}
	}
	s.regs[int64(i)] = v
	s.regsMu.Unlock()
}

// internTokens interns identifiers and strings in the order they appear, as TLC does when it
// reads the configuration and then the modules.
func internTokens(src string) {
	toks, _ := lexer.Tokenize(src)
	for _, t := range toks {
		switch t.Kind {
		case lexer.Ident, lexer.Keyword:
			value.Intern(t.Text)
		case lexer.String:
			value.Intern(t.Str)
		}
	}
}

// Load reads the specification at path and the configuration text.
func Load(path string, cfgText string) (s *Spec, err error) {
	c, cerr := cfg.Parse(cfgText)
	if cerr != nil {
		return nil, &LoadError{Kind: "config", Msg: cerr.Error(), Err: cerr}
	}
	internTokens(cfgText)
	src, rerr := os.ReadFile(path)
	if rerr != nil {
		return nil, &LoadError{Kind: "parse", Msg: rerr.Error(), Err: rerr}
	}
	s = &Spec{Path: path, Dir: filepath.Dir(path), Cfg: c, modules: map[string]*ast.Module{}}
	if i := headerIndex(string(src)); i >= 0 {
		internTokens(string(src)[i:])
	}
	mod, perr := parser.ParseModule(string(src))
	if perr != nil {
		return nil, &LoadError{Kind: "parse", Msg: perr.Error(), Err: perr, Mod: strings.TrimSuffix(filepath.Base(path), ".tla")}
	}
	s.Name = mod.Name
	s.modules[mod.Name] = mod
	s.readOrder = append(s.readOrder, mod.Name)
	defer func() {
		if r := recover(); r != nil {
			switch e := r.(type) {
			case *CompileError:
				err = &LoadError{Kind: "semantic", Msg: e.Msg, Err: e, Mod: s.Name}
			case *LoadError:
				err = e
			case *value.Error:
				err = &LoadError{Kind: "semantic", Msg: e.Msg, Err: e, Mod: s.Name}
			default:
				panic(r)
			}
		}
	}()
	s.root = &modScope{name: mod.Name, syms: map[string]*sym{}, spec: s}
	tracker := &symTracker{}
	s.loadInto(s.root, mod, tracker, map[string]bool{})
	s.VarOrder = tracker.varOrder(len(s.Vars))
	s.bindConfig()
	return s, nil
}

var headerRe = parserHeader()

func parserHeader() func(string) int {
	return func(src string) int {
		for i := 0; i+4 <= len(src); i++ {
			if strings.HasPrefix(src[i:], "----") {
				j := i
				for j < len(src) && src[j] == '-' {
					j++
				}
				k := j
				for k < len(src) && (src[k] == ' ' || src[k] == '\t') {
					k++
				}
				if strings.HasPrefix(src[k:], "MODULE") {
					return i
				}
				i = j
			}
		}
		return -1
	}
}

func headerIndex(src string) int { return headerRe(src) }

func (s *Spec) readModule(name string) *ast.Module {
	if m, ok := s.modules[name]; ok {
		return m
	}
	path := filepath.Join(s.Dir, name+".tla")
	src, err := os.ReadFile(path)
	embedded := false
	if err != nil {
		text, ok := stdlib.Module(name)
		if !ok {
			panic(&LoadError{Kind: "semantic", Msg: fmt.Sprintf("Cannot find source file for module %s.", name), Mod: name})
		}
		src, embedded = []byte(text), true
	}
	if i := headerIndex(string(src)); i >= 0 {
		internTokens(string(src)[i:])
	}
	m, perr := parser.ParseModule(string(src))
	if perr != nil {
		panic(&LoadError{Kind: "parse", Msg: perr.Error(), Err: perr, Mod: name})
	}
	s.modules[name] = m
	if !embedded {
		s.readOrder = append(s.readOrder, name)
	} else {
		if s.embedded == nil {
			s.embedded = map[string]bool{}
		}
		s.embedded[name] = true
	}
	return m
}

// ModuleOrder lists the modules read from files, in the order they were read.
func (s *Spec) ModuleOrder() []string { return s.readOrder }

// SemanticOrder lists the user modules with every module after the modules it depends on.
func (s *Spec) SemanticOrder() []string {
	var out []string
	seen := map[string]bool{}
	var visit func(name string)
	visit = func(name string) {
		if seen[name] {
			return
		}
		seen[name] = true
		m := s.modules[name]
		if m == nil {
			return
		}
		deps := append([]string(nil), m.Extends...)
		walk := func(us []ast.Unit) {
			for _, u := range us {
				if in, ok := u.(*ast.Instance); ok {
					deps = append(deps, in.Module)
				}
			}
		}
		walk(m.Units)
		for _, d := range deps {
			visit(d)
		}
		out = append(out, name)
	}
	visit(s.Name)
	return out
}

// symTracker models TLC's symbol table (a java.util.Hashtable keyed by name) to reproduce the
// order in which TLC lists variables.
type symTracker struct {
	count   int
	entries []trackedSym // tracked insertions (variables) with their insertion index
	names   map[string]bool
}

type trackedSym struct {
	name  string
	index int
	vidx  int
}

const sanyBuiltins = 72

func (t *symTracker) add(name string, vidx int) {
	if t.names == nil {
		t.names = map[string]bool{}
	}
	if t.names[name] {
		return
	}
	t.names[name] = true
	if vidx >= 0 {
		t.entries = append(t.entries, trackedSym{name, sanyBuiltins + t.count, vidx})
	}
	t.count++
}

func javaHash(s string) int32 {
	var h int32
	for _, r := range s {
		if r >= 0x10000 {
			r -= 0x10000
			h = 31*h + int32(0xD800+(r>>10))
			h = 31*h + int32(0xDC00+(r&0x3FF))
			continue
		}
		h = 31*h + int32(r)
	}
	return h
}

// varOrder simulates the Hashtable's bucket layout and returns the variables in TLC's order.
func (t *symTracker) varOrder(nvars int) []int {
	total := sanyBuiltins + t.count
	capacity, threshold := 11, 8
	tab := make([][]trackedSym, capacity) // each bucket: head first
	next := 0
	for i := 0; i < total; i++ {
		if i >= threshold {
			nc := capacity*2 + 1
			nt := make([][]trackedSym, nc)
			for b := capacity - 1; b >= 0; b-- {
				for _, e := range tab[b] {
					idx := int(javaHash(e.name)&0x7fffffff) % nc
					nt[idx] = append([]trackedSym{e}, nt[idx]...)
				}
			}
			tab, capacity, threshold = nt, nc, int(float64(nc)*0.75)
		}
		if next < len(t.entries) && t.entries[next].index == i {
			e := t.entries[next]
			idx := int(javaHash(e.name)&0x7fffffff) % capacity
			tab[idx] = append([]trackedSym{e}, tab[idx]...)
			next++
		}
	}
	var enum []int
	for b := capacity - 1; b >= 0; b-- {
		for _, e := range tab[b] {
			enum = append(enum, e.vidx)
		}
	}
	out := make([]int, 0, len(enum))
	for i := len(enum) - 1; i >= 0; i-- {
		out = append(out, enum[i])
	}
	if len(out) != nvars {
		out = out[:0]
		for i := 0; i < nvars; i++ {
			out = append(out, i)
		}
	}
	return out
}

// loadInto adds the declarations and definitions of mod (and the modules it extends) to scope.
func (s *Spec) loadInto(scope *modScope, mod *ast.Module, tr *symTracker, done map[string]bool) {
	if done[mod.Name] {
		return
	}
	done[mod.Name] = true
	for _, ext := range mod.Extends {
		if std, ok := stdModules[ext]; ok {
			s.addStd(scope, ext, std, tr)
			continue
		}
		s.loadInto(scope, s.readModule(ext), tr, done)
	}
	for _, u := range mod.Units {
		s.addUnit(scope, mod, u, tr, false)
	}
}

func (s *Spec) addStd(scope *modScope, name string, std map[string]builtin, tr *symTracker) {
	names, _ := StdModuleExports(name)
	for _, n := range names {
		b := std[n]
		if tr != nil && !untracked[name][n] {
			tr.add(n, -1)
		}
		if _, exists := scope.syms[n]; exists {
			continue
		}
		scope.add(n, &sym{kind: symDef, name: n, def: &Def{Name: n, Module: name, builtin: b.fn, builtinLevel: b.level,
			Params: make([]ast.OpDecl, b.arity)}})
	}
}

func (s *Spec) addUnit(scope *modScope, mod *ast.Module, u ast.Unit, tr *symTracker, instance bool) {
	track := func(name string, vidx int) {
		if tr != nil {
			tr.add(name, vidx)
		}
	}
	switch x := u.(type) {
	case *ast.Constants:
		for _, d := range x.Decls {
			track(d.Name, -1)
			if instance {
				continue
			}
			scope.add(d.Name, &sym{kind: symConst, name: d.Name, cname: d.Name})
		}
	case *ast.Variables:
		for _, v := range x.Names {
			if instance {
				track(v.Name, -1)
				continue
			}
			idx := len(s.Vars)
			s.Vars = append(s.Vars, v.Name)
			track(v.Name, idx)
			scope.add(v.Name, &sym{kind: symVar, name: v.Name, vidx: idx})
		}
	case *ast.OpDef:
		track(x.Name, -1)
		if b, ok := overrides[mod.Name][x.Name]; ok && s.embedded[mod.Name] {
			scope.add(x.Name, &sym{kind: symDef, name: x.Name, def: &Def{Name: x.Name, Module: mod.Name, builtin: b.fn,
				builtinLevel: b.level, Params: x.Params, Local: x.Local}})
			return
		}
		scope.add(x.Name, &sym{kind: symDef, name: x.Name, def: &Def{Name: x.Name, Module: mod.Name, Params: x.Params,
			BodySpan: x.Body.GetSpan(), opDef: x, scope: scope, Local: x.Local}})
	case *ast.FuncDef:
		track(x.Name, -1)
		scope.add(x.Name, &sym{kind: symDef, name: x.Name, def: &Def{Name: x.Name, Module: mod.Name,
			BodySpan: x.Body.GetSpan(), funcDef: x, scope: scope, Local: x.Local}})
	case *ast.Instance:
		inst := s.instantiate(scope, x)
		if x.Name != "" {
			track(x.Name, -1)
			scope.add(x.Name, &sym{kind: symInstance, name: x.Name, inst: inst})
			return
		}
		for _, n := range inst.order {
			sy := inst.syms[n]
			if sy.kind == symDef && !sy.def.Local {
				track(n, -1)
				if _, ok := scope.syms[n]; !ok {
					scope.add(n, sy)
				}
			}
		}
	case *ast.Assume:
		if x.Name != "" {
			track(x.Name, -1)
			od := &ast.OpDef{Span: x.Span, Name: x.Name, Body: x.Expr}
			scope.add(x.Name, &sym{kind: symDef, name: x.Name, def: &Def{Name: x.Name, Module: mod.Name,
				BodySpan: x.Expr.GetSpan(), opDef: od, scope: scope}})
		}
		if !instance && x.Kind != "AXIOM" {
			s.Assumes = append(s.Assumes, AssumeInfo{Node: lazyNode(scope, x.Expr), Span: x.Expr.GetSpan(), Mod: mod.Name})
		}
	case *ast.Theorem:
		if x.Name != "" {
			track(x.Name, -1)
			od := &ast.OpDef{Span: x.Span, Name: x.Name, Body: x.Expr}
			scope.add(x.Name, &sym{kind: symDef, name: x.Name, def: &Def{Name: x.Name, Module: mod.Name,
				BodySpan: x.Expr.GetSpan(), opDef: od, scope: scope}})
		}
	}
}

// lazyNode wraps an expression compiled on first use (after the configuration is bound).
func lazyNode(scope *modScope, e ast.Expr) Node {
	return &nDeferred{base: base{sp: e.GetSpan(), lvl: LConst}, scope: scope, e: e}
}

type nDeferred struct {
	base
	scope *modScope
	e     ast.Expr
	n     Node
}

func (d *nDeferred) get() Node {
	if d.n == nil {
		cs := &compScope{mod: d.scope}
		d.n = cs.expr(d.e)
	}
	return d.n
}

// Resolve compiles a deferred node.
func Resolve(n Node) Node {
	if d, ok := n.(*nDeferred); ok {
		return d.get()
	}
	return n
}

// instantiate builds the scope of INSTANCE M WITH subs inside scope.
func (s *Spec) instantiate(outer *modScope, x *ast.Instance) *modScope {
	if std, ok := stdModules[x.Module]; ok {
		inst := &modScope{name: x.Module, syms: map[string]*sym{}, spec: s}
		s.addStd(inst, x.Module, std, nil)
		return inst
	}
	m := s.readModule(x.Module)
	inst := &modScope{name: m.Name, syms: map[string]*sym{}, spec: s}
	subs := map[string]ast.Expr{}
	for _, sb := range x.Subs {
		subs[sb.Name] = sb.Expr
	}
	// parameters (constants and variables of M, including those it extends) are substituted
	var params []string
	var collect func(m *ast.Module, seen map[string]bool)
	collect = func(m *ast.Module, seen map[string]bool) {
		if seen[m.Name] {
			return
		}
		seen[m.Name] = true
		for _, e := range m.Extends {
			if std, ok := stdModules[e]; ok {
				s.addStd(inst, e, std, nil)
				continue
			}
			collect(s.readModule(e), seen)
		}
		for _, u := range m.Units {
			switch d := u.(type) {
			case *ast.Constants:
				for _, c := range d.Decls {
					params = append(params, c.Name)
				}
			case *ast.Variables:
				for _, v := range d.Names {
					params = append(params, v.Name)
				}
			}
		}
	}
	collect(m, map[string]bool{})
	instID := int(instCounter.Add(1))
	inst.instID, inst.nparams = instID, len(x.Params)
	for _, p := range params {
		cs := &compScope{mod: outer}
		if len(x.Params) > 0 {
			names := make([]string, len(x.Params))
			kinds := make([]slotKind, len(x.Params))
			for i, pp := range x.Params {
				names[i] = pp.Name
				if pp.Arity > 0 {
					kinds[i] = slotOp
				}
			}
			cs.frames = append(cs.frames, frame{names: names, kinds: kinds})
		}
		var node Node
		if e, ok := subs[p]; ok {
			node = cs.expr(e)
			if len(x.Params) > 0 {
				n := &nInstArg{inst: instID, x: node}
				n.sp, n.lvl = node.span(), max(node.level(), LState)
				node = n
			}
		} else {
			if outer.lookup(p) == nil {
				cfail(x.Span, "The constant or variable %s of module %s is not substituted in the INSTANCE and is not defined.", p, m.Name)
			}
			node = cs.name(p, x.Span)
		}
		inst.add(p, &sym{kind: symSubst, name: p, node: node})
	}
	var addAll func(m *ast.Module, seen map[string]bool)
	addAll = func(m *ast.Module, seen map[string]bool) {
		if seen[m.Name] {
			return
		}
		seen[m.Name] = true
		for _, e := range m.Extends {
			if _, ok := stdModules[e]; !ok {
				addAll(s.readModule(e), seen)
			}
		}
		for _, u := range m.Units {
			switch u.(type) {
			case *ast.Constants, *ast.Variables:
				continue
			}
			s.addUnit(inst, m, u, nil, true)
		}
	}
	addAll(m, map[string]bool{})
	return inst
}

// --- configuration ---

func configValue(v cfg.Value) value.Value {
	switch v.Kind {
	case cfg.Int:
		return value.Int(v.Int)
	case cfg.Str:
		return value.Intern(v.Str)
	case cfg.Bool:
		return value.Bool(v.Bool)
	case cfg.ModelValue:
		return value.Model(value.Intern(v.Str))
	case cfg.Set:
		elems := make([]value.Value, len(v.Elems))
		for i, e := range v.Elems {
			elems[i] = configValue(e)
		}
		return value.NewSet(elems)
	case cfg.Tuple:
		elems := make([]value.Value, len(v.Elems))
		for i, e := range v.Elems {
			elems[i] = configValue(e)
		}
		return &value.Tuple{Elems: elems}
	}
	return nil
}

func configErr(f string, a ...any) {
	panic(&LoadError{Kind: "config", Msg: fmt.Sprintf(f, a...)})
}

func (s *Spec) bindConfig() {
	c := s.Cfg
	for _, k := range c.Constants {
		sy := s.root.lookup(k.Name)
		if sy == nil {
			// TLC ignores assignments to names the spec does not declare only for definitions it overrides
			continue
		}
		switch {
		case k.Value != nil:
			v := configValue(*k.Value)
			if sy.kind == symConst {
				sy.val = v
			} else if sy.kind == symDef {
				// overriding a definition with a value
				*sy = sym{kind: symConst, name: k.Name, val: v}
			}
		case k.Subst != "":
			d := s.root.lookup(k.Subst)
			if d == nil || d.kind != symDef {
				configErr("The configuration file substitutes for %s with the undefined identifier %s.", k.Name, k.Subst)
			}
			*sy = sym{kind: symDef, name: k.Name, def: d.def}
		}
	}
	for _, n := range s.root.order {
		sy := s.root.syms[n]
		if sy.kind == symConst && sy.val == nil {
			configErr("The constant parameter %s is not assigned a value by the configuration file.", n)
		}
	}
	s.CheckDeadlock = true
	if c.CheckDeadlock != nil {
		s.CheckDeadlock = *c.CheckDeadlock
	}
	def := func(what, name string) *Def {
		sy := s.root.lookup(name)
		if sy == nil || sy.kind != symDef {
			configErr("The %s %s specified in the configuration file\nis not defined in the specification.", what, name)
		}
		return sy.def
	}
	ref := func(d *Def) Node {
		n := &nDef{d: d}
		n.sp, n.lvl, n.mod = d.BodySpan, d.Level(), d.Module
		return n
	}
	switch {
	case c.Spec != "":
		d := def("specification", c.Spec)
		s.splitSpec(ref(d))
		if s.Init == nil || s.Next == nil {
			configErr("The specification %s does not have the form Init /\\ [][Next]_vars.", c.Spec)
		}
	case c.Init == "" && c.Next == "":
		// no behaviour: only the assumptions are checked
	default:
		if c.Init == "" {
			configErr("The configuration file did not specify the initial state predicate.")
		}
		s.Init = ref(def("initial predicate", c.Init))
		if c.Next == "" {
			configErr("The configuration file did not specify the next state predicate.")
		}
		s.Next = ref(def("next state action", c.Next))
	}
	for _, n := range c.Invariants {
		d := def("invariant", n)
		s.Invariants = append(s.Invariants, Pred{Name: n, Node: ref(d), Def: d})
	}
	for _, n := range c.Constraints {
		d := def("constraint", n)
		s.Constraints = append(s.Constraints, Pred{Name: n, Node: ref(d), Def: d})
	}
	for _, n := range c.ActionConstraints {
		d := def("action constraint", n)
		s.ActionConstraints = append(s.ActionConstraints, Pred{Name: n, Node: ref(d), Def: d})
	}
	for _, n := range c.Properties {
		d := def("property", n)
		s.Properties = append(s.Properties, Pred{Name: n, Node: ref(d), Def: d})
		s.classifyProperty(n, ref(d))
	}
	if c.View != "" {
		s.View = ref(def("view", c.View))
	}
	if c.Alias != "" {
		s.Alias = ref(def("alias", c.Alias))
	}
	if c.Symmetry != "" {
		s.Symmetry = ref(def("symmetry", c.Symmetry))
		pv := s.EvalConst(s.Symmetry)
		for _, f := range value.Enumerate(pv).Elems {
			keys, vals := value.FcnParts(f)
			perm := map[value.Model]value.Model{}
			for i, k := range keys {
				km, ok1 := k.(value.Model)
				vm, ok2 := vals[i].(value.Model)
				if ok1 && ok2 && km != vm {
					perm[km] = vm
				}
			}
			if len(perm) > 0 {
				s.Perms = append(s.Perms, perm)
			}
		}
	}
	for i := range s.Assumes {
		s.Assumes[i].Node = Resolve(s.Assumes[i].Node)
	}
	cc := &Ctx{S: s}
	if s.Next == nil {
		return
	}
	s.splitActions(s.Next, emptyEnv, "Next", "Next", s.Name, cc, &s.Actions)
	if d, ok := s.Next.(*nDef); ok {
		for _, a := range s.Actions {
			if a.Name == "Next" {
				a.Name, a.Op, a.Mod = d.d.Name, d.d.Name, d.d.Module
			}
		}
	}
}

// classifyProperty sorts the parts of a property into implied invariants ([]P), implied actions
// ([][A]_v) and temporal formulas.
func (s *Spec) classifyProperty(name string, n Node) {
	switch x := n.(type) {
	case *nDef:
		if x.d.builtin == nil && x.d.Level() >= LTemporal {
			s.classifyProperty(name, x.d.Body())
			return
		}
	case *nAnd:
		if x.level() >= LTemporal {
			for _, it := range x.items {
				s.classifyProperty(name, it)
			}
			return
		}
	case *nLabel:
		s.classifyProperty(name, x.x)
		return
	case *nTemporal:
		if x.op == "[]" {
			arg := x.args[0]
			if arg.level() <= LState {
				s.ImpliedInvariants = append(s.ImpliedInvariants, Pred{Name: name, Node: arg})
				return
			}
			if as, ok := arg.(*nActionSub); ok && as.box {
				s.ImpliedActions = append(s.ImpliedActions, Pred{Name: name, Node: arg})
				return
			}
		}
	}
	if n.level() <= LState {
		s.InitPredicates = append(s.InitPredicates, Pred{Name: name, Node: n})
		return
	}
	s.Temporal = append(s.Temporal, Pred{Name: name, Node: n})
}

// splitSpec finds Init, Next and fairness in a temporal specification.
func (s *Spec) splitSpec(n Node) {
	if n.level() <= LState && s.Init == nil {
		s.Init = n
		return
	}
	switch x := n.(type) {
	case *nDef:
		if x.d.builtin == nil {
			s.splitSpec(x.d.Body())
			return
		}
	case *nAnd:
		for _, it := range x.items {
			s.splitSpec(it)
		}
		return
	case *nLabel:
		s.splitSpec(x.x)
		return
	case *nTemporal:
		if x.op == "[]" {
			if as, ok := x.args[0].(*nActionSub); ok && as.box {
				s.Next = as.action
				return
			}
		}
		s.Fairness = append(s.Fairness, n)
		return
	case *nFair:
		s.Fairness = append(s.Fairness, n)
		return
	}
	if n.level() <= LState && s.Init == nil {
		s.Init = n
		return
	}
	s.Fairness = append(s.Fairness, n)
}

// Eval evaluates a state-level node in state st (for invariants and the like).
func (s *Spec) Eval(n Node, w *Worker, st []value.Value) value.Value {
	return eval(n, emptyEnv, &Ctx{Cur: st, S: s, W: w})
}

// EvalAction evaluates an action-level node on a step.
func (s *Spec) EvalAction(n Node, w *Worker, st, next []value.Value) value.Value {
	return eval(n, emptyEnv, &Ctx{Cur: st, Next: next, S: s, W: w})
}

// EvalConst evaluates a constant-level node.
func (s *Spec) EvalConst(n Node) value.Value {
	return eval(n, emptyEnv, &Ctx{S: s})
}

// Span returns a node's source span.
func Span(n Node) ast.Span { return n.span() }

// Level returns a node's level.
func Level(n Node) int { return n.level() }

// AliasFields returns the field names of the ALIAS record in the order written, if the alias is
// a record constructor.
func (s *Spec) AliasFields() []string {
	n := s.Alias
	for {
		d, ok := n.(*nDef)
		if !ok || d.d.builtin != nil {
			break
		}
		n = d.d.Body()
	}
	r, ok := n.(*nRecord)
	if !ok {
		return nil
	}
	out := make([]string, len(r.names))
	for i, nm := range r.names {
		out[i] = nm.Text()
	}
	return out
}

var orderDependentOps = map[string]bool{"Print": true, "PrintT": true, "TLCSet": true, "TLCGet": true,
	"RandomElement": true, "JavaTime": true}

// CompileAll compiles every definition reachable from the root module, so that evaluation from
// several goroutines does not compile concurrently.
func (s *Spec) CompileAll() {
	seen := map[*modScope]bool{}
	var walk func(m *modScope)
	walk = func(m *modScope) {
		if seen[m] {
			return
		}
		seen[m] = true
		for _, n := range m.order {
			sy := m.syms[n]
			switch sy.kind {
			case symDef:
				sy.def.compile()
			case symInstance:
				walk(sy.inst)
			}
		}
	}
	walk(s.root)
}

// OrderDependent reports whether the specification uses operators whose results depend on the
// order states are explored in (printing, TLC registers and statistics, randomness).
func (s *Spec) OrderDependent() bool {
	s.CompileAll()
	c := s.Cfg
	names := []string{c.Init, c.Next, c.Spec, c.View, c.Symmetry}
	names = append(names, c.Invariants...)
	names = append(names, c.Constraints...)
	names = append(names, c.ActionConstraints...)
	names = append(names, c.Properties...)
	for _, n := range names {
		if n == "" {
			continue
		}
		if sy := s.root.lookup(n); sy != nil && sy.kind == symDef && sy.def.orderDep {
			return true
		}
	}
	return false
}

// InitLocation names the initial predicate and locates its body (for simulation traces).
func (s *Spec) InitLocation() (string, ast.Span, bool) {
	if d, ok := s.Init.(*nDef); ok && d.d.opDef != nil {
		return d.d.Name, d.d.BodySpan, true
	}
	if s.Init == nil {
		return "", ast.Span{}, false
	}
	return "Init", s.Init.span(), true
}
