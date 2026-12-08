// Package extract turns one uploaded document (PDF, Word .docx, Excel .xlsx
// or CSV, plus plain text and Markdown) into text and a section index with
// character offsets, under hard limits on input size, pages, kept text, time
// and decompressed bytes.
//
// It is meant to run inside an extract_document job's sandbox: no network
// code, no model, no token. This package makes no network calls and loads no
// model; it is pure Go on the standard library:
//
//   - CSV with encoding/csv.
//   - DOCX and XLSX with archive/zip and encoding/xml, after a zip-bomb check
//     (entry count, declared and actual uncompressed size, compression ratio).
//     Macros, embedded objects and external links are never run, opened or
//     followed.
//   - PDF with a minimal extractor: the object and page tree, object streams,
//     FlateDecode / ASCIIHex / ASCII85 streams, the Tj, TJ, ' and " text
//     operators, form XObjects, ToUnicode CMaps and the simple encodings
//     (WinAnsi, MacRoman, Standard, /Differences). It is honest about its
//     limits: a scanned or image-only PDF returns StatusNoTextLayer (no OCR is
//     attempted), and an encrypted PDF returns StatusUnsupported.
//
// A document over a limit ends StatusFailed with the reason in Result.Error;
// it is never retried with wider limits. Text over Limits.MaxTextBytes is cut
// at a rune boundary and Result.Truncated is set.
//
// Memory: Go cannot cap the heap of one call, so this package bounds every
// allocation it controls (input size, each decompressed stream, the archive's
// total uncompressed bytes, kept text). Run it in a
// sandbox with a cgroup memory limit (Limits.MaxMemoryBytes is passed to
// callers that set one, and documented as the expected ceiling).
//
//	res, err := extract.Extract(ctx, "spec.docx", data, extract.DefaultLimits())
//	for _, s := range res.Sections {
//	    fmt.Println(s.Title, res.Text[s.Start:s.End])
//	}
package extract
