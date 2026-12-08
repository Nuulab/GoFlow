package extract

import (
	"archive/zip"
	"bytes"
	"compress/zlib"
	"fmt"
	"strings"
	"testing"
)

// pdfObj is one object of a generated test PDF.
type pdfObj struct {
	body   string // dictionary or value
	stream []byte // raw stream content (compressed when deflate)
	flate  bool
}

// buildPDF writes a PDF with a valid xref table. Object numbers are 1-based
// positions in objs; the trailer's Root is object 1.
func buildPDF(objs []pdfObj, trailerExtra string) []byte {
	var b bytes.Buffer
	b.WriteString("%PDF-1.7\n%\xE2\xE3\xCF\xD3\n")
	offsets := make([]int, len(objs))
	for i, o := range objs {
		offsets[i] = b.Len()
		fmt.Fprintf(&b, "%d 0 obj\n", i+1)
		if o.stream != nil {
			data := o.stream
			body := o.body
			if o.flate {
				var z bytes.Buffer
				w := zlib.NewWriter(&z)
				w.Write(data)
				w.Close()
				data = z.Bytes()
				body = strings.Replace(body, "<<", "<< /Filter /FlateDecode", 1)
			}
			body = strings.Replace(body, "<<", fmt.Sprintf("<< /Length %d", len(data)), 1)
			b.WriteString(body)
			b.WriteString("\nstream\n")
			b.Write(data)
			b.WriteString("\nendstream")
		} else {
			b.WriteString(o.body)
		}
		b.WriteString("\nendobj\n")
	}
	xref := b.Len()
	fmt.Fprintf(&b, "xref\n0 %d\n0000000000 65535 f \n", len(objs)+1)
	for _, off := range offsets {
		fmt.Fprintf(&b, "%010d 00000 n \n", off)
	}
	fmt.Fprintf(&b, "trailer\n<< /Size %d /Root 1 0 R %s>>\nstartxref\n%d\n%%%%EOF\n", len(objs)+1, trailerExtra, xref)
	return b.Bytes()
}

// textPDF builds a document with one page per content string, using
// Helvetica (WinAnsi) and Flate-compressed content streams.
func textPDF(pages ...string) []byte {
	n := len(pages)
	// 1 catalog, 2 pages, 3 font, then for each page: page obj, content obj.
	objs := []pdfObj{
		{body: "<< /Type /Catalog /Pages 2 0 R >>"},
		{},
		{body: "<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding >>"},
	}
	var kids []string
	for i, content := range pages {
		pageNum := 4 + 2*i
		kids = append(kids, fmt.Sprintf("%d 0 R", pageNum))
		objs = append(objs,
			pdfObj{body: fmt.Sprintf("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Contents %d 0 R >>", pageNum+1)},
			pdfObj{body: "<< >>", stream: []byte(content), flate: true},
		)
	}
	objs[1] = pdfObj{body: fmt.Sprintf("<< /Type /Pages /Kids [%s] /Count %d /Resources << /Font << /F1 3 0 R >> >> >>", strings.Join(kids, " "), n)}
	return buildPDF(objs, "")
}

type zipEntry struct {
	name string
	data []byte
}

func buildZip(entries ...zipEntry) []byte {
	var b bytes.Buffer
	w := zip.NewWriter(&b)
	for _, e := range entries {
		f, _ := w.Create(e.name)
		f.Write(e.data)
	}
	w.Close()
	return b.Bytes()
}

func docxFixture() []byte {
	doc := `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main">
<w:body>
<w:p><w:pPr><w:pStyle w:val="Title"/></w:pPr><w:r><w:t>Budget Plan</w:t></w:r></w:p>
<w:p><w:r><w:t xml:space="preserve">Intro text with a </w:t></w:r><w:r><w:t>split run.</w:t></w:r></w:p>
<w:p><w:pPr><w:pStyle w:val="Heading2"/></w:pPr><w:r><w:t>Scope</w:t></w:r></w:p>
<w:p><w:r><w:t>Teams see token use.</w:t></w:r><w:r><w:instrText>HYPERLINK "http://evil"</w:instrText></w:r></w:p>
<w:tbl><w:tr><w:tc><w:p><w:r><w:t>Team</w:t></w:r></w:p></w:tc><w:tc><w:p><w:r><w:t>Tokens</w:t></w:r></w:p></w:tc></w:tr>
<w:tr><w:tc><w:p><w:r><w:t>dev2</w:t></w:r></w:p></w:tc><w:tc><w:p><w:r><w:t>2000</w:t></w:r></w:p></w:tc></w:tr></w:tbl>
<w:p><w:pPr><w:pStyle w:val="MyHead"/></w:pPr><w:r><w:t>Risks</w:t></w:r></w:p>
<w:p><w:r><w:t>None known — ünïcode.</w:t></w:r></w:p>
</w:body></w:document>`
	styles := `<w:styles xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main">
<w:style w:type="paragraph" w:styleId="MyHead"><w:name w:val="heading 3"/></w:style></w:styles>`
	return buildZip(
		zipEntry{"[Content_Types].xml", []byte(`<Types/>`)},
		zipEntry{"word/document.xml", []byte(doc)},
		zipEntry{"word/styles.xml", []byte(styles)},
	)
}

func xlsxFixture() []byte {
	wb := `<workbook xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships">
<sheets><sheet name="Usage" sheetId="1" r:id="rId1"/><sheet name="Notes" sheetId="2" r:id="rId2"/></sheets></workbook>`
	rels := `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">
<Relationship Id="rId1" Type="worksheet" Target="worksheets/sheet1.xml"/>
<Relationship Id="rId2" Type="worksheet" Target="/xl/worksheets/notes.xml"/>
<Relationship Id="rId9" Type="hyperlink" Target="http://example.com" TargetMode="External"/></Relationships>`
	shared := `<sst xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"><si><t>team</t></si><si><t>tokens</t></si><si><r><t>de</t></r><r><t>v2</t></r></si></sst>`
	sheet1 := `<worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"><sheetData>
<row r="1"><c r="A1" t="s"><v>0</v></c><c r="B1" t="s"><v>1</v></c></row>
<row r="2"><c r="A2" t="s"><v>2</v></c><c r="C2"><v>1500</v></c><c r="D2" t="b"><v>1</v></c></row>
</sheetData></worksheet>`
	notes := `<worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"><sheetData>
<row r="1"><c r="A1" t="inlineStr"><is><t>Inline note</t></is></c></row></sheetData></worksheet>`
	return buildZip(
		zipEntry{"xl/workbook.xml", []byte(wb)},
		zipEntry{"xl/_rels/workbook.xml.rels", []byte(rels)},
		zipEntry{"xl/sharedStrings.xml", []byte(shared)},
		zipEntry{"xl/worksheets/sheet1.xml", []byte(sheet1)},
		zipEntry{"xl/worksheets/notes.xml", []byte(notes)},
	)
}

func checkSections(t testing.TB, r *Result) {
	t.Helper()
	runes := []rune(r.Text)
	for _, s := range r.Sections {
		if s.Start < 0 || s.End < s.Start || s.End > len(r.Text) {
			t.Fatalf("section %+v out of range (len %d)", s, len(r.Text))
		}
		if s.CharStart < 0 || s.CharEnd < s.CharStart || s.CharEnd > len(runes) {
			t.Fatalf("section %+v char offsets out of range (%d runes)", s, len(runes))
		}
		if string(runes[s.CharStart:s.CharEnd]) != r.Text[s.Start:s.End] {
			t.Fatalf("section %q: char and byte offsets disagree", s.Title)
		}
	}
}
