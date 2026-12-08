package extract

import (
	"bytes"
	"compress/flate"
	"compress/zlib"
	"context"
	"encoding/ascii85"
	"fmt"
	"io"
	"math"
	"strings"
)

// pdfDoc is a parsed PDF: every object found by scanning the file for
// "n g obj" headers (so a damaged cross-reference table does not matter),
// plus objects from object streams. Later definitions win, as incremental
// updates append to the file.
type pdfDoc struct {
	objs     map[int]any
	trailers []pdfDict
	limits   Limits
	ctx      context.Context
	warn     map[string]bool
	decoded  map[*pdfStream][]byte
	fonts    map[any]*pdfFont
	unmapped int
}

func (d *pdfDoc) warnf(format string, a ...any) {
	if len(d.warn) < 20 {
		d.warn[fmt.Sprintf(format, a...)] = true
	}
}

func extractPDF(ctx context.Context, data []byte, limits Limits, tb *textBuilder) (*Result, error) {
	d := &pdfDoc{objs: map[int]any{}, limits: limits, ctx: ctx, warn: map[string]bool{},
		decoded: map[*pdfStream][]byte{}, fonts: map[any]*pdfFont{}}
	if err := d.scan(data); err != nil {
		return nil, err
	}
	for _, t := range d.trailers {
		if _, ok := t["Encrypt"]; ok {
			return nil, unsupported("encrypted PDF: text cannot be extracted without the password")
		}
	}
	d.loadObjectStreams()

	pages, err := d.pages()
	if err != nil {
		return nil, err
	}
	if len(pages) == 0 {
		return nil, fmt.Errorf("PDF has no pages")
	}
	res := &Result{Pages: len(pages)}
	visible := 0
	for i, pg := range pages {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		text := d.pageText(pg)
		tb.newline()
		tb.startSection(fmt.Sprintf("Page %d", i+1), "page", 0)
		tb.WriteString(text)
		visible += len(strings.TrimSpace(text))
		if tb.full() {
			break
		}
	}
	for w := range d.warn {
		res.Warnings = append(res.Warnings, w)
	}
	if visible == 0 {
		res.Status = StatusNoTextLayer
		res.Error = "the PDF has no text layer (it is scanned or image-only); OCR is not performed"
		if d.unmapped > 0 {
			res.Error = "the PDF's text uses fonts without a Unicode mapping, so it cannot be extracted; OCR is not performed"
		}
	}
	return res, nil
}

// scan finds every "n g obj" in the file and parses the object after it.
func (d *pdfDoc) scan(data []byte) error {
	pos := 0
	count := 0
	for pos < len(data) {
		if count%256 == 0 && d.ctx.Err() != nil {
			return d.ctx.Err()
		}
		i := bytes.Index(data[pos:], []byte("obj"))
		if i < 0 {
			break
		}
		at := pos + i
		pos = at + 3
		num, gen, ok := objHeader(data, at)
		if !ok || (at+3 < len(data) && !isWhite(data[at+3]) && !isDelim(data[at+3])) {
			continue
		}
		count++
		if count > d.limits.MaxPDFObjects {
			return &LimitError{"pdf_objects", fmt.Sprintf("more than %d objects", d.limits.MaxPDFObjects)}
		}
		_ = gen // later definitions win regardless of generation
		l := &lexer{b: data, pos: at + 3}
		v, err := l.parseObject(0)
		if err != nil {
			continue
		}
		if dict, ok := v.(pdfDict); ok {
			if s, end := d.readStream(data, l.pos, dict); s != nil {
				v = s
				l.pos = end
			}
		}
		d.objs[num] = v
		pos = max(pos, l.pos)
	}
	// Trailers: classic "trailer << >>" and cross-reference stream dicts.
	for pos := 0; pos < len(data); {
		i := bytes.Index(data[pos:], []byte("trailer"))
		if i < 0 {
			break
		}
		l := &lexer{b: data, pos: pos + i + len("trailer")}
		if v, err := l.parseObject(0); err == nil {
			if t, ok := v.(pdfDict); ok {
				d.trailers = append(d.trailers, t)
			}
		}
		pos += i + len("trailer")
	}
	for _, v := range d.objs {
		if s, ok := v.(*pdfStream); ok && nameOf(s.dict["Type"]) == "XRef" {
			d.trailers = append(d.trailers, s.dict)
		}
	}
	return nil
}

// objHeader checks that "obj" at index at is preceded by "num gen ".
func objHeader(data []byte, at int) (num, gen int, ok bool) {
	j := at - 1
	if j < 0 || !isWhite(data[j]) {
		return 0, 0, false
	}
	for j >= 0 && isWhite(data[j]) {
		j--
	}
	gen, j, ok = readIntBack(data, j)
	if !ok || j < 0 || !isWhite(data[j]) {
		return 0, 0, false
	}
	for j >= 0 && isWhite(data[j]) {
		j--
	}
	num, j, ok = readIntBack(data, j)
	if !ok {
		return 0, 0, false
	}
	if j >= 0 && !isWhite(data[j]) && !isDelim(data[j]) {
		return 0, 0, false
	}
	return num, gen, true
}

func readIntBack(data []byte, j int) (int, int, bool) {
	end := j
	for j >= 0 && data[j] >= '0' && data[j] <= '9' {
		j--
	}
	if j == end || end-j > 10 {
		return 0, j, false
	}
	n := 0
	for _, c := range data[j+1 : end+1] {
		n = n*10 + int(c-'0')
	}
	return n, j, true
}

// readStream reads stream data after a dictionary ending at pos.
func (d *pdfDoc) readStream(data []byte, pos int, dict pdfDict) (*pdfStream, int) {
	l := &lexer{b: data, pos: pos}
	l.skipSpace()
	if !bytes.HasPrefix(data[l.pos:], []byte("stream")) {
		return nil, pos
	}
	start := l.pos + len("stream")
	if start < len(data) && data[start] == '\r' {
		start++
	}
	if start < len(data) && data[start] == '\n' {
		start++
	}
	if n, ok := dict["Length"].(float64); ok && n >= 0 && start+int(n) <= len(data) {
		end := start + int(n)
		rest := bytes.TrimLeft(data[end:min(end+32, len(data))], "\r\n \t")
		if bytes.HasPrefix(rest, []byte("endstream")) {
			return &pdfStream{dict: dict, raw: data[start:end]}, end
		}
	}
	i := bytes.Index(data[start:], []byte("endstream"))
	if i < 0 {
		return &pdfStream{dict: dict, raw: data[start:]}, len(data)
	}
	end := start + i
	raw := data[start:end]
	raw = bytes.TrimSuffix(raw, []byte("\n"))
	raw = bytes.TrimSuffix(raw, []byte("\r"))
	return &pdfStream{dict: dict, raw: raw}, end + len("endstream")
}

func (d *pdfDoc) loadObjectStreams() {
	for _, v := range d.objs {
		s, ok := v.(*pdfStream)
		if !ok || nameOf(s.dict["Type"]) != "ObjStm" {
			continue
		}
		data, err := d.decode(s)
		if err != nil {
			continue
		}
		n := int(d.num(s.dict["N"]))
		first := int(d.num(s.dict["First"]))
		if n <= 0 || first <= 0 || first > len(data) || n > d.limits.MaxPDFObjects {
			continue
		}
		hl := &lexer{b: data[:first]}
		for i := 0; i < n; i++ {
			t1, t2 := hl.next(), hl.next()
			if t1.kind != tokNumber || t2.kind != tokNumber {
				break
			}
			num, off := int(t1.num), int(t2.num)
			if off < 0 || first+off >= len(data) {
				continue
			}
			if _, exists := d.objs[num]; exists {
				continue
			}
			ol := &lexer{b: data, pos: first + off}
			if obj, err := ol.parseObject(0); err == nil {
				d.objs[num] = obj
			}
		}
	}
}

// resolve follows references (bounded, so cycles end).
func (d *pdfDoc) resolve(v any) any {
	for i := 0; i < 32; i++ {
		r, ok := v.(pdfRef)
		if !ok {
			return v
		}
		v = d.objs[r.num]
	}
	return nil
}

func (d *pdfDoc) dict(v any) pdfDict {
	switch t := d.resolve(v).(type) {
	case pdfDict:
		return t
	case *pdfStream:
		return t.dict
	}
	return nil
}

func (d *pdfDoc) num(v any) float64 {
	f, _ := d.resolve(v).(float64)
	return f
}

func nameOf(v any) string {
	n, _ := v.(pdfName)
	return string(n)
}

// pages walks the page tree from the catalog, falling back to every
// /Type /Page object when the tree is broken.
func (d *pdfDoc) pages() ([]pdfDict, error) {
	var root pdfDict
	for i := len(d.trailers) - 1; i >= 0 && root == nil; i-- {
		root = d.dict(d.trailers[i]["Root"])
	}
	if root == nil {
		for _, v := range d.objs {
			if dd := d.dict(v); dd != nil && nameOf(dd["Type"]) == "Catalog" {
				root = dd
				break
			}
		}
	}
	var out []pdfDict
	visited := map[int]bool{}
	var walk func(node any, inherited pdfDict, depth int) error
	walk = func(node any, inherited pdfDict, depth int) error {
		if depth > 64 {
			return nil
		}
		if r, ok := node.(pdfRef); ok {
			if visited[r.num] {
				return nil // cycle or shared node
			}
			visited[r.num] = true
		}
		n := d.dict(node)
		if n == nil {
			return nil
		}
		res := inherited
		if r := n["Resources"]; r != nil {
			if rd := d.dict(r); rd != nil {
				res = rd
			}
		}
		kids, hasKids := d.resolve(n["Kids"]).([]any)
		if !hasKids {
			if nameOf(n["Type"]) == "Pages" {
				return nil
			}
			page := pdfDict{}
			for k, v := range n {
				page[k] = v
			}
			if res != nil {
				page["Resources"] = res
			}
			out = append(out, page)
			if len(out) > d.limits.MaxPages {
				return &LimitError{"max_pages", fmt.Sprintf("PDF has more than %d pages", d.limits.MaxPages)}
			}
			return nil
		}
		for _, k := range kids {
			if err := walk(k, res, depth+1); err != nil {
				return err
			}
		}
		return nil
	}
	if root != nil {
		if err := walk(root["Pages"], nil, 0); err != nil {
			return nil, err
		}
	}
	if len(out) == 0 {
		nums := sortedKeys(d.objs)
		for _, num := range nums {
			if dd := d.dict(d.objs[num]); dd != nil && nameOf(dd["Type"]) == "Page" {
				out = append(out, dd)
				if len(out) > d.limits.MaxPages {
					return nil, &LimitError{"max_pages", fmt.Sprintf("PDF has more than %d pages", d.limits.MaxPages)}
				}
			}
		}
	}
	return out, nil
}

func sortedKeys(m map[int]any) []int {
	keys := make([]int, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sortMarks(keys, func(a, b int) bool { return a < b })
	return keys
}

// ---------- stream filters ----------

func (d *pdfDoc) decode(s *pdfStream) ([]byte, error) {
	if out, ok := d.decoded[s]; ok {
		return out, nil
	}
	data := s.raw
	var filters []string
	var parms []pdfDict
	switch f := d.resolve(s.dict["Filter"]).(type) {
	case pdfName:
		filters = []string{string(f)}
		parms = []pdfDict{d.dict(s.dict["DecodeParms"])}
	case []any:
		pa, _ := d.resolve(s.dict["DecodeParms"]).([]any)
		for i, e := range f {
			filters = append(filters, nameOf(d.resolve(e)))
			var p pdfDict
			if i < len(pa) {
				p = d.dict(pa[i])
			}
			parms = append(parms, p)
		}
	}
	max := d.limits.MaxStreamBytes
	for i, f := range filters {
		var err error
		switch f {
		case "FlateDecode", "Fl":
			data, err = inflate(data, max)
			if err == nil {
				data, err = applyPredictor(data, parms[i])
			}
		case "ASCIIHexDecode", "AHx":
			l := &lexer{b: data}
			data = l.hexString()
		case "ASCII85Decode", "A85":
			data, err = decodeA85(data, max)
		case "RunLengthDecode", "RL":
			data, err = runLength(data, max)
		case "DCTDecode", "DCT", "JPXDecode", "JBIG2Decode", "CCITTFaxDecode", "CCF":
			return nil, fmt.Errorf("image data")
		default:
			d.warnf("PDF stream filter %s is not supported; its content was skipped", f)
			return nil, fmt.Errorf("unsupported filter %s", f)
		}
		if err != nil {
			return nil, err
		}
	}
	d.decoded[s] = data
	return data, nil
}

func inflate(data []byte, max int64) ([]byte, error) {
	var r io.Reader
	zr, err := zlib.NewReader(bytes.NewReader(data))
	if err == nil {
		r = zr
	} else {
		r = flate.NewReader(bytes.NewReader(data))
	}
	out, err := io.ReadAll(io.LimitReader(r, max+1))
	if int64(len(out)) > max {
		return nil, &LimitError{"stream_bytes", fmt.Sprintf("a PDF stream inflates past %d bytes", max)}
	}
	if err != nil && len(out) == 0 {
		// Some writers emit raw deflate behind a zlib header that lies.
		if len(data) > 2 {
			out2, _ := io.ReadAll(io.LimitReader(flate.NewReader(bytes.NewReader(data[2:])), max+1))
			if len(out2) > 0 && int64(len(out2)) <= max {
				return out2, nil
			}
		}
		return nil, err
	}
	// Truncated streams keep what inflated.
	return out, nil
}

func applyPredictor(data []byte, p pdfDict) ([]byte, error) {
	if p == nil {
		return data, nil
	}
	pred, _ := p["Predictor"].(float64)
	if pred < 10 {
		return data, nil
	}
	colors, bpc, cols := 1.0, 8.0, 1.0
	if v, ok := p["Colors"].(float64); ok && v >= 1 && v <= 32 {
		colors = v
	}
	if v, ok := p["BitsPerComponent"].(float64); ok && v >= 1 && v <= 16 {
		bpc = v
	}
	if v, ok := p["Columns"].(float64); ok && v >= 1 && v <= 1<<20 {
		cols = v
	}
	bpp := int(math.Max(1, colors*bpc/8))
	rowLen := int(math.Ceil(colors * bpc * cols / 8))
	if rowLen <= 0 {
		return data, nil
	}
	var out []byte
	prev := make([]byte, rowLen)
	for i := 0; i+1+rowLen <= len(data); i += rowLen + 1 {
		ft := data[i]
		row := append([]byte(nil), data[i+1:i+1+rowLen]...)
		for j := range row {
			var a, b, c byte
			if j >= bpp {
				a = row[j-bpp]
				c = prev[j-bpp]
			}
			b = prev[j]
			switch ft {
			case 1:
				row[j] += a
			case 2:
				row[j] += b
			case 3:
				row[j] += byte((int(a) + int(b)) / 2)
			case 4:
				row[j] += paeth(a, b, c)
			}
		}
		out = append(out, row...)
		prev = row
	}
	return out, nil
}

func paeth(a, b, c byte) byte {
	p := int(a) + int(b) - int(c)
	pa, pb, pc := abs(p-int(a)), abs(p-int(b)), abs(p-int(c))
	if pa <= pb && pa <= pc {
		return a
	}
	if pb <= pc {
		return b
	}
	return c
}

func abs(x int) int {
	if x < 0 {
		return -x
	}
	return x
}

func decodeA85(data []byte, max int64) ([]byte, error) {
	data = bytes.TrimSpace(data)
	data = bytes.TrimPrefix(data, []byte("<~"))
	if i := bytes.Index(data, []byte("~>")); i >= 0 {
		data = data[:i]
	}
	out, err := io.ReadAll(io.LimitReader(ascii85.NewDecoder(bytes.NewReader(data)), max+1))
	if int64(len(out)) > max {
		return nil, &LimitError{"stream_bytes", fmt.Sprintf("a PDF stream decodes past %d bytes", max)}
	}
	if err != nil && len(out) == 0 {
		return nil, err
	}
	return out, nil
}

func runLength(data []byte, max int64) ([]byte, error) {
	var out []byte
	for i := 0; i < len(data); {
		n := int(data[i])
		i++
		switch {
		case n == 128:
			return out, nil
		case n < 128:
			end := min(i+n+1, len(data))
			out = append(out, data[i:end]...)
			i = end
		default:
			if i < len(data) {
				out = append(out, bytes.Repeat(data[i:i+1], 257-n)...)
				i++
			}
		}
		if int64(len(out)) > max {
			return nil, &LimitError{"stream_bytes", fmt.Sprintf("a PDF stream decodes past %d bytes", max)}
		}
	}
	return out, nil
}

// ---------- fonts ----------

type pdfFont struct {
	toUni     *cmap
	enc       *[256]rune
	diffs     map[byte]rune
	twoByte   bool // Type0 composite font
	identityH bool
}

func (d *pdfDoc) font(v any) *pdfFont {
	key := v
	if r, ok := v.(pdfRef); ok {
		key = r
	} else {
		key = fmt.Sprintf("%p", d.dict(v))
	}
	if f, ok := d.fonts[key]; ok {
		return f
	}
	fd := d.dict(v)
	f := &pdfFont{enc: &standard}
	d.fonts[key] = f
	if fd == nil {
		return f
	}
	sub := nameOf(fd["Subtype"])
	switch sub {
	case "Type0":
		f.twoByte = true
		f.identityH = strings.HasPrefix(nameOf(d.resolve(fd["Encoding"])), "Identity")
	case "TrueType":
		f.enc = &winAnsi
	}
	if s, ok := d.resolve(fd["ToUnicode"]).(*pdfStream); ok {
		if data, err := d.decode(s); err == nil {
			f.toUni = parseCMap(data)
		}
	}
	switch e := d.resolve(fd["Encoding"]).(type) {
	case pdfName:
		f.setBase(string(e))
	case pdfDict:
		f.setBase(nameOf(e["BaseEncoding"]))
		if diffs, ok := d.resolve(e["Differences"]).([]any); ok {
			f.diffs = map[byte]rune{}
			code := 0
			for _, it := range diffs {
				switch t := d.resolve(it).(type) {
				case float64:
					code = int(t)
				case pdfName:
					if code >= 0 && code < 256 {
						if r, ok := runeForGlyph(string(t)); ok {
							f.diffs[byte(code)] = r
						}
					}
					code++
				}
			}
		}
	}
	return f
}

func (f *pdfFont) setBase(name string) {
	switch name {
	case "WinAnsiEncoding":
		f.enc = &winAnsi
	case "MacRomanEncoding":
		f.enc = &macRoman
	case "StandardEncoding":
		f.enc = &standard
	}
}

// decodeString maps a shown string's bytes to text.
func (d *pdfDoc) decodeString(f *pdfFont, s []byte) string {
	if f == nil {
		f = &pdfFont{enc: &standard}
	}
	var b strings.Builder
	def := 1
	if f.twoByte {
		def = 2
	}
	for i := 0; i < len(s); {
		n := def
		if f.toUni != nil {
			n = f.toUni.codeLen(s[i:], def)
		}
		if i+n > len(s) {
			n = len(s) - i
		}
		code := s[i : i+n]
		i += n
		if f.toUni != nil {
			if t, ok := f.toUni.lookup(code); ok {
				b.WriteString(t)
				continue
			}
		}
		if f.twoByte {
			d.unmapped++
			continue
		}
		c := code[0]
		if r, ok := f.diffs[c]; ok {
			b.WriteRune(r)
			continue
		}
		if r := f.enc[c]; r != 0 {
			b.WriteRune(r)
		} else if c == '\t' || c == '\n' || c == '\r' {
			b.WriteByte(' ')
		}
	}
	return b.String()
}

// ---------- content streams ----------

type textState struct {
	out      strings.Builder
	font     *pdfFont
	fontKey  any
	lineY    float64
	haveLine bool
	lastX    float64
}

func (ts *textState) newline() {
	s := ts.out.String()
	if len(s) > 0 && s[len(s)-1] != '\n' {
		ts.out.WriteByte('\n')
	}
}

func (ts *textState) space() {
	s := ts.out.String()
	if len(s) > 0 && s[len(s)-1] != ' ' && s[len(s)-1] != '\n' {
		ts.out.WriteByte(' ')
	}
}

func (d *pdfDoc) pageText(page pdfDict) string {
	ts := &textState{}
	res := d.dict(page["Resources"])
	var content []byte
	switch c := d.resolve(page["Contents"]).(type) {
	case *pdfStream:
		if data, err := d.decode(c); err == nil {
			content = data
		}
	case []any:
		for _, e := range c {
			if s, ok := d.resolve(e).(*pdfStream); ok {
				if data, err := d.decode(s); err == nil {
					content = append(content, data...)
					content = append(content, '\n')
				}
			}
		}
	}
	d.runContent(content, res, ts, 0)
	return strings.TrimRight(ts.out.String(), " \n") + "\n"
}

func (d *pdfDoc) runContent(content []byte, res pdfDict, ts *textState, depth int) {
	if depth > 6 || len(content) == 0 {
		return
	}
	l := &lexer{b: content}
	var ops []any
	var fontStack []*pdfFont
	steps := 0
	for {
		steps++
		if steps%8192 == 0 && d.ctx.Err() != nil {
			return
		}
		t := l.next()
		if t.kind == tokEOF {
			return
		}
		if t.kind != tokKeyword {
			v, err := l.parseFrom(t, 0)
			if err != nil {
				return
			}
			if len(ops) < 4096 {
				ops = append(ops, v)
			}
			continue
		}
		op := string(t.str)
		switch op {
		case "true", "false", "null":
			ops = append(ops, nil)
			continue
		case "BI":
			// Inline image: skip to EI after the ID data.
			idx := bytes.Index(content[l.pos:], []byte("ID"))
			if idx < 0 {
				return
			}
			l.pos += idx + 2
			for {
				e := bytes.Index(content[l.pos:], []byte("EI"))
				if e < 0 {
					return
				}
				at := l.pos + e
				l.pos = at + 2
				if at > 0 && isWhite(content[at-1]) && (l.pos >= len(content) || isWhite(content[l.pos])) {
					break
				}
			}
		case "q":
			fontStack = append(fontStack, ts.font)
		case "Q":
			if n := len(fontStack); n > 0 {
				ts.font = fontStack[n-1]
				fontStack = fontStack[:n-1]
			}
		case "BT":
			ts.haveLine = false
		case "ET":
		case "Tf":
			if len(ops) >= 2 {
				if name, ok := ops[len(ops)-2].(pdfName); ok {
					fonts := d.dict(res["Font"])
					if fonts != nil && fonts[string(name)] != nil {
						ts.font = d.font(fonts[string(name)])
					} else {
						ts.font = nil
					}
				}
			}
		case "Td", "TD":
			if len(ops) >= 2 {
				tx, _ := ops[len(ops)-2].(float64)
				ty, _ := ops[len(ops)-1].(float64)
				if ty != 0 {
					ts.newline()
				} else if tx > 0 {
					ts.space()
				}
				ts.lineY += ty
			}
		case "Tm":
			if len(ops) >= 6 {
				x, _ := ops[len(ops)-2].(float64)
				y, _ := ops[len(ops)-1].(float64)
				if ts.haveLine && math.Abs(y-ts.lineY) > 0.5 {
					ts.newline()
				} else if ts.haveLine && x > ts.lastX {
					ts.space()
				}
				ts.lineY, ts.lastX, ts.haveLine = y, x, true
			}
		case "T*":
			ts.newline()
		case "Tj":
			if len(ops) >= 1 {
				if s, ok := ops[len(ops)-1].(pdfString); ok {
					ts.out.WriteString(d.decodeString(ts.font, s))
				}
			}
		case "'":
			ts.newline()
			if len(ops) >= 1 {
				if s, ok := ops[len(ops)-1].(pdfString); ok {
					ts.out.WriteString(d.decodeString(ts.font, s))
				}
			}
		case "\"":
			ts.newline()
			if len(ops) >= 3 {
				if s, ok := ops[len(ops)-1].(pdfString); ok {
					ts.out.WriteString(d.decodeString(ts.font, s))
				}
			}
		case "TJ":
			if len(ops) >= 1 {
				if arr, ok := ops[len(ops)-1].([]any); ok {
					for _, e := range arr {
						switch v := e.(type) {
						case pdfString:
							ts.out.WriteString(d.decodeString(ts.font, v))
						case float64:
							if v < -250 {
								ts.space()
							}
						}
					}
				}
			}
		case "Do":
			if len(ops) >= 1 {
				if name, ok := ops[len(ops)-1].(pdfName); ok {
					xobjs := d.dict(res["XObject"])
					if xs, ok := d.resolve(xobjs[string(name)]).(*pdfStream); ok && nameOf(xs.dict["Subtype"]) == "Form" {
						if data, err := d.decode(xs); err == nil {
							sub := res
							if r := d.dict(xs.dict["Resources"]); r != nil {
								sub = r
							}
							saved := ts.font
							d.runContent(data, sub, ts, depth+1)
							ts.font = saved
						}
					}
				}
			}
		}
		ops = ops[:0]
		if ts.out.Len() > d.limits.MaxTextBytes*2 {
			return
		}
	}
}
