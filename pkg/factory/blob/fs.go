package blob

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// FSOptions configure an FS store.
type FSOptions struct {
	// SigningKey signs URLs (HMAC-SHA256). At least 32 bytes; SignedURL fails
	// without one.
	SigningKey []byte
	// BaseURL is where FS.Handler is mounted, for example
	// "https://artifacts.example.org/blob". Signed URLs are BaseURL + "/" + key.
	BaseURL string
	// MaxPutBytes caps a PUT through Handler (default 64 MiB).
	MaxPutBytes int64
	// Now is the clock (tests).
	Now func() time.Time
}

// FS stores objects as files: <dir>/data/<key> with a JSON sidecar
// <dir>/meta/<key>.json holding the content type and SHA-256. Writes are
// atomic (temp file, fsync, rename).
type FS struct {
	dir  string
	opts FSOptions
	mu   sync.Mutex // serializes IfNotExists checks within this process
}

// NewFS returns an FS store rooted at dir, creating it.
func NewFS(dir string, opts FSOptions) (*FS, error) {
	if dir == "" {
		return nil, errors.New("blob: FS needs a directory")
	}
	if opts.SigningKey != nil && len(opts.SigningKey) < 32 {
		return nil, errors.New("blob: FS signing key must be at least 32 bytes")
	}
	for _, d := range []string{"data", "meta"} {
		if err := os.MkdirAll(filepath.Join(dir, d), 0o700); err != nil {
			return nil, fmt.Errorf("blob: %w", err)
		}
	}
	if opts.MaxPutBytes <= 0 {
		opts.MaxPutBytes = 64 << 20
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	opts.BaseURL = strings.TrimRight(opts.BaseURL, "/")
	return &FS{dir: dir, opts: opts}, nil
}

type fsMeta struct {
	ContentType string `json:"content_type,omitempty"`
	SHA256      string `json:"sha256"`
}

func (f *FS) dataPath(key string) string {
	return filepath.Join(f.dir, "data", filepath.FromSlash(key))
}
func (f *FS) metaPath(key string) string {
	return filepath.Join(f.dir, "meta", filepath.FromSlash(key)+".json")
}

// Put writes r to key atomically.
func (f *FS) Put(ctx context.Context, key string, r io.Reader, opts *PutOptions) (Info, error) {
	if err := checkKey(key); err != nil {
		return Info{}, err
	}
	if opts == nil {
		opts = &PutOptions{}
	}
	path := f.dataPath(key)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return Info{}, err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".tmp-"+filepath.Base(path)+"-*")
	if err != nil {
		return Info{}, err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName) // a no-op after the rename
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(tmp, h), ctxReader{ctx, r})
	if err == nil {
		err = tmp.Sync()
	}
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return Info{}, err
	}
	sum := hex.EncodeToString(h.Sum(nil))
	meta, _ := json.Marshal(fsMeta{ContentType: opts.ContentType, SHA256: sum})

	if opts.IfNotExists {
		f.mu.Lock()
		defer f.mu.Unlock()
		// os.Link fails atomically when path exists. Filesystems without hard
		// links (exFAT) fall back to check-then-rename under the mutex.
		if lerr := os.Link(tmpName, path); lerr == nil {
			// linked; tmp is removed by the deferred Remove
		} else if errors.Is(lerr, fs.ErrExist) {
			return Info{}, fmt.Errorf("%w: %s", ErrExists, key)
		} else {
			if _, serr := os.Stat(path); serr == nil {
				return Info{}, fmt.Errorf("%w: %s", ErrExists, key)
			}
			if err := os.Rename(tmpName, path); err != nil {
				return Info{}, err
			}
		}
	} else if err := os.Rename(tmpName, path); err != nil {
		return Info{}, err
	}
	if err := writeAtomic(f.metaPath(key), meta); err != nil {
		return Info{}, err
	}
	st, err := os.Stat(path)
	if err != nil {
		return Info{}, err
	}
	return Info{Key: key, Size: n, ContentType: opts.ContentType, ETag: `"` + sum + `"`, ModTime: st.ModTime(), SHA256: sum}, nil
}

// Get opens key.
func (f *FS) Get(ctx context.Context, key string) (io.ReadCloser, Info, error) {
	info, err := f.Stat(ctx, key)
	if err != nil {
		return nil, Info{}, err
	}
	fh, err := os.Open(f.dataPath(key))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, Info{}, fmt.Errorf("%w: %s", ErrNotFound, key)
	}
	if err != nil {
		return nil, Info{}, err
	}
	return fh, info, nil
}

// Stat describes key.
func (f *FS) Stat(_ context.Context, key string) (Info, error) {
	if err := checkKey(key); err != nil {
		return Info{}, err
	}
	st, err := os.Stat(f.dataPath(key))
	if errors.Is(err, fs.ErrNotExist) || (err == nil && st.IsDir()) {
		return Info{}, fmt.Errorf("%w: %s", ErrNotFound, key)
	}
	if err != nil {
		return Info{}, err
	}
	info := Info{Key: key, Size: st.Size(), ModTime: st.ModTime()}
	if data, err := os.ReadFile(f.metaPath(key)); err == nil {
		var m fsMeta
		if json.Unmarshal(data, &m) == nil {
			info.ContentType, info.SHA256 = m.ContentType, m.SHA256
			info.ETag = `"` + m.SHA256 + `"`
		}
	}
	return info, nil
}

// List walks the data tree. Temp files and AppleDouble "._*" files are skipped.
func (f *FS) List(ctx context.Context, prefix string) ([]Info, error) {
	root := filepath.Join(f.dir, "data")
	var out []Info
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			return err
		}
		name := d.Name()
		if strings.HasPrefix(name, "._") || strings.HasPrefix(name, ".tmp-") {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return nil
		}
		key := filepath.ToSlash(rel)
		if !strings.HasPrefix(key, prefix) || !ValidKey(key) {
			return nil
		}
		info, err := f.Stat(ctx, key)
		if err == nil {
			out = append(out, info)
		}
		return nil
	})
	sort.Slice(out, func(i, j int) bool { return out[i].Key < out[j].Key })
	return out, err
}

// Delete removes key and its metadata.
func (f *FS) Delete(_ context.Context, key string) error {
	if err := checkKey(key); err != nil {
		return err
	}
	for _, p := range []string{f.dataPath(key), f.metaPath(key)} {
		if err := os.Remove(p); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	return nil
}

// SignedURL returns BaseURL/<key>?method=..&expires=<unix>&sig=<hex hmac>.
func (f *FS) SignedURL(_ context.Context, key, method string, expiry time.Duration) (string, error) {
	if err := checkKey(key); err != nil {
		return "", err
	}
	if err := checkSigned(method, expiry); err != nil {
		return "", err
	}
	if len(f.opts.SigningKey) == 0 {
		return "", errors.New("blob: FS has no signing key")
	}
	exp := f.opts.Now().Add(expiry).Unix()
	q := url.Values{}
	q.Set("method", method)
	q.Set("expires", strconv.FormatInt(exp, 10))
	q.Set("sig", f.sign(method, key, exp))
	return f.opts.BaseURL + "/" + escapePath(key) + "?" + q.Encode(), nil
}

func (f *FS) sign(method, key string, exp int64) string {
	m := hmac.New(sha256.New, f.opts.SigningKey)
	fmt.Fprintf(m, "goflow-blob-v1\n%s\n%s\n%d", method, key, exp)
	return hex.EncodeToString(m.Sum(nil))
}

// VerifySigned checks a signed request for key: the method matches, the URL
// has not expired and the signature is valid (constant-time compare).
func (f *FS) VerifySigned(method, key string, q url.Values) error {
	if len(f.opts.SigningKey) == 0 || q.Get("method") != method {
		return ErrBadSigned
	}
	exp, err := strconv.ParseInt(q.Get("expires"), 10, 64)
	if err != nil || f.opts.Now().Unix() > exp {
		return ErrBadSigned
	}
	got, err := hex.DecodeString(q.Get("sig"))
	if err != nil {
		return ErrBadSigned
	}
	want, _ := hex.DecodeString(f.sign(method, key, exp))
	if !hmac.Equal(got, want) {
		return ErrBadSigned
	}
	return nil
}

// Handler serves signed URLs: GET streams the object, PUT stores the body
// (honouring Content-Type, capped at MaxPutBytes). Mount it with
// http.StripPrefix at the path of BaseURL. Anything unsigned answers 403.
func (f *FS) Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key := strings.TrimPrefix(r.URL.Path, "/")
		if !ValidKey(key) {
			http.Error(w, "invalid key", http.StatusBadRequest)
			return
		}
		method := r.Method
		if method == http.MethodHead {
			method = http.MethodGet
		}
		if err := f.VerifySigned(method, key, r.URL.Query()); err != nil {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		switch r.Method {
		case http.MethodGet, http.MethodHead:
			rc, info, err := f.Get(r.Context(), key)
			if errors.Is(err, ErrNotFound) {
				http.NotFound(w, r)
				return
			}
			if err != nil {
				http.Error(w, "read failed", http.StatusInternalServerError)
				return
			}
			defer rc.Close()
			ct := info.ContentType
			if ct == "" {
				ct = "application/octet-stream"
			}
			w.Header().Set("Content-Type", ct)
			w.Header().Set("Content-Length", strconv.FormatInt(info.Size, 10))
			w.Header().Set("ETag", info.ETag)
			w.Header().Set("X-Content-Type-Options", "nosniff")
			w.Header().Set("Cache-Control", "private, no-store")
			if r.Method == http.MethodHead {
				return
			}
			_, _ = io.Copy(w, rc)
		case http.MethodPut:
			body := http.MaxBytesReader(w, r.Body, f.opts.MaxPutBytes)
			info, err := f.Put(r.Context(), key, body, &PutOptions{ContentType: r.Header.Get("Content-Type")})
			var mbe *http.MaxBytesError
			switch {
			case errors.As(err, &mbe):
				http.Error(w, "too large", http.StatusRequestEntityTooLarge)
			case err != nil:
				http.Error(w, "write failed", http.StatusInternalServerError)
			default:
				w.Header().Set("ETag", info.ETag)
				w.WriteHeader(http.StatusOK)
			}
		default:
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		}
	})
}

func writeAtomic(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".tmp-"+filepath.Base(path)+"-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(name, path)
}

// ctxReader stops a copy when ctx is cancelled.
type ctxReader struct {
	ctx context.Context
	r   io.Reader
}

func (c ctxReader) Read(p []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	return c.r.Read(p)
}

// escapePath percent-encodes each segment of a key for a URL path.
func escapePath(key string) string {
	segs := strings.Split(key, "/")
	for i, s := range segs {
		segs[i] = url.PathEscape(s)
	}
	return strings.Join(segs, "/")
}
