package extract

import (
	"bytes"
	"context"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestCSV(t *testing.T) {
	data := []byte("\xEF\xBB\xBFname,notes\nalice,\"multi\nline\"\nbob,plain\n")
	r := Extract(context.Background(), "people.csv", data, Limits{})
	if r.Status != StatusOK || r.Format != FormatCSV {
		t.Fatalf("status %s %s: %s", r.Status, r.Format, r.Error)
	}
	want := "name\tnotes\nalice\tmulti line\nbob\tplain\n"
	if r.Text != want {
		t.Fatalf("text %q, want %q", r.Text, want)
	}
	if len(r.Sections) != 1 || r.Sections[0].Kind != "table" {
		t.Fatalf("sections %+v", r.Sections)
	}
	checkSections(t, r)
}

func TestMarkdownSections(t *testing.T) {
	data := []byte("# Title\nintro\n```\n# not a heading\n```\n## Part two\nbody\n")
	r := Extract(context.Background(), "notes.md", data, Limits{})
	checkSections(t, r)
	var titles []string
	for _, s := range r.Sections {
		titles = append(titles, s.Title)
	}
	if strings.Join(titles, "|") != "Title|Part two" {
		t.Fatalf("titles %v", titles)
	}
	if got := r.Text[r.Sections[1].Start:r.Sections[1].End]; got != "## Part two\nbody\n" {
		t.Fatalf("section text %q", got)
	}
}

func TestDOCX(t *testing.T) {
	r := Extract(context.Background(), "plan.docx", docxFixture(), Limits{})
	if r.Status != StatusOK {
		t.Fatalf("status %s: %s", r.Status, r.Error)
	}
	checkSections(t, r)
	for _, want := range []string{"Budget Plan\n", "Intro text with a split run.\n", "Team \tTokens \t\ndev2 \t2000 \t\n", "None known — ünïcode."} {
		if !strings.Contains(r.Text, want) {
			t.Errorf("text missing %q:\n%s", want, r.Text)
		}
	}
	if strings.Contains(r.Text, "evil") {
		t.Errorf("field instruction text leaked: %q", r.Text)
	}
	var got []string
	for _, s := range r.Sections {
		got = append(got, s.Title+"/"+string(rune('0'+s.Level)))
	}
	if strings.Join(got, ",") != "Budget Plan/1,Scope/2,Risks/3" {
		t.Fatalf("sections %v", got)
	}
	risks := r.Sections[2]
	if !strings.HasPrefix(r.Text[risks.Start:risks.End], "Risks\nNone known") {
		t.Fatalf("risks section %q", r.Text[risks.Start:risks.End])
	}
}

func TestXLSX(t *testing.T) {
	r := Extract(context.Background(), "usage.xlsx", xlsxFixture(), Limits{})
	if r.Status != StatusOK {
		t.Fatalf("status %s: %s", r.Status, r.Error)
	}
	checkSections(t, r)
	if r.Pages != 2 || len(r.Sections) != 2 || r.Sections[0].Title != "Usage" || r.Sections[1].Title != "Notes" {
		t.Fatalf("pages %d sections %+v", r.Pages, r.Sections)
	}
	usage := r.Text[r.Sections[0].Start:r.Sections[0].End]
	if usage != "team\ttokens\ndev2\t\t1500\tTRUE\n" {
		t.Fatalf("usage sheet %q", usage)
	}
	if !strings.Contains(r.Text, "Inline note") {
		t.Fatalf("notes sheet missing: %q", r.Text)
	}
}

func TestZipBombGuards(t *testing.T) {
	zeros := bytes.Repeat([]byte{0}, 8<<20)
	bomb := buildZip(zipEntry{"word/document.xml", zeros})
	r := Extract(context.Background(), "bomb.docx", bomb, Limits{})
	if r.Status != StatusFailed || !strings.Contains(r.Error, "compression_ratio") {
		t.Fatalf("ratio bomb: %s %s", r.Status, r.Error)
	}

	var many []zipEntry
	for i := 0; i < 30; i++ {
		many = append(many, zipEntry{name: strings.Repeat("x", i+1), data: []byte("a")})
	}
	r = Extract(context.Background(), "many.xlsx", buildZip(many...), Limits{MaxArchiveEntries: 10})
	if r.Status != StatusFailed || !strings.Contains(r.Error, "archive_entries") {
		t.Fatalf("entries: %s %s", r.Status, r.Error)
	}

	big := buildZip(zipEntry{"word/document.xml", bytes.Repeat([]byte("<w:t>abc</w:t>"), 1<<16)})
	r = Extract(context.Background(), "big.docx", big, Limits{MaxUncompressed: 1 << 16, MaxCompressionRatio: 1e9})
	if r.Status != StatusFailed || !strings.Contains(r.Error, "archive_uncompressed") {
		t.Fatalf("uncompressed: %s %s", r.Status, r.Error)
	}
}

func TestDetectFormat(t *testing.T) {
	cases := []struct {
		name string
		head []byte
		want Status
	}{
		{"x.pdf", []byte("PK\x03\x04"), StatusFailed}, // extension and bytes disagree
		{"x.docx", []byte("%PDF-1.4"), StatusFailed},  // not a zip
		{"x.doc", []byte{0xD0, 0xCF, 0x11, 0xE0}, StatusUnsupported},
		{"x.docx", []byte{0xD0, 0xCF, 0x11, 0xE0, 0, 0}, StatusUnsupported},
		{"x.exe", []byte("MZ"), StatusUnsupported},
		{"x.csv", []byte("a,b\x00c"), StatusFailed},
	}
	for _, c := range cases {
		if r := Extract(context.Background(), c.name, c.head, Limits{}); r.Status != c.want {
			t.Errorf("%s: status %s (%s), want %s", c.name, r.Status, r.Error, c.want)
		}
	}
}

func TestSizeAndTextLimits(t *testing.T) {
	r := Extract(context.Background(), "a.txt", bytes.Repeat([]byte("a"), 100), Limits{MaxBytes: 10})
	if r.Status != StatusFailed || !strings.Contains(r.Error, "max_bytes") {
		t.Fatalf("max bytes: %s %s", r.Status, r.Error)
	}
	r = Extract(context.Background(), "a.txt", []byte(strings.Repeat("é", 20)), Limits{MaxTextBytes: 7})
	if !r.Truncated || r.Text != "ééé" {
		t.Fatalf("truncation: %v %q", r.Truncated, r.Text)
	}
	checkSections(t, r)
}

func TestTimeout(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	r := Extract(ctx, "a.csv", bytes.Repeat([]byte("a,b\n"), 10000), Limits{})
	if r.Status != StatusFailed || !strings.Contains(r.Error, "context canceled") && !strings.Contains(r.Error, "timeout") {
		t.Fatalf("canceled: %s %s", r.Status, r.Error)
	}
	r = Extract(context.Background(), "a.csv", bytes.Repeat([]byte("a,b\n"), 1<<18), Limits{Timeout: time.Nanosecond})
	if r.Status != StatusFailed || !strings.Contains(r.Error, "timeout") {
		t.Fatalf("timeout: %s %s", r.Status, r.Error)
	}
}

func TestPDFText(t *testing.T) {
	p1 := "BT /F1 12 Tf 72 720 Td (Hello, World) Tj 0 -14 Td [(Split) -400 (words)] TJ T* (caf\\351 \\(ok\\)) Tj ET"
	p2 := "BT /F1 12 Tf 1 0 0 1 72 700 Tm (Second page) Tj 1 0 0 1 72 680 Tm (next line) Tj ET"
	r := Extract(context.Background(), "doc.pdf", textPDF(p1, p2), Limits{})
	if r.Status != StatusOK {
		t.Fatalf("status %s: %s", r.Status, r.Error)
	}
	checkSections(t, r)
	if r.Pages != 2 || len(r.Sections) != 2 || r.Sections[0].Title != "Page 1" {
		t.Fatalf("pages %d sections %+v", r.Pages, r.Sections)
	}
	page1 := r.Text[r.Sections[0].Start:r.Sections[0].End]
	if page1 != "Hello, World\nSplit words\ncafé (ok)\n" {
		t.Fatalf("page 1 %q", page1)
	}
	page2 := r.Text[r.Sections[1].Start:r.Sections[1].End]
	if page2 != "Second page\nnext line\n" {
		t.Fatalf("page 2 %q", page2)
	}
}

func TestPDFToUnicodeAndObjectStream(t *testing.T) {
	cmap := "/CIDInit /ProcSet findresource begin 12 dict begin begincmap\n" +
		"1 begincodespacerange <0000> <FFFF> endcodespacerange\n" +
		"2 beginbfchar <0001> <0048> <0002> <0069> endbfchar\n" +
		"1 beginbfrange <0010> <0012> <0041> endbfrange\n" +
		"1 beginbfrange <0020> <0021> [<00E9> <D83DDE00>] endbfrange\n" +
		"endcmap end end"
	// Objects 3 (font) and 4 (page) live in an object stream (object 7).
	inner := "<< /Type /Font /Subtype /Type0 /BaseFont /X /Encoding /Identity-H /ToUnicode 5 0 R >> " +
		"<< /Type /Page /Parent 2 0 R /Contents 6 0 R /Resources << /Font << /F1 3 0 R >> >> >>"
	header := "3 0 4 " + strconv.Itoa(strings.Index(inner, "<< /Type /Page")) + " "
	objstm := []byte(header + inner)
	objs := []pdfObj{
		{body: "<< /Type /Catalog /Pages 2 0 R >>"},
		{body: "<< /Type /Pages /Kids [4 0 R] /Count 1 >>"},
		{body: "null"}, // placeholder: real object 3 is in the stream
		{body: "null"},
		{body: "<< >>", stream: []byte(cmap), flate: true},
		{body: "<< >>", stream: []byte("BT /F1 10 Tf <00010002> Tj <0010001100120020> Tj <0021> Tj ET"), flate: true},
		{body: "<< /Type /ObjStm /N 2 /First " + strconv.Itoa(len(header)) + " >>", stream: objstm, flate: true},
	}
	pdf := buildPDF(objs, "")
	// Drop the null placeholders so objects 3 and 4 come from the stream.
	pdf = bytes.Replace(pdf, []byte("3 0 obj\nnull\nendobj"), []byte("% removed 3"), 1)
	pdf = bytes.Replace(pdf, []byte("4 0 obj\nnull\nendobj"), []byte("% removed 4"), 1)
	r := Extract(context.Background(), "cid.pdf", pdf, Limits{})
	if r.Status != StatusOK {
		t.Fatalf("status %s: %s (%v)", r.Status, r.Error, r.Warnings)
	}
	if r.Text != "HiABCé😀\n" {
		t.Fatalf("text %q", r.Text)
	}
}

func TestPDFDifferencesAndFormXObject(t *testing.T) {
	objs := []pdfObj{
		{body: "<< /Type /Catalog /Pages 2 0 R >>"},
		{body: "<< /Type /Pages /Kids [3 0 R] /Count 1 >>"},
		{body: "<< /Type /Page /Parent 2 0 R /Contents 4 0 R /Resources << /Font << /F1 5 0 R >> /XObject << /X1 6 0 R >> >> >>"},
		{body: "<< >>", stream: []byte("q /X1 Do Q BT /F1 9 Tf 0 -20 Td (\\001\\002) Tj ET"), flate: true},
		{body: "<< /Type /Font /Subtype /Type1 /Encoding << /BaseEncoding /WinAnsiEncoding /Differences [1 /fi /emdash] >> >>"},
		{body: "<< /Type /XObject /Subtype /Form /BBox [0 0 100 100] /Resources << /Font << /F1 5 0 R >> >> >>", stream: []byte("BT /F1 9 Tf (In form) Tj ET")},
	}
	r := Extract(context.Background(), "form.pdf", buildPDF(objs, ""), Limits{})
	if r.Status != StatusOK || r.Text != "In form\nﬁ—\n" {
		t.Fatalf("%s %q %s", r.Status, r.Text, r.Error)
	}
}

func TestPDFNoTextLayer(t *testing.T) {
	objs := []pdfObj{
		{body: "<< /Type /Catalog /Pages 2 0 R >>"},
		{body: "<< /Type /Pages /Kids [3 0 R] /Count 1 >>"},
		{body: "<< /Type /Page /Parent 2 0 R /Contents 4 0 R /Resources << /XObject << /Im1 5 0 R >> >> >>"},
		{body: "<< >>", stream: []byte("q 612 0 0 792 0 0 cm /Im1 Do Q")},
		{body: "<< /Type /XObject /Subtype /Image /Width 1 /Height 1 /ColorSpace /DeviceGray /BitsPerComponent 8 /Filter /DCTDecode >>", stream: []byte{0xFF, 0xD8, 0xFF, 0xD9}},
	}
	r := Extract(context.Background(), "scan.pdf", buildPDF(objs, ""), Limits{})
	if r.Status != StatusNoTextLayer || !strings.Contains(r.Error, "no text layer") {
		t.Fatalf("status %s: %s", r.Status, r.Error)
	}
}

func TestPDFEncryptedAndPageLimit(t *testing.T) {
	enc := buildPDF([]pdfObj{
		{body: "<< /Type /Catalog /Pages 2 0 R >>"},
		{body: "<< /Type /Pages /Kids [] /Count 0 >>"},
		{body: "<< /Filter /Standard /V 2 /R 3 >>"},
	}, "/Encrypt 3 0 R ")
	if r := Extract(context.Background(), "enc.pdf", enc, Limits{}); r.Status != StatusUnsupported {
		t.Fatalf("encrypted: %s %s", r.Status, r.Error)
	}
	pages := make([]string, 5)
	for i := range pages {
		pages[i] = "BT /F1 12 Tf (p) Tj ET"
	}
	r := Extract(context.Background(), "many.pdf", textPDF(pages...), Limits{MaxPages: 3})
	if r.Status != StatusFailed || !strings.Contains(r.Error, "max_pages") {
		t.Fatalf("page limit: %s %s", r.Status, r.Error)
	}
}

func TestPDFCyclicPageTree(t *testing.T) {
	objs := []pdfObj{
		{body: "<< /Type /Catalog /Pages 2 0 R >>"},
		{body: "<< /Type /Pages /Kids [2 0 R 3 0 R] /Count 1 >>"},
		{body: "<< /Type /Page /Parent 2 0 R /Contents 4 0 R /Resources << /Font << /F1 5 0 R >> >> >>"},
		{body: "<< >>", stream: []byte("BT /F1 1 Tf (ok) Tj ET")},
		{body: "<< /Type /Font /Subtype /Type1 >>"},
	}
	r := Extract(context.Background(), "cycle.pdf", buildPDF(objs, ""), Limits{})
	if r.Status != StatusOK || r.Text != "ok\n" {
		t.Fatalf("%s %q %s", r.Status, r.Text, r.Error)
	}
}

func TestPDFStreamBomb(t *testing.T) {
	objs := []pdfObj{
		{body: "<< /Type /Catalog /Pages 2 0 R >>"},
		{body: "<< /Type /Pages /Kids [3 0 R] /Count 1 >>"},
		{body: "<< /Type /Page /Parent 2 0 R /Contents 4 0 R >>"},
		{body: "<< >>", stream: bytes.Repeat([]byte(" "), 4<<20), flate: true},
	}
	r := Extract(context.Background(), "bomb.pdf", buildPDF(objs, ""), Limits{MaxStreamBytes: 1 << 20})
	// The oversized stream is skipped (decode error), leaving no text.
	if r.Status != StatusNoTextLayer {
		t.Fatalf("%s %s", r.Status, r.Error)
	}
}
