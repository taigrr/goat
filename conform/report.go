package conform

import (
	"bytes"
	"fmt"
	"io"
	"strings"

	"github.com/taigrr/goat/tla/value"
	"github.com/taigrr/goat/trace"
)

func obsJSON(o *Obs) string {
	if o == nil {
		return "null"
	}
	return fmt.Sprintf(`{"index":%d,"line":%d,"observation":%s}`, o.Index, o.Line, o.compact())
}

// JSON renders the report as everystate's -json object.
func (r *Report) JSON() string {
	var b bytes.Buffer
	fmt.Fprintf(&b, `{"status":%s`, jsonQuote(r.Status))
	if r.Name != "" {
		fmt.Fprintf(&b, `,"name":%s`, jsonQuote(r.Name))
	}
	if r.Message != "" && (r.Status != "trace-error" || true) {
		fmt.Fprintf(&b, `,"message":%s`, jsonQuote(r.Message))
	}
	if r.Line > 0 && r.Status != "limit" {
		fmt.Fprintf(&b, `,"line":%d`, r.Line)
	}
	candidates := r.Candidates
	if r.Status == "limit" {
		candidates = 0
	}
	fmt.Fprintf(&b, `,"observations":%d,"ignored":%d,"matched":%d,"candidates":%d`, r.Obs, r.Ignored, r.Matched, candidates)
	if r.Failed != nil {
		fmt.Fprintf(&b, `,"failed":%s`, obsJSON(r.Failed))
	}
	if r.Status != "conforms" {
		if r.LastMatched == nil {
			b.WriteString(`,"lastMatched":null`)
		} else {
			fmt.Fprintf(&b, `,"lastMatched":{"index":%d,"line":%d,"candidates":%d}`, r.LastMatched.Index, r.LastMatched.Line, r.LastCands)
		}
	}
	if r.diag {
		b.WriteString(`,"before":[` + strings.Join(r.Before, ",") + "]")
		b.WriteString(`,"nearest":[`)
		for i, n := range r.Nearest {
			if i > 0 {
				b.WriteByte(',')
			}
			act := "null"
			if n.action != "" {
				act = jsonQuote(n.action)
			}
			fmt.Fprintf(&b, `{"action":%s,"differs":[`, act)
			for k, d := range n.differs {
				if k > 0 {
					b.WriteByte(',')
				}
				fmt.Fprintf(&b, `{"var":%s,"observed":%s,"expected":%s}`, jsonQuote(d.v), d.observed, d.expected)
			}
			b.WriteString("]}")
		}
		b.WriteString(`],"enabled":[`)
		for i, e := range r.Enabled {
			if i > 0 {
				b.WriteByte(',')
			}
			fmt.Fprintf(&b, `{"action":%s,"produces":%s,"matchesState":%t}`, jsonQuote(e.action), projJSON(e.produces), e.matches)
		}
		b.WriteString("]")
	}
	if len(r.Hints) > 0 {
		b.WriteString(`,"hints":[`)
		for i, h := range r.Hints {
			if i > 0 {
				b.WriteByte(',')
			}
			b.WriteString(jsonQuote(h))
		}
		b.WriteString("]")
	}
	if len(r.Notes) > 0 {
		b.WriteString(`,"notes":[`)
		for i, h := range r.Notes {
			if i > 0 {
				b.WriteByte(',')
			}
			b.WriteString(jsonQuote(h))
		}
		b.WriteString("]")
	}
	if r.Behavior != nil {
		s := r.spec
		b.WriteString(`,"vars":[`)
		for i, v := range s.VarOrder {
			if i > 0 {
				b.WriteByte(',')
			}
			b.WriteString(jsonQuote(s.Vars[v]))
		}
		b.WriteString(`],"behavior":[`)
		for i, x := range r.Behavior {
			if i > 0 {
				b.WriteByte(',')
			}
			line := "null"
			if x.line > 0 {
				line = fmt.Sprint(x.line)
			}
			act := "null"
			switch {
			case x.stut:
				act = `"(stuttering)"`
			case x.action != nil:
				act = jsonQuote(x.action.Op)
			}
			fmt.Fprintf(&b, `{"line":%s,"action":%s,"state":{`, line, act)
			for k, v := range s.VarOrder {
				if k > 0 {
					b.WriteByte(',')
				}
				fmt.Fprintf(&b, `%s:%s`, jsonQuote(s.Vars[v]), jsonQuote(value.String(x.st[v])))
			}
			b.WriteString("}}")
		}
		b.WriteString("]")
	}
	b.WriteString("}")
	return b.String()
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

// Text writes the report as the command line prints it.
func (r *Report) Text(w io.Writer) {
	s := r.spec
	switch r.Status {
	case "trace-error":
		if r.Line > 0 {
			fmt.Fprintf(w, "Error: trace line %d: %s\n", r.Line, r.Message)
		} else {
			fmt.Fprintf(w, "Error: %s\n", r.Message)
		}
		return
	case "conforms":
		fmt.Fprintf(w, "Trace conforms: %d %s matched; the recorded run is a behaviour of %s.\n", r.Obs, plural(r.Obs, "observation", "observations"), s.Name)
		if r.Ignored > 0 {
			fmt.Fprintf(w, "(%d trace %s without an \"action\" or \"state\" key ignored.)\n", r.Ignored, plural(r.Ignored, "entry", "entries"))
		}
		if r.Candidates > 1 {
			fmt.Fprintf(w, "%d spec states are consistent with the whole trace.\n", r.Candidates)
		}
		for _, n := range r.Notes {
			fmt.Fprintf(w, "Note: %s\n", n)
		}
		if r.Behavior != nil {
			fmt.Fprintln(w)
			fmt.Fprintln(w, "One behaviour of the spec that matches the trace:")
			r.writeBehavior(w)
		}
		return
	case "invariant":
		fmt.Fprintf(w, "Error: %s\n", r.Message)
		fmt.Fprintln(w, "The trace is a behaviour of the spec, so the spec itself allows this state and model checking finds it too: fix the model (or the invariant) first.")
		fmt.Fprintln(w)
		fmt.Fprintln(w, "The behaviour up to this point is:")
		r.writeBehavior(w)
		return
	case "limit":
		fmt.Fprintf(w, "Error: %s\n", r.Message)
		r.lastMatched(w)
		for _, h := range r.Hints {
			fmt.Fprintf(w, "Hint: %s\n", h)
		}
		return
	}
	fmt.Fprintf(w, "Error: Trace does not conform to %s: line %d (observation %d of %d) cannot be matched.\n\n", s.Name, r.Line, r.Failed.Index, r.Obs)
	fmt.Fprintf(w, "  line %d: %s\n", r.Line, r.Failed.compact())
	r.lastMatched(w)
	if len(r.Before) > 0 {
		var parts []string
		for _, b := range r.Before {
			parts = append(parts, beforeText(b))
		}
		fmt.Fprintf(w, "  before this step: %s\n", strings.Join(parts, " or "))
	}
	fmt.Fprintln(w)
	fmt.Fprintln(w, r.Message)
	if r.init {
		fmt.Fprintln(w, "Closest initial state:")
	} else if len(r.Nearest) > 0 {
		fmt.Fprintln(w, "Closest step the spec allows:")
	}
	for _, n := range r.Nearest {
		label := n.action
		if label == "" {
			label = "initial state"
		}
		if len(n.differs) == 0 {
			fmt.Fprintf(w, "  %s: gives the observed values, but it is a different action\n", label)
			continue
		}
		pad := strings.Repeat(" ", len(label)+4)
		for i, d := range n.differs {
			if i == 0 {
				fmt.Fprintf(w, "  %s: %s is %s in the spec, %s in the trace\n", label, d.v, d.expected, d.observed)
			} else {
				fmt.Fprintf(w, "%s%s is %s in the spec, %s in the trace\n", pad, d.v, d.expected, d.observed)
			}
		}
	}
	if len(r.Enabled) > 0 {
		if r.stateObs {
			fmt.Fprintln(w, "Steps the spec allows here, and the observed variables after each:")
		} else {
			fmt.Fprintln(w, "Steps the spec allows here:")
		}
		width := 0
		for _, e := range r.Enabled {
			width = max(width, len(e.action))
		}
		for _, e := range r.Enabled {
			if !r.stateObs {
				fmt.Fprintf(w, "  %s\n", e.action)
				continue
			}
			var parts []string
			for _, d := range e.produces {
				parts = append(parts, d.v+" = "+d.expected)
			}
			fmt.Fprintf(w, "  %-*s  %s\n", width, e.action, strings.Join(parts, ", "))
		}
	}
	for _, h := range r.Hints {
		fmt.Fprintf(w, "Hint: %s\n", h)
	}
	if r.Behavior != nil {
		fmt.Fprintln(w)
		fmt.Fprintln(w, "One behaviour of the spec that matches the trace up to the last matched line:")
		r.writeBehavior(w)
	}
}

func (r *Report) lastMatched(w io.Writer) {
	if r.LastMatched == nil {
		fmt.Fprintln(w, "  last matched: none")
		return
	}
	fmt.Fprintf(w, "  last matched: line %d (%d spec %s consistent with the trace up to there)\n", r.LastMatched.Line, r.LastCands, plural(r.LastCands, "state", "states"))
}

func (r *Report) writeBehavior(w io.Writer) {
	for i, x := range r.Behavior {
		label := "<Initial predicate>"
		switch {
		case x.stut:
			label = "Stuttering"
		case x.action != nil:
			label = "<" + x.action.Location() + ">"
		}
		fmt.Fprintf(w, "State %d: %s\n%s\n", i+1, label, trace.StateText(r.spec, x.st))
	}
	aligned := true
	for i, x := range r.Behavior {
		if x.line != i+1 {
			aligned = false
		}
	}
	if !aligned {
		var parts []string
		for i, x := range r.Behavior {
			if x.line > 0 {
				parts = append(parts, fmt.Sprintf("%d: line %d", i+1, x.line))
			} else {
				parts = append(parts, fmt.Sprintf("%d: not in the trace", i+1))
			}
		}
		fmt.Fprintf(w, "(State: trace line)  %s\n", strings.Join(parts, ", "))
	}
}

// beforeText renders a projection {"x":0,"y":0} as x = 0, y = 0.
func beforeText(js string) string {
	p := &jparser{s: js, line: 1}
	v := p.value()
	var parts []string
	for _, m := range v.Obj {
		parts = append(parts, m.Key+" = "+m.Val.compact())
	}
	return strings.Join(parts, ", ")
}
