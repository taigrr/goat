package eval

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"os"
	"strconv"
	"strings"

	"github.com/taigrr/goat/tla/value"
)

// The Json community module, natively (TLC implements it in Java).

func toJSON(v value.Value, sb *strings.Builder) {
	v = value.Strict(v)
	switch x := v.(type) {
	case value.Bool:
		if x {
			sb.WriteString("true")
		} else {
			sb.WriteString("false")
		}
	case value.Int:
		sb.WriteString(strconv.FormatInt(int64(x), 10))
	case value.Str:
		writeJSONStr(sb, x.Text())
	case value.Model:
		writeJSONStr(sb, x.Name())
	case *value.Tuple:
		sb.WriteByte('[')
		for i, e := range x.Elems {
			if i > 0 {
				sb.WriteByte(',')
			}
			toJSON(e, sb)
		}
		sb.WriteByte(']')
	case *value.Record:
		sb.WriteByte('{')
		for i, n := range x.Names {
			if i > 0 {
				sb.WriteByte(',')
			}
			writeJSONStr(sb, n.Text())
			sb.WriteByte(':')
			toJSON(x.Vals[i], sb)
		}
		sb.WriteByte('}')
	case *value.Func:
		sb.WriteByte('{')
		for i, k := range x.Keys {
			if i > 0 {
				sb.WriteByte(',')
			}
			key := value.String(k)
			if s, ok := k.(value.Str); ok {
				key = s.Text()
			}
			writeJSONStr(sb, key)
			sb.WriteByte(':')
			toJSON(x.Vals[i], sb)
		}
		sb.WriteByte('}')
	default:
		if value.IsSet(v) {
			sb.WriteByte('[')
			for i, e := range value.Enumerate(v).Elems {
				if i > 0 {
					sb.WriteByte(',')
				}
				toJSON(e, sb)
			}
			sb.WriteByte(']')
			return
		}
		writeJSONStr(sb, value.String(v))
	}
}

func writeJSONStr(sb *strings.Builder, s string) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(s)
	sb.Write(bytes.TrimRight(buf.Bytes(), "\n"))
}

func jsonString(v value.Value) string {
	var sb strings.Builder
	toJSON(v, &sb)
	return sb.String()
}

func fromJSON(x any) value.Value {
	switch t := x.(type) {
	case nil:
		return value.Intern("null")
	case bool:
		return value.Bool(t)
	case json.Number:
		// TLC's integers have 32 bits: larger numbers wrap
		if n, err := t.Int64(); err == nil {
			return value.Int(int64(int32(n)))
		}
		f, _ := t.Float64()
		return value.Int(int64(int32(int64(f))))
	case string:
		return value.Intern(t)
	case []any:
		es := make([]value.Value, len(t))
		for i, e := range t {
			es[i] = fromJSON(e)
		}
		return &value.Tuple{Elems: es}
	case map[string]any:
		names := make([]value.Str, 0, len(t))
		vals := make([]value.Value, 0, len(t))
		for k, e := range t {
			names = append(names, value.Intern(k))
			vals = append(vals, fromJSON(e))
		}
		if len(names) == 0 {
			return &value.Tuple{}
		}
		return value.MakeRecord(names, vals)
	}
	return value.Intern("")
}

func decodeJSON(r io.Reader) (any, error) {
	d := json.NewDecoder(r)
	d.UseNumber()
	var x any
	err := d.Decode(&x)
	return x, err
}

func (s *Spec) path(v value.Value, i int, op string) string {
	str, ok := v.(value.Str)
	if !ok {
		value.Fail("The %s argument of %s should be a string, but instead it is:\n%s", ordinals[i], op, value.String(v))
	}
	p := str.Text()
	if !strings.HasPrefix(p, "/") {
		// TLC resolves relative paths against its working directory
		return p
	}
	return p
}

func init() {
	jsonMod := map[string]builtin{
		"ToJson":      fn1(func(_ *Ctx, v value.Value) value.Value { return value.Intern(jsonString(v)) }),
		"ToJsonArray": fn1(func(_ *Ctx, v value.Value) value.Value { return value.Intern(jsonString(v)) }),
		"ToJsonObject": fn1(func(_ *Ctx, v value.Value) value.Value {
			if t, ok := value.Strict(v).(*value.Tuple); ok && len(t.Elems) == 0 {
				return value.Intern("{}")
			}
			return value.Intern(jsonString(v))
		}),
		"JsonSerialize": fn2(func(c *Ctx, f, v value.Value) value.Value {
			c.S.denyIO("JsonSerialize")
			v = value.Strict(v)
			switch v.(type) {
			case *value.Tuple, *value.Record:
			default:
				value.Fail("The second argument of JsonSerialize should be a sequence or record, but instead it is:\n%s", value.String(v))
			}
			if err := os.WriteFile(c.S.path(f, 0, "JsonSerialize"), []byte(jsonString(v)+"\n"), 0o644); err != nil {
				value.Fail("%v", err)
			}
			return value.Bool(true)
		}),
		"ndJsonSerialize": fn2(func(c *Ctx, f, v value.Value) value.Value {
			c.S.denyIO("ndJsonSerialize")
			t, ok := value.Strict(v).(*value.Tuple)
			if !ok {
				value.Fail("The second argument of ndJsonSerialize should be a sequence, but instead it is:\n%s", value.String(v))
			}
			var sb strings.Builder
			for _, e := range t.Elems {
				toJSON(e, &sb)
				sb.WriteByte('\n')
			}
			if err := os.WriteFile(c.S.path(f, 0, "ndJsonSerialize"), []byte(sb.String()), 0o644); err != nil {
				value.Fail("%v", err)
			}
			return value.Bool(true)
		}),
		"JsonDeserialize": fn1(func(c *Ctx, f value.Value) value.Value {
			fh, err := os.Open(c.S.path(f, 0, "JsonDeserialize"))
			if err != nil {
				value.Fail("%v", err)
			}
			defer fh.Close()
			x, err := decodeJSON(fh)
			if err != nil {
				value.Fail("%v", err)
			}
			return fromJSON(x)
		}),
		"ndJsonDeserialize": fn1(func(c *Ctx, f value.Value) value.Value {
			fh, err := os.Open(c.S.path(f, 0, "ndJsonDeserialize"))
			if err != nil {
				value.Fail("%v", err)
			}
			defer fh.Close()
			var out []value.Value
			sc := bufio.NewScanner(fh)
			sc.Buffer(make([]byte, 1<<20), 1<<30)
			for sc.Scan() {
				line := strings.TrimSpace(sc.Text())
				if line == "" {
					continue
				}
				x, err := decodeJSON(strings.NewReader(line))
				if err != nil {
					value.Fail("%v", err)
				}
				out = append(out, fromJSON(x))
			}
			return &value.Tuple{Elems: out}
		}),
	}
	for k, v := range jsonMod {
		override("Json", k, v)
	}
}
