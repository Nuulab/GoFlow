// Package secrets is the factory's one way to read secrets and keys: a
// SecretStore interface, key:// and secret:// references, and backends.
//
// Nothing secret is configured inline: settings hold references
// (secret://goflow/anthropic/team-a, key://goflow-qa-receipt) and
// the service that needs the value resolves it at the moment of use.
//
// Backends:
//
//   - EnvStore: environment variables (development and CI);
//   - FileStore: one AES-256-GCM encrypted file, key from an environment
//     variable, written atomically with mode 0600 (a build host);
//   - VaultStore: HashiCorp Vault or OpenBao KV v2 over HTTP with token auth;
//   - ExecStore: runs a configured CLI (aws secretsmanager, gcloud secrets,
//     az keyvault, op, ...) with no shell;
//   - Cached: a TTL cache over any store.
//
// Ed25519 resolves a key:// reference to a signing key.
package secrets

import (
	"context"
	"crypto/ed25519"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"fmt"
	"strings"
	"time"
)

// ErrNotFound is returned (wrapped) for a secret a store does not hold.
var ErrNotFound = errors.New("secrets: not found")

// ErrReadOnly is returned by a store that cannot write.
var ErrReadOnly = errors.New("secrets: store is read-only")

// Secret is a value and its version.
type Secret struct {
	Value []byte
	// Version is the backend's version id ("" when the backend has none).
	Version string
	// UpdatedAt is when the version was written, when known.
	UpdatedAt time.Time
}

// String never prints the value.
func (s Secret) String() string {
	return fmt.Sprintf("secret(version=%q, %d bytes)", s.Version, len(s.Value))
}

// SecretStore reads secrets by name. Names are slash-separated paths such
// as "goflow/anthropic/team-a"; each backend spells them its own way.
type SecretStore interface {
	Get(ctx context.Context, name string) (Secret, error)
}

// Writer is a store that can also write and delete.
type Writer interface {
	SecretStore
	Put(ctx context.Context, name string, value []byte) (version string, err error)
	Delete(ctx context.Context, name string) error
}

// Scheme is a reference's kind.
type Scheme string

const (
	// SchemeSecret names a value: secret://<name>[#<version>].
	SchemeSecret Scheme = "secret"
	// SchemeKey names a signing key held in the store: key://<name>.
	SchemeKey Scheme = "key"
)

// Ref is a parsed reference.
type Ref struct {
	Scheme  Scheme
	Name    string
	Version string
}

func (r Ref) String() string {
	s := string(r.Scheme) + "://" + r.Name
	if r.Version != "" {
		s += "#" + r.Version
	}
	return s
}

// ParseRef parses "secret://name[#version]" or "key://name".
func ParseRef(s string) (Ref, error) {
	scheme, rest, ok := strings.Cut(s, "://")
	if !ok || (scheme != string(SchemeSecret) && scheme != string(SchemeKey)) {
		return Ref{}, fmt.Errorf("secrets: %q is not a secret:// or key:// reference", redactRef(s))
	}
	name, version, _ := strings.Cut(rest, "#")
	if name == "" || strings.HasPrefix(name, "/") || strings.Contains(name, "..") || strings.ContainsAny(name, " \t\n?") {
		return Ref{}, fmt.Errorf("secrets: bad name in %q", redactRef(s))
	}
	return Ref{Scheme: Scheme(scheme), Name: name, Version: version}, nil
}

// IsRef reports whether s looks like a reference.
func IsRef(s string) bool {
	return strings.HasPrefix(s, "secret://") || strings.HasPrefix(s, "key://")
}

func redactRef(s string) string {
	if len(s) > 40 {
		return s[:40] + "…"
	}
	return s
}

// Resolve reads the value a secret:// reference names. A version pin must
// match the version the store returns (a store that reports no version
// cannot satisfy a pin).
func Resolve(ctx context.Context, store SecretStore, ref string) ([]byte, error) {
	r, err := ParseRef(ref)
	if err != nil {
		return nil, err
	}
	if r.Scheme != SchemeSecret {
		return nil, fmt.Errorf("secrets: %s names a key; use Ed25519", r)
	}
	s, err := store.Get(ctx, r.Name)
	if err != nil {
		return nil, err
	}
	if r.Version != "" && s.Version != r.Version {
		return nil, fmt.Errorf("secrets: %s: the store holds version %q", r, s.Version)
	}
	return s.Value, nil
}

// Ed25519 loads the signing key a key:// reference names. The stored value
// is a PKCS#8 PEM private key, or a 32-byte seed in standard base64.
func Ed25519(ctx context.Context, store SecretStore, ref string) (ed25519.PrivateKey, error) {
	r, err := ParseRef(ref)
	if err != nil {
		return nil, err
	}
	if r.Scheme != SchemeKey {
		return nil, fmt.Errorf("secrets: %s is not a key:// reference", r)
	}
	s, err := store.Get(ctx, r.Name)
	if err != nil {
		return nil, err
	}
	if block, _ := pem.Decode(s.Value); block != nil {
		k, err := x509.ParsePKCS8PrivateKey(block.Bytes)
		if err != nil {
			return nil, fmt.Errorf("secrets: %s: %w", r, err)
		}
		priv, ok := k.(ed25519.PrivateKey)
		if !ok {
			return nil, fmt.Errorf("secrets: %s is not an Ed25519 key", r)
		}
		return priv, nil
	}
	seed, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(s.Value)))
	if err != nil || len(seed) != ed25519.SeedSize {
		return nil, fmt.Errorf("secrets: %s is neither a PKCS#8 PEM key nor a base64 seed", r)
	}
	return ed25519.NewKeyFromSeed(seed), nil
}
