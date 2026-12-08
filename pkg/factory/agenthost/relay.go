package agenthost

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"
)

// Relay is a reverse proxy on 127.0.0.1 that forwards to one upstream and
// adds the current token, read from its file on every request. Clients in
// the sandbox talk to the relay with a placeholder credential, so the token
// is in no client config and a renewed token (the runner replaces the file
// atomically) takes effect on the next request.
type Relay struct {
	Upstream *url.URL
	// TokenFile holds the token.
	TokenFile string
	// Header names receiving the token: "Authorization" gets "Bearer
	// <token>", any other name the bare token.
	Header []string
	// Transport for upstream requests (http.ProxyFromEnvironment, so the
	// egress listener and NO_PROXY apply).
	Transport http.RoundTripper

	mu    sync.RWMutex
	extra map[string]string
	ln    net.Listener
	srv   *http.Server
}

// StartRelay starts a relay on 127.0.0.1 on an ephemeral port.
func StartRelay(upstream, tokenFile string, header ...string) (*Relay, error) {
	u, err := url.Parse(upstream)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return nil, fmt.Errorf("relay: bad upstream %q", upstream)
	}
	if len(header) == 0 {
		header = []string{"Authorization"}
	}
	r := &Relay{Upstream: u, TokenFile: tokenFile, Header: header}
	if err := r.Start(); err != nil {
		return nil, err
	}
	return r, nil
}

// Start listens and serves.
func (r *Relay) Start() error {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return err
	}
	tr := r.Transport
	if tr == nil {
		tr = &http.Transport{Proxy: http.ProxyFromEnvironment, ForceAttemptHTTP2: true, MaxIdleConns: 20,
			IdleConnTimeout: 90 * time.Second, TLSHandshakeTimeout: 10 * time.Second}
	}
	rp := &httputil.ReverseProxy{
		Transport:     tr,
		FlushInterval: -1,
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.SetURL(r.Upstream)
			pr.Out.Host = r.Upstream.Host
			pr.Out.Header.Del("Authorization")
			pr.Out.Header.Del("X-Api-Key")
			pr.Out.Header.Del("Forwarded")
			pr.Out.Header.Del("X-Forwarded-For")
			pr.Out.Header.Del("X-Forwarded-Host")
			pr.Out.Header.Del("X-Forwarded-Proto")
			if tok, ok := pr.In.Context().Value(tokenKey{}).(string); ok {
				for _, h := range r.Header {
					if strings.EqualFold(h, "Authorization") {
						pr.Out.Header.Set("Authorization", "Bearer "+tok)
					} else {
						pr.Out.Header.Set(h, tok)
					}
				}
			}
			r.mu.RLock()
			for k, v := range r.extra {
				pr.Out.Header.Set(k, v)
			}
			r.mu.RUnlock()
		},
		ErrorHandler: func(w http.ResponseWriter, req *http.Request, err error) {
			http.Error(w, "relay: upstream failed", http.StatusBadGateway)
		},
	}
	h := http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		tok, err := r.token()
		if err != nil {
			http.Error(w, "relay: token unavailable", http.StatusServiceUnavailable)
			return
		}
		rp.ServeHTTP(w, req.WithContext(context.WithValue(req.Context(), tokenKey{}, tok)))
	})
	r.ln = ln
	r.srv = &http.Server{Handler: h, ReadHeaderTimeout: 10 * time.Second}
	go func() { _ = r.srv.Serve(ln) }()
	return nil
}

type tokenKey struct{}

func (r *Relay) token() (string, error) {
	b, err := os.ReadFile(r.TokenFile)
	if err != nil {
		return "", err
	}
	tok := strings.TrimSpace(string(b))
	if tok == "" || strings.ContainsAny(tok, "\r\n") {
		return "", errors.New("relay: empty or malformed token")
	}
	return tok, nil
}

// URL is the relay's base URL ("http://127.0.0.1:<port>").
func (r *Relay) URL() string { return "http://" + r.ln.Addr().String() }

// SetHeader adds a header to every upstream request ("" removes it), e.g. the
// wrap-up marker for the handoff resume.
func (r *Relay) SetHeader(name, value string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.extra == nil {
		r.extra = map[string]string{}
	}
	if value == "" {
		delete(r.extra, name)
	} else {
		r.extra[name] = value
	}
}

// Close stops the relay.
func (r *Relay) Close() error {
	if r.srv == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	return r.srv.Shutdown(ctx)
}
