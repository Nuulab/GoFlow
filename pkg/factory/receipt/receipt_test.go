package receipt

import (
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

var t0 = time.Date(2026, 11, 23, 14, 2, 11, 0, time.UTC)

const head = "8d41e07c2b9a6f5e4d3c2b1a0f9e8d7c6b5a4f3e"

func statement() Statement {
	return Statement{
		ReceiptID: "019a9001-1a2b-7c3d-8e4f-5a6b7c8d9e0f", Scope: ScopeMission,
		ProjectKey: "GF", Repository: "acme/shop", MissionKey: "GF-M012", Attempt: 1,
		BaseSHA: "1a2b3c4d5e6f708192a3b4c5d6e7f8091a2b3c4d", HeadSHA: head,
		Tier: "t2", RulesHash: strings.Repeat("3e", 32),
		Stages: []Stage{
			{Name: "static", Mode: "enforce", Required: true, Result: "pass", ResultSHA256: strings.Repeat("a1", 32)},
			{Name: "security", Mode: "enforce", Result: "not_required"},
		},
		Verdict: VerdictPass, IssuedAt: t0,
	}
}

func setup(t *testing.T) (*Signer, *Verifier) {
	t.Helper()
	priv, err := GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	s := NewSigner(priv)
	return s, &Verifier{Keys: NewKeySet(s.PublicKey()), Now: func() time.Time { return t0.Add(time.Minute) }}
}

func TestCanonicalJSON(t *testing.T) {
	cases := []struct {
		in   any
		want string
		err  error
	}{
		{map[string]any{"b": 1, "a": []any{"x", true, nil}, "é": "<&>", "A": map[string]any{"z": 1, "y": 2}}, `{"A":{"y":2,"z":1},"a":["x",true,null],"b":1,"é":"<&>"}`, nil},
		{map[string]any{"ratio": 0.5}, "", ErrFloat},
		{map[string]any{"big": 1e300}, "", ErrFloat},
		{[]any{int64(-9007199254740993), "a\nb"}, `[-9007199254740993,"a\nb"]`, nil},
		{struct {
			B string `json:"b"`
			A int    `json:"a"`
		}{"x", 2}, `{"a":2,"b":"x"}`, nil},
		{map[string]any{"z": "", "aa": "", "a": ""}, `{"a":"","aa":"","z":""}`, nil},
		{make(chan int), "", ErrMalformed},
	}
	for i, c := range cases {
		got, err := CanonicalJSON(c.in)
		if c.err != nil {
			if !errors.Is(err, c.err) {
				t.Errorf("%d: err %v, want %v", i, err, c.err)
			}
			continue
		}
		if err != nil || string(got) != c.want {
			t.Errorf("%d: got %s (%v), want %s", i, got, err, c.want)
		}
	}
	b, _ := StatementBytes("tag\n", map[string]any{"a": 1})
	if string(b) != "tag\n{\"a\":1}" {
		t.Fatalf("statement bytes %q", b)
	}
}

func TestSignVerify(t *testing.T) {
	s, v := setup(t)
	r, err := s.Sign(statement())
	if err != nil {
		t.Fatal(err)
	}
	if r.Statement.KeyID != s.KeyID() || len(s.KeyID()) != 16 || r.Statement.SchemaVersion != SchemaVersion {
		t.Fatalf("%+v", r.Statement)
	}
	if err := v.Verify(r, head); err != nil {
		t.Fatal(err)
	}
	if err := v.Verify(r, ""); err != nil {
		t.Fatal(err)
	}
	// JSON round trip still verifies.
	raw, _ := json.Marshal(r)
	var back Receipt
	if err := json.Unmarshal(raw, &back); err != nil {
		t.Fatal(err)
	}
	if err := v.Verify(&back, head); err != nil {
		t.Fatalf("round trip: %v", err)
	}
	// Issue time is stamped and truncated.
	st := statement()
	st.IssuedAt = time.Time{}
	s2 := NewSigner(s.priv, WithClock(func() time.Time { return t0.Add(500 * time.Millisecond) }))
	r2, _ := s2.Sign(st)
	if !r2.Statement.IssuedAt.Equal(t0) {
		t.Fatalf("issued_at %v", r2.Statement.IssuedAt)
	}
}

// TestVerifyOrder walks each failure, and checks that a receipt failing
// several steps reports the earliest one.
func TestVerifyOrder(t *testing.T) {
	s, v := setup(t)
	other, _ := GenerateKey()
	third, _ := GenerateKey()
	foreign := NewSigner(third)
	sign := func(mut func(*Statement)) *Receipt {
		st := statement()
		if mut != nil {
			mut(&st)
		}
		r, err := s.Sign(st)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	cases := []struct {
		name string
		r    func() *Receipt
		head string
		want error
	}{
		{"version", func() *Receipt { r := sign(nil); r.Statement.SchemaVersion = "2.0"; return r }, head, ErrVersion},
		{"version before scope", func() *Receipt {
			r := sign(nil)
			r.Statement.SchemaVersion = "0"
			r.Statement.Scope = "nope"
			return r
		}, head, ErrVersion},
		{"unknown scope", func() *Receipt { return sign(func(st *Statement) { st.Scope = "repo" }) }, head, ErrScope},
		{"mission scope with checkpoint", func() *Receipt { return sign(func(st *Statement) { st.CheckpointKey = "cp01" }) }, head, ErrScope},
		{"checkpoint scope without key", func() *Receipt { return sign(func(st *Statement) { st.Scope = ScopeCheckpoint }) }, head, ErrScope},
		{"pr scope with mission", func() *Receipt {
			return sign(func(st *Statement) { st.Scope = ScopePullRequest; st.PullRequestNumber = 4 })
		}, head, ErrScope},
		{"scope before id", func() *Receipt { return sign(func(st *Statement) { st.Scope = "x"; st.ReceiptID = "1" }) }, head, ErrScope},
		{"receipt id", func() *Receipt { return sign(func(st *Statement) { st.ReceiptID = "R-1" }) }, head, ErrIDFormat},
		{"uppercase uuid", func() *Receipt {
			return sign(func(st *Statement) { st.ReceiptID = strings.ToUpper(st.ReceiptID) })
		}, head, ErrIDFormat},
		{"head sha", func() *Receipt { return sign(func(st *Statement) { st.HeadSHA = "main" }) }, "", ErrIDFormat},
		{"rules hash", func() *Receipt { return sign(func(st *Statement) { st.RulesHash = "abc" }) }, head, ErrIDFormat},
		{"verdict", func() *Receipt { return sign(func(st *Statement) { st.Verdict = "maybe" }) }, head, ErrIDFormat},
		{"key id shape", func() *Receipt { r := sign(nil); r.Statement.KeyID = "goflow-qa:x"; return r }, head, ErrKeyID},
		{"key id under another key", func() *Receipt {
			r := sign(nil)
			r.Statement.KeyID = KeyID(other.Public().(ed25519.PublicKey))
			return r
		}, head, ErrKeyID},
		{"untrusted key", func() *Receipt { r, _ := foreign.Sign(statement()); return r }, head, ErrUntrustedKey},
		{"future issue", func() *Receipt { return sign(func(st *Statement) { st.IssuedAt = t0.Add(3 * time.Minute) }) }, head, ErrIssuedAt},
		{"tampered", func() *Receipt { r := sign(nil); r.Statement.Verdict = VerdictFail; return r }, head, ErrSignature},
		{"stage relabelled", func() *Receipt { r := sign(nil); r.Statement.Stages[0].Result = "fail"; return r }, head, ErrSignature},
		{"garbage signature", func() *Receipt { r := sign(nil); r.Signature = "!!"; return r }, head, ErrSignature},
		{"signature before staleness", func() *Receipt { r := sign(nil); r.Statement.Tier = "t0"; return r }, "ffff", ErrSignature},
		{"stale head", func() *Receipt { return sign(nil) }, strings.Repeat("0", 40), ErrStale},
	}
	// Plant a mislabelled key for "key id under another key": the set maps
	// other's id to our key, which Verify must catch by recomputing.
	v.Keys[KeyID(other.Public().(ed25519.PublicKey))] = s.PublicKey()
	for _, c := range cases {
		err := v.Verify(c.r(), c.head)
		if !errors.Is(err, c.want) {
			t.Errorf("%s: got %v, want %v", c.name, err, c.want)
		}
		var e *Error
		if !errors.As(err, &e) || e.Code == "" {
			t.Errorf("%s: not a typed error: %v", c.name, err)
		}
	}
	// Max age.
	v2 := *v
	v2.MaxAge = time.Second
	if err := v2.Verify(sign(nil), head); !errors.Is(err, ErrStale) {
		t.Errorf("max age: %v", err)
	}
	// A configured domain tag must match.
	s3 := NewSigner(s.priv, WithDomainTag("other-v1\n"))
	r3, _ := s3.Sign(statement())
	if err := v.Verify(r3, head); !errors.Is(err, ErrSignature) {
		t.Errorf("foreign tag: %v", err)
	}
	v3 := *v
	v3.DomainTag = "other-v1\n"
	if err := v3.Verify(r3, head); err != nil {
		t.Errorf("own tag: %v", err)
	}
	if err := v.Verify(nil, ""); !errors.Is(err, ErrMalformed) {
		t.Errorf("nil: %v", err)
	}
}

func TestKeySetAndDetached(t *testing.T) {
	priv, _ := GenerateKey()
	pub := priv.Public().(ed25519.PublicKey)
	ks := KeySet{}
	if err := ks.Add("0000000000000000", pub); !errors.Is(err, ErrKeyID) {
		t.Fatalf("wrong id accepted: %v", err)
	}
	if err := ks.Add(KeyID(pub), pub); err != nil {
		t.Fatal(err)
	}
	sig, err := SignDetached(priv, "x\n", map[string]any{"n": 1})
	if err != nil {
		t.Fatal(err)
	}
	if err := VerifyDetached(pub, "x\n", map[string]any{"n": 1}, sig); err != nil {
		t.Fatal(err)
	}
	if err := VerifyDetached(pub, "y\n", map[string]any{"n": 1}, sig); !errors.Is(err, ErrSignature) {
		t.Fatal(err)
	}
	if _, err := SignDetached(priv, "x\n", map[string]any{"f": 1.5}); !errors.Is(err, ErrFloat) {
		t.Fatal(err)
	}
}

func TestKeyFiles(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "k", "receipt.ed25519")
	a, err := LoadOrCreateKey(path)
	if err != nil {
		t.Fatal(err)
	}
	info, _ := os.Stat(path)
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v", info.Mode().Perm())
	}
	b, err := LoadOrCreateKey(path)
	if err != nil || !a.Equal(b) {
		t.Fatalf("reload: %v", err)
	}
	if err := WritePrivateKey(path, a); !errors.Is(err, os.ErrExist) {
		t.Fatalf("overwrite: %v", err)
	}
	pubPath := filepath.Join(dir, "pub.pem")
	_ = os.WriteFile(pubPath, MarshalPublicKeyPEM(a.Public().(ed25519.PublicKey)), 0o644)
	pub, err := ReadPublicKey(pubPath)
	if err != nil || KeyID(pub) != KeyID(a.Public().(ed25519.PublicKey)) {
		t.Fatalf("public pem: %v", err)
	}
	if _, err := ParsePublicKey([]byte("bm90IGEga2V5")); err == nil {
		t.Fatal("short base64 accepted")
	}
	bad := filepath.Join(dir, "bad")
	_ = os.WriteFile(bad, []byte("nope"), 0o600)
	if _, err := LoadOrCreateKey(bad); err == nil {
		t.Fatal("corrupt key accepted")
	}
}
