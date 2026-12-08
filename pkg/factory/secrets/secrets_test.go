package secrets

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

var ctx = context.Background()

func TestParseRef(t *testing.T) {
	cases := []struct {
		in   string
		want Ref
		ok   bool
	}{
		{"secret://goflow/anthropic/team-a", Ref{SchemeSecret, "goflow/anthropic/team-a", ""}, true},
		{"secret://db/password#3", Ref{SchemeSecret, "db/password", "3"}, true},
		{"key://goflow-qa-receipt", Ref{SchemeKey, "goflow-qa-receipt", ""}, true},
		{"vault://x", Ref{}, false},
		{"secret://", Ref{}, false},
		{"secret:///abs", Ref{}, false},
		{"secret://a/../b", Ref{}, false},
		{"secret://a b", Ref{}, false},
		{"plain", Ref{}, false},
	}
	for _, c := range cases {
		got, err := ParseRef(c.in)
		if (err == nil) != c.ok || got != c.want {
			t.Errorf("%q: %+v %v", c.in, got, err)
		}
		if c.ok && got.String() != c.in {
			t.Errorf("%q round trips as %q", c.in, got.String())
		}
	}
	if !IsRef("key://x") || IsRef("https://x") {
		t.Fatal("IsRef")
	}
}

func TestEnvStoreAndResolve(t *testing.T) {
	env := map[string]string{"GF_GOFLOW_ANTHROPIC_TEAM_A": "sk-1"}
	s := EnvStore{Prefix: "GF_", Lookup: func(k string) (string, bool) { v, ok := env[k]; return v, ok }}
	if s.EnvName("goflow/anthropic/team-a") != "GF_GOFLOW_ANTHROPIC_TEAM_A" {
		t.Fatal(s.EnvName("goflow/anthropic/team-a"))
	}
	v, err := Resolve(ctx, s, "secret://goflow/anthropic/team-a")
	if err != nil || string(v) != "sk-1" {
		t.Fatalf("%q %v", v, err)
	}
	if _, err := Resolve(ctx, s, "secret://nope"); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
	if _, err := Resolve(ctx, s, "secret://goflow/anthropic/team-a#2"); err == nil {
		t.Fatal("a version pin was satisfied by an unversioned store")
	}
	if _, err := Resolve(ctx, s, "key://goflow/anthropic/team-a"); err == nil {
		t.Fatal("Resolve read a key")
	}
	t.Setenv("GOFLOW_SECRET_X", "from-os")
	if v, _ := Resolve(ctx, EnvStore{Prefix: "GOFLOW_SECRET_"}, "secret://x"); string(v) != "from-os" {
		t.Fatal("os env")
	}
	if (Secret{Value: []byte("hunter2")}).String() == "" || strings.Contains((Secret{Value: []byte("hunter2")}).String(), "hunter2") {
		t.Fatal("String leaks the value")
	}
}

func TestFileStore(t *testing.T) {
	t.Setenv("GF_FILE_KEY", GenerateFileKey())
	path := filepath.Join(t.TempDir(), "s", "secrets.enc")
	fs := NewFileStore(path, "GF_FILE_KEY")
	if _, err := fs.Get(ctx, "a"); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
	v1, err := fs.Put(ctx, "goflow/db", []byte("pw-1"))
	if err != nil || v1 != "1" {
		t.Fatalf("%q %v", v1, err)
	}
	v2, _ := fs.Put(ctx, "goflow/db", []byte("pw-2"))
	if v2 != "2" {
		t.Fatal(v2)
	}
	_, _ = fs.Put(ctx, "other", []byte("x"))
	s, err := fs.Get(ctx, "goflow/db")
	if err != nil || string(s.Value) != "pw-2" || s.Version != "2" || s.UpdatedAt.IsZero() {
		t.Fatalf("%v %v", s, err)
	}
	if got, _ := Resolve(ctx, fs, "secret://goflow/db#2"); string(got) != "pw-2" {
		t.Fatal("pinned version")
	}
	if _, err := Resolve(ctx, fs, "secret://goflow/db#1"); err == nil {
		t.Fatal("an old pin resolved")
	}
	info, _ := os.Stat(path)
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v", info.Mode().Perm())
	}
	raw, _ := os.ReadFile(path)
	if strings.Contains(string(raw), "pw-2") || strings.Contains(string(raw), "goflow/db") {
		t.Fatal("plaintext on disk")
	}
	entries, _ := os.ReadDir(filepath.Dir(path))
	if len(entries) != 1 {
		t.Fatalf("temporary files left: %v", entries)
	}
	names, _ := fs.List(ctx)
	if strings.Join(names, ",") != "goflow/db,other" {
		t.Fatal(names)
	}
	if err := fs.Delete(ctx, "other"); err != nil {
		t.Fatal(err)
	}
	if err := fs.Delete(ctx, "other"); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
	// The wrong key, no key, a bad key.
	t.Setenv("GF_OTHER_KEY", GenerateFileKey())
	if _, err := NewFileStore(path, "GF_OTHER_KEY").Get(ctx, "goflow/db"); err == nil || !strings.Contains(err.Error(), "does not decrypt") {
		t.Fatalf("wrong key: %v", err)
	}
	if _, err := NewFileStore(path, "GF_UNSET_KEY").Get(ctx, "goflow/db"); err == nil {
		t.Fatal("no key")
	}
	t.Setenv("GF_SHORT_KEY", "c2hvcnQ=")
	if _, err := NewFileStore(path, "GF_SHORT_KEY").Get(ctx, "goflow/db"); err == nil {
		t.Fatal("short key")
	}
	// A hex key works too.
	t.Setenv("GF_HEX_KEY", strings.Repeat("ab", 32))
	hs := NewFileStore(filepath.Join(t.TempDir(), "h"), "GF_HEX_KEY")
	if _, err := hs.Put(ctx, "a", []byte("b")); err != nil {
		t.Fatal(err)
	}
	// Concurrent writers do not lose updates.
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, _ = fs.Put(ctx, "c"+strconv.Itoa(i), []byte("v"))
		}(i)
	}
	wg.Wait()
	if names, _ := fs.List(ctx); len(names) != 9 {
		t.Fatalf("lost writes: %v", names)
	}
}

// fakeVault is a KV v2 engine at mount "kv".
func fakeVault(t *testing.T, token string) *httptest.Server {
	type ver struct {
		data map[string]any
		at   time.Time
	}
	var mu sync.Mutex
	store := map[string][]ver{}
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if r.Header.Get("X-Vault-Token") != token {
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"errors":["permission denied"]}`))
			return
		}
		if r.Header.Get("X-Vault-Namespace") != "team" {
			t.Errorf("namespace %q", r.Header.Get("X-Vault-Namespace"))
		}
		var name string
		switch {
		case strings.HasPrefix(r.URL.Path, "/v1/kv/data/"):
			name = strings.TrimPrefix(r.URL.Path, "/v1/kv/data/")
		case strings.HasPrefix(r.URL.Path, "/v1/kv/metadata/") && r.Method == http.MethodDelete:
			name = strings.TrimPrefix(r.URL.Path, "/v1/kv/metadata/")
			if _, ok := store[name]; !ok {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			delete(store, name)
			w.WriteHeader(http.StatusNoContent)
			return
		default:
			w.WriteHeader(http.StatusNotFound)
			return
		}
		switch r.Method {
		case http.MethodGet:
			vs := store[name]
			if len(vs) == 0 {
				w.WriteHeader(http.StatusNotFound)
				_, _ = w.Write([]byte(`{"errors":[]}`))
				return
			}
			v := vs[len(vs)-1]
			_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{
				"data": v.data, "metadata": map[string]any{"version": len(vs), "created_time": v.at},
			}})
		case http.MethodPost:
			var body struct {
				Data map[string]any `json:"data"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			store[name] = append(store[name], ver{data: body.Data, at: time.Now().UTC()})
			_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{"version": len(store[name])}})
		}
	}))
}

func TestVaultStore(t *testing.T) {
	srv := fakeVault(t, "s.token")
	defer srv.Close()
	v := &VaultStore{Addr: srv.URL, Mount: "kv", Token: "s.token", Namespace: "team"}
	if _, err := v.Get(ctx, "goflow/anthropic/team-a"); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
	ver, err := v.Put(ctx, "goflow/anthropic/team-a", []byte("sk-1"))
	if err != nil || ver != "1" {
		t.Fatalf("%q %v", ver, err)
	}
	_, _ = v.Put(ctx, "goflow/anthropic/team-a", []byte("sk-2"))
	s, err := v.Get(ctx, "goflow/anthropic/team-a")
	if err != nil || string(s.Value) != "sk-2" || s.Version != "2" {
		t.Fatalf("%v %v", s, err)
	}
	if got, err := Resolve(ctx, v, "secret://goflow/anthropic/team-a#2"); err != nil || string(got) != "sk-2" {
		t.Fatal(err)
	}
	other := *v
	other.Field = "password"
	if _, err := other.Get(ctx, "goflow/anthropic/team-a"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing field: %v", err)
	}
	bad := *v
	bad.Token = "wrong"
	if _, err := bad.Get(ctx, "goflow/anthropic/team-a"); err == nil || !strings.Contains(err.Error(), "permission denied") {
		t.Fatalf("bad token: %v", err)
	}
	if err := v.Delete(ctx, "goflow/anthropic/team-a"); err != nil {
		t.Fatal(err)
	}
	if err := v.Delete(ctx, "goflow/anthropic/team-a"); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
}

func TestExecStore(t *testing.T) {
	x := ExecStore{Command: []string{"printf", "%s\\n", "value-of-{name}"}}
	s, err := x.Get(ctx, "db/pw")
	if err != nil || string(s.Value) != "value-of-db/pw" {
		t.Fatalf("%q %v", s.Value, err)
	}
	nf := ExecStore{Command: []string{"sh", "-c", "echo 'An error occurred (ResourceNotFoundException)' >&2; exit 254"}}
	if _, err := nf.Get(ctx, "x"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("not found: %v", err)
	}
	fail := ExecStore{Command: []string{"sh", "-c", "echo boom >&2; exit 3"}}
	if _, err := fail.Get(ctx, "x"); err == nil || errors.Is(err, ErrNotFound) || !strings.Contains(err.Error(), "boom") {
		t.Fatalf("failure: %v", err)
	}
	if _, err := x.Get(ctx, "--help"); err == nil {
		t.Fatal("a flag-like name ran")
	}
	slow := ExecStore{Command: []string{"sleep", "5"}, Timeout: 50 * time.Millisecond}
	if _, err := slow.Get(ctx, "x"); err == nil {
		t.Fatal("timeout")
	}
	if _, err := (ExecStore{}).Get(ctx, "x"); err == nil {
		t.Fatal("no command")
	}
	env := ExecStore{Command: []string{"sh", "-c", "printf %s \"$GF_TEST_VAR\""}, Env: []string{"GF_TEST_VAR=ok"}}
	if s, _ := env.Get(ctx, "x"); string(s.Value) != "ok" {
		t.Fatalf("env %q", s.Value)
	}
}

type countingStore struct {
	n   atomic.Int32
	err error
}

func (c *countingStore) Get(context.Context, string) (Secret, error) {
	c.n.Add(1)
	if c.err != nil {
		return Secret{}, c.err
	}
	return Secret{Value: []byte("v"), Version: "1"}, nil
}

func TestCached(t *testing.T) {
	inner := &countingStore{}
	now := time.Unix(0, 0)
	c := NewCached(inner, time.Minute)
	c.Now = func() time.Time { return now }
	for i := 0; i < 3; i++ {
		if _, err := c.Get(ctx, "a"); err != nil {
			t.Fatal(err)
		}
	}
	if inner.n.Load() != 1 {
		t.Fatalf("%d backend reads", inner.n.Load())
	}
	now = now.Add(time.Minute)
	_, _ = c.Get(ctx, "a")
	if inner.n.Load() != 2 {
		t.Fatal("expired entry served")
	}
	c.Invalidate("a")
	_, _ = c.Get(ctx, "a")
	c.Invalidate()
	_, _ = c.Get(ctx, "a")
	if inner.n.Load() != 4 {
		t.Fatalf("invalidate: %d", inner.n.Load())
	}
	failing := NewCached(&countingStore{err: ErrNotFound}, time.Minute)
	_, _ = failing.Get(ctx, "a")
	_, _ = failing.Get(ctx, "a")
	if failing.Store.(*countingStore).n.Load() != 2 {
		t.Fatal("an error was cached")
	}
	if len(Fingerprint([]byte("x"))) != 12 {
		t.Fatal("fingerprint")
	}
}

func TestEd25519(t *testing.T) {
	_, priv, _ := ed25519.GenerateKey(rand.Reader)
	der, _ := x509.MarshalPKCS8PrivateKey(priv)
	pemKey := string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}))
	env := map[string]string{
		"K_PEM":  pemKey,
		"K_SEED": base64.StdEncoding.EncodeToString(priv.Seed()),
		"K_BAD":  "nope",
	}
	s := EnvStore{Prefix: "K_", Lookup: func(k string) (string, bool) { v, ok := env[k]; return v, ok }}
	for _, ref := range []string{"key://pem", "key://seed"} {
		got, err := Ed25519(ctx, s, ref)
		if err != nil || !got.Equal(priv) {
			t.Fatalf("%s: %v", ref, err)
		}
	}
	if _, err := Ed25519(ctx, s, "key://bad"); err == nil {
		t.Fatal("bad key")
	}
	if _, err := Ed25519(ctx, s, "secret://pem"); err == nil {
		t.Fatal("secret:// accepted as a key")
	}
}
