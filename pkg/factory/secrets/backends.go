package secrets

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

/* ───────────────────────── environment ───────────────────────── */

// EnvStore reads secrets from environment variables. A name maps to
// Prefix + the name upper-cased with every non-alphanumeric byte replaced
// by "_": with Prefix "GOFLOW_SECRET_", "goflow/anthropic/team-a" is
// GOFLOW_SECRET_GOFLOW_ANTHROPIC_TEAM_A. Version is always "".
type EnvStore struct {
	Prefix string
	// Lookup defaults to os.LookupEnv.
	Lookup func(string) (string, bool)
}

// EnvName returns the variable a name maps to.
func (e EnvStore) EnvName(name string) string {
	var b strings.Builder
	b.WriteString(e.Prefix)
	for _, r := range strings.ToUpper(name) {
		if (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	return b.String()
}

func (e EnvStore) Get(_ context.Context, name string) (Secret, error) {
	lookup := e.Lookup
	if lookup == nil {
		lookup = os.LookupEnv
	}
	v, ok := lookup(e.EnvName(name))
	if !ok {
		return Secret{}, fmt.Errorf("%w: %s (env %s)", ErrNotFound, name, e.EnvName(name))
	}
	return Secret{Value: []byte(v)}, nil
}

/* ───────────────────────── encrypted file ───────────────────────── */

// FileStore keeps secrets in one file encrypted with AES-256-GCM. The
// 32-byte key is read from the environment variable KeyEnv (standard
// base64 or hex). Every write replaces the file atomically (a temporary
// file, fsync, rename) with mode 0600. Each Put bumps the secret's version.
type FileStore struct {
	Path   string
	KeyEnv string

	mu sync.Mutex
}

const fileMagic = "GOFLOWSEC1"

type fileEntry struct {
	Value     []byte    `json:"value"`
	Version   int       `json:"version"`
	UpdatedAt time.Time `json:"updated_at"`
}

// NewFileStore returns a store over path whose key is in keyEnv.
func NewFileStore(path, keyEnv string) *FileStore { return &FileStore{Path: path, KeyEnv: keyEnv} }

// GenerateFileKey returns a new random key in standard base64, ready to put
// in the key environment variable.
func GenerateFileKey() string {
	k := make([]byte, 32)
	_, _ = rand.Read(k)
	return base64.StdEncoding.EncodeToString(k)
}

func (f *FileStore) aead() (cipher.AEAD, error) {
	raw := strings.TrimSpace(os.Getenv(f.KeyEnv))
	if raw == "" {
		return nil, fmt.Errorf("secrets: the file store key %s is not set", f.KeyEnv)
	}
	key, err := base64.StdEncoding.DecodeString(raw)
	if err != nil || len(key) != 32 {
		key, err = hex.DecodeString(raw)
	}
	if err != nil || len(key) != 32 {
		return nil, fmt.Errorf("secrets: %s must hold 32 bytes in base64 or hex", f.KeyEnv)
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

func (f *FileStore) load(aead cipher.AEAD) (map[string]fileEntry, error) {
	data, err := os.ReadFile(f.Path)
	if errors.Is(err, os.ErrNotExist) {
		return map[string]fileEntry{}, nil
	}
	if err != nil {
		return nil, err
	}
	if !bytes.HasPrefix(data, []byte(fileMagic)) || len(data) < len(fileMagic)+aead.NonceSize() {
		return nil, fmt.Errorf("secrets: %s is not a secrets file", f.Path)
	}
	data = data[len(fileMagic):]
	nonce, ct := data[:aead.NonceSize()], data[aead.NonceSize():]
	plain, err := aead.Open(nil, nonce, ct, []byte(fileMagic))
	if err != nil {
		return nil, fmt.Errorf("secrets: %s does not decrypt with %s", f.Path, f.KeyEnv)
	}
	out := map[string]fileEntry{}
	if err := json.Unmarshal(plain, &out); err != nil {
		return nil, fmt.Errorf("secrets: %s: %w", f.Path, err)
	}
	return out, nil
}

func (f *FileStore) save(aead cipher.AEAD, m map[string]fileEntry) error {
	plain, err := json.Marshal(m)
	if err != nil {
		return err
	}
	nonce := make([]byte, aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return err
	}
	out := append([]byte(fileMagic), nonce...)
	out = aead.Seal(out, nonce, plain, []byte(fileMagic))
	dir := filepath.Dir(f.Path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".secrets-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name()) // a no-op after the rename
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(out); err != nil {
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
	return os.Rename(tmp.Name(), f.Path)
}

func (f *FileStore) Get(_ context.Context, name string) (Secret, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	aead, err := f.aead()
	if err != nil {
		return Secret{}, err
	}
	m, err := f.load(aead)
	if err != nil {
		return Secret{}, err
	}
	e, ok := m[name]
	if !ok {
		return Secret{}, fmt.Errorf("%w: %s", ErrNotFound, name)
	}
	return Secret{Value: e.Value, Version: strconv.Itoa(e.Version), UpdatedAt: e.UpdatedAt}, nil
}

func (f *FileStore) Put(_ context.Context, name string, value []byte) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	aead, err := f.aead()
	if err != nil {
		return "", err
	}
	m, err := f.load(aead)
	if err != nil {
		return "", err
	}
	e := m[name]
	e.Value, e.Version, e.UpdatedAt = append([]byte(nil), value...), e.Version+1, time.Now().UTC()
	m[name] = e
	if err := f.save(aead, m); err != nil {
		return "", err
	}
	return strconv.Itoa(e.Version), nil
}

func (f *FileStore) Delete(_ context.Context, name string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	aead, err := f.aead()
	if err != nil {
		return err
	}
	m, err := f.load(aead)
	if err != nil {
		return err
	}
	if _, ok := m[name]; !ok {
		return fmt.Errorf("%w: %s", ErrNotFound, name)
	}
	delete(m, name)
	return f.save(aead, m)
}

// List returns the names held, sorted.
func (f *FileStore) List(context.Context) ([]string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	aead, err := f.aead()
	if err != nil {
		return nil, err
	}
	m, err := f.load(aead)
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out, nil
}

/* ───────────────────────── Vault KV v2 ───────────────────────── */

// VaultStore reads and writes a HashiCorp Vault (or OpenBao) KV version 2
// engine over HTTP with a token.
type VaultStore struct {
	// Addr is the server, e.g. "https://vault.internal:8200".
	Addr string
	// Mount is the KV v2 mount path; default "secret".
	Mount string
	// Token is the Vault token (resolve it from another store; never
	// configure it inline).
	Token string
	// Namespace sets X-Vault-Namespace (Vault Enterprise / HCP).
	Namespace string
	// Field is the key inside the secret's data that holds the value;
	// default "value".
	Field string
	// Client defaults to a client with a 15 s timeout.
	Client *http.Client
}

func (v *VaultStore) url(kind, name string) string {
	mount := v.Mount
	if mount == "" {
		mount = "secret"
	}
	esc := make([]string, 0, 4)
	for _, p := range strings.Split(name, "/") {
		esc = append(esc, url.PathEscape(p))
	}
	return strings.TrimRight(v.Addr, "/") + "/v1/" + strings.Trim(mount, "/") + "/" + kind + "/" + strings.Join(esc, "/")
}

func (v *VaultStore) field() string {
	if v.Field == "" {
		return "value"
	}
	return v.Field
}

func (v *VaultStore) do(ctx context.Context, method, u string, body any, out any) (int, error) {
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return 0, err
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, u, rd)
	if err != nil {
		return 0, err
	}
	req.Header.Set("X-Vault-Token", v.Token)
	if v.Namespace != "" {
		req.Header.Set("X-Vault-Namespace", v.Namespace)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	c := v.Client
	if c == nil {
		c = &http.Client{Timeout: 15 * time.Second}
	}
	resp, err := c.Do(req)
	if err != nil {
		return 0, fmt.Errorf("secrets: vault: %w", err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if resp.StatusCode >= 300 {
		var e struct {
			Errors []string `json:"errors"`
		}
		_ = json.Unmarshal(raw, &e)
		return resp.StatusCode, fmt.Errorf("secrets: vault %s: HTTP %d %s", method, resp.StatusCode, strings.Join(e.Errors, "; "))
	}
	if out != nil && len(raw) > 0 {
		if err := json.Unmarshal(raw, out); err != nil {
			return resp.StatusCode, fmt.Errorf("secrets: vault: %w", err)
		}
	}
	return resp.StatusCode, nil
}

func (v *VaultStore) Get(ctx context.Context, name string) (Secret, error) {
	var out struct {
		Data struct {
			Data     map[string]any `json:"data"`
			Metadata struct {
				Version     int       `json:"version"`
				CreatedTime time.Time `json:"created_time"`
			} `json:"metadata"`
		} `json:"data"`
	}
	code, err := v.do(ctx, http.MethodGet, v.url("data", name), nil, &out)
	if code == http.StatusNotFound {
		return Secret{}, fmt.Errorf("%w: %s", ErrNotFound, name)
	}
	if err != nil {
		return Secret{}, err
	}
	raw, ok := out.Data.Data[v.field()]
	if !ok || out.Data.Data == nil {
		return Secret{}, fmt.Errorf("%w: %s has no field %q", ErrNotFound, name, v.field())
	}
	s, ok := raw.(string)
	if !ok {
		return Secret{}, fmt.Errorf("secrets: vault %s field %q is not a string", name, v.field())
	}
	return Secret{Value: []byte(s), Version: strconv.Itoa(out.Data.Metadata.Version), UpdatedAt: out.Data.Metadata.CreatedTime}, nil
}

func (v *VaultStore) Put(ctx context.Context, name string, value []byte) (string, error) {
	var out struct {
		Data struct {
			Version int `json:"version"`
		} `json:"data"`
	}
	_, err := v.do(ctx, http.MethodPost, v.url("data", name), map[string]any{"data": map[string]string{v.field(): string(value)}}, &out)
	if err != nil {
		return "", err
	}
	return strconv.Itoa(out.Data.Version), nil
}

// Delete removes every version and the metadata of a secret.
func (v *VaultStore) Delete(ctx context.Context, name string) error {
	code, err := v.do(ctx, http.MethodDelete, v.url("metadata", name), nil, nil)
	if code == http.StatusNotFound {
		return fmt.Errorf("%w: %s", ErrNotFound, name)
	}
	return err
}

/* ───────────────────────── exec ───────────────────────── */

// ExecStore runs a command to read a secret, with no shell: each argument
// has "{name}" replaced by the secret's name, and the command's standard
// output (one trailing newline trimmed) is the value. For example AWS
// Secrets Manager:
//
//	ExecStore{Command: []string{"aws", "secretsmanager", "get-secret-value",
//	    "--secret-id", "{name}", "--query", "SecretString", "--output", "text"}}
//
// A non-zero exit whose output contains one of NotFoundMarkers is
// ErrNotFound. Version is always "".
type ExecStore struct {
	Command []string
	// Env is added to the process's environment.
	Env []string
	// Timeout defaults to 30 s.
	Timeout time.Duration
	// NotFoundMarkers default to "ResourceNotFound", "NOT_FOUND", "not found".
	NotFoundMarkers []string
}

func (x ExecStore) Get(ctx context.Context, name string) (Secret, error) {
	if len(x.Command) == 0 {
		return Secret{}, errors.New("secrets: exec store has no command")
	}
	if strings.HasPrefix(name, "-") {
		return Secret{}, fmt.Errorf("secrets: name %q may not start with '-'", name)
	}
	to := x.Timeout
	if to <= 0 {
		to = 30 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, to)
	defer cancel()
	args := make([]string, len(x.Command))
	for i, a := range x.Command {
		args[i] = strings.ReplaceAll(a, "{name}", name)
	}
	cmd := exec.CommandContext(ctx, args[0], args[1:]...)
	cmd.Env = append(os.Environ(), x.Env...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		markers := x.NotFoundMarkers
		if markers == nil {
			markers = []string{"ResourceNotFound", "NOT_FOUND", "not found"}
		}
		for _, m := range markers {
			if strings.Contains(msg, m) {
				return Secret{}, fmt.Errorf("%w: %s", ErrNotFound, name)
			}
		}
		if len(msg) > 300 {
			msg = msg[:300]
		}
		return Secret{}, fmt.Errorf("secrets: %s: %v: %s", args[0], err, msg)
	}
	return Secret{Value: bytes.TrimSuffix(bytes.TrimSuffix(stdout.Bytes(), []byte("\n")), []byte("\r"))}, nil
}

/* ───────────────────────── cache ───────────────────────── */

// Cached caches another store's answers for TTL. Errors are not cached.
// It is safe for concurrent use.
type Cached struct {
	Store SecretStore
	TTL   time.Duration
	// Now defaults to time.Now.
	Now func() time.Time

	mu      sync.Mutex
	entries map[string]cacheEntry
}

type cacheEntry struct {
	s       Secret
	expires time.Time
}

// NewCached wraps store with a cache of ttl.
func NewCached(store SecretStore, ttl time.Duration) *Cached { return &Cached{Store: store, TTL: ttl} }

func (c *Cached) now() time.Time {
	if c.Now != nil {
		return c.Now()
	}
	return time.Now()
}

func (c *Cached) Get(ctx context.Context, name string) (Secret, error) {
	c.mu.Lock()
	if e, ok := c.entries[name]; ok && c.now().Before(e.expires) {
		c.mu.Unlock()
		return e.s, nil
	}
	c.mu.Unlock()
	s, err := c.Store.Get(ctx, name)
	if err != nil {
		return Secret{}, err
	}
	c.mu.Lock()
	if c.entries == nil {
		c.entries = map[string]cacheEntry{}
	}
	c.entries[name] = cacheEntry{s: s, expires: c.now().Add(c.TTL)}
	c.mu.Unlock()
	return s, nil
}

// Invalidate drops one name, or everything when no name is given.
func (c *Cached) Invalidate(names ...string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(names) == 0 {
		c.entries = nil
		return
	}
	for _, n := range names {
		delete(c.entries, n)
	}
}

// Fingerprint returns a short, non-reversible id of a value (the first 12
// hex characters of its SHA-256), for showing that a secret is set and
// which version without showing it.
func Fingerprint(value []byte) string {
	sum := sha256.Sum256(value)
	return hex.EncodeToString(sum[:6])
}
