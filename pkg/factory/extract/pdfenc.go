package extract

import (
	"strconv"
	"strings"
	"unicode/utf16"
)

// Simple-font encodings (ISO 32000-1 Annex D), reduced to what text
// extraction needs: byte → rune.

var (
	winAnsi   [256]rune
	macRoman  [256]rune
	standard  [256]rune
	glyphRune = map[string]rune{}
)

func init() {
	asciiNames := []string{
		"space", "exclam", "quotedbl", "numbersign", "dollar", "percent", "ampersand", "quotesingle",
		"parenleft", "parenright", "asterisk", "plus", "comma", "hyphen", "period", "slash",
		"zero", "one", "two", "three", "four", "five", "six", "seven", "eight", "nine",
		"colon", "semicolon", "less", "equal", "greater", "question", "at",
	}
	for i, n := range asciiNames {
		glyphRune[n] = rune(0x20 + i)
	}
	for c := 'A'; c <= 'Z'; c++ {
		glyphRune[string(c)] = c
	}
	for c := 'a'; c <= 'z'; c++ {
		glyphRune[string(c)] = c
	}
	for i, n := range []string{"bracketleft", "backslash", "bracketright", "asciicircum", "underscore", "grave"} {
		glyphRune[n] = rune(0x5B + i)
	}
	for i, n := range []string{"braceleft", "bar", "braceright", "asciitilde"} {
		glyphRune[n] = rune(0x7B + i)
	}
	latin1 := strings.Fields(`exclamdown cent sterling currency yen brokenbar section dieresis copyright
		ordfeminine guillemotleft logicalnot hyphen registered macron degree plusminus twosuperior
		threesuperior acute mu paragraph periodcentered cedilla onesuperior ordmasculine guillemotright
		onequarter onehalf threequarters questiondown Agrave Aacute Acircumflex Atilde Adieresis Aring AE
		Ccedilla Egrave Eacute Ecircumflex Edieresis Igrave Iacute Icircumflex Idieresis Eth Ntilde Ograve
		Oacute Ocircumflex Otilde Odieresis multiply Oslash Ugrave Uacute Ucircumflex Udieresis Yacute Thorn
		germandbls agrave aacute acircumflex atilde adieresis aring ae ccedilla egrave eacute ecircumflex
		edieresis igrave iacute icircumflex idieresis eth ntilde ograve oacute ocircumflex otilde odieresis
		divide oslash ugrave uacute ucircumflex udieresis yacute thorn ydieresis`)
	for i, n := range latin1 {
		if n == "hyphen" {
			continue // 0xAD is soft hyphen; "hyphen" stays '-'
		}
		glyphRune[n] = rune(0xA1 + i)
	}
	extra := map[string]rune{
		"Euro": 0x20AC, "quotesinglbase": 0x201A, "florin": 0x0192, "quotedblbase": 0x201E,
		"ellipsis": 0x2026, "dagger": 0x2020, "daggerdbl": 0x2021, "circumflex": 0x02C6,
		"perthousand": 0x2030, "Scaron": 0x0160, "guilsinglleft": 0x2039, "OE": 0x0152,
		"Zcaron": 0x017D, "quoteleft": 0x2018, "quoteright": 0x2019, "quotedblleft": 0x201C,
		"quotedblright": 0x201D, "bullet": 0x2022, "endash": 0x2013, "emdash": 0x2014,
		"tilde": 0x02DC, "trademark": 0x2122, "scaron": 0x0161, "guilsinglright": 0x203A,
		"oe": 0x0153, "zcaron": 0x017E, "Ydieresis": 0x0178, "fi": 0xFB01, "fl": 0xFB02,
		"ff": 0xFB00, "ffi": 0xFB03, "ffl": 0xFB04, "minus": 0x2212, "dotlessi": 0x0131,
		"Lslash": 0x0141, "lslash": 0x0142, "fraction": 0x2044, "nbspace": 0xA0,
		"space.alt": ' ', "uni00A0": 0xA0, "breve": 0x02D8, "dotaccent": 0x02D9, "ring": 0x02DA,
		"hungarumlaut": 0x02DD, "ogonek": 0x02DB, "caron": 0x02C7,
	}
	for k, v := range extra {
		glyphRune[k] = v
	}

	for i := 0; i < 256; i++ {
		winAnsi[i] = rune(i)
		standard[i] = rune(i)
		macRoman[i] = rune(i)
	}
	for i := 0; i < 0x20; i++ {
		winAnsi[i], standard[i], macRoman[i] = 0, 0, 0
	}
	win80 := []rune{0x20AC, 0, 0x201A, 0x0192, 0x201E, 0x2026, 0x2020, 0x2021, 0x02C6, 0x2030, 0x0160, 0x2039, 0x0152, 0, 0x017D, 0,
		0, 0x2018, 0x2019, 0x201C, 0x201D, 0x2022, 0x2013, 0x2014, 0x02DC, 0x2122, 0x0161, 0x203A, 0x0153, 0, 0x017E, 0x0178}
	copy(winAnsi[0x80:], win80)
	standard['\''] = 0x2019
	standard['`'] = 0x2018
	mac := []rune{
		0xC4, 0xC5, 0xC7, 0xC9, 0xD1, 0xD6, 0xDC, 0xE1, 0xE0, 0xE2, 0xE4, 0xE3, 0xE5, 0xE7, 0xE9, 0xE8,
		0xEA, 0xEB, 0xED, 0xEC, 0xEE, 0xEF, 0xF1, 0xF3, 0xF2, 0xF4, 0xF6, 0xF5, 0xFA, 0xF9, 0xFB, 0xFC,
		0x2020, 0xB0, 0xA2, 0xA3, 0xA7, 0x2022, 0xB6, 0xDF, 0xAE, 0xA9, 0x2122, 0xB4, 0xA8, 0x2260, 0xC6, 0xD8,
		0x221E, 0xB1, 0x2264, 0x2265, 0xA5, 0xB5, 0x2202, 0x2211, 0x220F, 0x03C0, 0x222B, 0xAA, 0xBA, 0x03A9, 0xE6, 0xF8,
		0xBF, 0xA1, 0xAC, 0x221A, 0x0192, 0x2248, 0x2206, 0xAB, 0xBB, 0x2026, 0xA0, 0xC0, 0xC3, 0xD5, 0x0152, 0x0153,
		0x2013, 0x2014, 0x201C, 0x201D, 0x2018, 0x2019, 0xF7, 0x25CA, 0xFF, 0x0178, 0x2044, 0xA4, 0x2039, 0x203A, 0xFB01, 0xFB02,
		0x2021, 0xB7, 0x201A, 0x201E, 0x2030, 0xC2, 0xCA, 0xC1, 0xCB, 0xC8, 0xCD, 0xCE, 0xCF, 0xCC, 0xD3, 0xD4,
		0xF8FF, 0xD2, 0xDA, 0xDB, 0xD9, 0x0131, 0x02C6, 0x02DC, 0xAF, 0x02D8, 0x02D9, 0x02DA, 0xB8, 0x02DD, 0x02DB, 0x02C7,
	}
	copy(macRoman[0x80:], mac)
}

// runeForGlyph maps a glyph name (Adobe Glyph List subset, uniXXXX, uXXXX[XX]).
func runeForGlyph(name string) (rune, bool) {
	if r, ok := glyphRune[name]; ok {
		return r, true
	}
	if i := strings.IndexByte(name, '.'); i > 0 {
		if r, ok := glyphRune[name[:i]]; ok {
			return r, true
		}
	}
	if strings.HasPrefix(name, "uni") && len(name) >= 7 {
		if v, err := strconv.ParseUint(name[3:7], 16, 32); err == nil {
			return rune(v), true
		}
	}
	if strings.HasPrefix(name, "u") && len(name) >= 5 && len(name) <= 7 {
		if v, err := strconv.ParseUint(name[1:], 16, 32); err == nil && v <= 0x10FFFF {
			return rune(v), true
		}
	}
	return 0, false
}

// cmap is a ToUnicode CMap: codespace ranges and code → text mappings.
type cmap struct {
	spaces [][2][]byte // lo, hi of equal length
	single map[string]string
	ranges []cmapRange
}

type cmapRange struct {
	lo, hi []byte
	dst    []byte   // UTF-16BE start (incremented), or nil
	arr    []string // per-code destinations
}

func parseCMap(data []byte) *cmap {
	cm := &cmap{single: map[string]string{}}
	l := &lexer{b: data}
	var operands []any
	const maxOps = 1 << 20
	for steps := 0; steps < maxOps; steps++ {
		t := l.next()
		if t.kind == tokEOF {
			break
		}
		if t.kind == tokKeyword {
			switch string(t.str) {
			case "begincodespacerange", "beginbfchar", "beginbfrange":
				operands = operands[:0]
			case "endcodespacerange":
				for i := 0; i+1 < len(operands); i += 2 {
					lo, ok1 := operands[i].(pdfString)
					hi, ok2 := operands[i+1].(pdfString)
					if ok1 && ok2 && len(lo) == len(hi) && len(lo) > 0 && len(lo) <= 4 {
						cm.spaces = append(cm.spaces, [2][]byte{lo, hi})
					}
				}
				operands = operands[:0]
			case "endbfchar":
				for i := 0; i+1 < len(operands); i += 2 {
					src, ok1 := operands[i].(pdfString)
					dst, ok2 := operands[i+1].(pdfString)
					if ok1 && ok2 {
						cm.single[string(src)] = utf16BE(dst)
					}
				}
				operands = operands[:0]
			case "endbfrange":
				for i := 0; i+2 < len(operands); i += 3 {
					lo, ok1 := operands[i].(pdfString)
					hi, ok2 := operands[i+1].(pdfString)
					if !ok1 || !ok2 || len(lo) != len(hi) || len(lo) == 0 || len(lo) > 4 {
						continue
					}
					r := cmapRange{lo: lo, hi: hi}
					switch d := operands[i+2].(type) {
					case pdfString:
						r.dst = d
					case []any:
						for _, e := range d {
							if s, ok := e.(pdfString); ok {
								r.arr = append(r.arr, utf16BE(s))
							} else {
								r.arr = append(r.arr, "")
							}
						}
					default:
						continue
					}
					cm.ranges = append(cm.ranges, r)
				}
				operands = operands[:0]
			}
			continue
		}
		v, err := l.parseFrom(t, 0)
		if err != nil {
			break
		}
		if len(operands) < 1<<16 {
			operands = append(operands, v)
		}
	}
	return cm
}

func utf16BE(b []byte) string {
	if len(b)%2 == 1 {
		b = append(b[:len(b):len(b)], 0)
	}
	u := make([]uint16, len(b)/2)
	for i := range u {
		u[i] = uint16(b[2*i])<<8 | uint16(b[2*i+1])
	}
	return string(utf16.Decode(u))
}

func codeValue(b []byte) uint32 {
	var v uint32
	for _, c := range b {
		v = v<<8 | uint32(c)
	}
	return v
}

// lookup maps one code; ok is false when the CMap has no entry.
func (cm *cmap) lookup(code []byte) (string, bool) {
	if s, ok := cm.single[string(code)]; ok {
		return s, true
	}
	v := codeValue(code)
	for _, r := range cm.ranges {
		if len(r.lo) != len(code) {
			continue
		}
		lo, hi := codeValue(r.lo), codeValue(r.hi)
		if v < lo || v > hi {
			continue
		}
		off := v - lo
		if r.arr != nil {
			if int(off) < len(r.arr) {
				return r.arr[off], true
			}
			return "", false
		}
		dst := append([]byte(nil), r.dst...)
		// Increment the last byte(s) by off.
		carry := off
		for i := len(dst) - 1; i >= 0 && carry > 0; i-- {
			sum := uint32(dst[i]) + carry
			dst[i] = byte(sum)
			carry = sum >> 8
		}
		return utf16BE(dst), true
	}
	return "", false
}

// codeLen returns the byte length of the code at the start of b, using the
// codespace ranges, or def when none matches.
func (cm *cmap) codeLen(b []byte, def int) int {
	if cm == nil || len(cm.spaces) == 0 {
		return def
	}
	for n := 1; n <= 4 && n <= len(b); n++ {
		for _, sp := range cm.spaces {
			if len(sp[0]) != n {
				continue
			}
			ok := true
			for i := 0; i < n; i++ {
				if b[i] < sp[0][i] || b[i] > sp[1][i] {
					ok = false
					break
				}
			}
			if ok {
				return n
			}
		}
	}
	return def
}
