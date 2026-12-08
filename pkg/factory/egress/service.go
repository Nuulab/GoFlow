package egress

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
	"time"

	"github.com/nuulab/goflow/pkg/trace"
)

// DefaultSandboxHeader is the header a Service writes with the identified
// sandbox's name (any client copy is removed first).
const DefaultSandboxHeader = "X-Goflow-Sandbox"

// Service is a reverse-proxy listener for one fixed upstream: the model
// gateway or the MCP gatekeeper. A sandbox cannot choose the upstream, so
// the private-address rule does not apply; the profile's Listeners decide
// which sandboxes may use it.
type Service struct {
	// Name is the listener name profiles refer to ("gateway", "mcp").
	Name     string
	Upstream *url.URL
	// TLS is the upstream client config (mTLS with the egress certificate:
	// set Certificates and RootCAs). Nil uses the default for https.
	TLS      *tls.Config
	Registry *Registry
	// Config returns the current allow-list (Proxy.Config).
	Config func() *Config
	// StripPrefixes are client header prefixes removed before forwarding
	// ("x-goflow-" when nil).
	StripPrefixes []string
	// Keep are header names kept despite StripPrefixes (e.g.
	// "x-goflow-wrap-up" on the gateway listener).
	Keep []string
	// SandboxHeader is set to the sandbox name (DefaultSandboxHeader).
	SandboxHeader string
	// ExtraHeaders are added to every upstream request (e.g. a host id).
	ExtraHeaders map[string]string
	// Logger/OnRecord as on Proxy (Logger nil: slog.Default).
	Proxy *Proxy

	rp *httputil.ReverseProxy
}

// Handler returns the service's http.Handler.
func (s *Service) Handler() http.Handler {
	strip := s.StripPrefixes
	if strip == nil {
		strip = []string{"x-goflow-"}
	}
	sbHeader := s.SandboxHeader
	if sbHeader == "" {
		sbHeader = DefaultSandboxHeader
	}
	tr := &http.Transport{
		Proxy:                 nil,
		DialContext:           (&net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
		TLSClientConfig:       s.TLS,
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          100,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ExpectContinueTimeout: time.Second,
	}
	s.rp = &httputil.ReverseProxy{
		Transport:     tr,
		FlushInterval: -1, // stream model responses as they come
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.SetURL(s.Upstream)
			pr.Out.Host = s.Upstream.Host
			for name := range pr.Out.Header {
				lower := strings.ToLower(name)
				for _, p := range strip {
					if strings.HasPrefix(lower, p) && !containsFold(s.Keep, name) {
						pr.Out.Header.Del(name)
					}
				}
			}
			pr.Out.Header.Del(sbHeader)
			pr.Out.Header.Del("Forwarded")
			pr.Out.Header.Del("X-Forwarded-For")
			if reg, ok := pr.In.Context().Value(regKey{}).(*Registration); ok {
				pr.Out.Header.Set(sbHeader, reg.Sandbox)
			}
			for k, v := range s.ExtraHeaders {
				pr.Out.Header.Set(k, v)
			}
		},
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			http.Error(w, "egress: "+s.Name+" upstream failed", http.StatusBadGateway)
		},
	}
	return http.HandlerFunc(s.serve)
}

type regKey struct{}

func containsFold(list []string, s string) bool {
	for _, x := range list {
		if strings.EqualFold(x, s) {
			return true
		}
	}
	return false
}

func (s *Service) serve(w http.ResponseWriter, r *http.Request) {
	ctx, span := trace.Start(r.Context(), trace.KindInternal, "egress.service."+s.Name)
	rec := Record{Time: time.Now(), Kind: "service", Method: r.Method, Target: s.Name + ":" + r.URL.Path}
	emit := func() {
		rec.Duration = time.Since(rec.Time)
		if s.Proxy != nil {
			s.Proxy.emit(ctx, rec, span)
		} else {
			span.End(nil)
		}
	}
	reg, by, err := s.Registry.Identify(r)
	if err != nil {
		rec.Decision, rec.Rule, rec.Error = Denied, "unknown_sandbox", err.Error()
		emit()
		deny(w, http.StatusForbidden, rec.Rule)
		return
	}
	rec.Sandbox, rec.Hire, rec.Team, rec.Role, rec.IdentBy = reg.Sandbox, reg.Hire, reg.Team, reg.Role, by
	var cfg *Config
	if s.Config != nil {
		cfg = s.Config()
	}
	if cfg == nil || !cfg.Listener(reg, s.Name) {
		rec.Decision, rec.Rule = Denied, "listener_not_granted:"+s.Name
		emit()
		deny(w, http.StatusForbidden, rec.Rule)
		return
	}
	rec.Decision, rec.Rule = Allowed, "listener:"+s.Name
	cw := &countingWriter{ResponseWriter: w}
	r = r.WithContext(context.WithValue(ctx, regKey{}, reg))
	var body countingReader
	if r.Body != nil {
		body.r = r.Body
		r.Body = io.NopCloser(&body)
	}
	s.rp.ServeHTTP(cw, r)
	rec.Status, rec.BytesDown, rec.BytesUp = cw.status, cw.n, body.n
	emit()
}

type countingWriter struct {
	http.ResponseWriter
	n      int64
	status int
}

func (c *countingWriter) WriteHeader(code int) { c.status = code; c.ResponseWriter.WriteHeader(code) }
func (c *countingWriter) Write(b []byte) (int, error) {
	if c.status == 0 {
		c.status = http.StatusOK
	}
	n, err := c.ResponseWriter.Write(b)
	c.n += int64(n)
	return n, err
}
func (c *countingWriter) Flush() {
	if f, ok := c.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}
func (c *countingWriter) Unwrap() http.ResponseWriter { return c.ResponseWriter }

/* ───────────────────────── control API ───────────────────────── */

// ControlHandler serves the runner's control API (on a Unix socket):
//
//	POST   /v1/sandboxes                 register (Registration JSON)
//	PUT    /v1/sandboxes/{name}/phase    {"phase": "setup"|"session"}
//	DELETE /v1/sandboxes/{name}          unregister
//	GET    /v1/sandboxes                 list (tokens redacted)
//	POST   /v1/reload                    calls reload (SIGHUP equivalent)
func ControlHandler(reg *Registry, reload func() error, burst *DenyWatcher) http.Handler {
	mux := http.NewServeMux()
	writeJSON := func(w http.ResponseWriter, code int, v any) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(code)
		_ = json.NewEncoder(w).Encode(v)
	}
	fail := func(w http.ResponseWriter, code int, err error) {
		writeJSON(w, code, map[string]string{"error": err.Error()})
	}
	mux.HandleFunc("POST /v1/sandboxes", func(w http.ResponseWriter, r *http.Request) {
		var in Registration
		dec := json.NewDecoder(io.LimitReader(r.Body, 1<<20))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&in); err != nil {
			fail(w, http.StatusBadRequest, err)
			return
		}
		if err := reg.Register(in); err != nil {
			fail(w, http.StatusConflict, err)
			return
		}
		out, _ := reg.Get(in.Sandbox)
		writeJSON(w, http.StatusCreated, out)
	})
	mux.HandleFunc("PUT /v1/sandboxes/{name}/phase", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Phase string `json:"phase"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 1<<16)).Decode(&in); err != nil {
			fail(w, http.StatusBadRequest, err)
			return
		}
		if err := reg.SetPhase(r.PathValue("name"), in.Phase); err != nil {
			fail(w, http.StatusNotFound, err)
			return
		}
		out, _ := reg.Get(r.PathValue("name"))
		writeJSON(w, http.StatusOK, out)
	})
	mux.HandleFunc("DELETE /v1/sandboxes/{name}", func(w http.ResponseWriter, r *http.Request) {
		reg.Unregister(r.PathValue("name"))
		if burst != nil {
			burst.Reset(r.PathValue("name"))
		}
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("GET /v1/sandboxes", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, reg.List())
	})
	mux.HandleFunc("POST /v1/reload", func(w http.ResponseWriter, r *http.Request) {
		if reload == nil {
			fail(w, http.StatusNotImplemented, fmt.Errorf("reload is not configured"))
			return
		}
		if err := reload(); err != nil {
			fail(w, http.StatusUnprocessableEntity, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"status": "reloaded"})
	})
	return mux
}

// ControlClient talks to ControlHandler over a Unix socket (or any base URL
// with a custom HTTP client). The runner uses it to register sandboxes.
type ControlClient struct {
	BaseURL string
	HTTP    *http.Client
}

// NewControlClient returns a client for the control socket at path.
func NewControlClient(socket string) *ControlClient {
	return &ControlClient{BaseURL: "http://egress", HTTP: &http.Client{Timeout: 10 * time.Second,
		Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "unix", socket)
		}}}}
}

func (c *ControlClient) do(ctx context.Context, method, path string, in any) error {
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.BaseURL+path, body)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	hc := c.HTTP
	if hc == nil {
		hc = http.DefaultClient
	}
	resp, err := hc.Do(req)
	if err != nil {
		return fmt.Errorf("egress control: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		data, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return fmt.Errorf("egress control: %s %s: HTTP %d: %s", method, path, resp.StatusCode, strings.TrimSpace(string(data)))
	}
	return nil
}

// Register registers a sandbox.
func (c *ControlClient) Register(ctx context.Context, reg Registration) error {
	return c.do(ctx, http.MethodPost, "/v1/sandboxes", reg)
}

// SetPhase switches a sandbox's phase.
func (c *ControlClient) SetPhase(ctx context.Context, sandbox, phase string) error {
	return c.do(ctx, http.MethodPut, "/v1/sandboxes/"+url.PathEscape(sandbox)+"/phase", map[string]string{"phase": phase})
}

// Unregister removes a sandbox.
func (c *ControlClient) Unregister(ctx context.Context, sandbox string) error {
	return c.do(ctx, http.MethodDelete, "/v1/sandboxes/"+url.PathEscape(sandbox), nil)
}
