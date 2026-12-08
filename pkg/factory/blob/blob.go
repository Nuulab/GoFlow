// Package blob is GoFlow Factory's object storage: run logs, evidence, the
// audit export and people's uploads, behind one small Store interface.
//
// Two implementations ship here, both stdlib only:
//
//   - FS keeps objects as files under a directory, writes atomically (temp
//     file, fsync, rename) and signs URLs with HMAC-SHA256; FS.Handler serves
//     and verifies them.
//   - S3 talks to any S3-compatible store (AWS S3, Cloudflare R2, MinIO) with
//     AWS Signature Version 4 written against the stdlib, including presigned
//     GET and PUT URLs.
//
// On top of a Store, PutUpload writes content-addressed uploads under
// uploads/<purpose>/<sha256>, and WriteOnce wraps a Store so that nothing can be
// overwritten or deleted (the write-once store for audit exports and merge
// snapshots).
//
// The package does not depend on the factory root: take it alone.
package blob

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// Errors returned by every Store.
var (
	ErrNotFound   = errors.New("blob: not found")
	ErrExists     = errors.New("blob: object already exists")
	ErrInvalidKey = errors.New("blob: invalid key")
	ErrWriteOnce  = errors.New("blob: write-once store refuses overwrite and delete")
	ErrBadSigned  = errors.New("blob: invalid or expired signed URL")
	ErrTooLarge   = errors.New("blob: object too large")
)

// Info describes a stored object.
type Info struct {
	Key         string    `json:"key"`
	Size        int64     `json:"size"`
	ContentType string    `json:"content_type,omitempty"`
	ETag        string    `json:"etag,omitempty"`
	ModTime     time.Time `json:"mod_time"`
	// SHA256 is the hex SHA-256 of the content when the store knows it (FS
	// always; S3 when the object was written by this package).
	SHA256 string `json:"sha256,omitempty"`
}

// PutOptions tune one Put.
type PutOptions struct {
	ContentType string
	// IfNotExists makes the Put fail with ErrExists when the key is taken.
	// FS and S3 (If-None-Match: *) both apply it atomically.
	IfNotExists bool
}

// Store is object storage. Keys are slash-separated relative paths (see
// ValidKey). Get returns an error wrapping ErrNotFound for a missing key.
type Store interface {
	Put(ctx context.Context, key string, r io.Reader, opts *PutOptions) (Info, error)
	Get(ctx context.Context, key string) (io.ReadCloser, Info, error)
	Stat(ctx context.Context, key string) (Info, error)
	// List returns every object whose key starts with prefix, in key order.
	List(ctx context.Context, prefix string) ([]Info, error)
	// Delete removes key; deleting a missing key is not an error.
	Delete(ctx context.Context, key string) error
	// SignedURL returns a URL that allows method (GET or PUT) on key until
	// expiry has passed, with no other credential.
	SignedURL(ctx context.Context, key, method string, expiry time.Duration) (string, error)
}

// MaxSignedExpiry is the longest expiry SignedURL accepts (SigV4's limit).
const MaxSignedExpiry = 7 * 24 * time.Hour

// ValidKey reports whether key is acceptable to every Store: 1 to 1024 bytes,
// relative, no empty, "." or ".." segment, no backslash or NUL, and no
// segment starting with "._" (AppleDouble files on exFAT/macOS).
func ValidKey(key string) bool {
	if key == "" || len(key) > 1024 || strings.HasPrefix(key, "/") || strings.ContainsAny(key, "\\\x00") {
		return false
	}
	for _, seg := range strings.Split(key, "/") {
		if seg == "" || seg == "." || seg == ".." || strings.HasPrefix(seg, "._") {
			return false
		}
	}
	return true
}

func checkKey(key string) error {
	if !ValidKey(key) {
		return fmt.Errorf("%w: %q", ErrInvalidKey, key)
	}
	return nil
}

func checkSigned(method string, expiry time.Duration) error {
	if method != http.MethodGet && method != http.MethodPut {
		return fmt.Errorf("blob: signed URLs allow GET or PUT, not %q", method)
	}
	if expiry <= 0 || expiry > MaxSignedExpiry {
		return fmt.Errorf("blob: signed URL expiry must be in (0, %s]", MaxSignedExpiry)
	}
	return nil
}

// ReadAll reads a whole object.
func ReadAll(ctx context.Context, s Store, key string) ([]byte, Info, error) {
	rc, info, err := s.Get(ctx, key)
	if err != nil {
		return nil, info, err
	}
	defer rc.Close()
	data, err := io.ReadAll(rc)
	return data, info, err
}
