package blob

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"strings"
	"time"
)

var purposeRe = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,39}$`)

// UploadKey is the content-addressed key of an upload:
// uploads/<purpose>/<sha256 hex>.
func UploadKey(purpose, sha256Hex string) (string, error) {
	if !purposeRe.MatchString(purpose) {
		return "", fmt.Errorf("blob: upload purpose %q must match %s", purpose, purposeRe)
	}
	if len(sha256Hex) != 64 || strings.Trim(strings.ToLower(sha256Hex), "0123456789abcdef") != "" {
		return "", fmt.Errorf("blob: %q is not a hex SHA-256", sha256Hex)
	}
	return "uploads/" + purpose + "/" + strings.ToLower(sha256Hex), nil
}

// UploadOptions tune PutUpload.
type UploadOptions struct {
	ContentType string
	// MaxBytes refuses larger uploads with ErrTooLarge (default 64 MiB).
	MaxBytes int64
	// SpoolDir is where bodies too big for memory (over 8 MiB) are spooled
	// while hashing (default os.TempDir()).
	SpoolDir string
}

// PutUpload stores r content-addressed under uploads/<purpose>/<sha256>. The
// same bytes uploaded twice land on the same key and are written once: when
// the key already exists, the existing object's Info is returned.
func PutUpload(ctx context.Context, s Store, purpose string, r io.Reader, opts *UploadOptions) (Info, error) {
	if opts == nil {
		opts = &UploadOptions{}
	}
	limit := opts.MaxBytes
	if limit <= 0 {
		limit = 64 << 20
	}
	if !purposeRe.MatchString(purpose) {
		return Info{}, fmt.Errorf("blob: upload purpose %q must match %s", purpose, purposeRe)
	}

	// Hash while buffering: in memory up to 8 MiB, then spooled to a file.
	const memMax = 8 << 20
	h := sha256.New()
	var mem bytes.Buffer
	n, err := io.Copy(io.MultiWriter(&mem, h), io.LimitReader(ctxReader{ctx, r}, memMax))
	if err != nil {
		return Info{}, err
	}
	var body io.ReadSeeker = bytes.NewReader(mem.Bytes())
	if n == memMax {
		spool, err := os.CreateTemp(opts.SpoolDir, "goflow-upload-*")
		if err != nil {
			return Info{}, err
		}
		defer func() { spool.Close(); os.Remove(spool.Name()) }()
		if _, err := spool.Write(mem.Bytes()); err != nil {
			return Info{}, err
		}
		m, err := io.Copy(io.MultiWriter(spool, h), io.LimitReader(ctxReader{ctx, r}, limit-n+1))
		if err != nil {
			return Info{}, err
		}
		n += m
		if _, err := spool.Seek(0, io.SeekStart); err != nil {
			return Info{}, err
		}
		body = spool
	}
	if n > limit {
		return Info{}, fmt.Errorf("%w: upload over %d bytes", ErrTooLarge, limit)
	}
	sum := hex.EncodeToString(h.Sum(nil))
	key, _ := UploadKey(purpose, sum)
	info, err := s.Put(ctx, key, body, &PutOptions{ContentType: opts.ContentType, IfNotExists: true})
	if errors.Is(err, ErrExists) {
		return s.Stat(ctx, key)
	}
	if err != nil {
		return Info{}, err
	}
	info.SHA256 = sum
	return info, nil
}

// VerifyContent reads key and checks that its bytes hash to want (hex). For
// an upload key the expected hash is the key's last segment.
func VerifyContent(ctx context.Context, s Store, key, want string) error {
	rc, _, err := s.Get(ctx, key)
	if err != nil {
		return err
	}
	defer rc.Close()
	h := sha256.New()
	if _, err := io.Copy(h, rc); err != nil {
		return err
	}
	if got := hex.EncodeToString(h.Sum(nil)); !strings.EqualFold(got, want) {
		return fmt.Errorf("blob: %s hashes to %s, want %s", key, got, want)
	}
	return nil
}

// WriteOnce wraps s so that every Put is IfNotExists and Delete is refused
// with ErrWriteOnce: the store for audit exports and merge snapshots. A
// signed PUT URL is refused too, because it could overwrite.
func WriteOnce(s Store) Store { return writeOnce{s} }

type writeOnce struct{ Store }

func (w writeOnce) Put(ctx context.Context, key string, r io.Reader, opts *PutOptions) (Info, error) {
	o := PutOptions{}
	if opts != nil {
		o = *opts
	}
	o.IfNotExists = true
	return w.Store.Put(ctx, key, r, &o)
}

func (w writeOnce) Delete(context.Context, string) error { return ErrWriteOnce }

func (w writeOnce) SignedURL(ctx context.Context, key, method string, expiry time.Duration) (string, error) {
	if method != "GET" {
		return "", ErrWriteOnce
	}
	return w.Store.SignedURL(ctx, key, method, expiry)
}
