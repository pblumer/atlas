package cypher

import (
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// tokKind is a token's class. Keywords are identifiers: the parser compares them
// case-insensitively, and a backtick-quoted identifier is never one.
type tokKind int

const (
	tEOF tokKind = iota
	tIdent
	tInt
	tFloat
	tString
	tParam
	tPunct
)

type token struct {
	kind   tokKind
	text   string // the identifier, the punctuation, the decoded string, the parameter's name or the number as written
	quoted bool   // a backtick-quoted identifier
	pos    Pos
}

// puncts are the punctuation tokens, longest first so that "<>" wins over "<".
var puncts = []string{"..", "<>", "<=", ">=", "(", ")", "[", "]", "{", "}", ",", ".", ":", "|", "-", "<", ">", "=", "+", "*", "/", "%", "^", ";"}

// lex splits the text into tokens. It refuses text over MaxQueryBytes, more than
// MaxTokens tokens, invalid UTF-8, unterminated strings and comments, and
// characters that start no token.
func lex(text string) ([]token, error) {
	if len(text) > MaxQueryBytes {
		return nil, errorAt(Pos{1, 1}, ErrTooLarge, "", "the query is %d bytes, more than %d", len(text), MaxQueryBytes)
	}
	if !utf8.ValidString(text) {
		return nil, errorAt(Pos{1, 1}, ErrSyntax, "", "the query is not valid UTF-8")
	}
	l := &lexer{src: text, line: 1, col: 1}
	var out []token
	for {
		t, err := l.next()
		if err != nil {
			return nil, err
		}
		out = append(out, t)
		if t.kind == tEOF {
			return out, nil
		}
		if len(out) > MaxTokens {
			return nil, errorAt(t.pos, ErrTooLarge, "", "the query has more than %d tokens", MaxTokens)
		}
	}
}

type lexer struct {
	src       string
	i         int
	line, col int
}

func (l *lexer) pos() Pos { return Pos{l.line, l.col} }

func (l *lexer) peek(k int) byte {
	if l.i+k < len(l.src) {
		return l.src[l.i+k]
	}
	return 0
}

// advance moves past n bytes, counting lines and columns in runes.
func (l *lexer) advance(n int) {
	for _, r := range l.src[l.i : l.i+n] {
		if r == '\n' {
			l.line, l.col = l.line+1, 1
		} else {
			l.col++
		}
	}
	l.i += n
}

func (l *lexer) next() (token, error) {
	if err := l.skipSpace(); err != nil {
		return token{}, err
	}
	p := l.pos()
	if l.i >= len(l.src) {
		return token{kind: tEOF, pos: p}, nil
	}
	c := l.src[l.i]
	r, _ := utf8.DecodeRuneInString(l.src[l.i:])
	switch {
	case c == '\'' || c == '"':
		return l.str(p, c)
	case c == '`':
		end := strings.IndexByte(l.src[l.i+1:], '`')
		if end < 0 {
			return token{}, errorAt(p, ErrSyntax, "", "the quoted name is not closed")
		}
		name := l.src[l.i+1 : l.i+1+end]
		if name == "" {
			return token{}, errorAt(p, ErrSyntax, "", "a quoted name is empty")
		}
		l.advance(end + 2)
		return token{kind: tIdent, text: name, quoted: true, pos: p}, nil
	case c == '$':
		l.advance(1)
		name := l.word()
		if name == "" {
			return token{}, errorAt(p, ErrSyntax, "", "a parameter needs a name after $")
		}
		return token{kind: tParam, text: name, pos: p}, nil
	case c >= '0' && c <= '9':
		return l.number(p), nil
	case r == '_' || unicode.IsLetter(r):
		return token{kind: tIdent, text: l.word(), pos: p}, nil
	}
	for _, s := range puncts {
		if strings.HasPrefix(l.src[l.i:], s) {
			l.advance(len(s))
			return token{kind: tPunct, text: s, pos: p}, nil
		}
	}
	return token{}, errorAt(p, ErrSyntax, "", "unexpected character %q", r)
}

// skipSpace skips white space and comments.
func (l *lexer) skipSpace() error {
	for l.i < len(l.src) {
		r, size := utf8.DecodeRuneInString(l.src[l.i:])
		switch {
		case unicode.IsSpace(r):
			l.advance(size)
		case r == '/' && l.peek(1) == '/':
			end := strings.IndexByte(l.src[l.i:], '\n')
			if end < 0 {
				end = len(l.src) - l.i
			}
			l.advance(end)
		case r == '/' && l.peek(1) == '*':
			p := l.pos()
			end := strings.Index(l.src[l.i+2:], "*/")
			if end < 0 {
				return errorAt(p, ErrSyntax, "", "the comment is not closed")
			}
			l.advance(end + 4)
		default:
			return nil
		}
	}
	return nil
}

func (l *lexer) word() string {
	start := l.i
	for l.i < len(l.src) {
		r, size := utf8.DecodeRuneInString(l.src[l.i:])
		if r != '_' && !unicode.IsLetter(r) && !unicode.IsDigit(r) {
			break
		}
		l.advance(size)
	}
	return l.src[start:l.i]
}

// number reads an integer or a decimal. "1..3" is an integer and a range, not a
// decimal.
func (l *lexer) number(p Pos) token {
	start, kind := l.i, tInt
	digits := func() {
		for c := l.peek(0); c >= '0' && c <= '9'; c = l.peek(0) {
			l.advance(1)
		}
	}
	digits()
	if l.peek(0) == '.' && l.peek(1) >= '0' && l.peek(1) <= '9' {
		kind = tFloat
		l.advance(1)
		digits()
	}
	if e := l.peek(0); e == 'e' || e == 'E' {
		k := 1
		if s := l.peek(1); s == '+' || s == '-' {
			k = 2
		}
		if d := l.peek(k); d >= '0' && d <= '9' {
			kind = tFloat
			l.advance(k)
			digits()
		}
	}
	return token{kind: kind, text: l.src[start:l.i], pos: p}
}

// str reads a quoted string with the escapes of openCypher.
func (l *lexer) str(p Pos, quote byte) (token, error) {
	l.advance(1)
	var b strings.Builder
	for {
		if l.i >= len(l.src) {
			return token{}, errorAt(p, ErrSyntax, "", "the string is not closed")
		}
		c := l.src[l.i]
		switch {
		case c == quote:
			l.advance(1)
			return token{kind: tString, text: b.String(), pos: p}, nil
		case c == '\\':
			esc := l.peek(1)
			switch esc {
			case '\\', '\'', '"':
				b.WriteByte(esc)
			case 'n':
				b.WriteByte('\n')
			case 't':
				b.WriteByte('\t')
			case 'r':
				b.WriteByte('\r')
			case 'u':
				hex := ""
				if l.i+6 <= len(l.src) {
					hex = l.src[l.i+2 : l.i+6]
				}
				v, err := strconv.ParseUint(hex, 16, 32)
				if err != nil || len(hex) != 4 {
					return token{}, errorAt(l.pos(), ErrSyntax, "", "\\u needs four hexadecimal digits")
				}
				b.WriteRune(rune(v))
				l.advance(6)
				continue
			default:
				return token{}, errorAt(l.pos(), ErrSyntax, "", "unknown escape \\%c", esc)
			}
			l.advance(2)
		default:
			r, size := utf8.DecodeRuneInString(l.src[l.i:])
			b.WriteRune(r)
			l.advance(size)
		}
	}
}
