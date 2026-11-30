package ast

import (
	"fmt"
	"strings"
)

// String renders an expression as fully parenthesized TLA+ (for tests and debugging).
func String(e Expr) string {
	var sb strings.Builder
	write(&sb, e)
	return sb.String()
}

func writeList(sb *strings.Builder, es []Expr) {
	for i, e := range es {
		if i > 0 {
			sb.WriteString(", ")
		}
		write(sb, e)
	}
}

func writeBounds(sb *strings.Builder, bs []Bound) {
	for i, b := range bs {
		if i > 0 {
			sb.WriteString(", ")
		}
		writeBound(sb, b)
	}
}

func writeBound(sb *strings.Builder, b Bound) {
	if b.Tuple {
		sb.WriteString("<<" + strings.Join(b.Names, ", ") + ">>")
	} else {
		sb.WriteString(strings.Join(b.Names, ", "))
	}
	if b.Set != nil {
		sb.WriteString(` \in `)
		write(sb, b.Set)
	}
}

func isWordOp(op string) bool {
	return op != "" && (op[0] >= 'a' && op[0] <= 'z' || op[0] >= 'A' && op[0] <= 'Z' || op[0] == '_')
}

func write(sb *strings.Builder, e Expr) {
	switch x := e.(type) {
	case *Name:
		sb.WriteString(x.Name)
	case *Num:
		sb.WriteString(x.Text)
	case *Str:
		fmt.Fprintf(sb, "%q", x.Value)
	case *Bool:
		if x.Value {
			sb.WriteString("TRUE")
		} else {
			sb.WriteString("FALSE")
		}
	case *Builtin:
		sb.WriteString(x.Name)
	case *At:
		sb.WriteString("@")
	case *OpRef:
		sb.WriteString(x.Op)
	case *Paren:
		write(sb, x.X)
	case *Apply:
		switch {
		case x.Op == "'" || x.Op == "^+" || x.Op == "^*" || x.Op == "^#":
			sb.WriteString("(")
			write(sb, x.Args[0])
			sb.WriteString(")" + x.Op)
		case len(x.Args) == 1 && (x.Op == "-." || x.Op == "~" || x.Op == "[]" || x.Op == "<>" ||
			x.Op == "SUBSET" || x.Op == "UNION" || x.Op == "DOMAIN" || x.Op == "ENABLED" || x.Op == "UNCHANGED"):
			op := x.Op
			if op == "-." {
				op = "-"
			}
			sb.WriteString("(" + op + " ")
			write(sb, x.Args[0])
			sb.WriteString(")")
		case !isWordOp(x.Op) && len(x.Args) >= 2:
			sb.WriteString("(")
			for i, a := range x.Args {
				if i > 0 {
					sb.WriteString(" " + x.Op + " ")
				}
				write(sb, a)
			}
			sb.WriteString(")")
		default:
			sb.WriteString(x.Op + "(")
			writeList(sb, x.Args)
			sb.WriteString(")")
		}
	case *Qualified:
		for i, p := range x.Path {
			if i > 0 {
				sb.WriteString("!")
			}
			sb.WriteString(p.Name)
			if len(p.Args) > 0 {
				sb.WriteString("(")
				writeList(sb, p.Args)
				sb.WriteString(")")
			}
		}
	case *Tuple:
		sb.WriteString("<<")
		writeList(sb, x.Elems)
		sb.WriteString(">>")
	case *SetEnum:
		sb.WriteString("{")
		writeList(sb, x.Elems)
		sb.WriteString("}")
	case *SetFilter:
		sb.WriteString("{")
		writeBound(sb, x.Bound)
		sb.WriteString(" : ")
		write(sb, x.Pred)
		sb.WriteString("}")
	case *SetMap:
		sb.WriteString("{")
		write(sb, x.Elem)
		sb.WriteString(" : ")
		writeBounds(sb, x.Bounds)
		sb.WriteString("}")
	case *FuncCons:
		sb.WriteString("[")
		writeBounds(sb, x.Bounds)
		sb.WriteString(" |-> ")
		write(sb, x.Body)
		sb.WriteString("]")
	case *FuncSet:
		sb.WriteString("[")
		write(sb, x.Dom)
		sb.WriteString(" -> ")
		write(sb, x.Rng)
		sb.WriteString("]")
	case *Record, *RecordSet:
		var fs []Field
		sep := " |-> "
		if r, ok := x.(*Record); ok {
			fs = r.Fields
		} else {
			fs = x.(*RecordSet).Fields
			sep = " : "
		}
		sb.WriteString("[")
		for i, f := range fs {
			if i > 0 {
				sb.WriteString(", ")
			}
			sb.WriteString(f.Name + sep)
			write(sb, f.Expr)
		}
		sb.WriteString("]")
	case *Except:
		sb.WriteString("[")
		write(sb, x.Fn)
		sb.WriteString(" EXCEPT ")
		for i, u := range x.Updates {
			if i > 0 {
				sb.WriteString(", ")
			}
			sb.WriteString("!")
			for _, p := range u.Path {
				if p.Field != "" {
					sb.WriteString("." + p.Field)
				} else {
					sb.WriteString("[")
					writeList(sb, p.Args)
					sb.WriteString("]")
				}
			}
			sb.WriteString(" = ")
			write(sb, u.Val)
		}
		sb.WriteString("]")
	case *FuncApp:
		sb.WriteString("(")
		write(sb, x.Fn)
		sb.WriteString(")[")
		writeList(sb, x.Args)
		sb.WriteString("]")
	case *Dot:
		sb.WriteString("(")
		write(sb, x.Rec)
		sb.WriteString(")." + x.Field)
	case *If:
		sb.WriteString("(IF ")
		write(sb, x.Cond)
		sb.WriteString(" THEN ")
		write(sb, x.Then)
		sb.WriteString(" ELSE ")
		write(sb, x.Else)
		sb.WriteString(")")
	case *Case:
		sb.WriteString("(CASE ")
		for i, a := range x.Arms {
			if i > 0 {
				sb.WriteString(" [] ")
			}
			write(sb, a.Guard)
			sb.WriteString(" -> ")
			write(sb, a.Body)
		}
		if x.Other != nil {
			sb.WriteString(" [] OTHER -> ")
			write(sb, x.Other)
		}
		sb.WriteString(")")
	case *Let:
		sb.WriteString("(LET ")
		for _, d := range x.Defs {
			writeUnit(sb, d)
			sb.WriteString(" ")
		}
		sb.WriteString("IN ")
		write(sb, x.Body)
		sb.WriteString(")")
	case *Quant:
		sb.WriteString("(" + x.Op + " ")
		writeBounds(sb, x.Bounds)
		sb.WriteString(" : ")
		write(sb, x.Body)
		sb.WriteString(")")
	case *Choose:
		sb.WriteString("(CHOOSE ")
		writeBound(sb, x.Bound)
		sb.WriteString(" : ")
		write(sb, x.Body)
		sb.WriteString(")")
	case *Junction:
		sb.WriteString(strings.Repeat("(", len(x.Items)-1))
		for i, it := range x.Items {
			if i > 0 {
				sb.WriteString(" " + x.Op + " ")
			}
			write(sb, it)
			if i > 0 {
				sb.WriteString(")")
			}
		}
	case *ActionSub:
		if x.Box {
			sb.WriteString("[")
			write(sb, x.Action)
			sb.WriteString("]_")
		} else {
			sb.WriteString("<<")
			write(sb, x.Action)
			sb.WriteString(">>_")
		}
		write(sb, x.Sub)
	case *Fair:
		if x.Strong {
			sb.WriteString("SF_")
		} else {
			sb.WriteString("WF_")
		}
		write(sb, x.Sub)
		sb.WriteString("(")
		write(sb, x.Action)
		sb.WriteString(")")
	case *Lambda:
		sb.WriteString("(LAMBDA " + strings.Join(x.Params, ", ") + " : ")
		write(sb, x.Body)
		sb.WriteString(")")
	case *Label:
		sb.WriteString("(" + x.Name)
		if len(x.Params) > 0 {
			sb.WriteString("(" + strings.Join(x.Params, ", ") + ")")
		}
		sb.WriteString(" :: ")
		write(sb, x.Body)
		sb.WriteString(")")
	default:
		fmt.Fprintf(sb, "<?%T>", e)
	}
}

func writeDecl(sb *strings.Builder, d OpDecl) {
	sb.WriteString(d.Name)
	if d.Arity > 0 {
		sb.WriteString("(" + strings.TrimSuffix(strings.Repeat("_, ", d.Arity), ", ") + ")")
	}
}

func writeUnit(sb *strings.Builder, u Unit) {
	switch x := u.(type) {
	case *OpDef:
		if x.Local {
			sb.WriteString("LOCAL ")
		}
		switch x.Fix {
		case "infix":
			sb.WriteString(x.Params[0].Name + " " + x.Name + " " + x.Params[1].Name)
		case "prefix":
			op := x.Name
			if op == "-." {
				op = "-"
			}
			sb.WriteString(op + " " + x.Params[0].Name)
		case "postfix":
			sb.WriteString(x.Params[0].Name + x.Name)
		default:
			sb.WriteString(x.Name)
			if len(x.Params) > 0 {
				sb.WriteString("(")
				for i, p := range x.Params {
					if i > 0 {
						sb.WriteString(", ")
					}
					writeDecl(sb, p)
				}
				sb.WriteString(")")
			}
		}
		sb.WriteString(" == ")
		write(sb, x.Body)
	case *FuncDef:
		sb.WriteString(x.Name + "[")
		writeBounds(sb, x.Bounds)
		sb.WriteString("] == ")
		write(sb, x.Body)
	case *Instance:
		if x.Name != "" {
			sb.WriteString(x.Name + " == ")
		}
		sb.WriteString("INSTANCE " + x.Module)
		for i, s := range x.Subs {
			if i == 0 {
				sb.WriteString(" WITH ")
			} else {
				sb.WriteString(", ")
			}
			sb.WriteString(s.Name + " <- ")
			write(sb, s.Expr)
		}
	case *Recursive:
		sb.WriteString("RECURSIVE ")
		for i, d := range x.Decls {
			if i > 0 {
				sb.WriteString(", ")
			}
			writeDecl(sb, d)
		}
	default:
		fmt.Fprintf(sb, "<?%T>", u)
	}
}

// UnitString renders a unit (definitions only) as TLA+.
func UnitString(u Unit) string {
	var sb strings.Builder
	writeUnit(&sb, u)
	return sb.String()
}
