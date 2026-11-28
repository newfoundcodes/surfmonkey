package golden

import (
	"bytes"
	"strconv"

	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/types"
)

type tokenKind int

const (
	tokOperand tokenKind = iota
	tokOperator
)

// token is an operand (a number as float64, a name as types.Name, a string as []byte, an array as []any) or an
// operator.
type token struct {
	kind  tokenKind
	value any
	op    string
}

// lexer reads the tokens of a content stream, or of a CMap, which is written in the same syntax.
type lexer struct {
	b   []byte
	pos int
}

func isSpace(c byte) bool {
	return c == ' ' || c == '\n' || c == '\r' || c == '\t' || c == '\f' || c == 0
}

func isDelimiter(c byte) bool {
	switch c {
	case '(', ')', '<', '>', '[', ']', '{', '}', '/', '%':
		return true
	}
	return false
}

// next returns the following token; false at the end.
func (l *lexer) next() (token, bool) {
	for {
		for l.pos < len(l.b) && isSpace(l.b[l.pos]) {
			l.pos++
		}
		if l.pos >= len(l.b) {
			return token{}, false
		}
		if l.b[l.pos] == '%' {
			for l.pos < len(l.b) && l.b[l.pos] != '\n' && l.b[l.pos] != '\r' {
				l.pos++
			}
			continue
		}
		break
	}
	switch c := l.b[l.pos]; c {
	case '/':
		l.pos++
		start := l.pos
		for l.pos < len(l.b) && !isSpace(l.b[l.pos]) && !isDelimiter(l.b[l.pos]) {
			l.pos++
		}
		return token{kind: tokOperand, value: types.Name(unescapeName(l.b[start:l.pos]))}, true
	case '(':
		return token{kind: tokOperand, value: l.literal()}, true
	case '<':
		if l.pos+1 < len(l.b) && l.b[l.pos+1] == '<' {
			l.pos += 2
			l.skipDict()
			return token{kind: tokOperand, value: struct{}{}}, true
		}
		return token{kind: tokOperand, value: l.hex()}, true
	case '[':
		l.pos++
		arr := []any{}
		for {
			for l.pos < len(l.b) && isSpace(l.b[l.pos]) {
				l.pos++
			}
			if l.pos >= len(l.b) {
				return token{kind: tokOperand, value: arr}, true
			}
			if l.b[l.pos] == ']' {
				l.pos++
				return token{kind: tokOperand, value: arr}, true
			}
			t, ok := l.next()
			if !ok {
				return token{kind: tokOperand, value: arr}, true
			}
			if t.kind == tokOperand {
				arr = append(arr, t.value)
			}
		}
	case ']', '{', '}', ')', '>':
		// A stray delimiter: nothing that matters to the text.
		l.pos++
		return l.next()
	}
	start := l.pos
	for l.pos < len(l.b) && !isSpace(l.b[l.pos]) && !isDelimiter(l.b[l.pos]) {
		l.pos++
	}
	word := string(l.b[start:l.pos])
	if c := word[0]; c >= '0' && c <= '9' || c == '+' || c == '-' || c == '.' {
		if f, err := strconv.ParseFloat(word, 64); err == nil {
			return token{kind: tokOperand, value: f}, true
		}
	}
	if word == "BI" {
		l.skipInlineImage()
	}
	return token{kind: tokOperator, op: word}, true
}

func unescapeName(b []byte) string {
	if !bytes.ContainsRune(b, '#') {
		return string(b)
	}
	out := make([]byte, 0, len(b))
	for i := 0; i < len(b); i++ {
		if b[i] == '#' && i+2 < len(b) {
			if v, err := strconv.ParseUint(string(b[i+1:i+3]), 16, 8); err == nil {
				out = append(out, byte(v))
				i += 2
				continue
			}
		}
		out = append(out, b[i])
	}
	return string(out)
}

// literal reads a string in parentheses, with the escapes and the nested parentheses that the syntax has.
func (l *lexer) literal() []byte {
	l.pos++ // (
	depth := 1
	var out []byte
	for l.pos < len(l.b) {
		c := l.b[l.pos]
		l.pos++
		switch c {
		case '\\':
			if l.pos >= len(l.b) {
				return out
			}
			e := l.b[l.pos]
			l.pos++
			switch e {
			case 'n':
				out = append(out, '\n')
			case 'r':
				out = append(out, '\r')
			case 't':
				out = append(out, '\t')
			case 'b':
				out = append(out, '\b')
			case 'f':
				out = append(out, '\f')
			case '\r':
				if l.pos < len(l.b) && l.b[l.pos] == '\n' {
					l.pos++
				}
			case '\n':
			case '0', '1', '2', '3', '4', '5', '6', '7':
				v := int(e - '0')
				for i := 0; i < 2 && l.pos < len(l.b) && l.b[l.pos] >= '0' && l.b[l.pos] <= '7'; i++ {
					v = v*8 + int(l.b[l.pos]-'0')
					l.pos++
				}
				out = append(out, byte(v&0xff))
			default:
				out = append(out, e)
			}
		case '(':
			depth++
			out = append(out, c)
		case ')':
			depth--
			if depth == 0 {
				return out
			}
			out = append(out, c)
		default:
			out = append(out, c)
		}
	}
	return out
}

// hex reads a string in angle brackets; a last digit that has no partner is followed by a 0.
func (l *lexer) hex() []byte {
	l.pos++ // <
	var digits []byte
	for l.pos < len(l.b) && l.b[l.pos] != '>' {
		c := l.b[l.pos]
		l.pos++
		if v, ok := hexDigit(c); ok {
			digits = append(digits, v)
		}
	}
	l.pos++ // >
	if len(digits)%2 == 1 {
		digits = append(digits, 0)
	}
	out := make([]byte, len(digits)/2)
	for i := range out {
		out[i] = digits[2*i]<<4 | digits[2*i+1]
	}
	return out
}

func hexDigit(c byte) (byte, bool) {
	switch {
	case c >= '0' && c <= '9':
		return c - '0', true
	case c >= 'a' && c <= 'f':
		return c - 'a' + 10, true
	case c >= 'A' && c <= 'F':
		return c - 'A' + 10, true
	}
	return 0, false
}

// skipDict moves past the end of a dictionary, whatever is nested in it.
func (l *lexer) skipDict() {
	depth := 1
	for l.pos < len(l.b) && depth > 0 {
		switch {
		case l.b[l.pos] == '(':
			l.literal()
		case bytes.HasPrefix(l.b[l.pos:], []byte("<<")):
			depth++
			l.pos += 2
		case bytes.HasPrefix(l.b[l.pos:], []byte(">>")):
			depth--
			l.pos += 2
		default:
			l.pos++
		}
	}
}

// skipInlineImage moves past the data of an inline image, which is binary and ends with EI.
func (l *lexer) skipInlineImage() {
	i := bytes.Index(l.b[l.pos:], []byte("ID"))
	if i < 0 {
		l.pos = len(l.b)
		return
	}
	l.pos += i + 2
	for {
		j := bytes.Index(l.b[l.pos:], []byte("EI"))
		if j < 0 {
			l.pos = len(l.b)
			return
		}
		end := l.pos + j + 2
		before := l.pos + j - 1
		if (before < 0 || isSpace(l.b[before])) && (end >= len(l.b) || isSpace(l.b[end])) {
			l.pos = end
			return
		}
		l.pos = end
	}
}
