package conform

import (
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"
)

// A small JSON reader that keeps the order of object members and reports errors as the
// conformance checker words them.

type jkind int

const (
	jNull jkind = iota
	jBool
	jNum
	jStr
	jArr
	jObj
)

type jmember struct {
	Key string
	Val *jval
}

type jval struct {
	Kind jkind
	Bool bool
	Num  string // the number as written
	Str  string
	Arr  []*jval
	Obj  []jmember
	Line int // line of the value's first character (in the whole trace text)
}

func (v *jval) get(k string) (*jval, bool) {
	for _, m := range v.Obj {
		if m.Key == k {
			return m.Val, true
		}
	}
	return nil, false
}

type jparser struct {
	s    string
	i    int
	line int
}

type jerr struct {
	line int
	msg  string
}

func (e *jerr) Error() string { return e.msg }

func (p *jparser) fail(f string, a ...any) { panic(&jerr{p.line, fmt.Sprintf(f, a...)}) }

func (p *jparser) ws() {
	for p.i < len(p.s) {
		switch p.s[p.i] {
		case '\n':
			p.line++
			p.i++
		case ' ', '\t', '\r':
			p.i++
		default:
			return
		}
	}
}

func (p *jparser) value() *jval {
	p.ws()
	if p.i >= len(p.s) {
		p.fail("not valid JSON: unexpected end of input")
	}
	v := &jval{Line: p.line}
	switch c := p.s[p.i]; {
	case c == '{':
		p.i++
		v.Kind = jObj
		p.ws()
		if p.i < len(p.s) && p.s[p.i] == '}' {
			p.i++
			return v
		}
		for {
			p.ws()
			if p.i >= len(p.s) || p.s[p.i] != '"' {
				p.fail("not valid JSON: expected a string key in a JSON object")
			}
			k := p.str()
			p.ws()
			if p.i >= len(p.s) || p.s[p.i] != ':' {
				p.fail("not valid JSON: expected ':' after a key in a JSON object")
			}
			p.i++
			v.Obj = append(v.Obj, jmember{k, p.value()})
			p.ws()
			if p.i < len(p.s) && p.s[p.i] == ',' {
				p.i++
				continue
			}
			if p.i < len(p.s) && p.s[p.i] == '}' {
				p.i++
				return v
			}
			p.fail("not valid JSON: expected ',' or '}' in a JSON object")
		}
	case c == '[':
		p.i++
		v.Kind = jArr
		p.ws()
		if p.i < len(p.s) && p.s[p.i] == ']' {
			p.i++
			return v
		}
		for {
			v.Arr = append(v.Arr, p.value())
			p.ws()
			if p.i < len(p.s) && p.s[p.i] == ',' {
				p.i++
				continue
			}
			if p.i < len(p.s) && p.s[p.i] == ']' {
				p.i++
				return v
			}
			p.fail("not valid JSON: expected ',' or ']' in a JSON array")
		}
	case c == '"':
		v.Kind = jStr
		v.Str = p.str()
		return v
	case c == 't' && strings.HasPrefix(p.s[p.i:], "true"):
		p.i += 4
		v.Kind, v.Bool = jBool, true
		return v
	case c == 'f' && strings.HasPrefix(p.s[p.i:], "false"):
		p.i += 5
		v.Kind = jBool
		return v
	case c == 'n' && strings.HasPrefix(p.s[p.i:], "null"):
		p.i += 4
		return v
	case c == '-' || c >= '0' && c <= '9':
		start := p.i
		p.i++
		for p.i < len(p.s) && strings.IndexByte("0123456789.eE+-", p.s[p.i]) >= 0 {
			p.i++
		}
		v.Kind, v.Num = jNum, p.s[start:p.i]
		if _, err := strconv.ParseFloat(v.Num, 64); err != nil {
			p.fail("not valid JSON: invalid number")
		}
		return v
	}
	p.fail("not valid JSON: invalid JSON value")
	return nil
}

func (p *jparser) str() string {
	p.i++
	var sb strings.Builder
	for {
		if p.i >= len(p.s) || p.s[p.i] == '\n' {
			p.fail("not valid JSON: unterminated string")
		}
		c := p.s[p.i]
		switch c {
		case '"':
			p.i++
			return sb.String()
		case '\\':
			if p.i+1 >= len(p.s) {
				p.fail("not valid JSON: unterminated string")
			}
			e := p.s[p.i+1]
			p.i += 2
			switch e {
			case 'n':
				sb.WriteByte('\n')
			case 't':
				sb.WriteByte('\t')
			case 'r':
				sb.WriteByte('\r')
			case 'b':
				sb.WriteByte('\b')
			case 'f':
				sb.WriteByte('\f')
			case '/', '\\', '"':
				sb.WriteByte(e)
			case 'u':
				if p.i+4 > len(p.s) {
					p.fail("not valid JSON: invalid escape")
				}
				n, err := strconv.ParseUint(p.s[p.i:p.i+4], 16, 32)
				if err != nil {
					p.fail("not valid JSON: invalid escape")
				}
				p.i += 4
				sb.WriteRune(rune(n))
			default:
				p.fail("not valid JSON: invalid escape")
			}
		default:
			_, w := utf8.DecodeRuneInString(p.s[p.i:])
			sb.WriteString(p.s[p.i : p.i+w])
			p.i += w
		}
	}
}

// compact renders a JSON value without spaces, keeping member order.
func (v *jval) compact() string {
	var sb strings.Builder
	v.write(&sb)
	return sb.String()
}

func (v *jval) write(sb *strings.Builder) {
	switch v.Kind {
	case jNull:
		sb.WriteString("null")
	case jBool:
		sb.WriteString(strconv.FormatBool(v.Bool))
	case jNum:
		sb.WriteString(v.Num)
	case jStr:
		sb.WriteString(jsonQuote(v.Str))
	case jArr:
		sb.WriteByte('[')
		for i, e := range v.Arr {
			if i > 0 {
				sb.WriteByte(',')
			}
			e.write(sb)
		}
		sb.WriteByte(']')
	case jObj:
		sb.WriteByte('{')
		for i, m := range v.Obj {
			if i > 0 {
				sb.WriteByte(',')
			}
			sb.WriteString(jsonQuote(m.Key))
			sb.WriteByte(':')
			m.Val.write(sb)
		}
		sb.WriteByte('}')
	}
}

func jsonQuote(s string) string {
	var sb strings.Builder
	sb.WriteByte('"')
	for _, r := range s {
		switch r {
		case '"':
			sb.WriteString(`\"`)
		case '\\':
			sb.WriteString(`\\`)
		case '\n':
			sb.WriteString(`\n`)
		case '\r':
			sb.WriteString(`\r`)
		case '\t':
			sb.WriteString(`\t`)
		default:
			if r < 0x20 {
				fmt.Fprintf(&sb, `\u%04x`, r)
			} else {
				sb.WriteRune(r)
			}
		}
	}
	sb.WriteByte('"')
	return sb.String()
}
