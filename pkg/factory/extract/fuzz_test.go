package extract

import (
	"context"
	"strings"
	"testing"
	"time"
)

// fuzzLimits keeps each fuzz input cheap.
var fuzzLimits = Limits{
	MaxBytes: 1 << 20, MaxPages: 50, MaxTextBytes: 64 << 10, Timeout: 2 * time.Second,
	MaxArchiveEntries: 64, MaxUncompressed: 4 << 20, MaxStreamBytes: 1 << 20, MaxPDFObjects: 5000,
}

func fuzzCheck(t *testing.T, name string, data []byte) {
	r := Extract(context.Background(), name, data, fuzzLimits)
	if r == nil {
		t.Fatal("nil result")
	}
	if strings.Contains(r.Error, "panic") {
		t.Fatalf("parser panicked: %s", r.Error)
	}
	if len(r.Text) > fuzzLimits.MaxTextBytes {
		t.Fatalf("text %d bytes over the cap", len(r.Text))
	}
	switch r.Status {
	case StatusOK, StatusFailed, StatusUnsupported, StatusNoTextLayer:
	default:
		t.Fatalf("unknown status %q", r.Status)
	}
	checkSections(t, r)
}

func FuzzCSV(f *testing.F) {
	f.Add([]byte("a,b\n1,2\n"))
	f.Add([]byte("\"unterminated,x\n"))
	f.Add([]byte("\xEF\xBB\xBF\"q\"\"x\",\r\n,\n"))
	f.Fuzz(func(t *testing.T, data []byte) { fuzzCheck(t, "f.csv", data) })
}

func FuzzDOCX(f *testing.F) {
	f.Add(docxFixture())
	f.Add(buildZip(zipEntry{"word/document.xml", []byte("<w:p><w:r><w:t>x")}))
	f.Fuzz(func(t *testing.T, data []byte) { fuzzCheck(t, "f.docx", data) })
}

func FuzzXLSX(f *testing.F) {
	f.Add(xlsxFixture())
	f.Add(buildZip(zipEntry{"xl/workbook.xml", []byte(`<sheet name="a" r:id="x"/>`)}, zipEntry{"xl/worksheets/sheet1.xml", []byte(`<c r="ZZZZZZ1" t="s"><v>99</v></c>`)}))
	f.Fuzz(func(t *testing.T, data []byte) { fuzzCheck(t, "f.xlsx", data) })
}

func FuzzPDF(f *testing.F) {
	f.Add(textPDF("BT /F1 12 Tf (Hello) Tj ET"))
	f.Add(textPDF("BT /F1 12 Tf [(a) -300 (b)] TJ T* (c) ' ET", "BI /W 1 /H 1 ID \x00\xff EI BT (x) Tj ET"))
	f.Add([]byte("%PDF-1.4\n1 0 obj << /Type /Catalog /Pages 1 0 R >> endobj trailer << /Root 1 0 R >>"))
	f.Add([]byte("%PDF-1.5\n1 0 obj << /Length 999999 >> stream\nxx endstream endobj 2 0 obj [[[[[[ endobj"))
	f.Fuzz(func(t *testing.T, data []byte) { fuzzCheck(t, "f.pdf", data) })
}

func FuzzCMap(f *testing.F) {
	f.Add([]byte("1 begincodespacerange <00> <FF> endcodespacerange 1 beginbfrange <00> <FF> <0041> endbfrange"))
	f.Add([]byte("beginbfrange <FFFFFFFF> <00000000> [<00>] endbfrange beginbfchar <01> endbfchar"))
	f.Fuzz(func(t *testing.T, data []byte) {
		cm := parseCMap(data)
		for _, code := range [][]byte{{0}, {0x41}, {0, 1}, {0xff, 0xff, 0xff, 0xff}} {
			cm.lookup(code)
			cm.codeLen(code, 1)
		}
	})
}
