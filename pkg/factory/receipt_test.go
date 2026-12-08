package factory

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	qareceipt "github.com/nuulab/goflow/pkg/factory/receipt"
)

func testReceipt() *Receipt {
	return &Receipt{
		ID: "019a9001-1a2b-7c3d-8e4f-5a6b7c8d9e0f", MissionID: "m-1", Repo: "nuulab/demo", Branch: "factory/GF-12-1",
		HeadSHA: "8d41e07c2b9a6f5e4d3c2b1a0f9e8d7c6b5a4f3e",
		Checks: []CheckResult{
			{Name: "test", Status: CheckPass, DurationMs: 1520, OutputTail: "ok  \tgithub.com/x\t1.2s\n<html> & \"quotes\""},
			{Name: "vet", Status: CheckPass, DurationMs: 300, OutputTail: ""},
		},
		Verdict: VerdictPass, CreatedAt: time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC),
	}
}

func testSigner(t *testing.T) *Signer {
	t.Helper()
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return NewSigner(priv)
}

func TestReceiptSignVerify(t *testing.T) {
	s := testSigner(t)
	r := testReceipt()
	if err := s.Sign(r); err != nil {
		t.Fatal(err)
	}
	if r.KeyID != s.KeyID() || !strings.HasPrefix(r.KeyID, "goflow-qa:") || r.Signature == "" {
		t.Fatalf("key id %q signature %q", r.KeyID, r.Signature)
	}
	if err := s.Verify(r); err != nil {
		t.Fatalf("verify: %v", err)
	}
	if err := s.VerifyFor(r, r.HeadSHA); err != nil {
		t.Fatalf("verify for its head: %v", err)
	}
	// Offline verification with only the public key.
	if err := VerifyReceipt(r, s.PublicKey()); err != nil {
		t.Fatal(err)
	}

	// A JSON round trip (what a client posts back) still verifies.
	raw, _ := json.Marshal(r)
	var back Receipt
	if err := json.Unmarshal(raw, &back); err != nil {
		t.Fatal(err)
	}
	if err := s.Verify(&back); err != nil {
		t.Fatalf("after a JSON round trip: %v", err)
	}
}

func TestReceiptTampered(t *testing.T) {
	s := testSigner(t)
	base := testReceipt()
	if err := s.Sign(base); err != nil {
		t.Fatal(err)
	}
	tamper := map[string]func(r *Receipt){
		"check relabelled": func(r *Receipt) { r.Checks[0].Status = CheckFail },
		"verdict flipped":  func(r *Receipt) { r.Verdict = VerdictFail },
		"head changed":     func(r *Receipt) { r.HeadSHA = "0000000000000000000000000000000000000000" },
		"output edited":    func(r *Receipt) { r.Checks[0].OutputTail += "x" },
		"check dropped":    func(r *Receipt) { r.Checks = r.Checks[:1] },
		"time moved":       func(r *Receipt) { r.CreatedAt = r.CreatedAt.Add(time.Second) },
		"mission changed":  func(r *Receipt) { r.MissionID = "m-2" },
		"duration changed": func(r *Receipt) { r.Checks[1].DurationMs++ },
	}
	for name, fn := range tamper {
		r := *base
		r.Checks = append([]CheckResult(nil), base.Checks...)
		fn(&r)
		if err := s.Verify(&r); !errors.Is(err, ErrReceiptBadSig) {
			t.Errorf("%s: got %v, want %v", name, err, ErrReceiptBadSig)
		}
	}

	// A failing receipt re-signed with another key does not verify as ours.
	other := testSigner(t)
	r := *base
	r.Verdict = VerdictPass
	_ = other.Sign(&r)
	if err := s.Verify(&r); !errors.Is(err, ErrReceiptUnknownKey) {
		t.Errorf("foreign key: %v", err)
	}
	// Our key id with another key's signature.
	r.KeyID = s.KeyID()
	if err := s.Verify(&r); !errors.Is(err, ErrReceiptBadSig) {
		t.Errorf("foreign signature under our key id: %v", err)
	}
	// Garbage signature and missing fields.
	r = *base
	r.Signature = "not-base64!"
	if err := s.Verify(&r); !errors.Is(err, ErrReceiptBadSig) {
		t.Errorf("garbage signature: %v", err)
	}
	r = *base
	r.HeadSHA = ""
	if err := s.Verify(&r); !errors.Is(err, ErrReceiptMalformed) {
		t.Errorf("no head: %v", err)
	}
}

func TestReceiptWrongHead(t *testing.T) {
	s := testSigner(t)
	r := testReceipt()
	_ = s.Sign(r)
	// Authentic, but for another commit: only valid for its exact head.
	if err := s.VerifyFor(r, "1a2b3c4d5e6f708192a3b4c5d6e7f8091a2b3c4d"); !errors.Is(err, ErrReceiptStale) {
		t.Fatalf("wrong head: %v", err)
	}
	if err := s.VerifyFor(r, ""); !errors.Is(err, ErrReceiptStale) {
		t.Fatalf("no head: %v", err)
	}
	if err := s.VerifyFor(r, strings.ToUpper(r.HeadSHA)); err != nil {
		t.Fatalf("case-insensitive sha: %v", err)
	}
}

func TestCanonicalJSON(t *testing.T) {
	got, err := CanonicalJSON(map[string]any{"b": 1, "a": []any{"x", true, nil}, "é": "<&>", "A": map[string]any{"z": 1, "y": 2}})
	if err != nil {
		t.Fatal(err)
	}
	want := `{"A":{"y":2,"z":1},"a":["x",true,null],"b":1,"é":"<&>"}`
	if string(got) != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
	if _, err := CanonicalJSON(map[string]any{"ratio": 0.5}); err == nil {
		t.Fatal("a float was accepted")
	}
	// The statement starts with the domain tag and has no signature.
	r := testReceipt()
	r.Signature = "abc"
	stmt, err := ReceiptStatement(r)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(string(stmt), ReceiptDomainTag+"{") || strings.Contains(string(stmt), "signature") {
		t.Fatalf("statement %s", stmt)
	}
	if strings.Contains(string(stmt), " ") && !strings.Contains(string(stmt), "ok  ") {
		t.Fatalf("whitespace in statement: %s", stmt)
	}
}

func TestLoadOrCreateSigner(t *testing.T) {
	path := filepath.Join(t.TempDir(), "keys", "receipt.ed25519")
	a, err := LoadOrCreateSigner(path)
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("key file mode %v", info.Mode().Perm())
	}
	b, err := LoadOrCreateSigner(path)
	if err != nil {
		t.Fatal(err)
	}
	if a.KeyID() != b.KeyID() {
		t.Fatal("reloading the key changed it")
	}
	r := testReceipt()
	_ = a.Sign(r)
	if err := b.Verify(r); err != nil {
		t.Fatal(err)
	}
	ki := a.Info()
	if ki.Algorithm != "Ed25519" || ki.KeyID != a.KeyID() || !strings.Contains(ki.PEM, "PUBLIC KEY") {
		t.Fatalf("%+v", ki)
	}
	if err := os.WriteFile(filepath.Join(t.TempDir(), "x"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	bad := filepath.Join(t.TempDir(), "bad.pem")
	_ = os.WriteFile(bad, []byte("not a key"), 0o600)
	if _, err := LoadOrCreateSigner(bad); err == nil {
		t.Fatal("a corrupt key file was accepted")
	}
}

// TestReceiptDelegates checks the root receipt is a pkg/factory/receipt
// statement: the package verifies it, and its errors are the package's.
func TestReceiptDelegates(t *testing.T) {
	s := testSigner(t)
	r := testReceipt()
	if err := s.Sign(r); err != nil {
		t.Fatal(err)
	}
	doc, err := receiptDoc(r)
	if err != nil {
		t.Fatal(err)
	}
	if err := qareceipt.VerifyDetached(s.PublicKey(), ReceiptDomainTag, doc, r.Signature); err != nil {
		t.Fatalf("the receipt package does not verify a root receipt: %v", err)
	}
	if !strings.HasSuffix(r.KeyID, qareceipt.KeyID(s.PublicKey())) {
		t.Fatalf("key id %s", r.KeyID)
	}
	r.Verdict = VerdictFail
	err = s.Verify(r)
	if !errors.Is(err, qareceipt.ErrSignature) || !errors.Is(err, ErrReceiptBadSig) || !strings.HasPrefix(err.Error(), "receipt_signature_invalid") {
		t.Fatalf("tampered: %v", err)
	}
	if err := s.VerifyFor(testReceipt(), "x"); !errors.Is(err, qareceipt.ErrStale) && !errors.Is(err, ErrReceiptMalformed) {
		t.Fatalf("stale: %v", err)
	}
}
