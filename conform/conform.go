// Package conform checks that a recorded run of a real system (a trace of observations) is a
// behaviour of a TLA+ specification: everystate's `conform` command.
package conform

import (
	"bytes"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"

	"github.com/taigrr/goat/tla/eval"
	"github.com/taigrr/goat/tla/value"
)

// Options of a conformance check.
type Options struct {
	Hidden        int
	Stutter       bool
	Behavior      bool
	Limit         int
	NoConstraints bool
}

// Obs is one observation of the trace.
type Obs struct {
	Index, Line int
	Action      *string
	Params      *jval
	State       *jval // object, or nil
	raw         *jval
}

func (o *Obs) compact() string {
	var sb strings.Builder
	sb.WriteByte('{')
	first := true
	add := func(k string, v *jval) {
		if !first {
			sb.WriteByte(',')
		}
		first = false
		sb.WriteString(jsonQuote(k) + ":" + v.compact())
	}
	if o.Action != nil {
		add("action", &jval{Kind: jStr, Str: *o.Action})
	}
	if o.Params != nil {
		add("params", o.Params)
	}
	if o.State != nil {
		add("state", o.State)
	}
	sb.WriteByte('}')
	return sb.String()
}

// DefaultLimit is the default candidate limit (-limit).
const DefaultLimit = 100000

// Report statuses.
const (
	StatusConforms   = "conforms"
	StatusMismatch   = "mismatch"
	StatusTraceError = "trace-error"
	StatusLimit      = "limit"
	StatusInvariant  = "invariant"
)

// Exit statuses.
const (
	ExitConforms  = 0
	ExitMismatch  = 20
	ExitTrace     = 21
	ExitLimit     = 22
	ExitInvariant = 12
)

type cand struct {
	st     []value.Value
	fp     uint64
	parent *cand
	line   int // -1: unlogged
	action *eval.Action
	stut   bool
}

// Report is the outcome.
type Report struct {
	Status      string
	Name        string
	Message     string
	Line        int
	Obs         int
	Ignored     int
	Matched     int
	Candidates  int
	Failed      *Obs
	LastMatched *Obs
	LastCands   int
	Before      []string // JSON objects
	Nearest     []nearest
	Enabled     []enabled
	NoEnabled   bool // the field is present but there is nothing (initial states)
	Hints       []string
	Notes       []string
	Behavior    []*cand
	Exit        int
	diag        bool
	init        bool
	spec        *eval.Spec
	stateObs    bool
}

type diff struct{ v, observed, expected string }

type nearest struct {
	action  string // "" for an initial state
	differs []diff
}

type enabled struct {
	action   string
	produces []diff // observed: the variable's value in the spec (expected)
	matches  bool
}

type checker struct {
	s     *eval.Spec
	o     Options
	w     *eval.Worker
	nvars int
}

func (c *checker) fp(st []value.Value) uint64 {
	h := value.Seed
	for _, v := range st {
		h = value.Fingerprint(h, v)
	}
	return h
}

func (c *checker) allowed(st []value.Value, prev []value.Value) bool {
	if c.o.NoConstraints {
		return true
	}
	for _, p := range c.s.Constraints {
		if b, ok := c.s.Eval(p.Node, c.w, st).(value.Bool); ok && !bool(b) {
			return false
		}
	}
	if prev != nil {
		for _, p := range c.s.ActionConstraints {
			if b, ok := c.s.EvalAction(p.Node, c.w, prev, st).(value.Bool); ok && !bool(b) {
				return false
			}
		}
	}
	return true
}

type succ struct {
	st []value.Value
	a  *eval.Action
	ok bool // passes the constraints
}

func (c *checker) successors(st []value.Value) []succ {
	var out []succ
	for _, a := range c.s.Actions {
		c.s.Successors(c.w, a, st, func(next []value.Value) bool {
			out = append(out, succ{next, a, c.allowed(next, st)})
			return true
		})
	}
	return out
}

// Check runs a conformance check of trace (the file's text) against s.
func Check(s *eval.Spec, text string, o Options) (r *Report) {
	c := &checker{s: s, o: o, w: &eval.Worker{}, nvars: len(s.Vars)}
	r = &Report{spec: s}
	obs, ignored, terr := parseTrace(text, s)
	r.Ignored = ignored
	if terr != nil {
		r.Status, r.Message, r.Line, r.Exit = StatusTraceError, terr.msg, terr.line, ExitTrace
		return r
	}
	r.Obs = len(obs)
	limit := o.Limit
	var cands []*cand
	var lastObs *Obs
	lastCount := 0
	for k, ob := range obs {
		var next []*cand
		seen := map[uint64]bool{}
		add := func(x *cand) {
			if !seen[x.fp] {
				seen[x.fp] = true
				next = append(next, x)
			}
		}
		if k == 0 {
			var inits []*cand
			c.s.InitStates(c.w, func(st []value.Value) bool {
				if c.allowed(st, nil) {
					inits = append(inits, &cand{st: st, fp: c.fp(st), line: -1})
				}
				return true
			})
			if ob.Action == nil {
				for _, x := range c.expandHidden(inits, o.Hidden) {
					if c.stateMatches(ob, x.st) {
						y := *x
						if x.parent == nil && x.action == nil {
							y.line = ob.Line
						} else {
							y.line = ob.Line
						}
						add(&y)
					}
				}
			} else {
				for _, x := range c.step(inits, ob, o.Hidden, o.Stutter) {
					add(x)
				}
			}
			if len(next) == 0 {
				return c.mismatch(r, ob, nil, inits, lastObs, lastCount, true)
			}
		} else {
			for _, x := range c.step(cands, ob, o.Hidden, o.Stutter) {
				add(x)
			}
			if len(next) == 0 {
				if o.Behavior && len(cands) > 0 {
					r.Behavior = chain(cands[0])
				}
				return c.mismatch(r, ob, cands, nil, lastObs, lastCount, false)
			}
		}
		if len(next) > limit {
			r.Status, r.Exit = StatusLimit, ExitLimit
			r.Message = fmt.Sprintf("More than %d spec states are consistent with the trace at line %d; the check was stopped without a verdict.", limit, ob.Line)
			r.Matched, r.Failed, r.LastMatched, r.LastCands = k, ob, lastObs, lastCount
			r.Hints = []string{"Narrow the candidates: log more variables, name the action in each observation, or use a smaller -hidden. Or raise the limit with -limit N."}
			return r
		}
		cands = next
		lastObs, lastCount = ob, len(cands)
		// invariants of the configuration on the states consistent with the trace
		for _, p := range c.s.Invariants {
			bad := 0
			var first *cand
			for _, x := range cands {
				if b, ok := c.s.Eval(p.Node, c.w, x.st).(value.Bool); ok && !bool(b) {
					bad++
					if first == nil {
						first = x
					}
				}
			}
			if bad == len(cands) {
				r.Status, r.Name, r.Exit = StatusInvariant, p.Name, ExitInvariant
				r.Message = fmt.Sprintf("Invariant %s is violated by the recorded behaviour at line %d.", p.Name, ob.Line)
				r.Line, r.Matched, r.Candidates = ob.Line, k+1, len(cands)
				r.LastMatched, r.LastCands = ob, len(cands)
				r.Behavior = chain(first)
				return r
			}
			if bad > 0 {
				r.Notes = append(r.Notes, fmt.Sprintf("Invariant %s is violated in %d of the %d spec states consistent with the trace at line %d. The trace does not say which state the system was in; model-check the spec.", p.Name, bad, len(cands), ob.Line))
			}
		}
	}
	r.Status, r.Exit = StatusConforms, ExitConforms
	r.Matched, r.Candidates = len(obs), len(cands)
	if o.Behavior {
		r.Behavior = chain(cands[0])
	}
	return r
}

func chain(x *cand) []*cand {
	var out []*cand
	for ; x != nil; x = x.parent {
		out = append(out, x)
	}
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return out
}

// expandHidden returns the states reachable with up to h unlogged steps (states themselves first).
func (c *checker) expandHidden(from []*cand, h int) []*cand {
	all := append([]*cand(nil), from...)
	seen := map[uint64]bool{}
	for _, x := range from {
		seen[x.fp] = true
	}
	layer := from
	for i := 0; i < h; i++ {
		var nl []*cand
		for _, x := range layer {
			for _, sc := range c.successors(x.st) {
				if !sc.ok {
					continue
				}
				f := c.fp(sc.st)
				if seen[f] {
					continue
				}
				seen[f] = true
				y := &cand{st: sc.st, fp: f, parent: x, line: -1, action: sc.a}
				nl = append(nl, y)
			}
		}
		all = append(all, nl...)
		layer = nl
	}
	return all
}

// step matches observation ob as a step (after up to h hidden steps) from the candidates.
func (c *checker) step(cands []*cand, ob *Obs, h int, stutter bool) []*cand {
	var out []*cand
	for _, x0 := range cands {
		for _, x := range c.expandHidden([]*cand{x0}, h) {
			if stutter && ob.Action == nil && c.stateMatches(ob, x.st) {
				out = append(out, &cand{st: x.st, fp: x.fp, parent: x, line: ob.Line, stut: true})
			}
			for _, sc := range c.successors(x.st) {
				if !sc.ok || !c.actionMatches(ob, sc.a) || !c.stateMatches(ob, sc.st) {
					continue
				}
				out = append(out, &cand{st: sc.st, fp: c.fp(sc.st), parent: x, line: ob.Line, action: sc.a})
			}
		}
	}
	return out
}

func (c *checker) actionMatches(ob *Obs, a *eval.Action) bool {
	if ob.Action == nil {
		return true
	}
	if a.Op != *ob.Action {
		return false
	}
	if ob.Params == nil {
		return true
	}
	switch ob.Params.Kind {
	case jArr:
		if len(ob.Params.Arr) != len(a.Args) {
			return false
		}
		for i, p := range ob.Params.Arr {
			if !match(p, a.Args[i]) {
				return false
			}
		}
		return true
	case jObj:
		for _, m := range ob.Params.Obj {
			found := false
			for i, n := range a.Params {
				if n == m.Key {
					found = true
					if !match(m.Val, a.Args[i]) {
						return false
					}
				}
			}
			if !found {
				return false
			}
		}
		return true
	}
	return false
}

func (c *checker) stateMatches(ob *Obs, st []value.Value) bool {
	if ob.State == nil {
		return true
	}
	for _, m := range ob.State.Obj {
		if !match(m.Val, st[c.varIndex(m.Key)]) {
			return false
		}
	}
	return true
}

func (c *checker) varIndex(name string) int {
	for i, v := range c.s.Vars {
		if v == name {
			return i
		}
	}
	return -1
}

// --- matching JSON against values ---

func match(j *jval, v value.Value) bool {
	v = value.Strict(v)
	switch j.Kind {
	case jNull:
		return false
	case jBool:
		b, ok := v.(value.Bool)
		return ok && bool(b) == j.Bool
	case jNum:
		n, ok := v.(value.Int)
		f, err := strconv.ParseFloat(j.Num, 64)
		return ok && err == nil && f == math.Trunc(f) && int64(f) == int64(n)
	case jStr:
		switch x := v.(type) {
		case value.Str:
			return x.Text() == j.Str
		case value.Model:
			return x.Name() == j.Str
		}
		return false
	case jArr:
		if t, ok := v.(*value.Tuple); ok {
			if len(t.Elems) != len(j.Arr) {
				return false
			}
			for i, e := range j.Arr {
				if !match(e, t.Elems[i]) {
					return false
				}
			}
			return true
		}
		if f, ok := v.(*value.Func); ok && len(f.Keys) == 0 {
			return len(j.Arr) == 0
		}
		if value.IsSet(v) {
			es := value.Enumerate(v).Elems
			if len(es) != len(j.Arr) {
				return false
			}
			return perfectMatching(j.Arr, es)
		}
		return false
	case jObj:
		if !value.IsFcn(v) {
			return false
		}
		keys, vals := value.FcnParts(v)
		partial := false
		n := 0
		for _, m := range j.Obj {
			if m.Key == "..." {
				partial = true
				continue
			}
			n++
			found := false
			for i, k := range keys {
				if keyMatches(m.Key, k) {
					found = true
					if !match(m.Val, vals[i]) {
						return false
					}
					break
				}
			}
			if !found {
				return false
			}
		}
		return partial || n == len(keys)
	}
	return false
}

func keyMatches(s string, k value.Value) bool {
	switch x := k.(type) {
	case value.Str:
		return x.Text() == s
	case value.Model:
		return x.Name() == s
	case value.Int:
		return strconv.FormatInt(int64(x), 10) == s
	}
	return value.String(k) == s
}

// perfectMatching pairs each JSON element with a distinct set element it matches.
func perfectMatching(js []*jval, es []value.Value) bool {
	owner := make([]int, len(es))
	for i := range owner {
		owner[i] = -1
	}
	var try func(i int, seen []bool) bool
	try = func(i int, seen []bool) bool {
		for e := range es {
			if seen[e] || !match(js[i], es[e]) {
				continue
			}
			seen[e] = true
			if owner[e] < 0 || try(owner[e], seen) {
				owner[e] = i
				return true
			}
		}
		return false
	}
	for i := range js {
		if !try(i, make([]bool, len(es))) {
			return false
		}
	}
	return true
}

// toJSON renders a value as the JSON a trace would contain.
func toJSON(v value.Value) string {
	var b bytes.Buffer
	writeJSON(&b, v)
	return b.String()
}

func writeJSON(b *bytes.Buffer, v value.Value) {
	v = value.Strict(v)
	switch x := v.(type) {
	case value.Bool:
		b.WriteString(strconv.FormatBool(bool(x)))
	case value.Int:
		b.WriteString(strconv.FormatInt(int64(x), 10))
	case value.Str:
		b.WriteString(jsonQuote(x.Text()))
	case value.Model:
		b.WriteString(jsonQuote(x.Name()))
	case *value.Tuple:
		b.WriteByte('[')
		for i, e := range x.Elems {
			if i > 0 {
				b.WriteByte(',')
			}
			writeJSON(b, e)
		}
		b.WriteByte(']')
	case *value.Record:
		b.WriteByte('{')
		for i, n := range x.Names {
			if i > 0 {
				b.WriteByte(',')
			}
			b.WriteString(jsonQuote(n.Text()) + ":")
			writeJSON(b, x.Vals[i])
		}
		b.WriteByte('}')
	case *value.Func:
		b.WriteByte('{')
		for i, k := range x.Keys {
			if i > 0 {
				b.WriteByte(',')
			}
			key := value.String(k)
			switch kk := k.(type) {
			case value.Str:
				key = kk.Text()
			case value.Model:
				key = kk.Name()
			}
			b.WriteString(jsonQuote(key) + ":")
			writeJSON(b, x.Vals[i])
		}
		b.WriteByte('}')
	default:
		if value.IsSet(v) {
			b.WriteByte('[')
			for i, e := range value.Enumerate(v).Elems {
				if i > 0 {
					b.WriteByte(',')
				}
				writeJSON(b, e)
			}
			b.WriteByte(']')
			return
		}
		b.WriteString(jsonQuote(value.String(v)))
	}
}

// --- diagnostics ---

func (c *checker) diffs(ob *Obs, st []value.Value) []diff {
	var out []diff
	if ob.State == nil {
		return nil
	}
	for _, m := range ob.State.Obj {
		v := st[c.varIndex(m.Key)]
		if !match(m.Val, v) {
			out = append(out, diff{m.Key, m.Val.compact(), toJSON(v)})
		}
	}
	return out
}

func (c *checker) project(ob *Obs, st []value.Value) []diff {
	var out []diff
	if ob.State == nil {
		return nil
	}
	for _, m := range ob.State.Obj {
		out = append(out, diff{v: m.Key, expected: toJSON(st[c.varIndex(m.Key)])})
	}
	return out
}

func (c *checker) mismatch(r *Report, ob *Obs, cands, inits []*cand, last *Obs, lastCount int, first bool) *Report {
	r.Status, r.Exit, r.diag = StatusMismatch, ExitMismatch, true
	r.Line, r.Failed, r.LastMatched, r.LastCands = ob.Line, ob, last, lastCount
	r.Matched = ob.Index - 1
	r.stateObs = ob.State != nil
	from := cands
	if first {
		from = inits
	}
	r.Candidates = len(from)
	// the states before the step, projected on the observed variables
	if ob.State != nil && !(first && ob.Action == nil) {
		seen := map[string]bool{}
		for _, x := range from {
			p := c.project(ob, x.st)
			s := projJSON(p)
			if !seen[s] {
				seen[s] = true
				r.Before = append(r.Before, s)
			}
		}
	}
	if first && ob.Action == nil {
		r.init = true
		r.Message = "No initial state of the spec has the observed values."
		best := -1
		for _, x := range from {
			d := c.diffs(ob, x.st)
			if best < 0 || len(d) < best {
				best = len(d)
				r.Nearest = nil
			}
			if len(d) == best {
				r.Nearest = append(r.Nearest, nearest{"", d})
			}
		}
		r.NoEnabled = true
		if k := c.hiddenNeeded(nil, inits, ob); k > 0 {
			r.Hints = append(r.Hints, hiddenHint(k))
		}
		return r
	}
	// every step the spec allows from the candidates
	type st struct {
		a  *eval.Action
		ns []value.Value
	}
	var steps []st
	excluded := 0
	stepSeen := map[string]bool{}
	for _, x := range from {
		for _, sc := range c.successors(x.st) {
			key := sc.a.Name + "|" + strconv.FormatUint(c.fp(sc.st), 16)
			if stepSeen[key] {
				continue
			}
			stepSeen[key] = true
			if !sc.ok {
				if c.actionMatches(ob, sc.a) && c.stateMatches(ob, sc.st) {
					excluded++
				}
				continue
			}
			steps = append(steps, st{sc.a, sc.st})
		}
	}
	named := ob.Action != nil
	var ofAction []st
	for _, s := range steps {
		if named && s.a.Op == *ob.Action {
			ofAction = append(ofAction, s)
		}
	}
	paramsOK := false
	for _, s := range ofAction {
		if c.actionMatches(ob, s.a) {
			paramsOK = true
		}
	}
	switch {
	case !named:
		r.Message = "No step the spec allows here produces the observed values."
	case len(ofAction) == 0:
		r.Message = fmt.Sprintf("%s cannot happen here: the spec does not allow it in the state the trace has reached.", *ob.Action)
	case !paramsOK:
		var with []string
		for _, s := range ofAction {
			var args []string
			for _, a := range s.a.Args {
				args = append(args, value.String(a))
			}
			with = append(with, "("+strings.Join(args, ", ")+")")
		}
		r.Message = fmt.Sprintf("%s cannot happen here with these parameters; the spec allows it with %s.", *ob.Action, strings.Join(with, ", "))
	default:
		r.Message = fmt.Sprintf("%s can happen here, but it does not produce the observed values.", *ob.Action)
	}
	pool := steps
	if named && paramsOK {
		pool = nil
		for _, s := range ofAction {
			if c.actionMatches(ob, s.a) {
				pool = append(pool, s)
			}
		}
	}
	best := -1
	for _, s := range pool {
		d := c.diffs(ob, s.ns)
		if best < 0 || len(d) < best {
			best = len(d)
			r.Nearest = nil
		}
		if len(d) == best {
			r.Nearest = append(r.Nearest, nearest{actionLabel(s.a), d})
		}
	}
	for _, s := range steps {
		r.Enabled = append(r.Enabled, enabled{actionLabel(s.a), c.project(ob, s.ns), c.stateMatches(ob, s.ns)})
	}
	if !c.o.Stutter && !named {
		for _, x := range from {
			if c.stateMatches(ob, x.st) {
				r.Hints = append(r.Hints, "The observation matches the state before it, unchanged. If this line records a snapshot rather than a step, rerun with -stutter.")
				break
			}
		}
	}
	if len(r.Hints) == 0 {
		if k := c.hiddenNeeded(from, nil, ob); k > 0 {
			r.Hints = append(r.Hints, hiddenHint(k))
		}
	}
	if excluded > 0 && len(c.s.Constraints) > 0 {
		names := make([]string, len(c.s.Constraints))
		for i, p := range c.s.Constraints {
			names[i] = p.Name
		}
		noun := "matching state is"
		if excluded != 1 {
			noun = "matching states are"
		}
		r.Hints = append(r.Hints, fmt.Sprintf("%d %s outside the model's bound %s (a CONSTRAINT in the configuration). Rerun with -noconstraints to follow the trace beyond it.", excluded, noun, strings.Join(names, ", ")))
	}
	return r
}

func hiddenHint(k int) string {
	s := "steps"
	if k == 1 {
		s = "step"
	}
	return fmt.Sprintf("The observation can be matched if %d %s went unlogged before it. If the log does not record every step, rerun with -hidden %d.", k, s, k)
}

// hiddenNeeded finds the smallest number of unlogged steps that would let ob match (0: none).
func (c *checker) hiddenNeeded(cands, inits []*cand, ob *Obs) int {
	const maxHidden = 4
	for k := c.o.Hidden + 1; k <= c.o.Hidden+maxHidden; k++ {
		if inits != nil {
			for _, x := range c.expandHidden(inits, k) {
				if c.stateMatches(ob, x.st) {
					return k
				}
			}
			continue
		}
		if len(c.step(cands, ob, k, c.o.Stutter)) > 0 {
			return k
		}
	}
	return 0
}

func actionLabel(a *eval.Action) string { return a.Name }

func projJSON(p []diff) string {
	var sb strings.Builder
	sb.WriteByte('{')
	for i, d := range p {
		if i > 0 {
			sb.WriteByte(',')
		}
		sb.WriteString(jsonQuote(d.v) + ":" + d.expected)
	}
	sb.WriteByte('}')
	return sb.String()
}

// --- trace parsing ---

func parseTrace(text string, s *eval.Spec) ([]*Obs, int, *jerr) {
	text = strings.TrimPrefix(text, "\ufeff")
	var entries []*jval
	trimmed := strings.TrimLeft(text, " \t\r\n")
	if strings.TrimSpace(text) == "" {
		return nil, 0, &jerr{0, "the trace is empty"}
	}
	var perr *jerr
	func() {
		defer func() {
			if r := recover(); r != nil {
				e, ok := r.(*jerr)
				if !ok {
					panic(r)
				}
				perr = e
			}
		}()
		if strings.HasPrefix(trimmed, "[") {
			p := &jparser{s: text, line: 1}
			v := p.value()
			p.ws()
			if p.i < len(p.s) {
				p.fail("not valid JSON: unexpected text after the JSON value")
			}
			entries = v.Arr
			return
		}
		for i, l := range strings.Split(text, "\n") {
			if strings.TrimSpace(l) == "" {
				continue
			}
			p := &jparser{s: l, line: i + 1}
			v := p.value()
			p.ws()
			if p.i < len(p.s) {
				p.fail("not valid JSON: unexpected text after the JSON value (JSON Lines: one object per line)")
			}
			entries = append(entries, v)
		}
	}()
	if perr != nil {
		return nil, 0, perr
	}
	if len(entries) == 0 {
		return nil, 0, &jerr{0, "the trace is empty"}
	}
	var obs []*Obs
	ignored := 0
	var ops []string
	opSeen := map[string]bool{}
	for _, a := range s.Actions {
		if !opSeen[a.Op] {
			opSeen[a.Op] = true
			ops = append(ops, a.Op)
		}
	}
	for _, e := range entries {
		if e.Kind != jObj {
			return nil, ignored, &jerr{e.Line, `an observation must be a JSON object such as {"action": "Send", "state": {"sent": 1}}`}
		}
		o := &Obs{Line: e.Line, raw: e}
		act, hasAct := e.get("action")
		st, hasSt := e.get("state")
		par, hasPar := e.get("params")
		if !hasAct && !hasSt {
			ignored++
			continue
		}
		if hasAct {
			if act.Kind != jStr {
				return nil, ignored, &jerr{e.Line, `"action" must be a string (the name of an action of the spec)`}
			}
			if !opSeen[act.Str] {
				return nil, ignored, &jerr{e.Line, fmt.Sprintf("%q is not an action of %s. Its actions are: %s.", act.Str, s.Name, strings.Join(ops, ", "))}
			}
			name := act.Str
			o.Action = &name
		}
		if hasPar && o.Action != nil {
			ok := false
			for _, a := range s.Actions {
				if a.Op == *o.Action && a.Args != nil {
					ok = true
					if par.Kind == jObj {
						for _, m := range par.Obj {
							found := false
							for _, p := range a.Params {
								if p == m.Key {
									found = true
								}
							}
							if !found {
								var all []string
								for _, b := range s.Actions {
									if b.Op == *o.Action {
										all = append(all, b.Params...)
									}
								}
								return nil, ignored, &jerr{e.Line, fmt.Sprintf("%q is not a parameter of action %s. Its parameters are: %s.", m.Key, *o.Action, strings.Join(all, ", "))}
							}
						}
					}
					break
				}
			}
			if !ok {
				return nil, ignored, &jerr{e.Line, fmt.Sprintf(`"params" cannot be checked for action %s: in the model it has no parameters with fixed values (it is not an operator with parameters, or its arguments depend on the state). Remove "params" and observe the affected variables instead.`, *o.Action)}
			}
			o.Params = par
		}
		if hasSt {
			if st.Kind != jObj {
				return nil, ignored, &jerr{e.Line, `"state" must be a JSON object mapping variable names to values`}
			}
			seen := map[string]bool{}
			for _, m := range st.Obj {
				known := false
				for _, v := range s.Vars {
					if v == m.Key {
						known = true
					}
				}
				if !known {
					vs := append([]string(nil), s.Vars...)
					sort.Strings(vs)
					return nil, ignored, &jerr{e.Line, fmt.Sprintf("%q is not a variable of %s. Its variables are: %s.", m.Key, s.Name, strings.Join(s.Vars, ", "))}
				}
				if seen[m.Key] {
					return nil, ignored, &jerr{e.Line, fmt.Sprintf("variable %q is given twice in one observation", m.Key)}
				}
				seen[m.Key] = true
			}
			o.State = st
		}
		o.Index = len(obs) + 1
		obs = append(obs, o)
	}
	if len(obs) == 0 {
		return nil, ignored, &jerr{0, fmt.Sprintf(`the trace has no observations: none of its %d entries has an "action" or a "state" key`, len(entries))}
	}
	return obs, ignored, nil
}
