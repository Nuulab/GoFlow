package egress

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/nuulab/goflow/pkg/trace"
)

// Resolver resolves host names. *net.Resolver implements it.
type Resolver interface {
	LookupNetIP(ctx context.Context, network, host string) ([]netip.Addr, error)
}

// Record is one log line: a connection or a request.
type Record struct {
	Time      time.Time     `json:"time"`
	Sandbox   string        `json:"sandbox,omitempty"`
	Hire      string        `json:"hire,omitempty"`
	Team      string        `json:"team,omitempty"`
	Role      string        `json:"role,omitempty"`
	IdentBy   string        `json:"ident_by,omitempty"`
	Kind      string        `json:"kind"` // connect, http, service
	Method    string        `json:"method,omitempty"`
	Target    string        `json:"target"`
	SNI       string        `json:"sni,omitempty"`
	Addr      string        `json:"addr,omitempty"`
	Status    int           `json:"status,omitempty"`
	BytesUp   int64         `json:"bytes_up"`
	BytesDown int64         `json:"bytes_down"`
	Duration  time.Duration `json:"duration"`
	Decision  string        `json:"decision"`
	Rule      string        `json:"rule,omitempty"`
	Error     string        `json:"error,omitempty"`
}

// Proxy is the forward and CONNECT proxy.
type Proxy struct {
	Registry *Registry
	// Resolver resolves CONNECT and forward targets (net.DefaultResolver
	// when nil). The proxy connects only to the address it checked.
	Resolver Resolver
	// Dialer dials upstream (a net.Dialer with DialTimeout when nil).
	Dialer func(ctx context.Context, network, addr string) (net.Conn, error)
	// Logger receives one line per connection and request (slog.Default
	// when nil).
	Logger *slog.Logger
	// SkipSNICheck turns off the ClientHello SNI check (tests of plain
	// tunnels only; never in production).
	SkipSNICheck bool
	// DialTimeout (10s), HelloTimeout (10s) and IdleTimeout (5m) bound a
	// tunnel.
	DialTimeout  time.Duration
	HelloTimeout time.Duration
	IdleTimeout  time.Duration
	// OnRecord is called with every record (audit pipeline, tests).
	OnRecord func(Record)
	// Burst reports sandboxes that keep hitting denies (optional).
	Burst *DenyWatcher

	cfg atomic.Pointer[Config]
}

// NewProxy returns a proxy over cfg.
func NewProxy(cfg *Config, reg *Registry) (*Proxy, error) {
	p := &Proxy{Registry: reg}
	if err := p.SetConfig(cfg); err != nil {
		return nil, err
	}
	return p, nil
}

// SetConfig validates and swaps in a new allow-list (SIGHUP reload).
func (p *Proxy) SetConfig(cfg *Config) error {
	if cfg == nil {
		return errors.New("egress: nil config")
	}
	if err := cfg.Validate(); err != nil {
		return err
	}
	p.cfg.Store(cfg)
	return nil
}

// Config returns the current allow-list.
func (p *Proxy) Config() *Config { return p.cfg.Load() }

func (p *Proxy) logger() *slog.Logger {
	if p.Logger != nil {
		return p.Logger
	}
	return slog.Default()
}

func (p *Proxy) resolver() Resolver {
	if p.Resolver != nil {
		return p.Resolver
	}
	return net.DefaultResolver
}

func (p *Proxy) dial(ctx context.Context, addr string) (net.Conn, error) {
	t := p.DialTimeout
	if t <= 0 {
		t = 10 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, t)
	defer cancel()
	if p.Dialer != nil {
		return p.Dialer(ctx, "tcp", addr)
	}
	var d net.Dialer
	return d.DialContext(ctx, "tcp", addr)
}

func (p *Proxy) emit(ctx context.Context, rec Record, span *trace.Span) {
	rec.Time = rec.Time.UTC()
	level := slog.LevelInfo
	if rec.Decision == Denied {
		level = slog.LevelWarn
	}
	p.logger().LogAttrs(ctx, level, "egress", slog.String("sandbox", rec.Sandbox), slog.String("hire", rec.Hire),
		slog.String("team", rec.Team), slog.String("role", rec.Role), slog.String("kind", rec.Kind),
		slog.String("method", rec.Method), slog.String("target", rec.Target), slog.String("sni", rec.SNI),
		slog.String("addr", rec.Addr), slog.Int("status", rec.Status), slog.Int64("bytes_up", rec.BytesUp),
		slog.Int64("bytes_down", rec.BytesDown), slog.Int64("duration_ms", rec.Duration.Milliseconds()),
		slog.String("decision", rec.Decision), slog.String("rule", rec.Rule), slog.String("error", rec.Error))
	if span != nil {
		span.SetAttrs(map[string]any{"sandbox": rec.Sandbox, "target": rec.Target, "decision": rec.Decision,
			"rule": rec.Rule, "bytes_up": rec.BytesUp, "bytes_down": rec.BytesDown, "sni": rec.SNI})
		var err error
		if rec.Decision == Denied {
			err = fmt.Errorf("egress denied: %s", rec.Rule)
		} else if rec.Error != "" {
			err = errors.New(rec.Error)
		}
		span.End(err)
	}
	if rec.Decision == Denied && p.Burst != nil {
		p.Burst.Deny(rec.Sandbox, rec.Time)
	}
	if p.OnRecord != nil {
		p.OnRecord(rec)
	}
}

// ServeHTTP implements http.Handler.
func (p *Proxy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodConnect {
		p.serveConnect(w, r)
		return
	}
	p.serveForward(w, r)
}

func (p *Proxy) begin(r *http.Request, kind string) (context.Context, *trace.Span, Record, *Registration) {
	ctx, span := trace.Start(r.Context(), trace.KindInternal, "egress."+kind)
	rec := Record{Time: time.Now(), Kind: kind, Method: r.Method}
	reg, by, err := p.Registry.Identify(r)
	if err != nil {
		rec.Decision, rec.Rule, rec.Error = Denied, "unknown_sandbox", err.Error()
		return ctx, span, rec, nil
	}
	rec.Sandbox, rec.Hire, rec.Team, rec.Role, rec.IdentBy = reg.Sandbox, reg.Hire, reg.Team, reg.Role, by
	return ctx, span, rec, reg
}

func deny(w http.ResponseWriter, status int, rule string) {
	w.Header().Set("X-Egress-Rule", rule)
	http.Error(w, "egress denied: "+rule, status)
}

// checkTarget checks host:port and resolves it to one allowed address.
func (p *Proxy) checkTarget(ctx context.Context, reg *Registration, host string, port int) (netip.Addr, Verdict) {
	cfg := p.Config()
	v := cfg.Check(reg, host, port)
	if !v.Allowed() {
		return netip.Addr{}, v
	}
	var addrs []netip.Addr
	if ip, err := netip.ParseAddr(host); err == nil {
		addrs = []netip.Addr{ip}
	} else {
		rctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		res, err := p.resolver().LookupNetIP(rctx, "ip", host)
		cancel()
		if err != nil || len(res) == 0 {
			return netip.Addr{}, Verdict{Decision: Denied, Rule: "dns_failed"}
		}
		addrs = res
	}
	// Every resolved address must pass (no mixed public/private answers).
	var chosen netip.Addr
	for _, a := range addrs {
		iv := cfg.CheckIP(reg, a)
		if !iv.Allowed() {
			return netip.Addr{}, Verdict{Decision: Denied, Rule: iv.Rule}
		}
		if !chosen.IsValid() {
			chosen = a.Unmap()
		}
	}
	return chosen, v
}

func (p *Proxy) serveConnect(w http.ResponseWriter, r *http.Request) {
	ctx, span, rec, reg := p.begin(r, "connect")
	rec.Target = r.Host
	if reg == nil {
		p.emit(ctx, rec, span)
		deny(w, http.StatusProxyAuthRequired, rec.Rule)
		return
	}
	host, portS, err := net.SplitHostPort(r.Host)
	port, perr := strconv.Atoi(portS)
	if err != nil || perr != nil || port < 1 || port > 65535 {
		rec.Decision, rec.Rule = Denied, "bad_target"
		p.emit(ctx, rec, span)
		deny(w, http.StatusBadRequest, rec.Rule)
		return
	}
	ip, v := p.checkTarget(ctx, reg, host, port)
	rec.Decision, rec.Rule = v.Decision, v.Rule
	if !v.Allowed() {
		p.emit(ctx, rec, span)
		deny(w, http.StatusForbidden, rec.Rule)
		return
	}
	rec.Addr = netip.AddrPortFrom(ip, uint16(port)).String()
	hj, ok := w.(http.Hijacker)
	if !ok {
		rec.Decision, rec.Rule, rec.Error = Denied, "no_hijack", "connection cannot be hijacked"
		p.emit(ctx, rec, span)
		deny(w, http.StatusInternalServerError, rec.Rule)
		return
	}
	client, brw, err := hj.Hijack()
	if err != nil {
		rec.Error = err.Error()
		p.emit(ctx, rec, span)
		return
	}
	defer client.Close()
	if _, err := client.Write([]byte("HTTP/1.1 200 Connection Established\r\n\r\n")); err != nil {
		rec.Error = err.Error()
		p.emit(ctx, rec, span)
		return
	}
	// Bytes the client already sent sit in the buffered reader.
	var src io.Reader = client
	if n := brw.Reader.Buffered(); n > 0 {
		pre, _ := brw.Reader.Peek(n)
		src = io.MultiReader(bytes.NewReader(bytes.Clone(pre)), client)
	}
	var hello []byte
	if !p.SkipSNICheck {
		ht := p.HelloTimeout
		if ht <= 0 {
			ht = 10 * time.Second
		}
		_ = client.SetReadDeadline(time.Now().Add(ht))
		sni, raw, err := peekSNI(src)
		_ = client.SetReadDeadline(time.Time{})
		rec.SNI = sni
		hostIsIP := net.ParseIP(host) != nil
		switch {
		case err != nil:
			rec.Decision, rec.Rule, rec.Error = Denied, "no_client_hello", err.Error()
		case sni == "" && !hostIsIP:
			rec.Decision, rec.Rule = Denied, "sni_missing"
		case sni != "" && !strings.EqualFold(strings.TrimSuffix(sni, "."), strings.TrimSuffix(host, ".")):
			rec.Decision, rec.Rule = Denied, "sni_mismatch"
		}
		if rec.Decision == Denied {
			p.emit(ctx, rec, span)
			return
		}
		hello = raw
		src = io.MultiReader(bytes.NewReader(raw), client)
	}
	_ = hello
	upstream, err := p.dial(ctx, rec.Addr)
	if err != nil {
		rec.Error = "dial: " + err.Error()
		p.emit(ctx, rec, span)
		return
	}
	defer upstream.Close()
	up, down := p.splice(client, src, upstream, v.MaxBytes)
	rec.BytesUp, rec.BytesDown = up, down
	rec.Duration = time.Since(rec.Time)
	if v.MaxBytes > 0 && up+down > v.MaxBytes {
		rec.Error = fmt.Sprintf("byte cap %d reached; tunnel closed", v.MaxBytes)
	}
	p.emit(ctx, rec, span)
}

// splice copies both ways until either side closes, the idle timeout passes
// or the byte cap is reached.
func (p *Proxy) splice(client net.Conn, src io.Reader, upstream net.Conn, maxBytes int64) (int64, int64) {
	idle := p.IdleTimeout
	if idle <= 0 {
		idle = 5 * time.Minute
	}
	var total atomic.Int64
	var up, down atomic.Int64
	var once sync.Once
	closeAll := func() { once.Do(func() { client.Close(); upstream.Close() }) }
	copyDir := func(dst net.Conn, src io.Reader, from net.Conn, n *atomic.Int64) {
		buf := make([]byte, 32<<10)
		for {
			_ = from.SetReadDeadline(time.Now().Add(idle))
			k, err := src.Read(buf)
			if k > 0 {
				n.Add(int64(k))
				if t := total.Add(int64(k)); maxBytes > 0 && t > maxBytes {
					closeAll()
					return
				}
				if _, werr := dst.Write(buf[:k]); werr != nil {
					closeAll()
					return
				}
			}
			if err != nil {
				if tc, ok := dst.(interface{ CloseWrite() error }); ok && errors.Is(err, io.EOF) {
					_ = tc.CloseWrite()
					return
				}
				closeAll()
				return
			}
		}
	}
	var wg sync.WaitGroup
	wg.Add(2)
	go func() { defer wg.Done(); copyDir(upstream, src, client, &up) }()
	go func() { defer wg.Done(); copyDir(client, upstream, upstream, &down) }()
	wg.Wait()
	closeAll()
	return up.Load(), down.Load()
}

// hopHeaders are removed when forwarding.
var hopHeaders = []string{"Connection", "Proxy-Connection", "Keep-Alive", "Proxy-Authenticate", "Proxy-Authorization",
	"Te", "Trailer", "Transfer-Encoding", "Upgrade"}

func (p *Proxy) serveForward(w http.ResponseWriter, r *http.Request) {
	ctx, span, rec, reg := p.begin(r, "http")
	rec.Target = r.URL.String()
	if reg == nil {
		p.emit(ctx, rec, span)
		deny(w, http.StatusProxyAuthRequired, rec.Rule)
		return
	}
	if !r.URL.IsAbs() || r.URL.Scheme != "http" {
		rec.Decision, rec.Rule = Denied, "not_a_proxy_request"
		p.emit(ctx, rec, span)
		deny(w, http.StatusBadRequest, rec.Rule)
		return
	}
	host := r.URL.Hostname()
	port := 80
	if ps := r.URL.Port(); ps != "" {
		port, _ = strconv.Atoi(ps)
	}
	ip, v := p.checkTarget(ctx, reg, host, port)
	rec.Decision, rec.Rule = v.Decision, v.Rule
	if !v.Allowed() {
		p.emit(ctx, rec, span)
		deny(w, http.StatusForbidden, rec.Rule)
		return
	}
	rec.Addr = netip.AddrPortFrom(ip, uint16(port)).String()
	out := r.Clone(ctx)
	out.RequestURI = ""
	for _, h := range hopHeaders {
		out.Header.Del(h)
	}
	var upBytes countingReader
	if r.Body != nil {
		upBytes.r = r.Body
		out.Body = io.NopCloser(&upBytes)
	}
	addr := rec.Addr
	tr := &http.Transport{
		DialContext:       func(ctx context.Context, _, _ string) (net.Conn, error) { return p.dial(ctx, addr) },
		DisableKeepAlives: true,
		TLSClientConfig:   &tls.Config{MinVersion: tls.VersionTLS12},
	}
	defer tr.CloseIdleConnections()
	resp, err := tr.RoundTrip(out)
	if err != nil {
		rec.Error = err.Error()
		rec.Status = http.StatusBadGateway
		p.emit(ctx, rec, span)
		http.Error(w, "egress: upstream failed", http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()
	for _, h := range hopHeaders {
		resp.Header.Del(h)
	}
	for k, vv := range resp.Header {
		for _, x := range vv {
			w.Header().Add(k, x)
		}
	}
	w.WriteHeader(resp.StatusCode)
	var body io.Reader = resp.Body
	if v.MaxBytes > 0 {
		body = io.LimitReader(resp.Body, v.MaxBytes)
	}
	n, _ := io.Copy(w, body)
	rec.Status, rec.BytesDown, rec.BytesUp = resp.StatusCode, n, upBytes.n
	rec.Duration = time.Since(rec.Time)
	p.emit(ctx, rec, span)
}

type countingReader struct {
	r io.Reader
	n int64
}

func (c *countingReader) Read(b []byte) (int, error) {
	n, err := c.r.Read(b)
	c.n += int64(n)
	return n, err
}

/* ───────────────────────── SNI peek ───────────────────────── */

// peekSNI reads a TLS ClientHello from r and returns its SNI and every byte
// it read (to replay upstream). It runs crypto/tls's own parser on a conn
// that records reads and discards writes, and aborts the handshake as soon
// as the hello is parsed, so nothing is ever sent to the client.
func peekSNI(r io.Reader) (string, []byte, error) {
	rec := &recordingConn{r: r}
	var sni string
	errAbort := errors.New("hello read")
	srv := tls.Server(rec, &tls.Config{GetConfigForClient: func(h *tls.ClientHelloInfo) (*tls.Config, error) {
		sni = h.ServerName
		return nil, errAbort
	}})
	err := srv.Handshake()
	if sni == "" && (err == nil || !strings.Contains(err.Error(), errAbort.Error())) {
		if err == nil {
			err = errors.New("no ClientHello")
		}
		return "", rec.buf.Bytes(), fmt.Errorf("not a TLS ClientHello: %v", err)
	}
	return sni, rec.buf.Bytes(), nil
}

type recordingConn struct {
	r   io.Reader
	buf bytes.Buffer
}

func (c *recordingConn) Read(b []byte) (int, error) {
	n, err := c.r.Read(b)
	c.buf.Write(b[:n])
	return n, err
}
func (c *recordingConn) Write(b []byte) (int, error)        { return len(b), nil }
func (c *recordingConn) Close() error                       { return nil }
func (c *recordingConn) LocalAddr() net.Addr                { return &net.TCPAddr{} }
func (c *recordingConn) RemoteAddr() net.Addr               { return &net.TCPAddr{} }
func (c *recordingConn) SetDeadline(t time.Time) error      { return nil }
func (c *recordingConn) SetReadDeadline(t time.Time) error  { return nil }
func (c *recordingConn) SetWriteDeadline(t time.Time) error { return nil }

/* ───────────────────────── deny bursts ───────────────────────── */

// DenyWatcher calls OnBurst once when a sandbox reaches Threshold denies
// within Window (for example 20 in 10 minutes pauses the hire).
type DenyWatcher struct {
	Threshold int
	Window    time.Duration
	OnBurst   func(sandbox string, denies int)

	mu    sync.Mutex
	hits  map[string][]time.Time
	fired map[string]bool
}

// Deny records one deny.
func (d *DenyWatcher) Deny(sandbox string, at time.Time) {
	if sandbox == "" {
		return
	}
	th, win := d.Threshold, d.Window
	if th <= 0 {
		th = 20
	}
	if win <= 0 {
		win = 10 * time.Minute
	}
	d.mu.Lock()
	if d.hits == nil {
		d.hits, d.fired = map[string][]time.Time{}, map[string]bool{}
	}
	h := append(d.hits[sandbox], at)
	cut := 0
	for cut < len(h) && at.Sub(h[cut]) > win {
		cut++
	}
	h = h[cut:]
	d.hits[sandbox] = h
	fire := len(h) >= th && !d.fired[sandbox]
	if fire {
		d.fired[sandbox] = true
	}
	n := len(h)
	d.mu.Unlock()
	if fire && d.OnBurst != nil {
		d.OnBurst(sandbox, n)
	}
}

// Reset forgets a sandbox (on unregister).
func (d *DenyWatcher) Reset(sandbox string) {
	d.mu.Lock()
	delete(d.hits, sandbox)
	delete(d.fired, sandbox)
	d.mu.Unlock()
}
