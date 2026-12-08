package blob

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

/* ───────────────────────── SigV4 vectors ───────────────────────── */

// AWS SigV4 test suite, "get-vanilla".
func TestSignV4GetVanilla(t *testing.T) {
	req, _ := http.NewRequest("GET", "https://example.amazonaws.com/", nil)
	now, _ := time.Parse(amzDateFormat, "20150830T123600Z")
	SignV4(req, Credentials{AccessKeyID: "AKIDEXAMPLE", SecretAccessKey: "wJalrXUtnFEMI/K7MDENG+bPxRfiCYEXAMPLEKEY"},
		"us-east-1", "service", emptySHA256, now)
	want := "AWS4-HMAC-SHA256 Credential=AKIDEXAMPLE/20150830/us-east-1/service/aws4_request, " +
		"SignedHeaders=host;x-amz-date, Signature=5fa00fa31553b73ebf1942676e86291e8372ff2a2260956d9b8aae1d763fbf31"
	if got := req.Header.Get("Authorization"); got != want {
		t.Fatalf("Authorization\n got %s\nwant %s", got, want)
	}
}

// The presigned URL example of the S3 documentation ("Authenticating
// Requests: Using Query Parameters").
func TestPresignV4S3Example(t *testing.T) {
	u, _ := url.Parse("https://examplebucket.s3.amazonaws.com/test.txt")
	now, _ := time.Parse(amzDateFormat, "20130524T000000Z")
	got := PresignV4("GET", u, Credentials{AccessKeyID: "AKIAIOSFODNN7EXAMPLE",
		SecretAccessKey: "wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY"}, "us-east-1", "s3", now, 86400*time.Second)
	if !strings.HasSuffix(got, "X-Amz-Signature=aeeed9bbccd4d02ee5c0109b86d86835f995330da4c265957d157751f604d404") {
		t.Fatalf("presigned URL %s", got)
	}
}

func TestUriEncode(t *testing.T) {
	if got := uriEncode("a b/c~d+é", false); got != "a%20b/c~d%2B%C3%A9" {
		t.Fatal(got)
	}
	if got := uriEncode("a/b", true); got != "a%2Fb" {
		t.Fatal(got)
	}
}

func TestValidKey(t *testing.T) {
	for _, k := range []string{"a", "uploads/doc/abc", "runs/1/log.jsonl", "x y/z"} {
		if !ValidKey(k) {
			t.Errorf("%q should be valid", k)
		}
	}
	for _, k := range []string{"", "/a", "a//b", "a/../b", "..", "a/./b", `a\b`, "a/._b", "a\x00"} {
		if ValidKey(k) {
			t.Errorf("%q should be invalid", k)
		}
	}
}

/* ───────────────────────── shared behaviour ───────────────────────── */

func testStoreBehaviour(t *testing.T, s Store, fetch func(u string, method string, body []byte) (int, []byte)) {
	ctx := context.Background()
	prefix := "t" + randHex(4) + "/"

	info, err := s.Put(ctx, prefix+"a/one.txt", strings.NewReader("hello"), &PutOptions{ContentType: "text/plain"})
	if err != nil {
		t.Fatal(err)
	}
	if info.Size != 5 || info.SHA256 != "2cf24dba5fb0a30e26e83b2ac5b9e29e1b161e5c1fa7425e73043362938b9824" {
		t.Fatalf("put info %+v", info)
	}
	data, got, err := ReadAll(ctx, s, prefix+"a/one.txt")
	if err != nil || string(data) != "hello" || got.ContentType != "text/plain" {
		t.Fatalf("get %q %+v %v", data, got, err)
	}
	st, err := s.Stat(ctx, prefix+"a/one.txt")
	if err != nil || st.Size != 5 || st.SHA256 != info.SHA256 {
		t.Fatalf("stat %+v %v", st, err)
	}
	if _, err := s.Stat(ctx, prefix+"missing"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing stat: %v", err)
	}
	if _, _, err := s.Get(ctx, prefix+"missing"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing get: %v", err)
	}
	if _, err := s.Put(ctx, "../escape", strings.NewReader("x"), nil); !errors.Is(err, ErrInvalidKey) {
		t.Fatalf("bad key: %v", err)
	}

	// Overwrite, then IfNotExists.
	if _, err := s.Put(ctx, prefix+"a/one.txt", strings.NewReader("hello again"), nil); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Put(ctx, prefix+"a/one.txt", strings.NewReader("x"), &PutOptions{IfNotExists: true}); !errors.Is(err, ErrExists) {
		t.Fatalf("if-not-exists: %v", err)
	}
	data, _, _ = ReadAll(ctx, s, prefix+"a/one.txt")
	if string(data) != "hello again" {
		t.Fatalf("after refused put: %q", data)
	}

	// A ReadSeeker body (S3 hashes then rewinds).
	f, _ := os.CreateTemp(t.TempDir(), "body")
	f.WriteString("from a file")
	f.Seek(0, io.SeekStart)
	if _, err := s.Put(ctx, prefix+"b/file.bin", f, nil); err != nil {
		t.Fatal(err)
	}
	f.Close()
	_, _ = s.Put(ctx, prefix+"a/two.txt", strings.NewReader("2"), nil)

	list, err := s.List(ctx, prefix+"a/")
	if err != nil || len(list) != 2 || list[0].Key != prefix+"a/one.txt" || list[1].Key != prefix+"a/two.txt" {
		t.Fatalf("list %v %+v", err, list)
	}
	all, _ := s.List(ctx, prefix)
	if len(all) != 3 {
		t.Fatalf("list all %d", len(all))
	}

	// Signed URLs.
	if fetch != nil {
		u, err := s.SignedURL(ctx, prefix+"a/one.txt", "GET", time.Minute)
		if err != nil {
			t.Fatal(err)
		}
		if code, body := fetch(u, "GET", nil); code != 200 || string(body) != "hello again" {
			t.Fatalf("signed GET %d %q", code, body)
		}
		if code, _ := fetch(strings.Replace(u, prefix+"a/one.txt", prefix+"a/two.txt", 1), "GET", nil); code != 403 {
			t.Fatalf("signed GET for another key: %d", code)
		}
		pu, err := s.SignedURL(ctx, prefix+"c/put.txt", "PUT", time.Minute)
		if err != nil {
			t.Fatal(err)
		}
		if code, _ := fetch(pu, "PUT", []byte("via signed put")); code != 200 {
			t.Fatalf("signed PUT %d", code)
		}
		data, _, _ = ReadAll(ctx, s, prefix+"c/put.txt")
		if string(data) != "via signed put" {
			t.Fatalf("after signed put %q", data)
		}
		if code, _ := fetch(pu, "GET", nil); code != 403 {
			t.Fatalf("PUT URL used for GET: %d", code)
		}
	}
	if _, err := s.SignedURL(ctx, prefix+"a/one.txt", "DELETE", time.Minute); err == nil {
		t.Fatal("DELETE signed URL allowed")
	}
	if _, err := s.SignedURL(ctx, prefix+"a/one.txt", "GET", 8*24*time.Hour); err == nil {
		t.Fatal("expiry over 7 days allowed")
	}

	// Content-addressed uploads dedupe.
	up1, err := PutUpload(ctx, s, "doc", strings.NewReader("same bytes"), &UploadOptions{ContentType: "text/plain"})
	if err != nil {
		t.Fatal(err)
	}
	up2, err := PutUpload(ctx, s, "doc", strings.NewReader("same bytes"), nil)
	if err != nil || up2.Key != up1.Key || !strings.HasPrefix(up1.Key, "uploads/doc/") {
		t.Fatalf("upload keys %q %q %v", up1.Key, up2.Key, err)
	}
	if err := VerifyContent(ctx, s, up1.Key, strings.TrimPrefix(up1.Key, "uploads/doc/")); err != nil {
		t.Fatal(err)
	}

	// Write-once.
	wo := WriteOnce(s)
	key := prefix + "audit/2026-12.jsonl"
	if _, err := wo.Put(ctx, key, strings.NewReader("{}"), nil); err != nil {
		t.Fatal(err)
	}
	if _, err := wo.Put(ctx, key, strings.NewReader("tampered"), nil); !errors.Is(err, ErrExists) {
		t.Fatalf("write-once overwrite: %v", err)
	}
	if err := wo.Delete(ctx, key); !errors.Is(err, ErrWriteOnce) {
		t.Fatalf("write-once delete: %v", err)
	}
	if _, err := wo.SignedURL(ctx, key, "PUT", time.Minute); !errors.Is(err, ErrWriteOnce) {
		t.Fatalf("write-once signed put: %v", err)
	}

	// Cleanup / delete.
	for _, k := range []string{prefix + "a/one.txt", prefix + "a/two.txt", prefix + "b/file.bin", prefix + "c/put.txt", key, up1.Key} {
		if err := s.Delete(ctx, k); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Delete(ctx, prefix+"never-existed"); err != nil {
		t.Fatalf("delete missing: %v", err)
	}
	if left, _ := s.List(ctx, prefix); len(left) != 0 {
		t.Fatalf("left after delete: %+v", left)
	}
}

func httpFetch(u, method string, body []byte) (int, []byte) {
	req, _ := http.NewRequest(method, u, bytes.NewReader(body))
	if body == nil {
		req.Body = nil
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return 0, nil
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, data
}

/* ───────────────────────── FS ───────────────────────── */

func TestFSStore(t *testing.T) {
	key := bytes.Repeat([]byte("k"), 32)
	mux := http.NewServeMux()
	srv := httptest.NewServer(mux)
	defer srv.Close()
	fs, err := NewFS(t.TempDir(), FSOptions{SigningKey: key, BaseURL: srv.URL + "/blob"})
	if err != nil {
		t.Fatal(err)
	}
	mux.Handle("/blob/", http.StripPrefix("/blob", fs.Handler()))
	testStoreBehaviour(t, fs, httpFetch)
}

func TestFSSignedURLExpiry(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	fs, _ := NewFS(t.TempDir(), FSOptions{SigningKey: bytes.Repeat([]byte("k"), 32), BaseURL: "https://a.example/blob",
		Now: func() time.Time { return now }})
	u, _ := fs.SignedURL(context.Background(), "x/y.txt", "GET", time.Minute)
	pu, _ := url.Parse(u)
	if pu.Path != "/blob/x/y.txt" {
		t.Fatal(pu.Path)
	}
	if err := fs.VerifySigned("GET", "x/y.txt", pu.Query()); err != nil {
		t.Fatal(err)
	}
	now = now.Add(2 * time.Minute)
	if err := fs.VerifySigned("GET", "x/y.txt", pu.Query()); !errors.Is(err, ErrBadSigned) {
		t.Fatalf("expired: %v", err)
	}
	if _, err := NewFS(t.TempDir(), FSOptions{SigningKey: []byte("short")}); err == nil {
		t.Fatal("short key accepted")
	}
}

func TestFSIgnoresAppleDoubleAndTemp(t *testing.T) {
	dir := t.TempDir()
	fs, _ := NewFS(dir, FSOptions{})
	ctx := context.Background()
	_, _ = fs.Put(ctx, "logs/run.jsonl", strings.NewReader("{}"), nil)
	_ = os.WriteFile(filepath.Join(dir, "data", "logs", "._run.jsonl"), []byte{0, 5, 22, 7}, 0o600)
	_ = os.WriteFile(filepath.Join(dir, "data", "logs", ".tmp-run.jsonl-1"), []byte("partial"), 0o600)
	list, err := fs.List(ctx, "")
	if err != nil || len(list) != 1 || list[0].Key != "logs/run.jsonl" {
		t.Fatalf("%v %+v", err, list)
	}
}

func TestFSConcurrentIfNotExists(t *testing.T) {
	fs, _ := NewFS(t.TempDir(), FSOptions{})
	var wg sync.WaitGroup
	var mu sync.Mutex
	wins := 0
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, err := fs.Put(context.Background(), "once", strings.NewReader(strconv.Itoa(i)), &PutOptions{IfNotExists: true})
			if err == nil {
				mu.Lock()
				wins++
				mu.Unlock()
			} else if !errors.Is(err, ErrExists) {
				t.Error(err)
			}
		}(i)
	}
	wg.Wait()
	if wins != 1 {
		t.Fatalf("%d writers won", wins)
	}
}

/* ───────────────────────── S3 fake ───────────────────────── */

// fakeS3 is a path-style S3 that verifies SigV4 (header and query forms)
// with the request it actually received, and implements PUT (with
// If-None-Match), GET, HEAD, DELETE and ListObjectsV2 (paged by 2).
type fakeS3 struct {
	t      *testing.T
	creds  Credentials
	bucket string
	mu     sync.Mutex
	objs   map[string]fakeObj
	signed int
}

type fakeObj struct {
	data []byte
	ct   string
	sha  string
	mod  time.Time
}

func (f *fakeS3) verify(r *http.Request) bool {
	if q := r.URL.Query(); q.Get("X-Amz-Signature") != "" {
		amzDate, _ := time.Parse(amzDateFormat, q.Get("X-Amz-Date"))
		exp, _ := strconv.Atoi(q.Get("X-Amz-Expires"))
		if time.Now().After(amzDate.Add(time.Duration(exp) * time.Second)) {
			return false
		}
		sig := q.Get("X-Amz-Signature")
		u := *r.URL
		u.Host = r.Host
		q.Del("X-Amz-Signature")
		for _, k := range []string{"X-Amz-Algorithm", "X-Amz-Credential", "X-Amz-Date", "X-Amz-Expires", "X-Amz-SignedHeaders", "X-Amz-Security-Token"} {
			q.Del(k)
		}
		u.RawQuery = q.Encode()
		re := PresignV4(r.Method, &u, f.creds, "us-east-1", "s3", amzDate, time.Duration(exp)*time.Second)
		return strings.HasSuffix(re, "X-Amz-Signature="+sig)
	}
	auth := r.Header.Get("Authorization")
	amzDate, err := time.Parse(amzDateFormat, r.Header.Get("X-Amz-Date"))
	if err != nil || !strings.HasPrefix(auth, sigV4Algorithm) {
		return false
	}
	// Rebuild with exactly the signed headers.
	i := strings.Index(auth, "SignedHeaders=")
	names := strings.Split(strings.SplitN(auth[i+len("SignedHeaders="):], ",", 2)[0], ";")
	re, _ := http.NewRequest(r.Method, "http://"+r.Host+r.URL.RequestURI(), nil)
	re.URL.Path, re.URL.RawPath = r.URL.Path, r.URL.RawPath
	re.Host = r.Host
	for _, n := range names {
		if n != "host" && n != "x-amz-date" {
			re.Header.Set(n, r.Header.Get(n))
		}
	}
	SignV4(re, f.creds, "us-east-1", "s3", r.Header.Get("X-Amz-Content-Sha256"), amzDate)
	return re.Header.Get("Authorization") == auth
}

func (f *fakeS3) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if !f.verify(r) {
		w.WriteHeader(http.StatusForbidden)
		fmt.Fprint(w, `<Error><Code>SignatureDoesNotMatch</Code><Message>bad signature</Message></Error>`)
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.signed++
	path := strings.TrimPrefix(r.URL.Path, "/"+f.bucket)
	key := strings.TrimPrefix(path, "/")
	if key == "" && r.Method == http.MethodGet {
		f.list(w, r)
		return
	}
	switch r.Method {
	case http.MethodPut:
		body, _ := io.ReadAll(r.Body)
		if ph := r.Header.Get("X-Amz-Content-Sha256"); ph != "" && ph != unsignedPayload && ph != sha256Hex(body) {
			w.WriteHeader(http.StatusBadRequest)
			fmt.Fprint(w, `<Error><Code>XAmzContentSHA256Mismatch</Code></Error>`)
			return
		}
		if _, ok := f.objs[key]; ok && r.Header.Get("If-None-Match") == "*" {
			w.WriteHeader(http.StatusPreconditionFailed)
			fmt.Fprint(w, `<Error><Code>PreconditionFailed</Code></Error>`)
			return
		}
		f.objs[key] = fakeObj{data: body, ct: r.Header.Get("Content-Type"), sha: r.Header.Get("X-Amz-Meta-Sha256"), mod: time.Now()}
		w.Header().Set("ETag", `"`+sha256Hex(body)[:32]+`"`)
	case http.MethodGet, http.MethodHead:
		o, ok := f.objs[key]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Length", strconv.Itoa(len(o.data)))
		if o.ct != "" {
			w.Header().Set("Content-Type", o.ct)
		}
		if o.sha != "" {
			w.Header().Set("X-Amz-Meta-Sha256", o.sha)
		}
		w.Header().Set("Last-Modified", o.mod.UTC().Format(http.TimeFormat))
		if r.Method == http.MethodGet {
			w.Write(o.data)
		}
	case http.MethodDelete:
		delete(f.objs, key)
		w.WriteHeader(http.StatusNoContent)
	default:
		w.WriteHeader(http.StatusMethodNotAllowed)
	}
}

func (f *fakeS3) list(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	var keys []string
	for k := range f.objs {
		if strings.HasPrefix(k, q.Get("prefix")) {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	start, _ := strconv.Atoi(q.Get("continuation-token"))
	type content struct {
		Key          string
		LastModified time.Time
		Size         int
	}
	res := struct {
		XMLName               xml.Name `xml:"ListBucketResult"`
		Contents              []content
		IsTruncated           bool
		NextContinuationToken string `xml:",omitempty"`
	}{}
	end := min(start+2, len(keys))
	for _, k := range keys[start:end] {
		res.Contents = append(res.Contents, content{k, f.objs[k].mod, len(f.objs[k].data)})
	}
	if end < len(keys) {
		res.IsTruncated, res.NextContinuationToken = true, strconv.Itoa(end)
	}
	xml.NewEncoder(w).Encode(res)
}

func TestS3StoreAgainstFake(t *testing.T) {
	creds := Credentials{AccessKeyID: "AKIDTEST", SecretAccessKey: "secret/test+key"}
	fake := &fakeS3{t: t, creds: creds, bucket: "factory", objs: map[string]fakeObj{}}
	srv := httptest.NewServer(fake)
	defer srv.Close()
	s, err := NewS3(S3Config{Endpoint: srv.URL, Bucket: "factory", Credentials: creds, PathStyle: true})
	if err != nil {
		t.Fatal(err)
	}
	testStoreBehaviour(t, s, httpFetch)

	// Keys with spaces and unicode survive signing.
	ctx := context.Background()
	if _, err := s.Put(ctx, "odd keys/naïve file+1.txt", strings.NewReader("ok"), nil); err != nil {
		t.Fatal(err)
	}
	if data, _, err := ReadAll(ctx, s, "odd keys/naïve file+1.txt"); err != nil || string(data) != "ok" {
		t.Fatalf("%q %v", data, err)
	}

	// Wrong credentials are refused by the fake.
	bad, _ := NewS3(S3Config{Endpoint: srv.URL, Bucket: "factory", PathStyle: true,
		Credentials: Credentials{AccessKeyID: "AKIDTEST", SecretAccessKey: "wrong"}})
	var se *S3Error
	if _, err := bad.Stat(ctx, "odd keys/naïve file+1.txt"); !errors.As(err, &se) || se.Status != 403 {
		t.Fatalf("bad creds: %v", err)
	}
	// Buffer cap for non-seekable readers.
	small, _ := NewS3(S3Config{Endpoint: srv.URL, Bucket: "factory", PathStyle: true, Credentials: creds, MaxBufferBytes: 4})
	if _, err := small.Put(ctx, "big", io.MultiReader(strings.NewReader("12345")), nil); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("buffer cap: %v", err)
	}
}

func TestS3VirtualHostURL(t *testing.T) {
	s, _ := NewS3(S3Config{Endpoint: "https://s3.eu-west-1.amazonaws.com", Region: "eu-west-1", Bucket: "evidence",
		Credentials: Credentials{AccessKeyID: "A", SecretAccessKey: "B"}})
	u := s.objectURL("runs/a b.txt")
	if u.Host != "evidence.s3.eu-west-1.amazonaws.com" || u.EscapedPath() != "/runs/a%20b.txt" {
		t.Fatalf("%s %s", u.Host, u.EscapedPath())
	}
	if s.objectURL("").EscapedPath() != "/" {
		t.Fatal(s.objectURL("").EscapedPath())
	}
	ps, _ := NewS3(S3Config{Endpoint: "http://127.0.0.1:9000", Bucket: "b", PathStyle: true,
		Credentials: Credentials{AccessKeyID: "A", SecretAccessKey: "B"}})
	if p := ps.objectURL("").EscapedPath(); p != "/b" {
		t.Fatal(p)
	}
}

// TestS3Real runs the shared behaviour against a real S3-compatible store
// when GOFLOW_TEST_S3_ENDPOINT and GOFLOW_TEST_S3_BUCKET are set.
func TestS3Real(t *testing.T) {
	cfg, ok := S3ConfigFromEnv("GOFLOW_TEST_S3_")
	if !ok {
		t.Skip("set GOFLOW_TEST_S3_ENDPOINT, _BUCKET, _ACCESS_KEY_ID, _SECRET_ACCESS_KEY (and _REGION, _PATH_STYLE) to run")
	}
	s, err := NewS3(cfg)
	if err != nil {
		t.Fatal(err)
	}
	testStoreBehaviour(t, s, httpFetch)
}

func sha256Hex(b []byte) string {
	h := sha256Sum(b)
	return hex.EncodeToString(h[:])
}

func randHex(n int) string {
	b := make([]byte, n)
	rand.Read(b)
	return hex.EncodeToString(b)
}

func sha256Sum(b []byte) [32]byte { return sha256.Sum256(b) }
