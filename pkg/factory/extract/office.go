package extract

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/csv"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"path"
	"path/filepath"
	"strconv"
	"strings"
)

// ---------- CSV ----------

func extractCSV(ctx context.Context, name string, data []byte, tb *textBuilder) (*Result, error) {
	data = bytes.TrimPrefix(data, []byte("\xEF\xBB\xBF"))
	r := csv.NewReader(bytes.NewReader(data))
	r.FieldsPerRecord = -1
	r.LazyQuotes = true
	r.ReuseRecord = true
	if strings.EqualFold(filepath.Ext(name), ".tsv") {
		r.Comma = '\t'
	}
	tb.startSection("Table", "table", 0)
	res := &Result{}
	for row := 0; ; row++ {
		if row%1024 == 0 && ctx.Err() != nil {
			return nil, ctx.Err()
		}
		rec, err := r.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			var pe *csv.ParseError
			if errors.As(err, &pe) {
				res.Warnings = append(res.Warnings, fmt.Sprintf("csv line %d: %v; the rest of the file is skipped", pe.Line, pe.Err))
				break
			}
			return nil, err
		}
		tb.WriteString(strings.Join(cleanCells(rec), "\t"))
		tb.WriteString("\n")
		if tb.full() {
			break
		}
	}
	return res, nil
}

func cleanCells(rec []string) []string {
	out := make([]string, len(rec))
	for i, c := range rec {
		c = strings.ReplaceAll(c, "\r\n", " ")
		c = strings.ReplaceAll(c, "\n", " ")
		out[i] = strings.ReplaceAll(c, "\t", " ")
	}
	return out
}

// ---------- zip guard ----------

// safeZip is an opened Office archive whose entries passed the zip-bomb
// checks. Reads are bounded by the remaining uncompressed budget.
type safeZip struct {
	files  map[string]*zip.File
	budget int64
	limits Limits
}

func openZip(data []byte, limits Limits) (*safeZip, error) {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, fmt.Errorf("not a valid zip archive: %w", err)
	}
	if len(zr.File) > limits.MaxArchiveEntries {
		return nil, &LimitError{"archive_entries", fmt.Sprintf("archive has %d entries, more than %d", len(zr.File), limits.MaxArchiveEntries)}
	}
	var total uint64
	z := &safeZip{files: make(map[string]*zip.File, len(zr.File)), budget: limits.MaxUncompressed, limits: limits}
	for _, f := range zr.File {
		total += f.UncompressedSize64
		if total > uint64(limits.MaxUncompressed) {
			return nil, &LimitError{"archive_uncompressed", fmt.Sprintf("archive expands to more than %d bytes", limits.MaxUncompressed)}
		}
		if f.CompressedSize64 > 0 && float64(f.UncompressedSize64)/float64(f.CompressedSize64) > limits.MaxCompressionRatio {
			return nil, &LimitError{"compression_ratio", fmt.Sprintf("entry %q has a compression ratio above %.0f", oneLine(f.Name, 80), limits.MaxCompressionRatio)}
		}
		if f.Flags&0x1 != 0 {
			return nil, unsupported("archive entry %q is encrypted", oneLine(f.Name, 80))
		}
		z.files[path.Clean(strings.TrimPrefix(f.Name, "/"))] = f
	}
	return z, nil
}

// read returns an entry's bytes, enforcing the archive budget on the actual
// bytes inflated (declared sizes can lie) and the per-entry ratio.
func (z *safeZip) read(name string) ([]byte, error) {
	f, ok := z.files[path.Clean(name)]
	if !ok {
		return nil, fs404(name)
	}
	rc, err := f.Open()
	if err != nil {
		return nil, fmt.Errorf("open %s: %w", name, err)
	}
	defer rc.Close()
	maxRatio := int64(float64(f.CompressedSize64)*z.limits.MaxCompressionRatio) + 4096
	limit := min(z.budget, maxRatio)
	data, err := io.ReadAll(io.LimitReader(rc, limit+1))
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", name, err)
	}
	if int64(len(data)) > limit {
		if limit == z.budget {
			return nil, &LimitError{"archive_uncompressed", fmt.Sprintf("archive expands to more than %d bytes", z.limits.MaxUncompressed)}
		}
		return nil, &LimitError{"compression_ratio", fmt.Sprintf("entry %q inflates past a ratio of %.0f", oneLine(name, 80), z.limits.MaxCompressionRatio)}
	}
	z.budget -= int64(len(data))
	return data, nil
}

type notFoundError string

func (e notFoundError) Error() string { return "archive has no " + string(e) }

func fs404(name string) error { return notFoundError(name) }

func isNotFound(err error) bool {
	var nf notFoundError
	return errors.As(err, &nf)
}

// ---------- DOCX ----------

func extractDOCX(ctx context.Context, data []byte, limits Limits, tb *textBuilder) (*Result, error) {
	z, err := openZip(data, limits)
	if err != nil {
		return nil, err
	}
	res := &Result{}
	if _, ok := z.files["word/vbaProject.bin"]; ok {
		res.Warnings = append(res.Warnings, "document contains macros; they were not run")
	}
	styles := map[string]int{}
	if sx, err := z.read("word/styles.xml"); err == nil {
		styles = docxHeadingStyles(sx)
	} else if !isNotFound(err) {
		return nil, err
	}
	doc, err := z.read("word/document.xml")
	if err != nil {
		if isNotFound(err) {
			return nil, fmt.Errorf("not a Word document: word/document.xml is missing")
		}
		return nil, err
	}
	tb.startSection("Document", "document", 0)
	if err := docxBody(ctx, doc, styles, tb); err != nil {
		return nil, err
	}
	return res, nil
}

// docxHeadingStyles maps style ids to heading levels (Heading1..9, Title),
// including custom styles whose name is "heading N".
func docxHeadingStyles(data []byte) map[string]int {
	out := map[string]int{}
	dec := xml.NewDecoder(bytes.NewReader(data))
	var id string
	for {
		tok, err := dec.Token()
		if err != nil {
			return out
		}
		se, ok := tok.(xml.StartElement)
		if !ok {
			continue
		}
		switch se.Name.Local {
		case "style":
			id = attr(se, "styleId")
		case "name":
			if lvl := headingLevel(attr(se, "val")); lvl > 0 && id != "" {
				out[id] = lvl
			}
		case "outlineLvl":
			if n, err := strconv.Atoi(attr(se, "val")); err == nil && n >= 0 && n < 9 && id != "" {
				if _, set := out[id]; !set {
					out[id] = n + 1
				}
			}
		}
	}
}

func headingLevel(style string) int {
	s := strings.ToLower(strings.ReplaceAll(style, " ", ""))
	if s == "title" {
		return 1
	}
	if strings.HasPrefix(s, "heading") {
		if n, err := strconv.Atoi(s[len("heading"):]); err == nil && n >= 1 && n <= 9 {
			return n
		}
	}
	return 0
}

func attr(se xml.StartElement, local string) string {
	for _, a := range se.Attr {
		if a.Name.Local == local {
			return a.Value
		}
	}
	return ""
}

// docxBody walks word/document.xml: paragraphs become lines, table cells are
// separated by tabs and rows by newlines, and heading paragraphs open sections.
func docxBody(ctx context.Context, doc []byte, styles map[string]int, tb *textBuilder) error {
	dec := xml.NewDecoder(bytes.NewReader(doc))
	dec.Strict = false
	var (
		para      strings.Builder
		inText    bool
		level     int
		cellDepth int
		n         int
		skip      int // depth inside elements whose text is not body text
	)
	flushPara := func(endCell bool) {
		text := para.String()
		para.Reset()
		if level > 0 && cellDepth == 0 {
			tb.startSection(text, "heading", level)
		}
		level = 0
		if cellDepth > 0 {
			tb.WriteString(text)
			if !endCell {
				tb.WriteString(" ")
			}
			return
		}
		tb.WriteString(text)
		tb.WriteString("\n")
	}
	for {
		n++
		if n%4096 == 0 && ctx.Err() != nil {
			return ctx.Err()
		}
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return fmt.Errorf("word/document.xml: %w", err)
		}
		switch t := tok.(type) {
		case xml.StartElement:
			if skip > 0 {
				skip++
				continue
			}
			switch t.Name.Local {
			case "instrText", "delText", "fldData":
				skip = 1
			case "t":
				inText = true
			case "tab":
				para.WriteByte('\t')
			case "br", "cr":
				para.WriteByte(' ')
			case "pStyle":
				if l, ok := styles[attr(t, "val")]; ok {
					level = l
				} else if l := headingLevel(attr(t, "val")); l > 0 {
					level = l
				}
			case "outlineLvl":
				if v, err := strconv.Atoi(attr(t, "val")); err == nil && v >= 0 && v < 9 && level == 0 {
					level = v + 1
				}
			case "tc":
				cellDepth++
			}
		case xml.EndElement:
			if skip > 0 {
				skip--
				continue
			}
			switch t.Name.Local {
			case "t":
				inText = false
			case "p":
				flushPara(false)
			case "tc":
				if cellDepth > 0 {
					cellDepth--
				}
				if cellDepth == 0 {
					tb.WriteString("\t")
				}
			case "tr":
				if cellDepth == 0 {
					tb.WriteString("\n")
				}
			}
		case xml.CharData:
			if inText && skip == 0 {
				para.Write(t)
			}
		}
		if tb.full() {
			break
		}
	}
	if para.Len() > 0 {
		flushPara(false)
	}
	return nil
}

// ---------- XLSX ----------

func extractXLSX(ctx context.Context, data []byte, limits Limits, tb *textBuilder) (*Result, error) {
	z, err := openZip(data, limits)
	if err != nil {
		return nil, err
	}
	res := &Result{}
	if _, ok := z.files["xl/vbaProject.bin"]; ok {
		res.Warnings = append(res.Warnings, "workbook contains macros; they were not run")
	}
	wb, err := z.read("xl/workbook.xml")
	if err != nil {
		if isNotFound(err) {
			return nil, fmt.Errorf("not an Excel workbook: xl/workbook.xml is missing")
		}
		return nil, err
	}
	sheets := xlsxSheets(wb)
	rels := map[string]string{}
	if rx, err := z.read("xl/_rels/workbook.xml.rels"); err == nil {
		rels = xlsxRels(rx)
	} else if !isNotFound(err) {
		return nil, err
	}
	var shared []string
	if sx, err := z.read("xl/sharedStrings.xml"); err == nil {
		shared, err = xlsxSharedStrings(ctx, sx)
		if err != nil {
			return nil, err
		}
	} else if !isNotFound(err) {
		return nil, err
	}
	if len(sheets) > limits.MaxPages {
		return nil, &LimitError{"max_pages", fmt.Sprintf("workbook has %d sheets, more than %d", len(sheets), limits.MaxPages)}
	}
	res.Pages = len(sheets)
	for i, sh := range sheets {
		target := rels[sh.rid]
		if target == "" {
			target = fmt.Sprintf("worksheets/sheet%d.xml", i+1)
		}
		p := target
		if strings.HasPrefix(p, "/") {
			p = strings.TrimPrefix(p, "/")
		} else {
			p = path.Join("xl", p)
		}
		sx, err := z.read(p)
		if err != nil {
			if isNotFound(err) {
				res.Warnings = append(res.Warnings, fmt.Sprintf("sheet %q has no part %s", sh.name, p))
				continue
			}
			return nil, err
		}
		tb.newline()
		tb.startSection(sh.name, "sheet", 0)
		if err := xlsxSheet(ctx, sx, shared, tb); err != nil {
			return nil, fmt.Errorf("sheet %q: %w", sh.name, err)
		}
		if tb.full() {
			break
		}
	}
	return res, nil
}

type xlsxSheetRef struct{ name, rid string }

func xlsxSheets(data []byte) []xlsxSheetRef {
	var out []xlsxSheetRef
	dec := xml.NewDecoder(bytes.NewReader(data))
	for {
		tok, err := dec.Token()
		if err != nil {
			return out
		}
		if se, ok := tok.(xml.StartElement); ok && se.Name.Local == "sheet" {
			out = append(out, xlsxSheetRef{name: attr(se, "name"), rid: attr(se, "id")})
		}
	}
}

func xlsxRels(data []byte) map[string]string {
	out := map[string]string{}
	dec := xml.NewDecoder(bytes.NewReader(data))
	for {
		tok, err := dec.Token()
		if err != nil {
			return out
		}
		if se, ok := tok.(xml.StartElement); ok && se.Name.Local == "Relationship" {
			if strings.EqualFold(attr(se, "TargetMode"), "External") {
				continue // external links are never followed
			}
			out[attr(se, "Id")] = attr(se, "Target")
		}
	}
}

func xlsxSharedStrings(ctx context.Context, data []byte) ([]string, error) {
	var out []string
	dec := xml.NewDecoder(bytes.NewReader(data))
	var cur strings.Builder
	inSI, inT, inPhonetic := false, false, false
	for n := 0; ; n++ {
		if n%4096 == 0 && ctx.Err() != nil {
			return nil, ctx.Err()
		}
		tok, err := dec.Token()
		if err == io.EOF {
			return out, nil
		}
		if err != nil {
			return nil, fmt.Errorf("xl/sharedStrings.xml: %w", err)
		}
		switch t := tok.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case "si":
				inSI = true
				cur.Reset()
			case "t":
				inT = true
			case "rPh":
				inPhonetic = true
			}
		case xml.EndElement:
			switch t.Name.Local {
			case "si":
				inSI = false
				out = append(out, cur.String())
			case "t":
				inT = false
			case "rPh":
				inPhonetic = false
			}
		case xml.CharData:
			if inSI && inT && !inPhonetic {
				cur.Write(t)
			}
		}
	}
}

func xlsxSheet(ctx context.Context, data []byte, shared []string, tb *textBuilder) error {
	dec := xml.NewDecoder(bytes.NewReader(data))
	var (
		row       []string
		cellType  string
		col       int
		val       strings.Builder
		inV, inIS bool
		inT       bool
	)
	flushRow := func() {
		for len(row) > 0 && row[len(row)-1] == "" {
			row = row[:len(row)-1]
		}
		if len(row) > 0 {
			tb.WriteString(strings.Join(cleanCells(row), "\t"))
			tb.WriteString("\n")
		}
		row = row[:0]
	}
	for n := 0; ; n++ {
		if n%4096 == 0 && ctx.Err() != nil {
			return ctx.Err()
		}
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case "row":
				row = row[:0]
			case "c":
				cellType = attr(t, "t")
				col = colIndex(attr(t, "r"), len(row))
				val.Reset()
			case "v":
				inV = true
			case "is":
				inIS = true
			case "t":
				inT = true
			}
		case xml.EndElement:
			switch t.Name.Local {
			case "v":
				inV = false
			case "is":
				inIS = false
			case "t":
				inT = false
			case "c":
				v := val.String()
				switch cellType {
				case "s":
					if i, err := strconv.Atoi(strings.TrimSpace(v)); err == nil && i >= 0 && i < len(shared) {
						v = shared[i]
					} else {
						v = ""
					}
				case "b":
					if v == "1" {
						v = "TRUE"
					} else if v == "0" {
						v = "FALSE"
					}
				}
				if col > 16384 {
					col = len(row) // malformed reference: append
				}
				for len(row) < col {
					row = append(row, "")
				}
				row = append(row, v)
			case "row":
				flushRow()
			}
		case xml.CharData:
			if inV || (inIS && inT) {
				val.Write(t)
			}
		}
		if tb.full() {
			return nil
		}
	}
	if len(row) > 0 {
		flushRow()
	}
	return nil
}

// colIndex returns the zero-based column of a cell reference such as "C7",
// or def when the reference is missing or malformed.
func colIndex(ref string, def int) int {
	n := 0
	i := 0
	for ; i < len(ref) && i < 4; i++ {
		c := ref[i]
		if c >= 'a' && c <= 'z' {
			c -= 'a' - 'A'
		}
		if c < 'A' || c > 'Z' {
			break
		}
		n = n*26 + int(c-'A'+1)
	}
	if i == 0 || n == 0 {
		return def
	}
	return n - 1
}
