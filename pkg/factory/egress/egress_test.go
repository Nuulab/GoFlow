package egress

import (
	"bufio"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"fmt"
	"io"
	"log/slog"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

type mapResolver map[string]string

func (m mapResolver) LookupNetIP(_ context.Context, _, host string) ([]netip.Addr, error) {
	ip, ok := m[host]
	if !ok {
		return nil, fmt.Errorf("no such host %s", host)
	}
	return []netip.Addr{netip.MustParseAddr(ip)}, nil
}

type recorder struct {
	mu   sync.Mutex
	recs []Record
}

func (r *recorder) add(rec Record) { r.mu.Lock(); r.recs = append(r.recs, rec); r.mu.Unlock() }
func (r *recorder) last() Record {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.recs) == 0 {
		return Record{}
	}
	return r.recs[len(r.recs)-1]
}

func port(t *testing.T, rawURL string) int {
	u, _ := url.Parse(rawURL)
	p, err := strconv.Atoi(u.Port())
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// testProxy starts a proxy whose sandbox "sb-one" is 127.0.0.1 with profile.
func testProxy(t *testing.T, cfgJSON string, reg Registration) (*Proxy, *httptest.Server, *recorder) {
	t.Helper()
	cfg, err := ParseConfig([]byte(cfgJSON))
	if err != nil {
		t.Fatal(err)
	}
	r := NewRegistry()
	if reg.Sandbox == "" {
		reg = Registration{Sandbox: "sb-one", Hire: "H-1", Team: "dev", Role: "dev", Profile: "test", IPs: []string{"127.0.0.1"}}
	}
	if err := r.Register(reg); err != nil {
		t.Fatal(err)
	}
	p, err := NewProxy(cfg, r)
	if err != nil {
		t.Fatal(err)
	}
	rec := &recorder{}
	p.OnRecord = rec.add
	p.Logger = slog.New(slog.NewJSONHandler(io.Discard, nil))
	p.Resolver = mapResolver{"example.com": "127.0.0.1", "other.example": "127.0.0.1", "public.test": "93.184.216.34"}
	srv := httptest.NewServer(p)
	t.Cleanup(srv.Close)
	return p, srv, rec
}

func clientVia(proxyURL string, roots *x509.CertPool, header http.Header) *http.Client {
	pu, _ := url.Parse(proxyURL)
	return &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{
		Proxy:              http.ProxyURL(pu),
		TLSClientConfig:    &tls.Config{RootCAs: roots},
		ProxyConnectHeader: header,
	}}
}

func rootsOf(srv *httptest.Server) *x509.CertPool {
	pool := x509.NewCertPool()
	pool.AddCert(srv.Certificate())
	return pool
}

func TestConnectTunnelAllowed(t *testing.T) {
	up := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "hello from upstream") }))
	defer up.Close()
	pt := port(t, up.URL)
	cfg := fmt.Sprintf(`{"version":2,"profiles":{"test":{"connect":["example.com:%d"],"allow_cidrs":["127.0.0.1/32"]}}}`, pt)
	_, srv, rec := testProxy(t, cfg, Registration{})
	c := clientVia(srv.URL, rootsOf(up), nil)
	resp, err := c.Get(fmt.Sprintf("https://example.com:%d/", pt))
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if string(body) != "hello from upstream" {
		t.Fatalf("body %q", body)
	}
	time.Sleep(50 * time.Millisecond)
	c.CloseIdleConnections()
	deadline := time.Now().Add(2 * time.Second)
	for rec.last().Kind != "connect" && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	got := rec.last()
	if got.Decision != Allowed || got.SNI != "example.com" || got.Sandbox != "sb-one" || got.Hire != "H-1" || got.BytesDown == 0 {
		t.Fatalf("record %+v", got)
	}
}

func TestConnectDenials(t *testing.T) {
	up := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer up.Close()
	pt := port(t, up.URL)
	cfg := fmt.Sprintf(`{"version":2,"profiles":{
		"test":{"connect":["example.com:%[1]d","public.test:%[1]d"],"deny_hosts":["blocked.example"]},
		"open":{"connect":["example.com:%[1]d"],"allow_cidrs":["127.0.0.1/32"]}}}`, pt)
	_, srv, rec := testProxy(t, cfg, Registration{})
	c := clientVia(srv.URL, rootsOf(up), nil)

	// Allowed name, but it resolves to loopback: refused (DNS rebinding).
	if _, err := c.Get(fmt.Sprintf("https://example.com:%d/", pt)); err == nil {
		t.Fatal("private address reached")
	}
	if r := rec.last(); r.Decision != Denied || r.Rule != "private_address" {
		t.Fatalf("%+v", r)
	}
	// Not on the list.
	if _, err := c.Get(fmt.Sprintf("https://other.example:%d/", pt)); err == nil {
		t.Fatal("unlisted host reached")
	}
	if r := rec.last(); r.Rule != "not_allowlisted" {
		t.Fatalf("%+v", r)
	}
	// A literal metadata address.
	if _, err := c.Get("https://169.254.169.254/latest"); err == nil {
		t.Fatal("metadata reached")
	}
	// The wrong port of an allowed host.
	if _, err := c.Get("https://example.com:8443/"); err == nil {
		t.Fatal("wrong port reached")
	}
}

func TestConnectUnknownSandboxAndToken(t *testing.T) {
	up := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "ok") }))
	defer up.Close()
	pt := port(t, up.URL)
	cfg := fmt.Sprintf(`{"version":2,"profiles":{"test":{"connect":["example.com:%d"],"allow_cidrs":["127.0.0.1/32"]}}}`, pt)
	tok := "tok-0123456789abcdef"
	_, srv, rec := testProxy(t, cfg, Registration{Sandbox: "sb-tok", Profile: "test", Token: tok})
	// No token and no registered source address: 407.
	if _, err := clientVia(srv.URL, rootsOf(up), nil).Get(fmt.Sprintf("https://example.com:%d/", pt)); err == nil {
		t.Fatal("unknown sandbox allowed")
	}
	if r := rec.last(); r.Rule != "unknown_sandbox" {
		t.Fatalf("%+v", r)
	}
	h := http.Header{"Proxy-Authorization": {"Bearer " + tok}}
	resp, err := clientVia(srv.URL, rootsOf(up), h).Get(fmt.Sprintf("https://example.com:%d/", pt))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	bad := http.Header{"Proxy-Authorization": {"Bearer wrong-token-000000"}}
	if _, err := clientVia(srv.URL, rootsOf(up), bad).Get(fmt.Sprintf("https://example.com:%d/", pt)); err == nil {
		t.Fatal("wrong token allowed")
	}
}

// rawConnect opens a CONNECT tunnel by hand.
func rawConnect(t *testing.T, proxyURL, target string) net.Conn {
	t.Helper()
	pu, _ := url.Parse(proxyURL)
	conn, err := net.Dial("tcp", pu.Host)
	if err != nil {
		t.Fatal(err)
	}
	fmt.Fprintf(conn, "CONNECT %s HTTP/1.1\r\nHost: %s\r\n\r\n", target, target)
	br := bufio.NewReader(conn)
	resp, err := http.ReadResponse(br, &http.Request{Method: http.MethodConnect})
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != 200 {
		t.Fatalf("CONNECT status %d", resp.StatusCode)
	}
	return conn
}

func TestConnectSNIMismatch(t *testing.T) {
	up := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer up.Close()
	pt := port(t, up.URL)
	cfg := fmt.Sprintf(`{"version":2,"profiles":{"test":{"connect":["example.com:%d"],"allow_cidrs":["127.0.0.1/32"]}}}`, pt)
	_, srv, rec := testProxy(t, cfg, Registration{})
	conn := rawConnect(t, srv.URL, fmt.Sprintf("example.com:%d", pt))
	defer conn.Close()
	tc := tls.Client(conn, &tls.Config{ServerName: "evil.example", InsecureSkipVerify: true})
	_ = tc.SetDeadline(time.Now().Add(3 * time.Second))
	if err := tc.Handshake(); err == nil {
		t.Fatal("domain-fronted handshake succeeded")
	}
	deadline := time.Now().Add(2 * time.Second)
	for rec.last().Rule != "sni_mismatch" && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if r := rec.last(); r.Rule != "sni_mismatch" || r.SNI != "evil.example" {
		t.Fatalf("%+v", r)
	}
	// Not TLS at all.
	conn2 := rawConnect(t, srv.URL, fmt.Sprintf("example.com:%d", pt))
	defer conn2.Close()
	io.WriteString(conn2, "GET / HTTP/1.1\r\nHost: x\r\n\r\n")
	_ = conn2.SetReadDeadline(time.Now().Add(3 * time.Second))
	_, _ = io.ReadAll(conn2)
	deadline = time.Now().Add(2 * time.Second)
	for rec.last().Rule != "no_client_hello" && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if r := rec.last(); r.Rule != "no_client_hello" {
		t.Fatalf("%+v", r)
	}
}

func TestReportModeAndSetupPhase(t *testing.T) {
	up := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "ok") }))
	defer up.Close()
	pt := port(t, up.URL)
	cfg := fmt.Sprintf(`{"version":2,
		"hosts":{"registry":{"host":"example.com","port":%[1]d}},
		"profiles":{
			"base":{"setup":["registry"],"listeners":["gateway","mcp"],"allow_cidrs":["127.0.0.1/32"]},
			"test":{"extends":"base","report":["other.example:%[1]d"]}}}`, pt)
	p, srv, rec := testProxy(t, cfg, Registration{})
	c := clientVia(srv.URL, rootsOf(up), nil)
	// Session phase: the registry is not reachable.
	if _, err := c.Get(fmt.Sprintf("https://example.com:%d/", pt)); err == nil {
		t.Fatal("registry reachable outside setup")
	}
	if err := p.Registry.SetPhase("sb-one", PhaseSetup); err != nil {
		t.Fatal(err)
	}
	resp, err := c.Get(fmt.Sprintf("https://example.com:%d/", pt))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	// Report entry: allowed but logged as would_deny. The test cert does
	// not name other.example, so skip verification for this one.
	c2 := clientVia(srv.URL, nil, nil)
	c2.Transport.(*http.Transport).TLSClientConfig.InsecureSkipVerify = true
	_ = p.Registry.SetPhase("sb-one", PhaseSession)
	resp, err = c2.Get(fmt.Sprintf("https://other.example:%d/", pt))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	c2.CloseIdleConnections()
	deadline := time.Now().Add(2 * time.Second)
	for rec.last().Decision != WouldDeny && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if r := rec.last(); r.Decision != WouldDeny || r.Rule != "report:other.example:"+strconv.Itoa(pt) {
		t.Fatalf("%+v", r)
	}
	if !p.Config().Listener(&Registration{Profile: "test"}, "gateway") || p.Config().Listener(&Registration{Profile: "test", Phase: PhaseSetup}, "gateway") {
		t.Fatal("listener inheritance")
	}
}

func TestForwardHTTPAndByteCap(t *testing.T) {
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Proxy-Authorization") != "" {
			t.Error("proxy credentials leaked upstream")
		}
		io.WriteString(w, strings.Repeat("x", 100))
	}))
	defer up.Close()
	pt := port(t, up.URL)
	cfg := fmt.Sprintf(`{"version":2,"profiles":{"test":{"connect":["example.com:%d"],"allow_cidrs":["127.0.0.1/32"],"max_bytes":40}}}`, pt)
	_, srv, rec := testProxy(t, cfg, Registration{})
	resp, err := clientVia(srv.URL, nil, nil).Get(fmt.Sprintf("http://example.com:%d/x", pt))
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if len(body) != 40 {
		t.Fatalf("byte cap not applied: %d bytes", len(body))
	}
	if r := rec.last(); r.Kind != "http" || r.Decision != Allowed || r.Status != 200 {
		t.Fatalf("%+v", r)
	}
	// Port 80 not listed: denied.
	if resp, err := clientVia(srv.URL, nil, nil).Get("http://example.com/x"); err == nil {
		if resp.StatusCode != http.StatusForbidden {
			t.Fatalf("status %d", resp.StatusCode)
		}
		resp.Body.Close()
	}
}

func TestTunnelByteCap(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() { defer c.Close(); io.Copy(c, c) }()
		}
	}()
	pt := ln.Addr().(*net.TCPAddr).Port
	cfg := fmt.Sprintf(`{"version":2,"profiles":{"test":{"connect":["example.com:%d"],"allow_cidrs":["127.0.0.1/32"],"max_bytes":64}}}`, pt)
	p, srv, rec := testProxy(t, cfg, Registration{})
	p.SkipSNICheck = true
	conn := rawConnect(t, srv.URL, fmt.Sprintf("example.com:%d", pt))
	defer conn.Close()
	go conn.Write([]byte(strings.Repeat("y", 1000)))
	_ = conn.SetReadDeadline(time.Now().Add(3 * time.Second))
	n, _ := io.Copy(io.Discard, conn)
	if n >= 1000 {
		t.Fatalf("echoed %d bytes past the cap", n)
	}
	deadline := time.Now().Add(2 * time.Second)
	for !strings.Contains(rec.last().Error, "byte cap") && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if r := rec.last(); !strings.Contains(r.Error, "byte cap") {
		t.Fatalf("%+v", r)
	}
}

func selfSignedClientCert(t *testing.T) tls.Certificate {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "egress-host-1"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}, KeyUsage: x509.KeyUsageDigitalSignature}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}
}

func TestServiceListenerMTLS(t *testing.T) {
	var got http.Header
	var peer string
	up := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Header.Clone()
		if len(r.TLS.PeerCertificates) > 0 {
			peer = r.TLS.PeerCertificates[0].Subject.CommonName
		}
		io.WriteString(w, "gateway says hi")
	}))
	up.TLS = &tls.Config{ClientAuth: tls.RequireAnyClientCert}
	up.StartTLS()
	defer up.Close()
	cfg, err := ParseConfig([]byte(`{"version":2,"profiles":{"test":{"listeners":["gateway"]},"none":{}}}`))
	if err != nil {
		t.Fatal(err)
	}
	reg := NewRegistry()
	_ = reg.Register(Registration{Sandbox: "sb-one", Profile: "test", IPs: []string{"127.0.0.1"}})
	u, _ := url.Parse(up.URL)
	svc := &Service{Name: "gateway", Upstream: u, Registry: reg, Config: func() *Config { return cfg },
		Keep: []string{"X-Goflow-Wrap-Up"},
		TLS:  &tls.Config{RootCAs: rootsOf(up), Certificates: []tls.Certificate{selfSignedClientCert(t)}}}
	srv := httptest.NewServer(svc.Handler())
	defer srv.Close()
	req, _ := http.NewRequest(http.MethodPost, srv.URL+"/v1/messages", strings.NewReader("{}"))
	req.Header.Set("Authorization", "Bearer run-token")

	req.Header.Set("X-Goflow-Sandbox", "someone-else")
	req.Header.Set("X-Goflow-Admin", "1")
	req.Header.Set("X-Goflow-Wrap-Up", "1")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if string(body) != "gateway says hi" {
		t.Fatalf("%d %q", resp.StatusCode, body)
	}
	if got.Get("X-Goflow-Sandbox") != "sb-one" || got.Get("X-Goflow-Admin") != "" ||
		got.Get("X-Goflow-Wrap-Up") != "1" || got.Get("Authorization") != "Bearer run-token" {
		t.Fatalf("upstream headers %v", got)
	}
	if peer != "egress-host-1" {
		t.Fatalf("mTLS client cert not presented: %q", peer)
	}
	// A profile without the listener is refused.
	_ = reg.Register(Registration{Sandbox: "sb-one", Profile: "none", IPs: []string{"127.0.0.1"}})
	resp, err = http.Get(srv.URL + "/v1/messages")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("status %d", resp.StatusCode)
	}
}

func TestControlSocket(t *testing.T) {
	dir, err := os.MkdirTemp("/tmp", "gfeg")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	sock := dir + "/c.sock"
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	reg := NewRegistry()
	reloaded := 0
	srv := &http.Server{Handler: ControlHandler(reg, func() error { reloaded++; return nil }, nil)}
	go srv.Serve(ln)
	defer srv.Close()
	c := NewControlClient(sock)
	ctx := context.Background()
	if err := c.Register(ctx, Registration{Sandbox: "sb-two", Role: "dev", Subnets: []string{"10.9.0.0/28"}, Token: "abcdefghijklmnopq"}); err != nil {
		t.Fatal(err)
	}
	if err := c.Register(ctx, Registration{Sandbox: "sb-three", Role: "dev", Subnets: []string{"10.9.0.8/29"}}); err == nil {
		t.Fatal("overlapping subnet accepted")
	}
	if err := c.SetPhase(ctx, "sb-two", PhaseSetup); err != nil {
		t.Fatal(err)
	}
	if g, _ := reg.Get("sb-two"); g.Phase != PhaseSetup || g.Token != "redacted" {
		t.Fatalf("%+v", g)
	}
	if err := c.Unregister(ctx, "sb-two"); err != nil {
		t.Fatal(err)
	}
	if len(reg.List()) != 0 {
		t.Fatal("not unregistered")
	}
	if err := c.Register(ctx, Registration{Sandbox: "BAD NAME", Role: "dev", IPs: []string{"10.0.0.1"}}); err == nil {
		t.Fatal("bad name accepted")
	}
}

func TestConfigValidation(t *testing.T) {
	for name, bad := range map[string]string{
		"forbidden host": `{"profiles":{"p":{"connect":["api.anthropic.com"]}},"forbidden_hosts":["api.anthropic.com"]}`,
		"private ip":     `{"profiles":{"p":{"connect":["10.0.0.5"]}}}`,
		"extends loop":   `{"profiles":{"a":{"extends":"b"},"b":{"extends":"a"}}}`,
		"bad wildcard":   `{"profiles":{"p":{"connect":["a.*.com"]}}}`,
		"unknown list":   `{"profiles":{"p":{"connect":["@nope"]}}}`,
		"unknown field":  `{"profiles":{"p":{"connnect":[]}}}`,
		"bad role":       `{"profiles":{"p":{}},"roles":{"dev":"q"}}`,
	} {
		if _, err := ParseConfig([]byte(bad)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	cfg, err := ParseConfig([]byte(`{"lists":{"docs":["*.example.org","go.dev"]},
		"profiles":{"research":{"connect":["@docs"],"deny_hosts":["evil.example.org"]},"imp":{"job_hosts":true}},
		"roles":{"researcher":"research"}}`))
	if err != nil {
		t.Fatal(err)
	}
	r := &Registration{Sandbox: "sb", Role: "researcher"}
	for host, want := range map[string]string{"docs.example.org": Allowed, "example.org": Denied, "go.dev": Allowed, "evil.example.org": Denied, "x.com": Denied} {
		if v := cfg.Check(r, host, 443); v.Decision != want {
			t.Errorf("%s: %+v", host, v)
		}
	}
	imp := &Registration{Sandbox: "sb", Profile: "imp", JobHosts: []string{"github.com"}}
	if !cfg.Check(imp, "github.com", 443).Allowed() || cfg.Check(imp, "gitlab.com", 443).Allowed() {
		t.Fatal("job hosts")
	}
}

func TestForbiddenAddresses(t *testing.T) {
	for addr, want := range map[string]bool{
		"127.0.0.1": true, "10.1.2.3": true, "172.16.0.1": true, "192.168.1.1": true, "169.254.169.254": true,
		"100.64.0.1": true, "0.0.0.0": true, "::1": true, "fe80::1": true, "fd00:ec2::254": true,
		"::ffff:10.0.0.1": true, "224.0.0.1": true, "64:ff9b::a00:1": true,
		"93.184.216.34": false, "2606:4700::1111": false, "8.8.8.8": false,
	} {
		if got := Forbidden(netip.MustParseAddr(addr)); got != want {
			t.Errorf("Forbidden(%s) = %v", addr, got)
		}
	}
}

func TestDenyWatcher(t *testing.T) {
	var fired []string
	d := &DenyWatcher{Threshold: 3, Window: time.Minute, OnBurst: func(s string, n int) { fired = append(fired, s) }}
	now := time.Now()
	d.Deny("a", now)
	d.Deny("a", now.Add(2*time.Minute)) // the first fell out of the window
	d.Deny("a", now.Add(2*time.Minute+time.Second))
	if len(fired) != 0 {
		t.Fatal("fired early")
	}
	d.Deny("a", now.Add(2*time.Minute+2*time.Second))
	d.Deny("a", now.Add(2*time.Minute+3*time.Second))
	if len(fired) != 1 {
		t.Fatalf("fired %v", fired)
	}
}
