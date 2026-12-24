// Package trace renders check results as TLC-style text and as everystate's JSON.
package trace

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/taigrr/goat/check"
	"github.com/taigrr/goat/tla/eval"
	"github.com/taigrr/goat/tla/value"
)

// Now is the time stamp TLC prints.
func Now() string { return time.Now().Format("2006-01-02 15:04:05") }

// StateText renders a state as TLC prints it.
func StateText(s *eval.Spec, st []value.Value) string {
	var sb strings.Builder
	if len(s.Vars) == 1 {
		sb.WriteString(s.Vars[0] + " = " + value.Pretty(st[0], 80) + "\n")
		return sb.String()
	}
	for _, i := range s.VarOrder {
		sb.WriteString("/\\ " + s.Vars[i] + " = " + value.Pretty(st[i], 80) + "\n")
	}
	return sb.String()
}

func plural(n int64, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

// aliasText renders a state through the ALIAS expression, evaluated on the step to the next state.
func aliasText(s *eval.Spec, st, next []value.Value) (txt string) {
	defer func() {
		if r := recover(); r != nil {
			ve, ok := r.(*value.Error)
			if !ok {
				panic(r)
			}
			txt = StateText(s, st) + "/\\ _ALIASEvalError = " + value.QuoteString(ve.Msg) + "\n"
		}
	}()
	v := s.EvalAction(s.Alias, &eval.Worker{}, st, next)
	r, ok := v.(*value.Record)
	if !ok {
		return StateText(s, st)
	}
	var sb strings.Builder
	order := s.AliasFields()
	if len(order) != len(r.Names) {
		order = nil
		for _, n := range r.Names {
			order = append(order, n.Text())
		}
	}
	for _, name := range order {
		fv, _ := value.Apply(r, value.Intern(name))
		sb.WriteString("/\\ " + name + " = " + value.Pretty(fv, 80) + "\n")
	}
	return sb.String()
}

// Behavior writes the states of a trace, "State n: <action>" each followed by a blank line.
func Behavior(w io.Writer, s *eval.Spec, tr []check.Step) {
	BehaviorInit(w, s, tr, "Initial predicate")
}

// BehaviorInit is Behavior with the label of the initial state given.
func BehaviorInit(w io.Writer, s *eval.Spec, tr []check.Step, initLabel string) {
	for i, st := range tr {
		label := initLabel
		if st.Action != nil {
			label = st.Action.Location()
		}
		text := ""
		if s.Alias != nil {
			next := st.State
			if i+1 < len(tr) {
				next = tr[i+1].State
			}
			text = aliasText(s, st.State, next)
		} else {
			text = StateText(s, st.State)
		}
		fmt.Fprintf(w, "State %d: <%s>\n%s\n", i+1, label, text)
	}
}

// ToolMode makes error reports include the outdegree line, as TLC's -tool output does.
var ToolMode bool

// Stats writes the "states generated" and depth lines.
func Stats(w io.Writer, r *check.Result) {
	fmt.Fprintf(w, "%d states generated, %d distinct states found, %d states left on queue.\n", r.Generated, r.Distinct, r.Queue)
	fmt.Fprintf(w, "The depth of the complete state graph search is %d.\n", r.Depth)
	if ToolMode && r.Status != check.StatusOK && r.OutDegKnown {
		fmt.Fprintf(w, "The average outdegree of the complete state graph is %d (minimum is %d, the maximum %d and the 95th percentile is %d).\n", r.OutAvg, r.OutMin, r.OutMax, r.OutP95)
	}
}

// JavaDouble formats a double as Java's Double.toString does.
func JavaDouble(v float64) string {
	if v == 0 {
		return "0.0"
	}
	a := math.Abs(v)
	if a >= 1e-3 && a < 1e7 {
		s := strconv.FormatFloat(v, 'f', -1, 64)
		if !strings.Contains(s, ".") {
			s += ".0"
		}
		return s
	}
	s := strconv.FormatFloat(v, 'E', -1, 64)
	mant, exp, _ := strings.Cut(s, "E")
	if !strings.Contains(mant, ".") {
		mant += ".0"
	}
	e, _ := strconv.Atoi(exp)
	return mant + "E" + strconv.Itoa(e)
}

// CollisionProbability is TLC's optimistic estimate, rounded to two significant digits.
func CollisionProbability(r *check.Result) string {
	p := float64(r.Distinct) * float64(r.Generated-r.Distinct) / math.Pow(2, 64)
	if p == 0 {
		return "0.0"
	}
	s := strconv.FormatFloat(p, 'E', 1, 64)
	f, _ := strconv.ParseFloat(s, 64)
	return JavaDouble(f)
}

// Text writes the result part of TLC's output (after "Computing initial states...").
func Text(w io.Writer, s *eval.Spec, r *check.Result) {
	initLine := func() {}
	finishedLive := func() {
		if r.LiveChecked {
			fmt.Fprintf(w, "Finished checking temporal properties in 00s at %s\n", Now())
		}
	}
	switch r.Status {
	case check.StatusLiveness:
		fmt.Fprintln(w, "Error: Temporal properties were violated.")
		fmt.Fprintln(w)
		fmt.Fprintln(w, "Error: The following behavior constitutes a counter-example:")
		fmt.Fprintln(w)
		var states []check.Step
		var loop *check.Step
		for i := range r.Trace {
			if r.Trace[i].Loop {
				loop = &r.Trace[i]
			} else {
				states = append(states, r.Trace[i])
			}
		}
		Behavior(w, s, states)
		if loop != nil {
			label := "Stuttering"
			if loop.Action != nil {
				label = loop.Action.Location()
			}
			fmt.Fprintf(w, "Back to state %d: <%s>\n\n", r.LoopTo+1, label)
		} else if r.LiveChecked {
			fmt.Fprintf(w, "State %d: Stuttering\n", len(states)+1)
		}
		finishedLive()
		fmt.Fprintf(w, "%d states generated, %d distinct states found, %d states left on queue.\n", r.Generated, r.Distinct, r.Queue)
		if !r.LiveChecked {
			fmt.Fprintf(w, "The depth of the complete state graph search is %d.\n", r.Depth)
		}
	case check.StatusOK:
		finishedLive()
		initLine()
		fmt.Fprintln(w, "Model checking completed. No error has been found.")
		fmt.Fprintln(w, "  Estimates of the probability that TLC did not check all reachable states")
		fmt.Fprintln(w, "  because two distinct states had the same fingerprint:")
		fmt.Fprintf(w, "  calculated (optimistic):  val = %s\n", CollisionProbability(r))
		Stats(w, r)
		if r.Distinct == 0 {
			break
		}
		fmt.Fprintf(w, "The average outdegree of the complete state graph is %d (minimum is %d, the maximum %d and the 95th percentile is %d).\n", r.OutAvg, r.OutMin, r.OutMax, r.OutP95)
	case check.StatusInvariantInit:
		fmt.Fprintf(w, "Error: Invariant %s is violated by the initial state:\n%s\n", r.Name, StateText(s, r.Trace[len(r.Trace)-1].State))
	case check.StatusActionProperty:
		fmt.Fprintf(w, "Error: Action property %s is violated.\n", r.Name)
		fmt.Fprintln(w, "Error: The behavior up to this point is:")
		Behavior(w, s, r.Trace)
		Stats(w, r)
	case check.StatusInvariant:
		initLine()
		fmt.Fprintf(w, "Error: Invariant %s is violated.\n", r.Name)
		fmt.Fprintln(w, "Error: The behavior up to this point is:")
		Behavior(w, s, r.Trace)
		Stats(w, r)
	case check.StatusDeadlock:
		initLine()
		fmt.Fprintln(w, "Error: Deadlock reached.")
		fmt.Fprintln(w, "Error: The behavior up to this point is:")
		Behavior(w, s, r.Trace)
		Stats(w, r)
	case check.StatusIncomplete:
		initLine()
		fmt.Fprintf(w, "Error: %s\n\n", r.Message)
		fmt.Fprintln(w, "Error: The behavior up to this point is:")
		Behavior(w, s, r.Trace)
		Stats(w, r)
	case check.StatusError:
		initLine()
		switch r.ErrorKind {
		case "assert", "eval", "init-eval":
			Banner(w, r.Message)
		case "pred-eval":
			fmt.Fprintf(w, "Error: %s\n", r.Message)
		default:
			fmt.Fprintf(w, "Error: %s\n", r.Message)
		}
		if len(r.Trace) > 0 {
			fmt.Fprintln(w, "Error: The behavior up to this point is:")
			Behavior(w, s, r.Trace)
		}
		Stats(w, r)
	default:
		fmt.Fprintf(w, "Error: %s\n", r.Message)
	}
}

// Banner prints an error the way TLC reports an unexpected exception.
func Banner(w io.Writer, msg string) {
	fmt.Fprintln(w, "Error: TLC threw an unexpected exception.")
	fmt.Fprintln(w, "This was probably caused by an error in the spec or model.")
	fmt.Fprintln(w, "See the User Output or TLC Console for clues to what happened.")
	fmt.Fprintln(w, "The exception was a java.lang.RuntimeException")
	fmt.Fprintf(w, ": %s\n", msg)
}

// InitLine is the line printed when the initial states have been computed.
func InitLine(n int64) string {
	return fmt.Sprintf("Finished computing initial states: %d distinct %s generated at %s.", n, plural(n, "state", "states"), Now())
}

// JSONResult is everystate's -json result object.
func JSON(s *eval.Spec, r *check.Result) []byte {
	var b bytes.Buffer
	b.WriteString(`{"status":`)
	writeJSONString(&b, r.Status)
	if r.Name != "" {
		b.WriteString(`,"name":`)
		writeJSONString(&b, r.Name)
	}
	if r.Message != "" && r.Status != check.StatusOK {
		b.WriteString(`,"message":`)
		writeJSONString(&b, r.Message)
	}
	if r.Mode != "" {
		b.WriteString(`,"mode":`)
		writeJSONString(&b, r.Mode)
	}
	fmt.Fprintf(&b, `,"generated":%d,"distinct":%d,"queue":%d,"depth":%d`, r.Generated, r.Distinct, r.Queue, r.Depth)
	if r.Status == check.StatusLiveness {
		fmt.Fprintf(&b, `,"loopTo":%d`, r.LoopTo)
	}
	if r.Sim != nil {
		fmt.Fprintf(&b, `,"traces":%d,"seed":%d,"aril":%d`, r.Sim.Traces, r.Sim.Seed, r.Sim.Aril)
	}
	if len(r.Trace) > 0 {
		b.WriteString(`,"trace":[`)
		first := true
		for _, st := range r.Trace {
			if st.Loop {
				continue
			}
			if !first {
				b.WriteByte(',')
			}
			first = false
			b.WriteString(`{"action":`)
			if st.Action == nil {
				b.WriteString("null")
			} else {
				writeJSONString(&b, st.Action.Op)
			}
			b.WriteString(`,"state":{`)
			for j, vi := range s.VarOrder {
				if j > 0 {
					b.WriteByte(',')
				}
				writeJSONString(&b, s.Vars[vi])
				b.WriteByte(':')
				writeJSONString(&b, value.String(st.State[vi]))
			}
			b.WriteString("}}")
		}
		b.WriteByte(']')
	}
	b.WriteByte('}')
	return b.Bytes()
}

func writeJSONString(b *bytes.Buffer, s string) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(s)
	b.Write(bytes.TrimRight(buf.Bytes(), "\n"))
}

// SetupError renders a {"status":"setup-error"} object.
func SetupError(kind, msg string) []byte {
	var b bytes.Buffer
	b.WriteString(`{"status":"setup-error","kind":`)
	writeJSONString(&b, kind)
	b.WriteString(`,"message":`)
	writeJSONString(&b, msg)
	b.WriteByte('}')
	return b.Bytes()
}

// SimText writes the error part of a simulation's output.
func SimText(w io.Writer, s *eval.Spec, r *check.Result, initLabel string) {
	switch r.Status {
	case check.StatusInvariant:
		fmt.Fprintf(w, "Error: Invariant %s is violated.\n", r.Name)
	case check.StatusDeadlock:
		fmt.Fprintln(w, "Error: Deadlock reached.")
	case check.StatusActionProperty:
		fmt.Fprintf(w, "Error: Action property %s is violated.\n", r.Name)
	case check.StatusLiveness:
		fmt.Fprintln(w, "Error: Temporal properties were violated.")
		fmt.Fprintln(w)
		fmt.Fprintln(w, "Error: The following behavior constitutes a counter-example:")
		fmt.Fprintln(w)
		var states []check.Step
		var loop *check.Step
		for i := range r.Trace {
			if r.Trace[i].Loop {
				loop = &r.Trace[i]
			} else {
				states = append(states, r.Trace[i])
			}
		}
		BehaviorInit(w, s, states, initLabel)
		if loop != nil {
			label := "Stuttering"
			if loop.Action != nil {
				label = loop.Action.Location()
			}
			fmt.Fprintf(w, "Back to state %d: <%s>\n\n", r.LoopTo+1, label)
		} else {
			fmt.Fprintf(w, "State %d: Stuttering\n", len(states)+1)
		}
		return
	default:
		fmt.Fprintf(w, "Error: %s\n", r.Message)
	}
	fmt.Fprintln(w, "Error: The behavior up to this point is:")
	BehaviorInit(w, s, r.Trace, initLabel)
}
