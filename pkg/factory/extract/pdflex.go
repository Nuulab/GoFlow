package extract

import (
	"bytes"
	"errors"
	"strconv"
)

// PDF object model (ISO 32000-1 §7.3). Numbers are float64, names pdfName,
// strings pdfString, arrays []any, dictionaries pdfDict, references pdfRef,
// streams *pdfStream, and keywords (content-stream operators) pdfKeyword.
type (
	pdfName    string
	pdfString  []byte
	pdfKeyword string
	pdfDict    map[string]any
	pdfRef     struct{ num, gen int }
	pdfStream  struct {
		dict pdfDict
		raw  []byte
	}
)

var errPDFSyntax = errors.New("pdf syntax error")

const maxPDFDepth = 64

// lexer tokenizes PDF syntax. It never panics on malformed input and every
// call to next consumes at least one byte or reports EOF.
type lexer struct {
	b   []byte
	pos int
}

func isWhite(c byte) bool {
	return c == 0 || c == '\t' || c == '\n' || c == '\f' || c == '\r' || c == ' '
}

func isDelim(c byte) bool {
	switch c {
	case '(', ')', '<', '>', '[', ']', '{', '}', '/', '%':
		return true
	}
	return false
}

func (l *lexer) skipSpace() {
	for l.pos < len(l.b) {
		c := l.b[l.pos]
		if isWhite(c) {
			l.pos++
			continue
		}
		if c == '%' {
			for l.pos < len(l.b) && l.b[l.pos] != '\n' && l.b[l.pos] != '\r' {
				l.pos++
			}
			continue
		}
		return
	}
}

// token kinds returned by next.
type tokKind int

const (
	tokEOF tokKind = iota
	tokNumber
	tokName
	tokString
	tokKeyword
	tokArrayOpen
	tokArrayClose
	tokDictOpen
	tokDictClose
	tokOther // stray delimiter
)

type token struct {
	kind tokKind
	num  float64
	str  []byte // name, string or keyword bytes
}

func (l *lexer) next() token {
	l.skipSpace()
	if l.pos >= len(l.b) {
		return token{kind: tokEOF}
	}
	c := l.b[l.pos]
	switch {
	case c == '/':
		l.pos++
		start := l.pos
		for l.pos < len(l.b) && !isWhite(l.b[l.pos]) && !isDelim(l.b[l.pos]) {
			l.pos++
		}
		return token{kind: tokName, str: unescapeName(l.b[start:l.pos])}
	case c == '(':
		l.pos++
		return token{kind: tokString, str: l.literalString()}
	case c == '<':
		if l.pos+1 < len(l.b) && l.b[l.pos+1] == '<' {
			l.pos += 2
			return token{kind: tokDictOpen}
		}
		l.pos++
		return token{kind: tokString, str: l.hexString()}
	case c == '>':
		if l.pos+1 < len(l.b) && l.b[l.pos+1] == '>' {
			l.pos += 2
			return token{kind: tokDictClose}
		}
		l.pos++
		return token{kind: tokOther}
	case c == '[':
		l.pos++
		return token{kind: tokArrayOpen}
	case c == ']':
		l.pos++
		return token{kind: tokArrayClose}
	case c == '{' || c == '}' || c == ')':
		l.pos++
		return token{kind: tokOther}
	case c == '+' || c == '-' || c == '.' || (c >= '0' && c <= '9'):
		start := l.pos
		l.pos++
		for l.pos < len(l.b) {
			d := l.b[l.pos]
			if (d >= '0' && d <= '9') || d == '.' {
				l.pos++
				continue
			}
			break
		}
		f, err := strconv.ParseFloat(string(l.b[start:l.pos]), 64)
		if err != nil {
			// "+", "-", "." alone, or "1.2.3": read as a keyword token so
			// callers skip it.
			f = 0
			if l.pos-start == 1 && (c == '+' || c == '-' || c == '.') {
				return token{kind: tokKeyword, str: l.b[start:l.pos]}
			}
		}
		return token{kind: tokNumber, num: f}
	default:
		start := l.pos
		for l.pos < len(l.b) && !isWhite(l.b[l.pos]) && !isDelim(l.b[l.pos]) {
			l.pos++
		}
		if l.pos == start { // defensive: always consume
			l.pos++
		}
		return token{kind: tokKeyword, str: l.b[start:l.pos]}
	}
}

func unescapeName(b []byte) []byte {
	if bytes.IndexByte(b, '#') < 0 {
		return b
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
	return out
}

func (l *lexer) literalString() []byte {
	var out []byte
	depth := 1
	for l.pos < len(l.b) {
		c := l.b[l.pos]
		l.pos++
		switch c {
		case '(':
			depth++
			out = append(out, c)
		case ')':
			depth--
			if depth == 0 {
				return out
			}
			out = append(out, c)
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
			default:
				if e >= '0' && e <= '7' {
					v := int(e - '0')
					for k := 0; k < 2 && l.pos < len(l.b) && l.b[l.pos] >= '0' && l.b[l.pos] <= '7'; k++ {
						v = v*8 + int(l.b[l.pos]-'0')
						l.pos++
					}
					out = append(out, byte(v))
				} else {
					out = append(out, e)
				}
			}
		default:
			out = append(out, c)
		}
	}
	return out
}

func (l *lexer) hexString() []byte {
	var out []byte
	hi, have := byte(0), false
	for l.pos < len(l.b) {
		c := l.b[l.pos]
		l.pos++
		if c == '>' {
			break
		}
		v, ok := hexVal(c)
		if !ok {
			continue
		}
		if have {
			out = append(out, hi<<4|v)
			have = false
		} else {
			hi, have = v, true
		}
	}
	if have {
		out = append(out, hi<<4)
	}
	return out
}

func hexVal(c byte) (byte, bool) {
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

// parseObject parses one object starting at the current position. It
// resolves "n g R" into pdfRef. Keywords other than true/false/null are
// returned as pdfKeyword so content-stream operators surface to the caller.
func (l *lexer) parseObject(depth int) (any, error) {
	if depth > maxPDFDepth {
		return nil, errPDFSyntax
	}
	t := l.next()
	return l.parseFrom(t, depth)
}

func (l *lexer) parseFrom(t token, depth int) (any, error) {
	switch t.kind {
	case tokEOF:
		return nil, errPDFSyntax
	case tokNumber:
		// Possible reference: int int R.
		if t.num >= 0 && t.num == float64(int(t.num)) {
			save := l.pos
			t2 := l.next()
			if t2.kind == tokNumber && t2.num >= 0 && t2.num == float64(int(t2.num)) {
				t3 := l.next()
				if t3.kind == tokKeyword && string(t3.str) == "R" {
					return pdfRef{int(t.num), int(t2.num)}, nil
				}
			}
			l.pos = save
		}
		return t.num, nil
	case tokName:
		return pdfName(t.str), nil
	case tokString:
		return pdfString(t.str), nil
	case tokArrayOpen:
		var arr []any
		for {
			l.skipSpace()
			if l.pos >= len(l.b) {
				return arr, errPDFSyntax
			}
			if l.b[l.pos] == ']' {
				l.pos++
				return arr, nil
			}
			v, err := l.parseObject(depth + 1)
			if err != nil {
				return arr, err
			}
			arr = append(arr, v)
		}
	case tokDictOpen:
		d := pdfDict{}
		for {
			kt := l.next()
			switch kt.kind {
			case tokDictClose:
				return d, nil
			case tokEOF:
				return d, errPDFSyntax
			case tokName:
				l.skipSpace()
				if l.pos < len(l.b) && l.b[l.pos] == '>' && l.pos+1 < len(l.b) && l.b[l.pos+1] == '>' {
					d[string(kt.str)] = nil
					continue
				}
				v, err := l.parseObject(depth + 1)
				if err != nil {
					return d, err
				}
				d[string(kt.str)] = v
			default:
				// Malformed key: skip it.
			}
		}
	case tokKeyword:
		switch string(t.str) {
		case "true":
			return true, nil
		case "false":
			return false, nil
		case "null":
			return nil, nil
		}
		return pdfKeyword(t.str), nil
	}
	return pdfKeyword(""), nil
}
