package eval

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/taigrr/goat/tla/value"
)

// The IOUtils community module, natively. Values are serialized in the binary format TLC's
// ValueOutputStream uses (as observed in the files TLC and everystate write); compression is
// not supported, as in everystate.

// Value kinds of the serialization format.
const (
	vosBool     = 0
	vosInt      = 1
	vosString   = 3
	vosRecord   = 4
	vosSet      = 5
	vosTuple    = 7
	vosFunc     = 9
	vosInterval = 23
)

const (
	execSuccess      = "Finish writing to the file with success!"
	serializeOnly    = `Serialize: only [format |-> "TXT", charset |-> ..., openOptions |-> ...] is supported.`
	deserializeOnly  = `Deserialize: only [format |-> "TXT", charset |-> ...] is supported.`
	serializeParams  = "Serialize error invalid parameters: payload and file must be strings, charset a string and openOptions a sequence of strings"
	deserializeParam = "Deserialize error invalid parameters: file and charset must be strings"
)

var errUnserializable = errors.New("unserializable")

type vosWriter struct{ bytes.Buffer }

func (w *vosWriter) int32(n int32) { _ = binary.Write(w, binary.BigEndian, n) }

// nat writes a length: two bytes when it fits, else the negated length in four.
func (w *vosWriter) nat(n int) {
	if n <= 0x7fff {
		_ = binary.Write(w, binary.BigEndian, int16(n))
		return
	}
	w.int32(int32(-n))
}

func (w *vosWriter) str(s string) {
	w.WriteByte(vosString)
	w.int32(0)
	w.int32(-1)
	w.int32(int32(len(s)))
	w.WriteString(s)
}

func (w *vosWriter) int(n int64) error {
	if n < -1<<31 || n >= 1<<31 {
		return errUnserializable
	}
	w.WriteByte(vosInt)
	w.int32(int32(n))
	return nil
}

func (w *vosWriter) value(v value.Value) error {
	switch x := value.Strict(v).(type) {
	case value.Bool:
		w.WriteByte(vosBool)
		if x {
			w.WriteByte(1)
		} else {
			w.WriteByte(0)
		}
	case value.Int:
		return w.int(int64(x))
	case value.Str:
		w.str(x.Text())
	case *value.Interval:
		if x.Lo < -1<<31 || x.Hi >= 1<<31 {
			return errUnserializable
		}
		w.WriteByte(vosInterval)
		w.int32(int32(x.Lo))
		w.int32(int32(x.Hi))
	case *value.Tuple:
		w.WriteByte(vosTuple)
		w.nat(len(x.Elems))
		for _, e := range x.Elems {
			if err := w.value(e); err != nil {
				return err
			}
		}
	case *value.Record:
		w.WriteByte(vosRecord)
		w.int32(int32(-len(x.Names)))
		for i := range x.Names {
			w.str(x.Names[i].Text())
			if err := w.value(x.Vals[i]); err != nil {
				return err
			}
		}
	case *value.Func:
		w.WriteByte(vosFunc)
		w.nat(len(x.Keys))
		w.WriteByte(2)
		for i := range x.Keys {
			if err := w.value(x.Keys[i]); err != nil {
				return err
			}
			if err := w.value(x.Vals[i]); err != nil {
				return err
			}
		}
	default:
		if !value.IsSet(x) || x.Kind() == value.KModel {
			return errUnserializable
		}
		s := value.Enumerate(x)
		w.WriteByte(vosSet)
		w.int32(int32(-len(s.Elems)))
		for _, e := range s.Elems {
			if err := w.value(e); err != nil {
				return err
			}
		}
	}
	return nil
}

type vosReader struct{ r *bytes.Reader }

func (r *vosReader) byte() byte {
	b, err := r.r.ReadByte()
	if err != nil {
		value.Fail("ValueInputStream: unexpected end of the file")
	}
	return b
}

func (r *vosReader) int32() int32 {
	var n int32
	if err := binary.Read(r.r, binary.BigEndian, &n); err != nil {
		value.Fail("ValueInputStream: unexpected end of the file")
	}
	return n
}

func (r *vosReader) nat() int {
	var hi int16
	if err := binary.Read(r.r, binary.BigEndian, &hi); err != nil {
		value.Fail("ValueInputStream: unexpected end of the file")
	}
	if hi >= 0 {
		return int(hi)
	}
	var lo uint16
	if err := binary.Read(r.r, binary.BigEndian, &lo); err != nil {
		value.Fail("ValueInputStream: unexpected end of the file")
	}
	return -int(int32(uint32(uint16(hi))<<16 | uint32(lo)))
}

func (r *vosReader) size() int {
	n := int(r.int32())
	if n < 0 {
		n = -n
	}
	return n
}

func (r *vosReader) str() string {
	r.int32()
	r.int32()
	n := r.int32()
	if n < 0 || int64(n) > int64(r.r.Len()) {
		value.Fail("ValueInputStream: unexpected end of the file")
	}
	b := make([]byte, n)
	_, _ = io.ReadFull(r.r, b)
	return string(b)
}

func (r *vosReader) value() value.Value {
	switch k := r.byte(); k {
	case vosBool:
		return value.Bool(r.byte() != 0)
	case vosInt:
		return value.Int(r.int32())
	case vosString:
		return value.Intern(r.str())
	case vosInterval:
		lo := r.int32()
		hi := r.int32()
		if lo > hi {
			return value.NewSet(nil)
		}
		return &value.Interval{Lo: int64(lo), Hi: int64(hi)}
	case vosTuple:
		elems := make([]value.Value, r.nat())
		for i := range elems {
			elems[i] = r.value()
		}
		return &value.Tuple{Elems: elems}
	case vosRecord:
		n := r.size()
		names := make([]value.Str, n)
		vals := make([]value.Value, n)
		for i := range names {
			if r.byte() != vosString {
				value.Fail("ValueInputStream: a record field name is not a string")
			}
			names[i] = value.Intern(r.str())
			vals[i] = r.value()
		}
		return value.MakeRecord(names, vals)
	case vosFunc:
		n := r.nat()
		r.byte()
		keys := make([]value.Value, n)
		vals := make([]value.Value, n)
		for i := range keys {
			keys[i] = r.value()
			vals[i] = r.value()
		}
		return value.MakeFuncUnsorted(keys, vals)
	case vosSet:
		elems := make([]value.Value, r.size())
		for i := range elems {
			elems[i] = r.value()
		}
		return value.NewSet(elems)
	default:
		value.Fail("ValueInputStream: Can not unpickle a value of kind %d", k)
	}
	return nil
}

// execResult is the record IOExec and Serialize return.
func execResult(code int, stdout, stderr string) value.Value {
	return value.MakeRecord(
		[]value.Str{value.Intern("exitValue"), value.Intern("stdout"), value.Intern("stderr")},
		[]value.Value{value.Int(code), value.Intern(stdout), value.Intern(stderr)})
}

// commandArgs returns a command given as a sequence of strings, failing as op does.
func commandArgs(v value.Value, op string) []string {
	t, ok := value.Strict(v).(*value.Tuple)
	if !ok {
		value.Fail("The argument of %s should be a sequence, but instead it is:\n%s", op, value.String(v))
	}
	args := make([]string, len(t.Elems))
	for i, e := range t.Elems {
		s, ok := value.Strict(e).(value.Str)
		if !ok {
			value.Fail("The argument of %s should be a sequence, but instead it is:\n%s", op, value.String(e))
		}
		args[i] = s.Text()
	}
	return args
}

func envArg(v value.Value, op string) []string {
	r, ok := value.Strict(v).(*value.Record)
	if !ok {
		value.Fail("The argument of %s should be a record, but instead it is:\n%s", op, value.String(v))
	}
	env := os.Environ()
	for i, n := range r.Names {
		val := value.Strict(r.Vals[i])
		text := value.String(val)
		if s, ok := val.(value.Str); ok {
			text = s.Text()
		}
		env = append(env, n.Text()+"="+text)
	}
	return env
}

func runCommand(args, env []string) value.Value {
	if len(args) == 0 {
		value.Fail("empty command")
	}
	cmd := exec.Command(args[0], args[1:]...)
	cmd.Env = env
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	var exitErr *exec.ExitError
	switch {
	case err == nil:
	case errors.As(err, &exitErr):
	case errors.Is(err, exec.ErrNotFound), errors.Is(err, fs.ErrNotExist):
		value.Fail("No such file or directory (os error 2)")
	default:
		value.Fail("%v", err)
	}
	return execResult(cmd.ProcessState.ExitCode(), stdout.String(), stderr.String())
}

var formatVerb = regexp.MustCompile(`%(?:(\d+)\$)?s|%%`)

// javaFormat substitutes the %s and %n$s conversions of Java's String.format.
func javaFormat(tmpl string, params []string, next *int) string {
	return formatVerb.ReplaceAllStringFunc(tmpl, func(m string) string {
		if m == "%%" {
			return "%"
		}
		i := *next
		if sub := formatVerb.FindStringSubmatch(m); sub[1] != "" {
			n, _ := strconv.Atoi(sub[1])
			i = n - 1
		} else {
			*next++
		}
		if i < 0 || i >= len(params) {
			value.Fail("Missing format argument for %s in %q", m, tmpl)
		}
		return params[i]
	})
}

func templateCommand(tmpl, params value.Value) []string {
	parts := commandArgs(tmpl, "IOExec")
	ps := commandArgs(params, "IOExec")
	for i, p := range parts {
		next := 0
		parts[i] = javaFormat(p, ps, &next)
	}
	return parts
}

// recordField returns a record's field, or nil.
func recordField(v value.Value, name string) value.Value {
	r, ok := value.Strict(v).(*value.Record)
	if !ok {
		return nil
	}
	for i, n := range r.Names {
		if n.Text() == name {
			return value.Strict(r.Vals[i])
		}
	}
	return nil
}

func isTXT(options value.Value) bool {
	f, ok := recordField(options, "format").(value.Str)
	return ok && f.Text() == "TXT"
}

var openOptions = map[string]bool{"READ": true, "WRITE": true, "APPEND": true, "TRUNCATE_EXISTING": true,
	"CREATE": true, "CREATE_NEW": true, "DELETE_ON_CLOSE": true, "SPARSE": true, "SYNC": true, "DSYNC": true}

func serializeTXT(payload, dest, options value.Value) value.Value {
	text, ok1 := value.Strict(payload).(value.Str)
	file, ok2 := value.Strict(dest).(value.Str)
	_, ok3 := recordField(options, "charset").(value.Str)
	opts, ok4 := recordField(options, "openOptions").(*value.Tuple)
	if !ok1 || !ok2 || !ok3 || !ok4 {
		return execResult(1, "", serializeParams)
	}
	set := map[string]bool{}
	for _, o := range opts.Elems {
		s, ok := value.Strict(o).(value.Str)
		if !ok {
			return execResult(1, "", serializeParams)
		}
		if !openOptions[s.Text()] {
			return execResult(1, "", "Serialize error writing to the file: java.lang.IllegalArgumentException: No enum constant java.nio.file.StandardOpenOption."+s.Text())
		}
		set[s.Text()] = true
	}
	path := file.Text()
	flags := os.O_WRONLY
	switch {
	case len(set) == 0:
		flags |= os.O_CREATE | os.O_TRUNC
	case set["APPEND"]:
		flags |= os.O_APPEND
	default:
		flags |= os.O_TRUNC
	}
	if set["CREATE"] {
		flags |= os.O_CREATE
	}
	if set["CREATE_NEW"] {
		flags |= os.O_CREATE | os.O_EXCL
	}
	if flags&os.O_CREATE != 0 {
		_ = os.MkdirAll(filepath.Dir(path), 0o755)
	}
	fh, err := os.OpenFile(path, flags, 0o644)
	if err == nil {
		_, err = fh.WriteString(text.Text())
		if cerr := fh.Close(); err == nil {
			err = cerr
		}
	}
	if err != nil {
		return execResult(1, "", "Serialize error writing to the file: "+javaIOError(err, path))
	}
	return execResult(0, execSuccess, "")
}

func javaIOError(err error, path string) string {
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return "java.nio.file.NoSuchFileException: " + path
	case errors.Is(err, fs.ErrExist):
		return "java.nio.file.FileAlreadyExistsException: " + path
	case errors.Is(err, fs.ErrPermission):
		return "java.nio.file.AccessDeniedException: " + path
	}
	return "java.io.IOException: " + err.Error()
}

func init() {
	override("IOUtils", "IOEnv", builtin{arity: 0, fn: func(c *Ctx, _ *Env, _ []Node) value.Value {
		if c.S.Sandbox {
			return value.MakeRecord(nil, nil)
		}
		var names []value.Str
		var vals []value.Value
		seen := map[string]bool{}
		for _, kv := range os.Environ() {
			k, v, _ := strings.Cut(kv, "=")
			if seen[k] {
				continue
			}
			seen[k] = true
			names = append(names, value.Intern(k))
			vals = append(vals, value.Intern(v))
		}
		return value.MakeRecord(names, vals)
	}})
	override("IOUtils", "atoi", fn1(func(_ *Ctx, v value.Value) value.Value {
		s, ok := value.Strict(v).(value.Str)
		var n int64
		var err error = errUnserializable
		if ok {
			n, err = strconv.ParseInt(s.Text(), 10, 64)
		}
		if err != nil {
			value.Fail("The argument of atoi should be a string, but instead it is:\n%s", value.String(v))
		}
		return value.Int(n)
	}))
	override("IOUtils", "IOExec", fn1(func(c *Ctx, cmd value.Value) value.Value {
		c.S.denyIO("IOExec")
		return runCommand(commandArgs(cmd, "IOExec"), os.Environ())
	}))
	override("IOUtils", "IOEnvExec", fn2(func(c *Ctx, env, cmd value.Value) value.Value {
		c.S.denyIO("IOEnvExec")
		e := envArg(env, "IOEnvExec")
		return runCommand(commandArgs(cmd, "IOEnvExec"), e)
	}))
	override("IOUtils", "IOExecTemplate", fn2(func(c *Ctx, tmpl, params value.Value) value.Value {
		c.S.denyIO("IOExecTemplate")
		return runCommand(templateCommand(tmpl, params), os.Environ())
	}))
	override("IOUtils", "IOEnvExecTemplate", builtin{arity: 3, fn: func(c *Ctx, env *Env, args []Node) value.Value {
		c.S.denyIO("IOEnvExecTemplate")
		e := envArg(eval(args[0], env, c), "IOEnvExecTemplate")
		return runCommand(templateCommand(eval(args[1], env, c), eval(args[2], env, c)), e)
	}})
	override("IOUtils", "IOSerialize", builtin{arity: 3, fn: func(c *Ctx, env *Env, args []Node) value.Value {
		c.S.denyIO("IOSerialize")
		v := eval(args[0], env, c)
		file := c.S.path(eval(args[1], env, c), 1, "IOSerialize")
		if b, ok := eval(args[2], env, c).(value.Bool); !ok || bool(b) {
			value.Fail("IOSerialize: compressed (gzip) output is not supported; pass FALSE as the third argument.")
		}
		var w vosWriter
		if err := w.value(v); err != nil {
			value.Fail("IOSerialize cannot serialize the value:\n%s", value.String(v))
		}
		_ = os.MkdirAll(filepath.Dir(file), 0o755)
		if err := os.WriteFile(file, w.Bytes(), 0o644); err != nil {
			value.Fail("%v", err)
		}
		return value.Bool(true)
	}})
	override("IOUtils", "IODeserialize", fn2(func(c *Ctx, f, compressed value.Value) value.Value {
		file := c.S.path(f, 0, "IODeserialize")
		if b, ok := compressed.(value.Bool); !ok || bool(b) {
			value.Fail("IODeserialize: compressed (gzip) input is not supported; pass FALSE as the second argument.")
		}
		data, err := os.ReadFile(file)
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				value.Fail("%s (No such file or directory)", file)
			}
			value.Fail("%v", err)
		}
		r := &vosReader{r: bytes.NewReader(data)}
		return r.value()
	}))
	override("IOUtils", "Serialize", builtin{arity: 3, fn: func(c *Ctx, env *Env, args []Node) value.Value {
		c.S.denyIO("Serialize")
		payload, dest, options := eval(args[0], env, c), eval(args[1], env, c), eval(args[2], env, c)
		if !isTXT(options) {
			value.Fail("%s", serializeOnly)
		}
		return serializeTXT(payload, dest, options)
	}})
	override("IOUtils", "Deserialize", fn2(func(_ *Ctx, src, options value.Value) value.Value {
		if !isTXT(options) {
			value.Fail("%s", deserializeOnly)
		}
		file, ok1 := value.Strict(src).(value.Str)
		_, ok2 := recordField(options, "charset").(value.Str)
		if !ok1 || !ok2 {
			return execResult(1, "", deserializeParam)
		}
		data, err := os.ReadFile(file.Text())
		if err != nil {
			return execResult(1, "", "Deserialize error reading from the file: "+javaIOError(err, file.Text()))
		}
		return execResult(0, string(data), "")
	}))
}
