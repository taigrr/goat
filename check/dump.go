package check

import (
	"bufio"
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/taigrr/goat/tla/value"
)

// Dump options: the reachable state graph is written as the search goes (-dump).
type Dump struct {
	W io.Writer
	// Dot writes a GraphViz graph; otherwise the states are listed.
	Dot bool
	// ActionLabels labels the edges of the dot graph with the actions.
	ActionLabels bool
}

type dumper struct {
	d     *Dump
	w     *bufio.Writer
	ranks [][]int64 // per level: the expanded states that have a successor
	has   map[int32]bool
}

func dotLabel(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`)
	return r.Replace(s)
}

func (c *checker) stateLabel(st []value.Value) string {
	if len(c.s.Vars) == 1 {
		return c.s.Vars[0] + " = " + value.Pretty(st[0], 80)
	}
	var parts []string
	for _, i := range c.s.VarOrder {
		parts = append(parts, `/\ `+c.s.Vars[i]+" = "+value.Pretty(st[i], 80))
	}
	return strings.Join(parts, "\n")
}

func (c *checker) dumpID(i int32) int64 { return int64(c.ids[i]) }

func (c *checker) dumpStart() {
	if c.opts.Dump == nil {
		return
	}
	c.dump = &dumper{d: c.opts.Dump, w: bufio.NewWriter(c.opts.Dump.W), has: map[int32]bool{}}
	if c.dump.d.Dot {
		c.dump.w.WriteString("strict digraph DiskGraph {\nnodesep=0.35;\nsubgraph cluster_graph {\ncolor=\"white\";\n")
	}
}

func (c *checker) dumpNode(i int32, st []value.Value, init bool) {
	if c.dump == nil || !c.dump.d.Dot {
		return
	}
	end := "];"
	if init {
		end = ",style = filled]"
	}
	fmt.Fprintf(c.dump.w, "%d [label=\"%s\"%s\n", c.dumpID(i), dotLabel(c.stateLabel(st)), end)
}

func (c *checker) dumpEdge(from, to int32, action int) {
	if c.dump == nil || !c.dump.d.Dot {
		return
	}
	label := ""
	if c.dump.d.ActionLabels {
		label = c.s.Actions[action].Name
	}
	fmt.Fprintf(c.dump.w, "%d -> %d [label=\"%s\",color=\"black\",fontcolor=\"black\"];\n", c.dumpID(from), c.dumpID(to), dotLabel(label))
	if !c.dump.has[from] {
		c.dump.has[from] = true
		lvl := int(c.states[from].level) - 1
		for len(c.dump.ranks) <= lvl {
			c.dump.ranks = append(c.dump.ranks, nil)
		}
		c.dump.ranks[lvl] = append(c.dump.ranks[lvl], c.dumpID(from))
	}
}

func (c *checker) dumpEnd() {
	if c.dump == nil {
		return
	}
	w := c.dump.w
	if c.dump.d.Dot {
		for _, r := range c.dump.ranks {
			if len(r) == 0 {
				continue
			}
			w.WriteString("{rank = same; ")
			for _, id := range r {
				w.WriteString(strconv.FormatInt(id, 10) + ";")
			}
			w.WriteString("}\n")
		}
		w.WriteString("}\n}\n")
	} else {
		for i := range c.states {
			fmt.Fprintf(w, "State %d:\n%s\n\n", i+1, c.stateLabel(c.load(int32(i))))
		}
	}
	w.Flush()
	c.dump = nil
}
