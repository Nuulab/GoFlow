package factory

import (
	"bytes"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	qareceipt "github.com/nuulab/goflow/pkg/factory/receipt"
)

// The receipt primitives live in pkg/factory/receipt (canonical JSON,
// Ed25519 statements behind a domain tag, key files, typed errors); this
// file keeps the root package's Receipt shape and REST contract on top.

// ReceiptDomainTag prefixes the canonical JSON of a receipt in the signed
// statement (a domain tag, then the canonical JSON).
const ReceiptDomainTag = qareceipt.DefaultDomainTag

// DefaultKeyPath is where the receipt signing key is kept.
const DefaultKeyPath = ".goflow/factory/receipt.ed25519"

// KeyInfo is the public half of the receipt key.
type KeyInfo struct {
	KeyID     string `json:"key_id"`
	Algorithm string `json:"algorithm"`
	// PublicKey is the raw 32-byte Ed25519 public key, base64 (standard).
	PublicKey string `json:"public_key"`
	// PEM is the public key as a PKIX PEM block.
	PEM string `json:"public_key_pem"`
}

// Signer signs and verifies receipts with one Ed25519 key.
type Signer struct {
	priv  ed25519.PrivateKey
	pub   ed25519.PublicKey
	keyID string
}

// KeyIDFor derives a key id from a public key: "goflow-qa:" and the first 16
// hex digits of its SHA-256 (receipt.KeyID). Verification recomputes it, so
// a receipt cannot name one key and be signed by another.
func KeyIDFor(pub ed25519.PublicKey) string {
	return "goflow-qa:" + qareceipt.KeyID(pub)
}

// NewSigner wraps a private key.
func NewSigner(priv ed25519.PrivateKey) *Signer {
	pub := priv.Public().(ed25519.PublicKey)
	return &Signer{priv: priv, pub: pub, keyID: KeyIDFor(pub)}
}

// LoadOrCreateSigner reads the PKCS#8 PEM private key at path, or generates
// one and writes it there (mode 0600, directory 0700) when the file does not
// exist.
func LoadOrCreateSigner(path string) (*Signer, error) {
	if path == "" {
		path = DefaultKeyPath
	}
	priv, err := qareceipt.LoadOrCreateKey(path)
	if err != nil {
		return nil, fmt.Errorf("factory: receipt key %s: %w", path, err)
	}
	return NewSigner(priv), nil
}

// KeyID returns the signer's key id.
func (s *Signer) KeyID() string { return s.keyID }

// PublicKey returns the public key.
func (s *Signer) PublicKey() ed25519.PublicKey { return s.pub }

// Info returns the public key in the shapes the API serves.
func (s *Signer) Info() KeyInfo {
	return KeyInfo{
		KeyID:     s.keyID,
		Algorithm: "Ed25519",
		PublicKey: base64.StdEncoding.EncodeToString(s.pub),
		PEM:       string(qareceipt.MarshalPublicKeyPEM(s.pub)),
	}
}

// Sign sets r.KeyID and r.Signature over r's statement.
func (s *Signer) Sign(r *Receipt) error {
	r.KeyID = s.keyID
	doc, err := receiptDoc(r)
	if err != nil {
		return err
	}
	sig, err := qareceipt.SignDetached(s.priv, ReceiptDomainTag, doc)
	if err != nil {
		return err
	}
	r.Signature = sig
	return nil
}

// Receipt verification failures, in the order they are checked. The first
// four are the receipt package's typed errors, so errors.Is matches either
// name.
var (
	ErrReceiptMalformed   error = qareceipt.ErrMalformed
	ErrReceiptUnknownKey  error = qareceipt.ErrUntrustedKey
	ErrReceiptBadSig      error = qareceipt.ErrSignature
	ErrReceiptStale       error = qareceipt.ErrStale
	ErrReceiptNotPass           = errors.New("receipt_not_pass")
	ErrReceiptWrongTarget       = errors.New("receipt_wrong_mission")
)

// Verify checks a receipt's signature against this key. It checks, in order:
// the fields a statement needs; the key id (recomputed from the public key);
// the signature over the canonical statement. The first failure is returned.
func (s *Signer) Verify(r *Receipt) error {
	return VerifyReceipt(r, s.pub)
}

// VerifyFor is Verify plus the head check: a receipt is only valid for its
// exact head_sha, so a receipt for any other commit is stale.
func (s *Signer) VerifyFor(r *Receipt, headSHA string) error {
	if err := s.Verify(r); err != nil {
		return err
	}
	if headSHA == "" || !strings.EqualFold(r.HeadSHA, headSHA) {
		return fmt.Errorf("%w: receipt is for %s, the head is %s", ErrReceiptStale, short(r.HeadSHA), short(headSHA))
	}
	return nil
}

// VerifyReceipt verifies r against a public key (for offline verification).
func VerifyReceipt(r *Receipt, pub ed25519.PublicKey) error {
	if r == nil {
		return fmt.Errorf("%w: no receipt", ErrReceiptMalformed)
	}
	switch {
	case r.ID == "", r.HeadSHA == "", r.Signature == "", r.KeyID == "", r.CreatedAt.IsZero():
		return fmt.Errorf("%w: id, head_sha, created_at, key_id and signature are required", ErrReceiptMalformed)
	case r.Verdict != VerdictPass && r.Verdict != VerdictFail:
		return fmt.Errorf("%w: verdict %q", ErrReceiptMalformed, r.Verdict)
	}
	if len(pub) != ed25519.PublicKeySize || r.KeyID != KeyIDFor(pub) {
		return fmt.Errorf("%w: %s", ErrReceiptUnknownKey, r.KeyID)
	}
	doc, err := receiptDoc(r)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrReceiptMalformed, err)
	}
	if err := qareceipt.VerifyDetached(pub, ReceiptDomainTag, doc, r.Signature); err != nil {
		if errors.Is(err, qareceipt.ErrSignature) {
			return err
		}
		return fmt.Errorf("%w: %v", ErrReceiptMalformed, err)
	}
	return nil
}

// ReceiptStatement returns the bytes that are signed: ReceiptDomainTag
// followed by the canonical JSON of every receipt field except signature.
func ReceiptStatement(r *Receipt) ([]byte, error) {
	doc, err := receiptDoc(r)
	if err != nil {
		return nil, err
	}
	return qareceipt.StatementBytes(ReceiptDomainTag, doc)
}

// receiptDoc is r as a JSON object without its signature, created_at in UTC.
func receiptDoc(r *Receipt) (map[string]any, error) {
	c := *r
	c.Signature = ""
	c.CreatedAt = c.CreatedAt.UTC()
	raw, err := json.Marshal(c)
	if err != nil {
		return nil, err
	}
	var doc map[string]any
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if err := dec.Decode(&doc); err != nil {
		return nil, err
	}
	delete(doc, "signature")
	return doc, nil
}

// CanonicalJSON encodes v with object keys sorted by their UTF-8 bytes, no
// insignificant whitespace, and integers only (a non-integer number is an
// error). v is anything json.Marshal accepts. It is
// receipt.CanonicalJSON.
func CanonicalJSON(v any) ([]byte, error) { return qareceipt.CanonicalJSON(v) }

func short(sha string) string {
	if len(sha) > 12 {
		return sha[:12]
	}
	if sha == "" {
		return "(none)"
	}
	return sha
}
