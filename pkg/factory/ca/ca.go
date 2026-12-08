// Package ca is a small internal certificate authority for mutual TLS
// between factory services, built on crypto/x509.
//
// It is the factory's internal CA (its key a key:// key in the SecretStore).
// It signs each runner host's client certificate and its separate egress
// certificate at enrolment and renewal, and the server certificates of the
// API, the model gateway and the MCP gatekeeper:
//
//   - NewRoot creates a root (ECDSA P-256); Load reads one back;
//   - Issue and IssueCSR sign a certificate for one Purpose: server,
//     runner, egress or client. The purpose is written into the subject
//     (OU "goflow-purpose:<purpose>") and the extended key usage, so a
//     runner certificate cannot stand in for an egress one;
//   - Renew re-issues a certificate with the same key, names and purpose;
//   - Revoke, IsRevoked and CRL keep a revocation list;
//   - ServerTLSConfig and ClientTLSConfig build tls.Configs that require
//     and verify the other side, its purpose and its revocation.
package ca

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"net"
	"slices"
	"strings"
	"sync"
	"time"
)

// Purpose is what a certificate is for.
type Purpose string

const (
	// PurposeServer authenticates a service to its clients.
	PurposeServer Purpose = "server"
	// PurposeRunner authenticates a runner host to the control plane.
	PurposeRunner Purpose = "runner"
	// PurposeEgress authenticates a runner host's egress proxy to the
	// gateway, the MCP gatekeeper and the preview proxy, and is the
	// certificate run tokens are bound to.
	PurposeEgress Purpose = "egress"
	// PurposeClient is any other client.
	PurposeClient Purpose = "client"
)

func (p Purpose) valid() bool {
	return p == PurposeServer || p == PurposeRunner || p == PurposeEgress || p == PurposeClient
}

// IsClient reports whether certificates of this purpose authenticate clients.
func (p Purpose) IsClient() bool { return p.valid() && p != PurposeServer }

const purposeOU = "goflow-purpose:"

// PurposeOf reads the purpose a certificate was issued for ("" if none).
func PurposeOf(cert *x509.Certificate) Purpose {
	for _, ou := range cert.Subject.OrganizationalUnit {
		if p, ok := strings.CutPrefix(ou, purposeOU); ok && Purpose(p).valid() {
			return Purpose(p)
		}
	}
	return ""
}

// DefaultValidity is how long an issued certificate lasts (30 days, renewed
// at 20).
const DefaultValidity = 30 * 24 * time.Hour

// Revocations answers whether a serial number is revoked.
type Revocations interface {
	IsRevoked(serial *big.Int) bool
}

// CA is a certificate authority. It is safe for concurrent use.
type CA struct {
	cert    *x509.Certificate
	certPEM []byte
	key     crypto.Signer
	now     func() time.Time

	mu        sync.Mutex
	revoked   map[string]x509.RevocationListEntry
	crlNumber int64
}

// RootOptions configure NewRoot.
type RootOptions struct {
	CommonName   string // default "GoFlow Factory Internal CA"
	Organization string
	// Validity defaults to ten years.
	Validity time.Duration
	// Now defaults to time.Now.
	Now func() time.Time
}

// NewRoot creates a self-signed root.
func NewRoot(o RootOptions) (*CA, error) {
	now := o.Now
	if now == nil {
		now = time.Now
	}
	if o.CommonName == "" {
		o.CommonName = "GoFlow Factory Internal CA"
	}
	if o.Validity <= 0 {
		o.Validity = 10 * 365 * 24 * time.Hour
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	serial, err := newSerial()
	if err != nil {
		return nil, err
	}
	subj := pkix.Name{CommonName: o.CommonName}
	if o.Organization != "" {
		subj.Organization = []string{o.Organization}
	}
	t := now()
	tmpl := &x509.Certificate{
		SerialNumber: serial, Subject: subj,
		NotBefore: t.Add(-5 * time.Minute), NotAfter: t.Add(o.Validity),
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign | x509.KeyUsageDigitalSignature,
		BasicConstraintsValid: true, IsCA: true, MaxPathLenZero: true,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		return nil, err
	}
	return newCA(der, key, now)
}

func newCA(der []byte, key crypto.Signer, now func() time.Time) (*CA, error) {
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		return nil, err
	}
	if now == nil {
		now = time.Now
	}
	return &CA{
		cert: cert, key: key, now: now,
		certPEM: pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}),
		revoked: map[string]x509.RevocationListEntry{},
	}, nil
}

// Load reads a CA from its PEM certificate and PKCS#8 PEM private key.
func Load(certPEM, keyPEM []byte) (*CA, error) {
	cb, _ := pem.Decode(certPEM)
	if cb == nil || cb.Type != "CERTIFICATE" {
		return nil, errors.New("ca: no CERTIFICATE block")
	}
	kb, _ := pem.Decode(keyPEM)
	if kb == nil {
		return nil, errors.New("ca: no private key block")
	}
	k, err := x509.ParsePKCS8PrivateKey(kb.Bytes)
	if err != nil {
		return nil, fmt.Errorf("ca: %w", err)
	}
	signer, ok := k.(crypto.Signer)
	if !ok {
		return nil, errors.New("ca: the key cannot sign")
	}
	c, err := newCA(cb.Bytes, signer, nil)
	if err != nil {
		return nil, err
	}
	if !c.cert.IsCA {
		return nil, errors.New("ca: the certificate is not a CA")
	}
	if !publicKeysEqual(c.cert.PublicKey, signer.Public()) {
		return nil, errors.New("ca: the key does not match the certificate")
	}
	return c, nil
}

// SetClock replaces the CA's clock (for tests and tools).
func (c *CA) SetClock(now func() time.Time) { c.now = now }

// Certificate returns the CA certificate.
func (c *CA) Certificate() *x509.Certificate { return c.cert }

// CertPEM returns the CA certificate as PEM: the trust anchor to ship.
func (c *CA) CertPEM() []byte { return append([]byte(nil), c.certPEM...) }

// KeyPEM returns the CA key as PKCS#8 PEM. Keep it in a SecretStore.
func (c *CA) KeyPEM() ([]byte, error) {
	der, err := x509.MarshalPKCS8PrivateKey(c.key)
	if err != nil {
		return nil, err
	}
	return pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}), nil
}

// Pool returns a pool holding only this CA.
func (c *CA) Pool() *x509.CertPool {
	p := x509.NewCertPool()
	p.AddCert(c.cert)
	return p
}

// Request asks for one certificate.
type Request struct {
	Purpose     Purpose
	CommonName  string
	DNSNames    []string
	IPAddresses []net.IP
	// PublicKey is the subject's key; when nil a P-256 key is generated and
	// returned in Issued.KeyPEM.
	PublicKey crypto.PublicKey
	// Validity defaults to DefaultValidity.
	Validity time.Duration
}

// Issued is a signed certificate.
type Issued struct {
	Cert    *x509.Certificate
	CertPEM []byte
	// KeyPEM is set only when the CA generated the key.
	KeyPEM []byte
	// ChainPEM is the certificate followed by the CA certificate.
	ChainPEM []byte
}

// TLSCertificate pairs the certificate with its generated key.
func (i *Issued) TLSCertificate() (tls.Certificate, error) {
	if i.KeyPEM == nil {
		return tls.Certificate{}, errors.New("ca: the key was not generated by the CA; use tls.X509KeyPair with your own key")
	}
	return tls.X509KeyPair(i.ChainPEM, i.KeyPEM)
}

// Issue signs a certificate for req.
func (c *CA) Issue(req Request) (*Issued, error) {
	if !req.Purpose.valid() {
		return nil, fmt.Errorf("ca: unknown purpose %q", req.Purpose)
	}
	if req.CommonName == "" {
		return nil, errors.New("ca: a certificate needs a common name")
	}
	if req.Purpose == PurposeServer && len(req.DNSNames) == 0 && len(req.IPAddresses) == 0 {
		return nil, errors.New("ca: a server certificate needs a DNS name or an IP address")
	}
	var keyPEM []byte
	pub := req.PublicKey
	if pub == nil {
		k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		if err != nil {
			return nil, err
		}
		der, err := x509.MarshalPKCS8PrivateKey(k)
		if err != nil {
			return nil, err
		}
		keyPEM = pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})
		pub = &k.PublicKey
	}
	validity := req.Validity
	if validity <= 0 {
		validity = DefaultValidity
	}
	serial, err := newSerial()
	if err != nil {
		return nil, err
	}
	eku := x509.ExtKeyUsageClientAuth
	if req.Purpose == PurposeServer {
		eku = x509.ExtKeyUsageServerAuth
	}
	t := c.now()
	notAfter := t.Add(validity)
	if notAfter.After(c.cert.NotAfter) {
		notAfter = c.cert.NotAfter
	}
	tmpl := &x509.Certificate{
		SerialNumber: serial,
		Subject:      pkix.Name{CommonName: req.CommonName, OrganizationalUnit: []string{purposeOU + string(req.Purpose)}},
		DNSNames:     slices.Clone(req.DNSNames), IPAddresses: slices.Clone(req.IPAddresses),
		NotBefore: t.Add(-5 * time.Minute), NotAfter: notAfter,
		KeyUsage:    x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
		ExtKeyUsage: []x509.ExtKeyUsage{eku},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, c.cert, pub, c.key)
	if err != nil {
		return nil, fmt.Errorf("ca: %w", err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		return nil, err
	}
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	return &Issued{Cert: cert, CertPEM: certPEM, KeyPEM: keyPEM, ChainPEM: append(append([]byte(nil), certPEM...), c.certPEM...)}, nil
}

// IssueCSR signs a PEM certificate request (the subject keeps its private
// key). The CSR's signature is checked; its common name and SANs are used.
func (c *CA) IssueCSR(csrPEM []byte, purpose Purpose, validity time.Duration) (*Issued, error) {
	b, _ := pem.Decode(csrPEM)
	if b == nil || b.Type != "CERTIFICATE REQUEST" {
		return nil, errors.New("ca: no CERTIFICATE REQUEST block")
	}
	csr, err := x509.ParseCertificateRequest(b.Bytes)
	if err != nil {
		return nil, fmt.Errorf("ca: %w", err)
	}
	if err := csr.CheckSignature(); err != nil {
		return nil, fmt.Errorf("ca: the request's signature: %w", err)
	}
	return c.Issue(Request{Purpose: purpose, CommonName: csr.Subject.CommonName, DNSNames: csr.DNSNames, IPAddresses: csr.IPAddresses, PublicKey: csr.PublicKey, Validity: validity})
}

// Renew re-issues cert (which this CA must have issued and not revoked)
// with the same key, names and purpose and a new serial and validity. The
// old certificate stays valid until it expires or is revoked.
func (c *CA) Renew(cert *x509.Certificate, validity time.Duration) (*Issued, error) {
	if err := cert.CheckSignatureFrom(c.cert); err != nil {
		return nil, fmt.Errorf("ca: not issued by this CA: %w", err)
	}
	if c.IsRevoked(cert.SerialNumber) {
		return nil, errors.New("ca: the certificate is revoked")
	}
	p := PurposeOf(cert)
	if p == "" {
		return nil, errors.New("ca: the certificate has no purpose")
	}
	return c.Issue(Request{Purpose: p, CommonName: cert.Subject.CommonName, DNSNames: cert.DNSNames, IPAddresses: cert.IPAddresses, PublicKey: cert.PublicKey, Validity: validity})
}

// Revoke adds a serial number to the revocation list. reason is an RFC 5280
// reason code (0 unspecified, 1 key compromise, 4 superseded, 5 cessation).
func (c *CA) Revoke(serial *big.Int, reason int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.revoked[serial.String()] = x509.RevocationListEntry{SerialNumber: new(big.Int).Set(serial), RevocationTime: c.now().UTC(), ReasonCode: reason}
}

// IsRevoked reports whether serial is revoked.
func (c *CA) IsRevoked(serial *big.Int) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	_, ok := c.revoked[serial.String()]
	return ok
}

// CRL returns a signed DER certificate revocation list valid for validity
// (default 24 hours). Each call has a higher CRL number.
func (c *CA) CRL(validity time.Duration) ([]byte, error) {
	if validity <= 0 {
		validity = 24 * time.Hour
	}
	c.mu.Lock()
	c.crlNumber++
	n := c.crlNumber
	entries := make([]x509.RevocationListEntry, 0, len(c.revoked))
	for _, e := range c.revoked {
		entries = append(entries, e)
	}
	c.mu.Unlock()
	slices.SortFunc(entries, func(a, b x509.RevocationListEntry) int { return a.SerialNumber.Cmp(b.SerialNumber) })
	t := c.now()
	return x509.CreateRevocationList(rand.Reader, &x509.RevocationList{
		Number: big.NewInt(n), ThisUpdate: t, NextUpdate: t.Add(validity), RevokedCertificateEntries: entries,
	}, c.cert, c.key)
}

// CRLSet is a parsed revocation list, usable where the CA itself is not.
type CRLSet struct{ serials map[string]bool }

// ParseCRL parses a DER revocation list and checks it was signed by issuer.
func ParseCRL(der []byte, issuer *x509.Certificate) (*CRLSet, error) {
	rl, err := x509.ParseRevocationList(der)
	if err != nil {
		return nil, fmt.Errorf("ca: %w", err)
	}
	if err := rl.CheckSignatureFrom(issuer); err != nil {
		return nil, fmt.Errorf("ca: the revocation list: %w", err)
	}
	s := &CRLSet{serials: map[string]bool{}}
	for _, e := range rl.RevokedCertificateEntries {
		s.serials[e.SerialNumber.String()] = true
	}
	return s, nil
}

// IsRevoked reports whether serial is on the list.
func (s *CRLSet) IsRevoked(serial *big.Int) bool { return s != nil && s.serials[serial.String()] }

/* ───────────────────────── mTLS ───────────────────────── */

// ServerTLSConfig requires a client certificate that chains to roots, is
// not revoked (rev may be nil) and, when allow is not empty, was issued for
// one of the allowed purposes.
func ServerTLSConfig(cert tls.Certificate, roots *x509.CertPool, rev Revocations, allow ...Purpose) *tls.Config {
	return &tls.Config{
		MinVersion:   tls.VersionTLS12,
		Certificates: []tls.Certificate{cert},
		ClientAuth:   tls.RequireAndVerifyClientCert,
		ClientCAs:    roots,
		VerifyConnection: func(cs tls.ConnectionState) error {
			return checkPeer(cs, rev, allow)
		},
	}
}

// ClientTLSConfig presents cert and requires a server certificate for
// serverName that chains to roots, is not revoked (rev may be nil) and was
// issued for PurposeServer.
func ClientTLSConfig(cert tls.Certificate, roots *x509.CertPool, serverName string, rev Revocations) *tls.Config {
	return &tls.Config{
		MinVersion:   tls.VersionTLS12,
		Certificates: []tls.Certificate{cert},
		RootCAs:      roots,
		ServerName:   serverName,
		VerifyConnection: func(cs tls.ConnectionState) error {
			return checkPeer(cs, rev, []Purpose{PurposeServer})
		},
	}
}

// ServerTLS is ServerTLSConfig with this CA as the root and the revocation list.
func (c *CA) ServerTLS(cert tls.Certificate, allow ...Purpose) *tls.Config {
	return ServerTLSConfig(cert, c.Pool(), c, allow...)
}

// ClientTLS is ClientTLSConfig with this CA as the root and the revocation list.
func (c *CA) ClientTLS(cert tls.Certificate, serverName string) *tls.Config {
	return ClientTLSConfig(cert, c.Pool(), serverName, c)
}

// ErrPeerRefused is wrapped by every refusal of checkPeer.
var ErrPeerRefused = errors.New("ca: peer certificate refused")

func checkPeer(cs tls.ConnectionState, rev Revocations, allow []Purpose) error {
	if len(cs.PeerCertificates) == 0 {
		return fmt.Errorf("%w: none presented", ErrPeerRefused)
	}
	leaf := cs.PeerCertificates[0]
	if rev != nil {
		for _, c := range cs.PeerCertificates {
			if rev.IsRevoked(c.SerialNumber) {
				return fmt.Errorf("%w: serial %s is revoked", ErrPeerRefused, c.SerialNumber)
			}
		}
	}
	if len(allow) > 0 && !slices.Contains(allow, PurposeOf(leaf)) {
		return fmt.Errorf("%w: purpose %q is not one of %v", ErrPeerRefused, PurposeOf(leaf), allow)
	}
	return nil
}

func newSerial() (*big.Int, error) {
	return rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 127))
}

func publicKeysEqual(a, b crypto.PublicKey) bool {
	type eq interface{ Equal(crypto.PublicKey) bool }
	ea, ok := a.(eq)
	return ok && ea.Equal(b)
}
