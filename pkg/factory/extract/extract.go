package extract

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"
)

// Format is a supported document format.
type Format string

const (
	FormatPDF      Format = "pdf"
	FormatDOCX     Format = "docx"
	FormatXLSX     Format = "xlsx"
	FormatCSV      Format = "csv"
	FormatText     Format = "txt"
	FormatMarkdown Format = "md"
)

// Status is the outcome of an extraction (source_document.text_status).
type Status string

const (
	// StatusOK means text was extracted.
	StatusOK Status = "ok"
	// StatusFailed means a limit was hit or the file is malformed; see Error.
	StatusFailed Status = "failed"
	// StatusUnsupported means the format (or a variant such as an encrypted
	// PDF or a legacy .doc) is not handled.
	StatusUnsupported Status = "unsupported"
	// StatusNoTextLayer means a PDF parsed but carries no extractable text:
	// it is scanned or image-only. No OCR is attempted.
	StatusNoTextLayer Status = "no_text_layer"
)

// Limits bound one extraction. Zero fields take the DefaultLimits value.
type Limits struct {
	MaxBytes            int64         // input size (25 MiB)
	MaxPages            int           // PDF pages, XLSX sheets (2,000)
	MaxTextBytes        int           // kept text, UTF-8 bytes (2 MiB)
	Timeout             time.Duration // wall clock (30 s)
	MaxArchiveEntries   int           // DOCX/XLSX zip entries (2,000)
	MaxUncompressed     int64         // DOCX/XLSX total uncompressed bytes (100 MiB)
	MaxCompressionRatio float64       // per zip entry, uncompressed/compressed (200)
	MaxStreamBytes      int64         // one decoded PDF stream (64 MiB)
	MaxPDFObjects       int           // PDF objects parsed (500,000)
	// MaxMemoryBytes documents the expected memory ceiling (512 MiB) for the
	// sandbox's cgroup. Go cannot enforce it per call; the other limits bound
	// every allocation this package makes.
	MaxMemoryBytes int64
}

// DefaultLimits returns the default extract_document limits.
func DefaultLimits() Limits {
	return Limits{
		MaxBytes:            25 << 20,
		MaxPages:            2000,
		MaxTextBytes:        2 << 20,
		Timeout:             30 * time.Second,
		MaxArchiveEntries:   2000,
		MaxUncompressed:     100 << 20,
		MaxCompressionRatio: 200,
		MaxStreamBytes:      64 << 20,
		MaxPDFObjects:       500000,
		MaxMemoryBytes:      512 << 20,
	}
}

func (l Limits) withDefaults() Limits {
	d := DefaultLimits()
	if l.MaxBytes <= 0 {
		l.MaxBytes = d.MaxBytes
	}
	if l.MaxPages <= 0 {
		l.MaxPages = d.MaxPages
	}
	if l.MaxTextBytes <= 0 {
		l.MaxTextBytes = d.MaxTextBytes
	}
	if l.Timeout <= 0 {
		l.Timeout = d.Timeout
	}
	if l.MaxArchiveEntries <= 0 {
		l.MaxArchiveEntries = d.MaxArchiveEntries
	}
	if l.MaxUncompressed <= 0 {
		l.MaxUncompressed = d.MaxUncompressed
	}
	if l.MaxCompressionRatio <= 0 {
		l.MaxCompressionRatio = d.MaxCompressionRatio
	}
	if l.MaxStreamBytes <= 0 {
		l.MaxStreamBytes = d.MaxStreamBytes
	}
	if l.MaxPDFObjects <= 0 {
		l.MaxPDFObjects = d.MaxPDFObjects
	}
	if l.MaxMemoryBytes <= 0 {
		l.MaxMemoryBytes = d.MaxMemoryBytes
	}
	return l
}

// Section is one entry of the section index. Start and End are byte offsets
// into Result.Text (so Text[Start:End] is the section); CharStart and CharEnd
// are the same span in Unicode code points.
type Section struct {
	Title     string `json:"title"`
	Kind      string `json:"kind"` // page, heading, sheet, table, document
	Level     int    `json:"level,omitempty"`
	Start     int    `json:"start"`
	End       int    `json:"end"`
	CharStart int    `json:"char_start"`
	CharEnd   int    `json:"char_end"`
}

// Result is the outcome of one extraction.
type Result struct {
	Status    Status    `json:"status"`
	Format    Format    `json:"format,omitempty"`
	Text      string    `json:"text"`
	Sections  []Section `json:"sections"`
	Pages     int       `json:"pages,omitempty"` // PDF pages or XLSX sheets
	Truncated bool      `json:"truncated,omitempty"`
	Error     string    `json:"error,omitempty"`
	Warnings  []string  `json:"warnings,omitempty"`
}

// LimitError reports a limit that ended an extraction.
type LimitError struct {
	Limit string // max_bytes, max_pages, timeout, archive_entries, ...
	Msg   string
}

func (e *LimitError) Error() string { return e.Limit + ": " + e.Msg }

var errUnsupported = errors.New("unsupported")

type unsupportedError struct{ msg string }

func (e *unsupportedError) Error() string { return e.msg }
func (e *unsupportedError) Unwrap() error { return errUnsupported }

func unsupported(format string, a ...any) error {
	return &unsupportedError{msg: fmt.Sprintf(format, a...)}
}

// DetectFormat decides the format from the file name's extension and checks
// that the leading bytes match it (the content type is never taken from
// the request). It returns an error when the extension is unknown or
// the bytes contradict it.
func DetectFormat(name string, head []byte) (Format, error) {
	ext := strings.ToLower(strings.TrimPrefix(filepath.Ext(name), "."))
	switch ext {
	case "pdf":
		if !bytes.HasPrefix(bytes.TrimLeft(head, "\x00\t\r\n "), []byte("%PDF-")) {
			return "", fmt.Errorf("leading bytes are not a PDF header")
		}
		return FormatPDF, nil
	case "docx", "xlsx":
		if bytes.HasPrefix(head, []byte{0xD0, 0xCF, 0x11, 0xE0}) {
			return "", unsupported("%s is an OLE compound file (encrypted or legacy Office format)", ext)
		}
		if !bytes.HasPrefix(head, []byte("PK\x03\x04")) {
			return "", fmt.Errorf("leading bytes are not a zip archive")
		}
		return Format(ext), nil
	case "csv", "txt", "md", "markdown", "tsv":
		if looksBinary(head) {
			return "", fmt.Errorf("leading bytes are not text")
		}
		switch ext {
		case "csv", "tsv":
			return FormatCSV, nil
		case "md", "markdown":
			return FormatMarkdown, nil
		}
		return FormatText, nil
	case "doc", "xls", "ppt", "pptx", "rtf", "odt", "ods":
		return "", unsupported("format .%s is not supported", ext)
	}
	return "", unsupported("unknown file extension %q", ext)
}

func looksBinary(head []byte) bool {
	n := min(len(head), 1024)
	for _, b := range head[:n] {
		if b == 0 {
			return true
		}
	}
	return false
}

// ExtractReader reads at most limits.MaxBytes+1 bytes from r and extracts them.
func ExtractReader(ctx context.Context, name string, r io.Reader, limits Limits) (*Result, error) {
	limits = limits.withDefaults()
	data, err := io.ReadAll(io.LimitReader(r, limits.MaxBytes+1))
	if err != nil {
		return nil, err
	}
	return Extract(ctx, name, data, limits), nil
}

// Extract extracts one document. It never panics and always returns a Result;
// failures are reported in Result.Status and Result.Error.
func Extract(ctx context.Context, name string, data []byte, limits Limits) (res *Result) {
	limits = limits.withDefaults()
	if int64(len(data)) > limits.MaxBytes {
		return fail("", &LimitError{"max_bytes", fmt.Sprintf("file is larger than %d bytes", limits.MaxBytes)})
	}
	format, err := DetectFormat(name, data)
	if err != nil {
		if errors.Is(err, errUnsupported) {
			return &Result{Status: StatusUnsupported, Error: err.Error(), Sections: []Section{}}
		}
		return fail("", err)
	}
	ctx, cancel := context.WithTimeout(ctx, limits.Timeout)
	defer cancel()

	defer func() {
		if r := recover(); r != nil {
			res = fail(format, fmt.Errorf("internal error: panic: %v", r))
		}
	}()

	tb := newTextBuilder(limits.MaxTextBytes)
	var out *Result
	switch format {
	case FormatCSV:
		out, err = extractCSV(ctx, name, data, tb)
	case FormatText, FormatMarkdown:
		out, err = extractText(ctx, data, format, tb)
	case FormatDOCX:
		out, err = extractDOCX(ctx, data, limits, tb)
	case FormatXLSX:
		out, err = extractXLSX(ctx, data, limits, tb)
	case FormatPDF:
		out, err = extractPDF(ctx, data, limits, tb)
	}
	if err == nil && ctx.Err() != nil {
		err = ctx.Err()
	}
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			err = &LimitError{"timeout", fmt.Sprintf("extraction took longer than %s", limits.Timeout)}
		}
		if errors.Is(err, errUnsupported) {
			return &Result{Status: StatusUnsupported, Format: format, Error: err.Error(), Sections: []Section{}}
		}
		return fail(format, err)
	}
	out.Format = format
	if out.Status == "" {
		out.Status = StatusOK
	}
	out.Text = tb.String()
	out.Truncated = tb.truncated
	out.Sections = tb.sections()
	return out
}

func fail(format Format, err error) *Result {
	return &Result{Status: StatusFailed, Format: format, Error: err.Error(), Sections: []Section{}}
}

// textBuilder accumulates text up to a byte cap and records sections.
type textBuilder struct {
	buf       strings.Builder
	max       int
	truncated bool
	secs      []Section
	open      int // index of the open section, -1 when none
}

func newTextBuilder(max int) *textBuilder { return &textBuilder{max: max, open: -1} }

// full reports whether the cap has been reached.
func (t *textBuilder) full() bool { return t.truncated }

// WriteString appends s, cut at a rune boundary when the cap is reached.
func (t *textBuilder) WriteString(s string) {
	if t.truncated || s == "" {
		return
	}
	if !utf8.ValidString(s) {
		s = strings.ToValidUTF8(s, "�")
	}
	room := t.max - t.buf.Len()
	if len(s) > room {
		cut := room
		for cut > 0 && !utf8.RuneStart(s[cut]) {
			cut--
		}
		s = s[:cut]
		t.truncated = true
	}
	t.buf.WriteString(s)
}

func (t *textBuilder) Len() int { return t.buf.Len() }

// endsWithNewline reports whether the text is empty or ends with '\n'.
func (t *textBuilder) endsWithNewline() bool {
	s := t.buf.String()
	return s == "" || s[len(s)-1] == '\n'
}

// newline ensures the text ends with a line break.
func (t *textBuilder) newline() {
	if !t.endsWithNewline() {
		t.WriteString("\n")
	}
}

// startSection closes the open section and opens a new one at the current offset.
func (t *textBuilder) startSection(title, kind string, level int) {
	if t.open >= 0 && t.secs[t.open].Kind == "document" && t.secs[t.open].Start == t.buf.Len() {
		// Drop an empty catch-all section that a heading replaces.
		t.secs = t.secs[:t.open]
		t.open = -1
	}
	t.endSection()
	t.secs = append(t.secs, Section{Title: oneLine(title, 200), Kind: kind, Level: level, Start: t.buf.Len(), End: -1})
	t.open = len(t.secs) - 1
}

func (t *textBuilder) endSection() {
	if t.open >= 0 {
		t.secs[t.open].End = t.buf.Len()
		t.open = -1
	}
}

func (t *textBuilder) String() string { return t.buf.String() }

// sections closes the open section and fills code point offsets.
func (t *textBuilder) sections() []Section {
	t.endSection()
	text := t.buf.String()
	out := make([]Section, 0, len(t.secs))
	// Offsets are monotonic, so one pass converts bytes to code points.
	type mark struct {
		pos int
		dst *int
	}
	for _, s := range t.secs {
		if s.End < s.Start {
			s.End = s.Start
		}
		out = append(out, s)
	}
	marks := make([]mark, 0, 2*len(out))
	for i := range out {
		marks = append(marks, mark{out[i].Start, &out[i].CharStart}, mark{out[i].End, &out[i].CharEnd})
	}
	// Sections are recorded in text order, so the marks are almost sorted.
	sortMarks(marks, func(a, b mark) bool { return a.pos < b.pos })
	chars, bytePos := 0, 0
	for _, m := range marks {
		if m.pos > len(text) {
			m.pos = len(text)
		}
		if m.pos > bytePos {
			chars += utf8.RuneCountInString(text[bytePos:m.pos])
			bytePos = m.pos
		}
		*m.dst = chars
	}
	return out
}

func sortMarks[T any](s []T, less func(a, b T) bool) {
	// insertion sort: inputs are nearly sorted and small.
	for i := 1; i < len(s); i++ {
		for j := i; j > 0 && less(s[j], s[j-1]); j-- {
			s[j], s[j-1] = s[j-1], s[j]
		}
	}
}

// oneLine collapses whitespace and control characters and caps the length.
func oneLine(s string, max int) string {
	var b strings.Builder
	space := false
	for _, r := range s {
		if r < 0x20 || r == 0x7f || r == ' ' || r == ' ' {
			space = true
			continue
		}
		if space && b.Len() > 0 {
			b.WriteByte(' ')
		}
		space = false
		b.WriteRune(r)
		if b.Len() >= max {
			break
		}
	}
	return b.String()
}

// extractText handles .txt and .md; Markdown ATX headings become sections.
func extractText(ctx context.Context, data []byte, format Format, tb *textBuilder) (*Result, error) {
	s := strings.ToValidUTF8(string(bytes.TrimPrefix(data, []byte("\xEF\xBB\xBF"))), "�")
	s = strings.ReplaceAll(s, "\r\n", "\n")
	if format != FormatMarkdown {
		tb.startSection("Document", "document", 0)
		tb.WriteString(s)
		return &Result{}, nil
	}
	tb.startSection("Document", "document", 0)
	inFence := false
	for i, line := range strings.SplitAfter(s, "\n") {
		if i%4096 == 0 && ctx.Err() != nil {
			return nil, ctx.Err()
		}
		trim := strings.TrimSpace(line)
		if strings.HasPrefix(trim, "```") || strings.HasPrefix(trim, "~~~") {
			inFence = !inFence
		}
		if !inFence && strings.HasPrefix(trim, "#") {
			level := len(trim) - len(strings.TrimLeft(trim, "#"))
			if level <= 6 && (len(trim) == level || trim[level] == ' ') {
				tb.startSection(strings.TrimSpace(trim[level:]), "heading", level)
			}
		}
		tb.WriteString(line)
		if tb.full() {
			break
		}
	}
	return &Result{}, nil
}
