package ca

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func mustRoot(t *testing.T) *CA {
	t.Helper()
	c, err := NewRoot(RootOptions{Organization: "Nuulab"})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func mustIssue(t *testing.T, c *CA, req Request) (*Issued, tls.Certificate) {
	t.Helper()
	is, err := c.Issue(req)
	if err != nil {
		t.Fatal(err)
	}
	pair, err := is.TLSCertificate()
	if err != nil {
		t.Fatal(err)
	}
	return is, pair
}

func TestIssuePurposes(t *testing.T) {
	c := mustRoot(t)
	if !c.Certificate().IsCA || c.Certificate().Subject.CommonName == "" {
		t.Fatal("root")
	}
	srv, _ := mustIssue(t, c, Request{Purpose: PurposeServer, CommonName: "mcp", DNSNames: []string{"localhost"}, IPAddresses: []net.IP{net.ParseIP("127.0.0.1")}})
	run, _ := mustIssue(t, c, Request{Purpose: PurposeRunner, CommonName: "runner-1"})
	egr, _ := mustIssue(t, c, Request{Purpose: PurposeEgress, CommonName: "runner-1-egress"})
	cases := []struct {
		is  *Issued
		p   Purpose
		eku x509.ExtKeyUsage
	}{{srv, PurposeServer, x509.ExtKeyUsageServerAuth}, {run, PurposeRunner, x509.ExtKeyUsageClientAuth}, {egr, PurposeEgress, x509.ExtKeyUsageClientAuth}}
	for _, k := range cases {
		if PurposeOf(k.is.Cert) != k.p || k.is.Cert.ExtKeyUsage[0] != k.eku {
			t.Errorf("%s: purpose %q eku %v", k.p, PurposeOf(k.is.Cert), k.is.Cert.ExtKeyUsage)
		}
		if _, err := k.is.Cert.Verify(x509.VerifyOptions{Roots: c.Pool(), KeyUsages: []x509.ExtKeyUsage{k.eku}}); err != nil {
			t.Errorf("%s: %v", k.p, err)
		}
		if d := k.is.Cert.NotAfter.Sub(k.is.Cert.NotBefore); d < DefaultValidity || d > DefaultValidity+time.Hour {
			t.Errorf("%s: validity %v", k.p, d)
		}
	}
	if run.Cert.SerialNumber.Cmp(egr.Cert.SerialNumber) == 0 {
		t.Fatal("serials repeat")
	}
	for _, bad := range []Request{
		{Purpose: "admin", CommonName: "x"},
		{Purpose: PurposeRunner},
		{Purpose: PurposeServer, CommonName: "no-names"},
	} {
		if _, err := c.Issue(bad); err == nil {
			t.Errorf("%+v issued", bad)
		}
	}
	if PurposeServer.IsClient() || !PurposeEgress.IsClient() {
		t.Fatal("IsClient")
	}
}

func TestCSRRenewLoad(t *testing.T) {
	c := mustRoot(t)
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	csrDER, _ := x509.CreateCertificateRequest(rand.Reader, &x509.CertificateRequest{Subject: pkix.Name{CommonName: "runner-7"}}, key)
	csrPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE REQUEST", Bytes: csrDER})
	is, err := c.IssueCSR(csrPEM, PurposeRunner, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if is.KeyPEM != nil || !is.Cert.PublicKey.(*ecdsa.PublicKey).Equal(&key.PublicKey) || is.Cert.Subject.CommonName != "runner-7" {
		t.Fatal("csr issue")
	}
	if _, err := is.TLSCertificate(); err == nil {
		t.Fatal("TLSCertificate without a generated key")
	}
	if _, err := c.IssueCSR([]byte("junk"), PurposeRunner, 0); err == nil {
		t.Fatal("junk csr")
	}
	// Renew: same key and purpose, a new serial.
	ren, err := c.Renew(is.Cert, 2*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if ren.Cert.SerialNumber.Cmp(is.Cert.SerialNumber) == 0 || PurposeOf(ren.Cert) != PurposeRunner || !ren.Cert.PublicKey.(*ecdsa.PublicKey).Equal(&key.PublicKey) {
		t.Fatal("renew")
	}
	// A foreign certificate and a revoked one are not renewed.
	other := mustRoot(t)
	foreign, _ := mustIssue(t, other, Request{Purpose: PurposeRunner, CommonName: "x"})
	if _, err := c.Renew(foreign.Cert, 0); err == nil {
		t.Fatal("renewed a foreign certificate")
	}
	c.Revoke(ren.Cert.SerialNumber, 1)
	if _, err := c.Renew(ren.Cert, 0); err == nil {
		t.Fatal("renewed a revoked certificate")
	}
	// Load round trip.
	keyPEM, _ := c.KeyPEM()
	back, err := Load(c.CertPEM(), keyPEM)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := back.Issue(Request{Purpose: PurposeClient, CommonName: "cli"}); err != nil {
		t.Fatal(err)
	}
	otherKey, _ := other.KeyPEM()
	if _, err := Load(c.CertPEM(), otherKey); err == nil {
		t.Fatal("mismatched key loaded")
	}
	leafKey := foreign.KeyPEM
	if _, err := Load(foreign.CertPEM, leafKey); err == nil {
		t.Fatal("a leaf loaded as a CA")
	}
}

func TestCRL(t *testing.T) {
	c := mustRoot(t)
	a, _ := mustIssue(t, c, Request{Purpose: PurposeRunner, CommonName: "a"})
	b, _ := mustIssue(t, c, Request{Purpose: PurposeRunner, CommonName: "b"})
	c.Revoke(a.Cert.SerialNumber, 4)
	der, err := c.CRL(time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	set, err := ParseCRL(der, c.Certificate())
	if err != nil {
		t.Fatal(err)
	}
	if !set.IsRevoked(a.Cert.SerialNumber) || set.IsRevoked(b.Cert.SerialNumber) {
		t.Fatal("crl contents")
	}
	if _, err := ParseCRL(der, mustRoot(t).Certificate()); err == nil {
		t.Fatal("a CRL verified under another CA")
	}
	der2, _ := c.CRL(0)
	rl1, _ := x509.ParseRevocationList(der)
	rl2, _ := x509.ParseRevocationList(der2)
	if rl2.Number.Cmp(rl1.Number) <= 0 {
		t.Fatal("CRL number did not grow")
	}
}

// TestMTLS runs a real TLS server that admits only runner certificates.
func TestMTLS(t *testing.T) {
	c := mustRoot(t)
	_, serverPair := mustIssue(t, c, Request{Purpose: PurposeServer, CommonName: "api", DNSNames: []string{"localhost"}, IPAddresses: []net.IP{net.ParseIP("127.0.0.1")}})
	runner, runnerPair := mustIssue(t, c, Request{Purpose: PurposeRunner, CommonName: "runner-1"})
	_, egressPair := mustIssue(t, c, Request{Purpose: PurposeEgress, CommonName: "runner-1-egress"})
	_, clientAsServer := mustIssue(t, c, Request{Purpose: PurposeRunner, CommonName: "impostor"})
	_, foreignPair := mustIssue(t, mustRoot(t), Request{Purpose: PurposeRunner, CommonName: "foreign"})

	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, r.TLS.PeerCertificates[0].Subject.CommonName)
	}))
	srv.TLS = c.ServerTLS(serverPair, PurposeRunner)
	srv.StartTLS()
	defer srv.Close()

	get := func(pair tls.Certificate) (string, error) {
		cl := &http.Client{Transport: &http.Transport{TLSClientConfig: c.ClientTLS(pair, "localhost")}, Timeout: 5 * time.Second}
		resp, err := cl.Get(srv.URL)
		if err != nil {
			return "", err
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return string(b), nil
	}
	if who, err := get(runnerPair); err != nil || who != "runner-1" {
		t.Fatalf("runner: %q %v", who, err)
	}
	if _, err := get(egressPair); err == nil {
		t.Fatal("an egress certificate was admitted where only runners are")
	}
	if _, err := get(foreignPair); err == nil {
		t.Fatal("a foreign CA's certificate was admitted")
	}
	if _, err := get(tls.Certificate{}); err == nil {
		t.Fatal("no client certificate was admitted")
	}
	c.Revoke(runner.Cert.SerialNumber, 1)
	if _, err := get(runnerPair); err == nil {
		t.Fatal("a revoked certificate was admitted")
	}

	// The client refuses a server whose certificate is not a server one.
	bad := httptest.NewUnstartedServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	bad.TLS = &tls.Config{Certificates: []tls.Certificate{clientAsServer}}
	bad.StartTLS()
	defer bad.Close()
	cl := &http.Client{Transport: &http.Transport{TLSClientConfig: ClientTLSConfig(egressPair, c.Pool(), "localhost", nil)}, Timeout: 5 * time.Second}
	if _, err := cl.Get(bad.URL); err == nil {
		t.Fatal("the client trusted a runner certificate as a server")
	}
	err := checkPeer(tls.ConnectionState{}, nil, nil)
	if !errors.Is(err, ErrPeerRefused) {
		t.Fatal(err)
	}
}
