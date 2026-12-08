package receipt

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// KeyID derives a key id from a public key: the first 16 hex characters of
// the SHA-256 of the raw 32-byte key. Verification recomputes it, so a
// statement cannot name one key and be signed by another.
func KeyID(pub ed25519.PublicKey) string {
	sum := sha256.Sum256(pub)
	return hex.EncodeToString(sum[:8])
}

var keyIDPattern = regexp.MustCompile(`^[0-9a-f]{16}$`)

// KeySet is a set of trusted public keys by key id. Build it with
// NewKeySet or Add, which recompute each id from its key.
type KeySet map[string]ed25519.PublicKey

// NewKeySet returns a key set holding pubs.
func NewKeySet(pubs ...ed25519.PublicKey) KeySet {
	ks := KeySet{}
	for _, p := range pubs {
		ks[KeyID(p)] = p
	}
	return ks
}

// Add trusts pub under id. It refuses an id that is not the key's own.
func (ks KeySet) Add(id string, pub ed25519.PublicKey) error {
	if len(pub) != ed25519.PublicKeySize {
		return newError(CodeKeyID, "not an Ed25519 public key")
	}
	if want := KeyID(pub); id != want {
		return newError(CodeKeyID, fmt.Sprintf("key id %s is not the key's own (%s)", id, want))
	}
	ks[id] = pub
	return nil
}

// GenerateKey makes a new Ed25519 private key.
func GenerateKey() (ed25519.PrivateKey, error) {
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	return priv, err
}

// MarshalPrivateKeyPEM encodes priv as a PKCS#8 "PRIVATE KEY" PEM block.
func MarshalPrivateKeyPEM(priv ed25519.PrivateKey) ([]byte, error) {
	der, err := x509.MarshalPKCS8PrivateKey(priv)
	if err != nil {
		return nil, err
	}
	return pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}), nil
}

// ParsePrivateKeyPEM decodes a PKCS#8 PEM Ed25519 private key.
func ParsePrivateKeyPEM(data []byte) (ed25519.PrivateKey, error) {
	block, _ := pem.Decode(data)
	if block == nil {
		return nil, errors.New("receipt: no PEM block")
	}
	key, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, fmt.Errorf("receipt: %w", err)
	}
	priv, ok := key.(ed25519.PrivateKey)
	if !ok {
		return nil, errors.New("receipt: the key is not Ed25519")
	}
	return priv, nil
}

// MarshalPublicKeyPEM encodes pub as a PKIX "PUBLIC KEY" PEM block.
func MarshalPublicKeyPEM(pub ed25519.PublicKey) []byte {
	der, _ := x509.MarshalPKIXPublicKey(pub) // never fails for Ed25519
	return pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der})
}

// ParsePublicKey reads a public key as a PKIX PEM block or as the raw 32
// bytes in standard base64 (the two shapes a key endpoint serves).
func ParsePublicKey(data []byte) (ed25519.PublicKey, error) {
	if block, _ := pem.Decode(data); block != nil {
		key, err := x509.ParsePKIXPublicKey(block.Bytes)
		if err != nil {
			return nil, fmt.Errorf("receipt: %w", err)
		}
		pub, ok := key.(ed25519.PublicKey)
		if !ok {
			return nil, errors.New("receipt: the public key is not Ed25519")
		}
		return pub, nil
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(data)))
	if err != nil || len(raw) != ed25519.PublicKeySize {
		return nil, errors.New("receipt: not a PEM or base64 Ed25519 public key")
	}
	return ed25519.PublicKey(raw), nil
}

// ReadPrivateKey reads a PKCS#8 PEM Ed25519 private key file.
func ReadPrivateKey(path string) (ed25519.PrivateKey, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	priv, err := ParsePrivateKeyPEM(data)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return priv, nil
}

// ReadPublicKey reads a public key file (PEM or base64).
func ReadPublicKey(path string) (ed25519.PublicKey, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	pub, err := ParsePublicKey(data)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return pub, nil
}

// WritePrivateKey writes priv to path as PKCS#8 PEM, mode 0600, creating
// the directory with mode 0700. It never overwrites an existing file.
func WritePrivateKey(path string, priv ed25519.PrivateKey) error {
	data, err := MarshalPrivateKeyPEM(priv)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		_ = os.Remove(path)
		return err
	}
	return f.Close()
}

// LoadOrCreateKey reads the private key at path, or generates one and
// writes it there when the file does not exist. Two processes racing to
// create it end up with the same key.
func LoadOrCreateKey(path string) (ed25519.PrivateKey, error) {
	priv, err := ReadPrivateKey(path)
	if err == nil || !errors.Is(err, os.ErrNotExist) {
		return priv, err
	}
	priv, err = GenerateKey()
	if err != nil {
		return nil, err
	}
	if err := WritePrivateKey(path, priv); err != nil {
		if errors.Is(err, os.ErrExist) {
			return ReadPrivateKey(path)
		}
		return nil, err
	}
	return priv, nil
}
