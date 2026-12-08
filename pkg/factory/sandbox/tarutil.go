package sandbox

import (
	"archive/tar"
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"time"
)

// tarOneFile builds a tar holding one regular file.
func tarOneFile(name string, data []byte, mode fs.FileMode) ([]byte, error) {
	if mode == 0 {
		mode = 0o644
	}
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	hdr := &tar.Header{
		Name: name, Mode: int64(mode.Perm()), Size: int64(len(data)),
		Typeflag: tar.TypeReg, ModTime: time.Now(), Format: tar.FormatPAX,
	}
	if err := tw.WriteHeader(hdr); err != nil {
		return nil, err
	}
	if _, err := tw.Write(data); err != nil {
		return nil, err
	}
	if err := tw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// untarOneFile returns the regular file named name from a tar stream,
// refusing anything larger than limit and any non-regular entry by that name
// (a symlink in the sandbox must not make the host read something else; tar
// only reports the link itself, but refuse it explicitly).
func untarOneFile(r io.Reader, name string, limit int64) ([]byte, error) {
	tr := tar.NewReader(r)
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return nil, fmt.Errorf("%w: %s not in archive", fs.ErrNotExist, name)
		}
		if err != nil {
			return nil, fmt.Errorf("sandbox: read archive: %w", err)
		}
		if path.Clean(hdr.Name) != name {
			continue
		}
		if hdr.Typeflag != tar.TypeReg {
			return nil, fmt.Errorf("sandbox: %s is not a regular file", name)
		}
		if hdr.Size > limit {
			return nil, fmt.Errorf("sandbox: %s: file larger than %d bytes", name, limit)
		}
		return io.ReadAll(io.LimitReader(tr, limit))
	}
}
