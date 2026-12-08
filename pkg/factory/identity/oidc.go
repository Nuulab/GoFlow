package identity

import (
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"hash"
	"io"
	"math/big"
	"net/http"
	"strings"
	"sync"
	"time"
)

// The ID token check is written against the stdlib (crypto/rsa,
// crypto/ecdsa): OIDC discovery, the provider's JWKS and the claims an RP
// must check (OpenID Connect Core §3.1.3.7).

// providerMeta is the discovery document's subset the RP uses.
type providerMeta struct {
	Issuer                string   `json:"issuer"`
	AuthorizationEndpoint string   `json:"authorization_endpoint"`
	TokenEndpoint         string   `json:"token_endpoint"`
	JWKSURI               string   `json:"jwks_uri"`
	SigningAlgs           []string `json:"id_token_signing_alg_values_supported"`
}

func fetchJSON(ctx context.Context, hc *http.Client, u string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	resp, err := hc.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("GET %s: %d", u, resp.StatusCode)
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(out)
}

// discover reads <issuer>/.well-known/openid-configuration and checks that
// the document names the same issuer.
func discover(ctx context.Context, hc *http.Client, issuer string) (*providerMeta, error) {
	var m providerMeta
	if err := fetchJSON(ctx, hc, strings.TrimRight(issuer, "/")+"/.well-known/openid-configuration", &m); err != nil {
		return nil, err
	}
	if m.Issuer != issuer {
		return nil, fmt.Errorf("discovery issuer %q does not match %q", m.Issuer, issuer)
	}
	if m.AuthorizationEndpoint == "" || m.TokenEndpoint == "" || m.JWKSURI == "" {
		return nil, errors.New("discovery document lacks an endpoint")
	}
	return &m, nil
}

// keySet caches the provider's signing keys, refetching on an unknown kid
// (at most every 30 s).
type keySet struct {
	uri     string
	hc      *http.Client
	mu      sync.Mutex
	keys    map[string]crypto.PublicKey // kid -> key ("" for keys without kid)
	fetched time.Time
}

type jwk struct {
	Kty string `json:"kty"`
	Kid string `json:"kid"`
	Use string `json:"use"`
	Alg string `json:"alg"`
	N   string `json:"n"`
	E   string `json:"e"`
	Crv string `json:"crv"`
	X   string `json:"x"`
	Y   string `json:"y"`
}

func b64int(s string) (*big.Int, error) {
	b, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil {
		return nil, err
	}
	return new(big.Int).SetBytes(b), nil
}

func (k jwk) publicKey() (crypto.PublicKey, error) {
	switch k.Kty {
	case "RSA":
		n, err := b64int(k.N)
		if err != nil {
			return nil, err
		}
		e, err := b64int(k.E)
		if err != nil || !e.IsInt64() || e.Int64() < 3 {
			return nil, errors.New("bad RSA exponent")
		}
		if n.BitLen() < 2048 {
			return nil, errors.New("RSA key under 2048 bits")
		}
		return &rsa.PublicKey{N: n, E: int(e.Int64())}, nil
	case "EC":
		var curve elliptic.Curve
		switch k.Crv {
		case "P-256":
			curve = elliptic.P256()
		case "P-384":
			curve = elliptic.P384()
		default:
			return nil, fmt.Errorf("curve %q", k.Crv)
		}
		x, err := b64int(k.X)
		if err != nil {
			return nil, err
		}
		y, err := b64int(k.Y)
		if err != nil {
			return nil, err
		}
		pk := &ecdsa.PublicKey{Curve: curve, X: x, Y: y}
		if !curve.IsOnCurve(x, y) { //nolint:staticcheck // validation of untrusted input
			return nil, errors.New("EC point not on curve")
		}
		return pk, nil
	}
	return nil, fmt.Errorf("key type %q", k.Kty)
}

func (s *keySet) refresh(ctx context.Context) error {
	var doc struct {
		Keys []jwk `json:"keys"`
	}
	if err := fetchJSON(ctx, s.hc, s.uri, &doc); err != nil {
		return err
	}
	keys := map[string]crypto.PublicKey{}
	for _, k := range doc.Keys {
		if k.Use != "" && k.Use != "sig" {
			continue
		}
		if pk, err := k.publicKey(); err == nil {
			keys[k.Kid] = pk
		}
	}
	s.keys, s.fetched = keys, time.Now()
	return nil
}

func (s *keySet) key(ctx context.Context, kid string) (crypto.PublicKey, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if k, ok := s.keys[kid]; ok {
		return k, nil
	}
	if time.Since(s.fetched) < 30*time.Second && s.keys != nil {
		return nil, fmt.Errorf("unknown signing key %q", kid)
	}
	if err := s.refresh(ctx); err != nil {
		return nil, fmt.Errorf("jwks: %w", err)
	}
	if k, ok := s.keys[kid]; ok {
		return k, nil
	}
	if kid == "" && len(s.keys) == 1 {
		for _, k := range s.keys {
			return k, nil
		}
	}
	return nil, fmt.Errorf("unknown signing key %q", kid)
}

// verifySignature checks a JWS compact signature with alg and key.
func verifySignature(alg string, key crypto.PublicKey, signingInput, sig []byte) error {
	var (
		h  hash.Hash
		ch crypto.Hash
	)
	switch alg {
	case "RS256", "ES256", "PS256":
		h, ch = sha256.New(), crypto.SHA256
	case "RS384", "ES384", "PS384":
		h, ch = sha512.New384(), crypto.SHA384
	case "RS512", "PS512":
		h, ch = sha512.New(), crypto.SHA512
	default:
		return fmt.Errorf("alg %q not accepted", alg)
	}
	h.Write(signingInput)
	digest := h.Sum(nil)
	switch k := key.(type) {
	case *rsa.PublicKey:
		switch alg[:2] {
		case "RS":
			return rsa.VerifyPKCS1v15(k, ch, digest, sig)
		case "PS":
			return rsa.VerifyPSS(k, ch, digest, sig, &rsa.PSSOptions{SaltLength: rsa.PSSSaltLengthEqualsHash})
		}
	case *ecdsa.PublicKey:
		if alg[:2] != "ES" {
			break
		}
		size := (k.Curve.Params().BitSize + 7) / 8
		if len(sig) != 2*size {
			return errors.New("bad ECDSA signature length")
		}
		r, s := new(big.Int).SetBytes(sig[:size]), new(big.Int).SetBytes(sig[size:])
		if ecdsa.Verify(k, digest, r, s) {
			return nil
		}
		return errors.New("ECDSA signature invalid")
	}
	return fmt.Errorf("alg %q does not fit the key", alg)
}

// audience is the aud claim: a string or an array.
type audience []string

func (a *audience) UnmarshalJSON(b []byte) error {
	var s string
	if json.Unmarshal(b, &s) == nil {
		*a = []string{s}
		return nil
	}
	var l []string
	if err := json.Unmarshal(b, &l); err != nil {
		return err
	}
	*a = l
	return nil
}

// verifyIDToken checks an ID token: the signature with the provider's key,
// iss, aud (and azp when there are several audiences), exp and iat with 60 s
// skew, and the nonce. It returns the claims.
func (a *Auth) verifyIDToken(ctx context.Context, raw, nonce string) (*Claims, error) {
	parts := strings.Split(raw, ".")
	if len(parts) != 3 {
		return nil, errors.New("malformed id token")
	}
	hb, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return nil, errors.New("malformed id token header")
	}
	var hdr struct {
		Alg string `json:"alg"`
		Kid string `json:"kid"`
	}
	if err := json.Unmarshal(hb, &hdr); err != nil {
		return nil, errors.New("malformed id token header")
	}
	if hdr.Alg == "none" || strings.HasPrefix(hdr.Alg, "HS") {
		return nil, fmt.Errorf("alg %q not accepted", hdr.Alg)
	}
	sig, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		return nil, errors.New("malformed id token signature")
	}
	key, err := a.keys.key(ctx, hdr.Kid)
	if err != nil {
		return nil, err
	}
	if err := verifySignature(hdr.Alg, key, []byte(parts[0]+"."+parts[1]), sig); err != nil {
		return nil, fmt.Errorf("id token signature: %w", err)
	}
	cb, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return nil, errors.New("malformed id token claims")
	}
	var std struct {
		Iss   string   `json:"iss"`
		Aud   audience `json:"aud"`
		Azp   string   `json:"azp"`
		Exp   int64    `json:"exp"`
		Iat   int64    `json:"iat"`
		Nonce string   `json:"nonce"`
	}
	if err := json.Unmarshal(cb, &std); err != nil {
		return nil, errors.New("malformed id token claims")
	}
	now := a.cfg.Now().Unix()
	const skew = 60
	switch {
	case std.Iss != a.meta.Issuer:
		return nil, fmt.Errorf("id token issuer %q", std.Iss)
	case !containsString(std.Aud, a.cfg.ClientID):
		return nil, errors.New("id token audience does not include the client")
	case len(std.Aud) > 1 && std.Azp != a.cfg.ClientID:
		return nil, errors.New("id token azp is not the client")
	case std.Exp == 0 || now > std.Exp+skew:
		return nil, errors.New("id token expired")
	case std.Iat > now+skew:
		return nil, errors.New("id token issued in the future")
	case nonce == "" || std.Nonce != nonce:
		return nil, errors.New("id token nonce mismatch")
	}
	var c Claims
	if err := json.Unmarshal(cb, &c); err != nil {
		return nil, err
	}
	_ = json.Unmarshal(cb, &c.Raw)
	return &c, nil
}

func containsString(l []string, s string) bool {
	for _, x := range l {
		if x == s {
			return true
		}
	}
	return false
}
