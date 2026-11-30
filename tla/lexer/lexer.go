// Package lexer turns TLA+ source text into tokens.
package lexer

import (
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Kind classifies a token.
type Kind int

const (
	EOF Kind = iota
	Ident
	Number
	String
	Op          // operator or punctuation; Text holds its canonical spelling
	Keyword     // reserved word; Text holds it
	ModuleBegin // ---- MODULE (the dashes and the keyword)
	ModuleEnd   // ====...
	Separator   // ---- on its own
)

func (k Kind) String() string {
	switch k {
	case EOF:
		return "end of file"
	case Ident:
		return "identifier"
	case Number:
		return "number"
	case String:
		return "string"
	case Op:
		return "operator"
	case Keyword:
		return "keyword"
	case ModuleBegin:
		return "MODULE header"
	case ModuleEnd:
		return "end of module"
	case Separator:
		return "separator"
	}
	return "?"
}

// Pos is a source position. Line and Col are 1-based; Col counts runes.
type Pos struct {
	Offset int
	Line   int
	Col    int
}

func (p Pos) String() string { return fmt.Sprintf("line %d, col %d", p.Line, p.Col) }

// Token is one lexeme.
type Token struct {
	Kind Kind
	Text string // canonical text (operators are normalized, e.g. \land -> /\)
	Raw  string // the text as written
	Pos  Pos    // first rune
	End  Pos    // last rune (inclusive)
	// Value of a String token (escapes decoded).
	Str string
}

func (t Token) String() string {
	switch t.Kind {
	case EOF:
		return "end of file"
	case String:
		return fmt.Sprintf("%q", t.Str)
	}
	return t.Raw
}

// Error is a lexical error.
type Error struct {
	Pos Pos
	Msg string
}

func (e *Error) Error() string { return fmt.Sprintf("%s: %s", e.Pos, e.Msg) }

var keywords = map[string]bool{}

func init() {
	for _, k := range strings.Fields(`ASSUME ASSUMPTION AXIOM BOOLEAN CASE CHOOSE CONSTANT CONSTANTS
		DOMAIN ELSE ENABLED EXCEPT EXTENDS IF IN INSTANCE LET LOCAL MODULE OTHER SUBSET THEN THEOREM
		UNCHANGED UNION VARIABLE VARIABLES WITH LAMBDA RECURSIVE TRUE FALSE STRING
		LEMMA PROPOSITION COROLLARY PROOF BY OBVIOUS OMITTED QED DEF DEFS HAVE TAKE WITNESS PICK
		SUFFICES ASSUMPTION NEW STATE ACTION TEMPORAL USE HIDE DEFINE ONLY`) {
		keywords[k] = true
	}
}

// IsKeyword reports whether s is a reserved word.
func IsKeyword(s string) bool { return keywords[s] }

// Backslash operators, mapped to canonical spellings.
var backslashOps = map[string]string{
	`\land`: `/\`, `\lor`: `\/`, `\lnot`: `~`, `\neg`: `~`, `\equiv`: `<=>`,
	`\in`: `\in`, `\notin`: `\notin`, `\cup`: `\cup`, `\union`: `\cup`, `\cap`: `\cap`, `\intersect`: `\cap`,
	`\subseteq`: `\subseteq`, `\subset`: `\subset`, `\supseteq`: `\supseteq`, `\supset`: `\supset`,
	`\X`: `\X`, `\times`: `\X`, `\div`: `\div`, `\o`: `\o`, `\circ`: `\o`, `\cdot`: `\cdot`,
	`\leq`: `<=`, `\geq`: `>=`, `\E`: `\E`, `\A`: `\A`, `\EE`: `\EE`, `\AA`: `\AA`,
	`\prec`: `\prec`, `\preceq`: `\preceq`, `\succ`: `\succ`, `\succeq`: `\succeq`, `\sim`: `\sim`,
	`\simeq`: `\simeq`, `\approx`: `\approx`, `\cong`: `\cong`, `\asymp`: `\asymp`, `\doteq`: `\doteq`,
	`\propto`: `\propto`, `\star`: `\star`, `\bullet`: `\bullet`, `\bigcirc`: `\bigcirc`, `\uplus`: `\uplus`,
	`\sqcap`: `\sqcap`, `\sqcup`: `\sqcup`, `\sqsubset`: `\sqsubset`, `\sqsubseteq`: `\sqsubseteq`,
	`\sqsupset`: `\sqsupset`, `\sqsupseteq`: `\sqsupseteq`, `\oplus`: `(+)`, `\ominus`: `(-)`, `\odot`: `(.)`,
	`\otimes`: `(\X)`, `\oslash`: `(/)`, `\wr`: `\wr`, `\ll`: `\ll`, `\gg`: `\gg`,
}

// Symbolic operators, longest first within each leading rune when matched.
var symOps = []string{
	`-+->`, `<=>`, `=>`, `...`, `..`, `::=`, `:=`, `::`, `|->`, `->`, `<-`, `<<`, `>>`, `<:`, `:>`, `@@`,
	`[]`, `<>`, `~>`, `/\`, `\/`, `/=`, `<=`, `=<`, `>=`, `==`, `=|`, `-|`, `|-`, `|=`,
	`^+`, `^*`, `^#`, `^^`, `++`, `--`, `**`, `//`, `%%`, `##`, `$$`, `??`, `!!`, `&&`, `||`,
	`(+)`, `(-)`, `(.)`, `(/)`, `(\X)`,
	`=`, `#`, `<`, `>`, `+`, `-`, `*`, `/`, `%`, `^`, `&`, `|`, `$`, `~`, `'`, `!`, `@`, `:`, `,`, `.`,
	`(`, `)`, `[`, `]`, `{`, `}`, `\`, `_`, `?`,
}

var canonical = map[string]string{`/=`: `#`, `=<`: `<=`, `\leq`: `<=`}

// Unicode spellings of operators.
var unicodeOps = map[rune]string{
	'∧': `/\`, '∨': `\/`, '¬': `~`, '⇒': `=>`, '⇔': `<=>`, '≡': `<=>`, '∈': `\in`, '∉': `\notin`,
	'∪': `\cup`, '∩': `\cap`, '⊆': `\subseteq`, '⊂': `\subset`, '⊇': `\supseteq`, '⊃': `\supset`,
	'×': `\X`, '≤': `<=`, '≥': `>=`, '≠': `#`, '∃': `\E`, '∀': `\A`, '□': `[]`, '◇': `<>`,
	'↝': `~>`, '⟨': `<<`, '⟩': `>>`, '↦': `|->`, '→': `->`, '←': `<-`, '≜': `==`, '∘': `\o`,
	'⊕': `(+)`, '⊖': `(-)`, '⊙': `(.)`, '⊗': `(\X)`, '⊘': `(/)`, '≺': `\prec`, '≻': `\succ`,
	'⪯': `\preceq`, '⪰': `\succeq`, '∼': `\sim`, '≃': `\simeq`, '≈': `\approx`, '≅': `\cong`,
	'≍': `\asymp`, '≐': `\doteq`, '∝': `\propto`, '⋆': `\star`, '•': `\bullet`, '◯': `\bigcirc`,
	'⊎': `\uplus`, '⊓': `\sqcap`, '⊔': `\sqcup`, '⊏': `\sqsubset`, '⊑': `\sqsubseteq`,
	'⊐': `\sqsupset`, '⊒': `\sqsupseteq`, '≀': `\wr`, '≪': `\ll`, '≫': `\gg`, '÷': `\div`,
	'⊢': `|-`, '⊨': `|=`, '⊣': `-|`, '⫤': `=|`,
}

type lexer struct {
	src  string
	off  int
	line int
	col  int
	toks []Token
	prev Kind
	// text of the previous significant token, to decide whether '_' is a subscript.
	prevText string
}

// Tokenize lexes the whole input. Text before the first module header and after the last
// end-of-module line is skipped by the parser, not here; comments are dropped.
func Tokenize(src string) ([]Token, error) {
	lx := &lexer{src: src, line: 1, col: 1}
	for {
		t, err := lx.next()
		if err != nil {
			return lx.toks, err
		}
		lx.toks = append(lx.toks, t)
		if t.Kind == EOF {
			return lx.toks, nil
		}
		lx.prev, lx.prevText = t.Kind, t.Text
	}
}

func (lx *lexer) pos() Pos { return Pos{lx.off, lx.line, lx.col} }

func (lx *lexer) peek(n int) rune {
	o := lx.off
	for i := 0; i < n; i++ {
		if o >= len(lx.src) {
			return 0
		}
		_, w := utf8.DecodeRuneInString(lx.src[o:])
		o += w
	}
	if o >= len(lx.src) {
		return 0
	}
	r, _ := utf8.DecodeRuneInString(lx.src[o:])
	return r
}

func (lx *lexer) advance() rune {
	r, w := utf8.DecodeRuneInString(lx.src[lx.off:])
	lx.off += w
	if r == '\n' {
		lx.line++
		lx.col = 1
	} else {
		lx.col++
	}
	return r
}

func (lx *lexer) advanceN(n int) Pos {
	var last Pos
	for i := 0; i < n; i++ {
		last = lx.pos()
		lx.advance()
	}
	return last
}

func (lx *lexer) errf(p Pos, f string, a ...any) error {
	return &Error{p, fmt.Sprintf(f, a...)}
}

func isIdentRune(r rune) bool {
	return r == '_' || r < utf8.RuneSelf && (r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9')
}

func isLetter(r rune) bool { return r < utf8.RuneSelf && unicode.IsLetter(r) }

func (lx *lexer) skipSpaceAndComments() error {
	for lx.off < len(lx.src) {
		r := lx.peek(0)
		switch {
		case r == ' ' || r == '\t' || r == '\n' || r == '\r' || r == '\f':
			lx.advance()
		case r == '\\' && lx.peek(1) == '*':
			for lx.off < len(lx.src) && lx.peek(0) != '\n' {
				lx.advance()
			}
		case r == '(' && lx.peek(1) == '*':
			start := lx.pos()
			lx.advanceN(2)
			depth := 1
			for depth > 0 {
				if lx.off >= len(lx.src) {
					return lx.errf(start, "unterminated comment")
				}
				switch {
				case lx.peek(0) == '(' && lx.peek(1) == '*':
					lx.advanceN(2)
					depth++
				case lx.peek(0) == '*' && lx.peek(1) == ')':
					lx.advanceN(2)
					depth--
				default:
					lx.advance()
				}
			}
		default:
			if unicode.IsSpace(r) {
				lx.advance()
				continue
			}
			return nil
		}
	}
	return nil
}

func (lx *lexer) next() (Token, error) {
	if err := lx.skipSpaceAndComments(); err != nil {
		return Token{}, err
	}
	start := lx.pos()
	if lx.off >= len(lx.src) {
		return Token{Kind: EOF, Pos: start, End: start}, nil
	}
	mk := func(k Kind, text string, n int) Token {
		raw := lx.src[lx.off:]
		o := lx.off
		end := lx.advanceN(n)
		raw = lx.src[o:lx.off]
		if c, ok := canonical[text]; ok {
			text = c
		}
		return Token{Kind: k, Text: text, Raw: raw, Pos: start, End: end}
	}
	r := lx.peek(0)

	// ---- MODULE / ---- separators / ==== end
	if r == '-' && lx.peek(1) == '-' && lx.peek(2) == '-' && lx.peek(3) == '-' {
		n := 0
		for lx.peek(n) == '-' {
			n++
		}
		end := lx.advanceN(n)
		// look ahead for MODULE
		save := *lx
		if err := lx.skipSpaceAndComments(); err == nil && strings.HasPrefix(lx.src[lx.off:], "MODULE") && !isIdentRune(lx.peek(6)) {
			end = lx.advanceN(6)
			return Token{Kind: ModuleBegin, Text: "MODULE", Raw: lx.src[start.Offset:lx.off], Pos: start, End: end}, nil
		}
		*lx = save
		return Token{Kind: Separator, Text: "----", Raw: lx.src[start.Offset:lx.off], Pos: start, End: end}, nil
	}
	if r == '=' && lx.peek(1) == '=' && lx.peek(2) == '=' && lx.peek(3) == '=' {
		n := 0
		for lx.peek(n) == '=' {
			n++
		}
		end := lx.advanceN(n)
		return Token{Kind: ModuleEnd, Text: "====", Raw: lx.src[start.Offset:lx.off], Pos: start, End: end}, nil
	}

	// subscript underscore after ] or >>
	if r == '_' && lx.prev == Op && (lx.prevText == "]" || lx.prevText == ">>") {
		return mk(Op, "_", 1), nil
	}

	if r == '"' {
		return lx.string()
	}

	if isIdentRune(r) {
		n := 0
		for isIdentRune(lx.peek(n)) {
			n++
		}
		word := lx.src[lx.off : lx.off+n]
		hasLetter := false
		for _, c := range word {
			if isLetter(c) || c == '_' {
				hasLetter = true
				break
			}
		}
		if word == "_" {
			return mk(Op, "_", 1), nil
		}
		if !hasLetter {
			return lx.number()
		}
		// WF_ / SF_ prefixes
		if (strings.HasPrefix(word, "WF_") || strings.HasPrefix(word, "SF_")) && len(word) >= 3 {
			return mk(Keyword, word[:3], 3), nil
		}
		if keywords[word] {
			return mk(Keyword, word, n), nil
		}
		return mk(Ident, word, n), nil
	}

	if r == '\\' {
		// \b \o \h number prefixes
		c := lx.peek(1)
		if (c == 'b' || c == 'B' || c == 'o' || c == 'O' || c == 'h' || c == 'H') && isDigitFor(c, lx.peek(2)) {
			return lx.number()
		}
		if isLetter(c) {
			n := 1
			for isLetter(lx.peek(n)) {
				n++
			}
			word := lx.src[lx.off : lx.off+n]
			if canon, ok := backslashOps[word]; ok {
				return mk(Op, canon, n), nil
			}
			// \in followed by letters? (e.g. "\intersect" handled) - otherwise try shortest known prefix
			for m := n - 1; m > 1; m-- {
				if canon, ok := backslashOps[lx.src[lx.off:lx.off+m]]; ok {
					return mk(Op, canon, m), nil
				}
			}
			return Token{}, lx.errf(start, "unknown operator %s", word)
		}
	}

	if r >= utf8.RuneSelf {
		if s, ok := unicodeOps[r]; ok {
			return mk(Op, s, 1), nil
		}
		return Token{}, lx.errf(start, "illegal character %q", r)
	}

	for _, op := range symOps {
		if strings.HasPrefix(lx.src[lx.off:], op) {
			// "(*" is a comment and handled earlier; "\*" too.
			return mk(Op, op, utf8.RuneCountInString(op)), nil
		}
	}
	return Token{}, lx.errf(start, "illegal character %q", r)
}

func isDigitFor(base, r rune) bool {
	switch base {
	case 'b', 'B':
		return r == '0' || r == '1'
	case 'o', 'O':
		return r >= '0' && r <= '7'
	default:
		return r >= '0' && r <= '9' || r >= 'a' && r <= 'f' || r >= 'A' && r <= 'F'
	}
}

func (lx *lexer) number() (Token, error) {
	start := lx.pos()
	o := lx.off
	var end Pos
	if lx.peek(0) == '\\' {
		base := lx.peek(1)
		end = lx.advanceN(2)
		for isDigitFor(base, lx.peek(0)) {
			end = lx.advanceN(1)
		}
	} else {
		for lx.peek(0) >= '0' && lx.peek(0) <= '9' {
			end = lx.advanceN(1)
		}
		if lx.peek(0) == '.' && lx.peek(1) >= '0' && lx.peek(1) <= '9' {
			end = lx.advanceN(1)
			for lx.peek(0) >= '0' && lx.peek(0) <= '9' {
				end = lx.advanceN(1)
			}
		}
	}
	raw := lx.src[o:lx.off]
	return Token{Kind: Number, Text: raw, Raw: raw, Pos: start, End: end}, nil
}

func (lx *lexer) string() (Token, error) {
	start := lx.pos()
	o := lx.off
	lx.advance()
	var sb strings.Builder
	for {
		if lx.off >= len(lx.src) || lx.peek(0) == '\n' {
			return Token{}, lx.errf(start, "unterminated string")
		}
		c := lx.peek(0)
		if c == '"' {
			end := lx.advanceN(1)
			raw := lx.src[o:lx.off]
			return Token{Kind: String, Text: raw, Raw: raw, Str: sb.String(), Pos: start, End: end}, nil
		}
		if c == '\\' {
			lx.advance()
			e := lx.advance()
			switch e {
			case 'n':
				sb.WriteByte('\n')
			case 't':
				sb.WriteByte('\t')
			case 'r':
				sb.WriteByte('\r')
			case 'f':
				sb.WriteByte('\f')
			case '"':
				sb.WriteByte('"')
			case '\\':
				sb.WriteByte('\\')
			default:
				sb.WriteByte('\\')
				sb.WriteRune(e)
			}
			continue
		}
		sb.WriteRune(lx.advance())
	}
}
