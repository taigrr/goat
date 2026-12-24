package run

import (
	"fmt"
	"io"
	"regexp"
	"strings"
)

// toolFrame converts the TLC-style text output to TLC's -tool message framing.
type toolMsg struct {
	re     *regexp.Regexp
	code   int
	class  int
	strip  string // prefix removed from the message
	block  bool   // the message runs to the next blank line (included)
	until  string // the message runs to (not including) a line with this prefix
	follow int    // number of following lines that belong to the message
}

var toolMsgs = []toolMsg{
	{re: regexp.MustCompile(`^TLC2 Version `), code: 2262},
	{re: regexp.MustCompile(`^Running `), code: 2187},
	{re: regexp.MustCompile(`^Starting\.\.\. `), code: 2185},
	{re: regexp.MustCompile(`^Implied-temporal checking`), code: 2212},
	{re: regexp.MustCompile(`^Computing initial states\.\.\.$`), code: 2189},
	{re: regexp.MustCompile(`^Computed \d+ initial states`), code: 2269},
	{re: regexp.MustCompile(`^Finished computing initial states`), code: 2190},
	{re: regexp.MustCompile(`^Error: Invariant .* is violated by the initial state:$`), code: 2107, class: 1, strip: "Error: ", block: true},
	{re: regexp.MustCompile(`^Error: Invariant .* is violated\.$`), code: 2110, class: 1, strip: "Error: "},
	{re: regexp.MustCompile(`^Error: Action property .* is violated\.$`), code: 2112, class: 1, strip: "Error: "},
	{re: regexp.MustCompile(`^Error: Deadlock reached\.$`), code: 2114, class: 1, strip: "Error: "},
	{re: regexp.MustCompile(`^Error: Temporal properties were violated\.$`), code: 2116, class: 1, strip: "Error: ", follow: 1},
	{re: regexp.MustCompile(`^Error: The following behavior constitutes a counter-example:$`), code: 2264, class: 1, strip: "Error: ", follow: 1},
	{re: regexp.MustCompile(`^Error: The behavior up to this point is:$`), code: 2121, class: 1, strip: "Error: "},
	{re: regexp.MustCompile(`^Error: Successor state is not completely specified`), code: 2109, class: 1, strip: "Error: ", follow: 1},
	{re: regexp.MustCompile(`^Error: Assumption .* is false\.$`), code: 2104, class: 1, strip: "Error: "},
	{re: regexp.MustCompile(`^Error: Parsing or semantic analysis failed\.$`), code: 3002, class: 1, strip: "Error: "},
	{re: regexp.MustCompile(`^Error: Evaluating invariant .* failed\.$`), code: 2111, class: 1, strip: "Error: ", until: "Error: "},
	{re: regexp.MustCompile(`^Error: Evaluating assumption .* failed\.$`), code: 2105, class: 1, strip: "Error: ", until: "Error: "},
	{re: regexp.MustCompile(`^Error: TLC threw an unexpected exception\.$`), code: 1000, class: 1, strip: "Error: ", until: "Error: "},
	{re: regexp.MustCompile(`^Error: `), code: 1000, class: 1, strip: "Error: ", until: "Error: "},
	{re: regexp.MustCompile(`^Checking (\d+ branches of )?temporal properties for the `), code: 2192},
	{re: regexp.MustCompile(`^Finished checking temporal properties`), code: 2267},
	{re: regexp.MustCompile(`^Model checking completed\. No error has been found\.$`), code: 2193, follow: 3},
	{re: regexp.MustCompile(`^\d+ states generated, \d+ distinct states found, \d+ states left on queue\.$`), code: 2199},
	{re: regexp.MustCompile(`^The depth of the complete state graph search is `), code: 2194},
	{re: regexp.MustCompile(`^The average outdegree of the complete state graph is `), code: 2268},
	{re: regexp.MustCompile(`^Finished in `), code: 2186},
}

var (
	stateLine = regexp.MustCompile(`^State (\d+): (<.*>)$`)
	stutter   = regexp.MustCompile(`^State (\d+): Stuttering$`)
	backTo    = regexp.MustCompile(`^Back to state (\d+): (<.*>)$`)
	statsLine = regexp.MustCompile(`^(\d+) states generated, (\d+) distinct states found, (\d+) states left on queue\.$`)
	progress  = regexp.MustCompile(`^Progress\(\d+\) at `)
)

func frame(w io.Writer, code, class int, body string) {
	fmt.Fprintf(w, "@!@!@STARTMSG %d:%d @!@!@\n%s\n@!@!@ENDMSG %d @!@!@\n", code, class, body, code)
}

// toTool rewrites text (the complete TLC-style output) as -tool output; depth is the search
// depth for the progress message.
func toTool(w io.Writer, text string, depth int64) {
	lines := strings.Split(strings.TrimSuffix(text, "\n"), "\n")
	sany := false
	for i := 0; i < len(lines); i++ {
		l := lines[i]
		if strings.HasPrefix(l, "Parsing file ") && !sany {
			sany = true
			frame(w, 2220, 0, "Starting SANY...")
		}
		if strings.HasPrefix(l, "Starting... ") && sany {
			frame(w, 2219, 0, "SANY finished.")
			sany = false
		}
		if progress.MatchString(l) {
			continue // TLC's tool output reports progress with the statistics
		}
		if m := stateLine.FindStringSubmatch(l); m != nil {
			body := []string{m[1] + ": " + m[2]}
			for i+1 < len(lines) && lines[i+1] != "" {
				i++
				body = append(body, lines[i])
			}
			if i+1 < len(lines) {
				i++
			}
			frame(w, 2217, 4, strings.Join(body, "\n")+"\n")
			continue
		}
		if m := stutter.FindStringSubmatch(l); m != nil {
			frame(w, 2218, 4, m[1]+": Stuttering")
			continue
		}
		if m := backTo.FindStringSubmatch(l); m != nil {
			if i+1 < len(lines) && lines[i+1] == "" {
				i++
			}
			frame(w, 2122, 4, m[1]+": Back to state: "+m[2]+"\n")
			continue
		}
		if m := statsLine.FindStringSubmatch(l); m != nil {
			frame(w, 2200, 0, fmt.Sprintf("Progress(%d) at %s: %s states generated (0 s/min), %s distinct states found (0 ds/min), %s states left on queue.",
				depth, now(), commaStr(m[1]), commaStr(m[2]), commaStr(m[3])))
		}
		matched := false
		for _, t := range toolMsgs {
			if !t.re.MatchString(l) {
				continue
			}
			body := []string{strings.TrimPrefix(l, t.strip)}
			switch {
			case t.block:
				for i+1 < len(lines) {
					i++
					body = append(body, lines[i])
					if lines[i] == "" {
						break
					}
				}
			case t.until != "":
				for i+1 < len(lines) && !strings.HasPrefix(lines[i+1], t.until) && !statsLine.MatchString(lines[i+1]) && !strings.HasPrefix(lines[i+1], "Finished in ") {
					i++
					body = append(body, lines[i])
				}
			default:
				for k := 0; k < t.follow && i+1 < len(lines); k++ {
					i++
					body = append(body, lines[i])
				}
			}
			frame(w, t.code, t.class, strings.Join(body, "\n"))
			matched = true
			break
		}
		if !matched {
			fmt.Fprintln(w, l)
		}
	}
}

func commaStr(s string) string {
	var n int64
	fmt.Sscan(s, &n)
	return commas(n)
}
