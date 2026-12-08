package blob

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

// S3Config configures an S3-compatible store.
type S3Config struct {
	// Endpoint is the service URL: "https://s3.us-east-1.amazonaws.com",
	// "https://<account>.r2.cloudflarestorage.com", "http://127.0.0.1:9000".
	Endpoint string
	// Region signs requests ("us-east-1" by default; R2 uses "auto").
	Region string
	Bucket string
	Credentials
	// PathStyle addresses objects as <endpoint>/<bucket>/<key> (MinIO, most
	// self-hosted stores) instead of <bucket>.<endpoint host>/<key>.
	PathStyle bool
	// MaxBufferBytes caps a Put whose reader is not an io.ReadSeeker: the
	// body is buffered to compute its SHA-256 (default 64 MiB). Pass an
	// *os.File (or any io.ReadSeeker) for larger objects.
	MaxBufferBytes int64
	HTTP           *http.Client
	Now            func() time.Time
}

// S3 is a Store on an S3-compatible service, signed with SigV4. Each object
// written by this package carries its SHA-256 as x-amz-meta-sha256.
type S3 struct {
	cfg  S3Config
	base *url.URL
}

// NewS3 returns an S3 store.
func NewS3(cfg S3Config) (*S3, error) {
	if cfg.Endpoint == "" || cfg.Bucket == "" {
		return nil, errors.New("blob: S3 needs an endpoint and a bucket")
	}
	if cfg.AccessKeyID == "" || cfg.SecretAccessKey == "" {
		return nil, errors.New("blob: S3 needs credentials")
	}
	u, err := url.Parse(strings.TrimRight(cfg.Endpoint, "/"))
	if err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") {
		return nil, fmt.Errorf("blob: bad S3 endpoint %q", cfg.Endpoint)
	}
	if cfg.Region == "" {
		cfg.Region = "us-east-1"
	}
	if cfg.MaxBufferBytes <= 0 {
		cfg.MaxBufferBytes = 64 << 20
	}
	if cfg.HTTP == nil {
		cfg.HTTP = &http.Client{Timeout: 5 * time.Minute}
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	return &S3{cfg: cfg, base: u}, nil
}

// S3ConfigFromEnv reads <prefix>ENDPOINT, REGION, BUCKET, ACCESS_KEY_ID,
// SECRET_ACCESS_KEY, SESSION_TOKEN and PATH_STYLE ("true"). ok is false
// when the endpoint or bucket is unset. The tests use prefix "GOFLOW_TEST_S3_".
func S3ConfigFromEnv(prefix string) (cfg S3Config, ok bool) {
	cfg = S3Config{
		Endpoint:  os.Getenv(prefix + "ENDPOINT"),
		Region:    os.Getenv(prefix + "REGION"),
		Bucket:    os.Getenv(prefix + "BUCKET"),
		PathStyle: os.Getenv(prefix+"PATH_STYLE") == "true",
		Credentials: Credentials{
			AccessKeyID:     os.Getenv(prefix + "ACCESS_KEY_ID"),
			SecretAccessKey: os.Getenv(prefix + "SECRET_ACCESS_KEY"),
			SessionToken:    os.Getenv(prefix + "SESSION_TOKEN"),
		},
	}
	return cfg, cfg.Endpoint != "" && cfg.Bucket != ""
}

// objectURL is the URL of key (or of the bucket when key is "").
func (s *S3) objectURL(key string) *url.URL {
	u := *s.base
	basePath := strings.TrimRight(s.base.Path, "/")
	baseRaw := strings.TrimRight(s.base.EscapedPath(), "/")
	if s.cfg.PathStyle {
		basePath += "/" + s.cfg.Bucket
		baseRaw += "/" + uriEncode(s.cfg.Bucket, false)
	} else {
		u.Host = s.cfg.Bucket + "." + u.Host
	}
	switch {
	case key != "":
		u.Path, u.RawPath = basePath+"/"+key, baseRaw+"/"+uriEncode(key, false)
	case basePath == "":
		u.Path, u.RawPath = "/", "/"
	default:
		u.Path, u.RawPath = basePath, baseRaw
	}
	return &u
}

func (s *S3) newRequest(ctx context.Context, method string, u *url.URL, body io.Reader, size int64, payloadHash string) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, method, u.String(), body)
	if err != nil {
		return nil, err
	}
	// Keep our exact encoding (http.NewRequest re-parses the string).
	req.URL.Path, req.URL.RawPath = u.Path, u.RawPath
	if body != nil {
		req.ContentLength = size
	}
	req.Header.Set("X-Amz-Content-Sha256", payloadHash)
	return req, nil
}

func (s *S3) do(req *http.Request, payloadHash string) (*http.Response, error) {
	SignV4(req, s.cfg.Credentials, s.cfg.Region, "s3", payloadHash, s.cfg.Now())
	return s.cfg.HTTP.Do(req)
}

// S3Error is a non-2xx answer from the store.
type S3Error struct {
	Status  int
	Code    string `xml:"Code"`
	Message string `xml:"Message"`
}

func (e *S3Error) Error() string {
	return fmt.Sprintf("blob: s3 %d %s: %s", e.Status, e.Code, e.Message)
}

func s3Error(resp *http.Response) error {
	e := &S3Error{Status: resp.StatusCode}
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	_ = xml.Unmarshal(data, e)
	if e.Code == "" {
		e.Code = http.StatusText(resp.StatusCode)
	}
	return e
}

// Put uploads r. The body's SHA-256 is computed first (it signs the request
// and is stored as metadata).
func (s *S3) Put(ctx context.Context, key string, r io.Reader, opts *PutOptions) (Info, error) {
	if err := checkKey(key); err != nil {
		return Info{}, err
	}
	if opts == nil {
		opts = &PutOptions{}
	}
	var (
		body io.Reader
		size int64
		sum  string
	)
	if rs, ok := r.(io.ReadSeeker); ok {
		start, err := rs.Seek(0, io.SeekCurrent)
		if err != nil {
			return Info{}, err
		}
		h := sha256.New()
		n, err := io.Copy(h, rs)
		if err != nil {
			return Info{}, err
		}
		if _, err := rs.Seek(start, io.SeekStart); err != nil {
			return Info{}, err
		}
		body, size, sum = io.LimitReader(rs, n), n, hex.EncodeToString(h.Sum(nil))
	} else {
		data, err := io.ReadAll(io.LimitReader(r, s.cfg.MaxBufferBytes+1))
		if err != nil {
			return Info{}, err
		}
		if int64(len(data)) > s.cfg.MaxBufferBytes {
			return Info{}, fmt.Errorf("%w: pass an io.ReadSeeker for objects over %d bytes", ErrTooLarge, s.cfg.MaxBufferBytes)
		}
		h := sha256.Sum256(data)
		body, size, sum = bytes.NewReader(data), int64(len(data)), hex.EncodeToString(h[:])
	}
	req, err := s.newRequest(ctx, http.MethodPut, s.objectURL(key), body, size, sum)
	if err != nil {
		return Info{}, err
	}
	if opts.ContentType != "" {
		req.Header.Set("Content-Type", opts.ContentType)
	}
	req.Header.Set("X-Amz-Meta-Sha256", sum)
	if opts.IfNotExists {
		req.Header.Set("If-None-Match", "*")
	}
	resp, err := s.do(req, sum)
	if err != nil {
		return Info{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusPreconditionFailed || (opts.IfNotExists && resp.StatusCode == http.StatusConflict) {
		return Info{}, fmt.Errorf("%w: %s", ErrExists, key)
	}
	if resp.StatusCode/100 != 2 {
		return Info{}, s3Error(resp)
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	return Info{Key: key, Size: size, ContentType: opts.ContentType, ETag: resp.Header.Get("ETag"),
		ModTime: s.cfg.Now(), SHA256: sum}, nil
}

func infoFromHeader(key string, h http.Header) Info {
	size, _ := strconv.ParseInt(h.Get("Content-Length"), 10, 64)
	mod, _ := http.ParseTime(h.Get("Last-Modified"))
	return Info{Key: key, Size: size, ContentType: h.Get("Content-Type"), ETag: h.Get("ETag"),
		ModTime: mod, SHA256: h.Get("X-Amz-Meta-Sha256")}
}

// Get downloads key.
func (s *S3) Get(ctx context.Context, key string) (io.ReadCloser, Info, error) {
	if err := checkKey(key); err != nil {
		return nil, Info{}, err
	}
	req, err := s.newRequest(ctx, http.MethodGet, s.objectURL(key), nil, 0, emptySHA256)
	if err != nil {
		return nil, Info{}, err
	}
	resp, err := s.do(req, emptySHA256)
	if err != nil {
		return nil, Info{}, err
	}
	if resp.StatusCode == http.StatusNotFound {
		resp.Body.Close()
		return nil, Info{}, fmt.Errorf("%w: %s", ErrNotFound, key)
	}
	if resp.StatusCode/100 != 2 {
		defer resp.Body.Close()
		return nil, Info{}, s3Error(resp)
	}
	return resp.Body, infoFromHeader(key, resp.Header), nil
}

// Stat is a HEAD request.
func (s *S3) Stat(ctx context.Context, key string) (Info, error) {
	if err := checkKey(key); err != nil {
		return Info{}, err
	}
	req, err := s.newRequest(ctx, http.MethodHead, s.objectURL(key), nil, 0, emptySHA256)
	if err != nil {
		return Info{}, err
	}
	resp, err := s.do(req, emptySHA256)
	if err != nil {
		return Info{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return Info{}, fmt.Errorf("%w: %s", ErrNotFound, key)
	}
	if resp.StatusCode/100 != 2 {
		return Info{}, &S3Error{Status: resp.StatusCode, Code: http.StatusText(resp.StatusCode)}
	}
	return infoFromHeader(key, resp.Header), nil
}

type listResult struct {
	Contents []struct {
		Key          string    `xml:"Key"`
		LastModified time.Time `xml:"LastModified"`
		ETag         string    `xml:"ETag"`
		Size         int64     `xml:"Size"`
	} `xml:"Contents"`
	IsTruncated           bool   `xml:"IsTruncated"`
	NextContinuationToken string `xml:"NextContinuationToken"`
}

// List pages through ListObjectsV2.
func (s *S3) List(ctx context.Context, prefix string) ([]Info, error) {
	var out []Info
	token := ""
	for {
		u := s.objectURL("")
		q := url.Values{"list-type": {"2"}}
		if prefix != "" {
			q.Set("prefix", prefix)
		}
		if token != "" {
			q.Set("continuation-token", token)
		}
		u.RawQuery = canonicalQuery(q)
		req, err := s.newRequest(ctx, http.MethodGet, u, nil, 0, emptySHA256)
		if err != nil {
			return nil, err
		}
		resp, err := s.do(req, emptySHA256)
		if err != nil {
			return nil, err
		}
		if resp.StatusCode/100 != 2 {
			err := s3Error(resp)
			resp.Body.Close()
			return nil, err
		}
		var lr listResult
		err = xml.NewDecoder(io.LimitReader(resp.Body, 32<<20)).Decode(&lr)
		resp.Body.Close()
		if err != nil {
			return nil, fmt.Errorf("blob: s3 list: %w", err)
		}
		for _, c := range lr.Contents {
			out = append(out, Info{Key: c.Key, Size: c.Size, ETag: c.ETag, ModTime: c.LastModified})
		}
		if !lr.IsTruncated || lr.NextContinuationToken == "" {
			return out, nil
		}
		token = lr.NextContinuationToken
	}
}

// Delete removes key (a missing key is not an error).
func (s *S3) Delete(ctx context.Context, key string) error {
	if err := checkKey(key); err != nil {
		return err
	}
	req, err := s.newRequest(ctx, http.MethodDelete, s.objectURL(key), nil, 0, emptySHA256)
	if err != nil {
		return err
	}
	resp, err := s.do(req, emptySHA256)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 && resp.StatusCode != http.StatusNotFound {
		return s3Error(resp)
	}
	return nil
}

// SignedURL presigns GET or PUT on key (query-string SigV4).
func (s *S3) SignedURL(_ context.Context, key, method string, expiry time.Duration) (string, error) {
	if err := checkKey(key); err != nil {
		return "", err
	}
	if err := checkSigned(method, expiry); err != nil {
		return "", err
	}
	return PresignV4(method, s.objectURL(key), s.cfg.Credentials, s.cfg.Region, "s3", s.cfg.Now(), expiry), nil
}
