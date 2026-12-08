package gate

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"time"
)

// Signer signs gate statements. The runner host's result key implements it;
// Ed25519Signer is the in-process one.
type Signer interface {
	KeyID() string
	Sign(message []byte) ([]byte, error)
}

// Ed25519Signer signs with an Ed25519 private key.
type Ed25519Signer struct {
	ID  string
	Key ed25519.PrivateKey
}

// KeyID implements Signer.
func (s Ed25519Signer) KeyID() string { return s.ID }

// Sign implements Signer.
func (s Ed25519Signer) Sign(msg []byte) ([]byte, error) {
	if len(s.Key) != ed25519.PrivateKeySize {
		return nil, errors.New("gate: bad Ed25519 key")
	}
	return ed25519.Sign(s.Key, msg), nil
}

// Signed is what a receipt issuer consumes: the exact statement bytes, their
// signature and the signing key's id. *SignedResult implements it.
type Signed interface {
	StatementBytes() []byte
	SignatureBytes() []byte
	SignerKeyID() string
	Algorithm() string
}

// SignedResult is a Result with its canonical statement and signature.
type SignedResult struct {
	Result          *Result   `json:"result"`
	Statement       []byte    `json:"statement"` // canonical JSON of Result (base64 in JSON)
	StatementSHA256 string    `json:"statement_sha256"`
	Signature       []byte    `json:"signature"`
	KeyID           string    `json:"key_id"`
	Alg             string    `json:"alg"`
	SignedAt        time.Time `json:"signed_at"`
}

// StatementBytes implements Signed.
func (s *SignedResult) StatementBytes() []byte { return s.Statement }

// SignatureBytes implements Signed.
func (s *SignedResult) SignatureBytes() []byte { return s.Signature }

// SignerKeyID implements Signed.
func (s *SignedResult) SignerKeyID() string { return s.KeyID }

// Algorithm implements Signed.
func (s *SignedResult) Algorithm() string { return s.Alg }

// Sign signs a result's canonical statement.
func Sign(r *Result, s Signer) (*SignedResult, error) {
	if r == nil || s == nil {
		return nil, errors.New("gate: nothing to sign")
	}
	stmt, err := Canonical(r)
	if err != nil {
		return nil, err
	}
	sig, err := s.Sign(stmt)
	if err != nil {
		return nil, fmt.Errorf("gate: sign: %w", err)
	}
	sum := sha256.Sum256(stmt)
	return &SignedResult{Result: r, Statement: stmt, StatementSHA256: hex.EncodeToString(sum[:]), Signature: sig,
		KeyID: s.KeyID(), Alg: "Ed25519", SignedAt: time.Now().UTC()}, nil
}

// Verify checks a signed statement with an Ed25519 public key and that the
// statement matches the embedded result.
func Verify(s Signed, pub ed25519.PublicKey) error {
	if s.Algorithm() != "Ed25519" {
		return fmt.Errorf("gate: algorithm %q", s.Algorithm())
	}
	if !ed25519.Verify(pub, s.StatementBytes(), s.SignatureBytes()) {
		return errors.New("gate: bad signature")
	}
	if sr, ok := s.(*SignedResult); ok && sr.Result != nil {
		again, err := Canonical(sr.Result)
		if err != nil {
			return err
		}
		if string(again) != string(sr.Statement) {
			return errors.New("gate: the result does not match its signed statement")
		}
	}
	return nil
}
