package eval

import (
	"github.com/taigrr/everystate-go/tla/value"
)

// TLCExt: TLC's extension module, implemented natively (TLC implements it in Java).
func tlcExtModule() map[string]builtin {
	return map[string]builtin{
		"AssertEq": {arity: 2, fn: func(c *Ctx, env *Env, args []Node) value.Value {
			a, b := eval(args[0], env, c), eval(args[1], env, c)
			if equalNoFail(a, b) {
				return value.Bool(true)
			}
			c.S.print("\nAssertion failed:\n" + value.String(a) + "\n!=\n" + value.String(b) + "\n")
			return value.Bool(false)
		}},
		"AssertError": {arity: 2, fn: func(c *Ctx, env *Env, args []Node) value.Value {
			want := eval(args[0], env, c)
			got, failed := evalError(args[1], env, c)
			if !failed {
				return value.Bool(false)
			}
			w, ok := want.(value.Str)
			if ok && w.Text() == got {
				return value.Bool(true)
			}
			c.S.print("\nAssertion failed:\n" + value.String(want) + "\n!=\n" + value.QuoteString(got) + "\n")
			return value.Bool(false)
		}},
		"TLCModelValue": {arity: 1, fn: func(c *Ctx, env *Env, args []Node) value.Value {
			v := eval(args[0], env, c)
			s, ok := v.(value.Str)
			if !ok {
				value.Fail("The argument of TLCModelValue should be a string, but instead it is:\n%s", value.String(v))
			}
			return value.Model(s)
		}},
		"TLCNoOp": {arity: 1, fn: func(c *Ctx, env *Env, args []Node) value.Value { return eval(args[0], env, c) }},
		"TLCDefer": {arity: 1, fn: func(c *Ctx, env *Env, args []Node) value.Value {
			eval(args[0], env, c)
			return value.Bool(true)
		}},
		"TLCCache": {arity: 2, fn: func(c *Ctx, env *Env, args []Node) value.Value { return eval(args[0], env, c) }},
		"PickSuccessor": {arity: 1, level: LAction, fn: func(c *Ctx, env *Env, args []Node) value.Value {
			return eval(args[0], env, c)
		}},
		"TLCFP": {arity: 1, fn: func(c *Ctx, env *Env, args []Node) value.Value {
			return value.Int(int64(value.FP(eval(args[0], env, c)) & 0x7fffffffffffffff))
		}},
		"Trace":        {arity: 0, level: LState, fn: func(*Ctx, *Env, []Node) value.Value { return &value.Tuple{} }},
		"TLCGetAndSet": {arity: 4, level: LState, fn: tlcGetAndSet},
		"CounterExample": {arity: 0, level: LState, fn: func(*Ctx, *Env, []Node) value.Value {
			return value.MakeRecord([]value.Str{value.Intern("action"), value.Intern("state")}, []value.Value{value.EmptySet, value.EmptySet})
		}},
		"ToTrace": {arity: 1, fn: func(c *Ctx, env *Env, args []Node) value.Value { return &value.Tuple{} }},
	}
}

func tlcGetAndSet(c *Ctx, env *Env, args []Node) value.Value {
	key := eval(args[0], env, c)
	op := argOp(eval(args[1], env, c), 1, "TLCGetAndSet")
	val := eval(args[2], env, c)
	def := eval(args[3], env, c)
	c.S.regsMu.Lock()
	defer c.S.regsMu.Unlock()
	k, ok := key.(value.Int)
	if !ok {
		value.Fail("The first argument of TLCGetAndSet should be an integer.")
	}
	old, set := c.S.regs[int64(k)]
	if !set {
		old = def
	}
	if c.S.regs == nil {
		c.S.regs = map[int64]value.Value{}
	}
	c.S.regs[int64(k)] = op.Call(c, []value.Value{old, val})
	return old
}

func equalNoFail(a, b value.Value) (eq bool) {
	defer func() {
		if r := recover(); r != nil {
			if _, ok := r.(*value.Error); !ok {
				panic(r)
			}
			eq = false
		}
	}()
	return value.Equal(a, b)
}

// evalError evaluates n and returns the message of the error it raises.
func evalError(n Node, env *Env, c *Ctx) (msg string, failed bool) {
	defer func() {
		if r := recover(); r != nil {
			switch e := r.(type) {
			case *value.Error:
				msg, failed = e.Msg, true
			case *AssertError:
				msg, failed = e.Msg, true
			default:
				panic(r)
			}
		}
	}()
	eval(n, env, c)
	return "", false
}

func init() {
	stdModules["TLCExt"] = tlcExtModule()
}
