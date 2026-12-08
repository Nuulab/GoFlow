// Command goflow-egress is GoFlow's per-host egress proxy for sandboxes. It
// serves:
//
//   - the forward and CONNECT proxy (the only way out of a sandbox network),
//     enforcing each sandbox's egress profile from the allow-list;
//   - the service listeners that forward to the model gateway and the MCP
//     gatekeeper, optionally over mTLS with this host's egress certificate;
//   - the runner's control API on a Unix socket.
//
// It reloads the allow-list on SIGHUP (and POST /v1/reload on the control
// socket); a list that fails validation is refused and the old one stays.
//
//	goflow-egress -config /etc/goflow/egress.json
package main

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/nuulab/goflow/pkg/factory/egress"
)

// serviceConfig is one service listener.
type serviceConfig struct {
	Name     string            `json:"name"`     // "gateway", "mcp"
	Listen   string            `json:"listen"`   // ":8080" or "10.0.0.1:80"
	Upstream string            `json:"upstream"` // "https://gateway.internal"
	Keep     []string          `json:"keep,omitempty"`
	Headers  map[string]string `json:"headers,omitempty"`
	// mTLS client certificate (the egress certificate) and the CA bundle
	// for the upstream's server certificate.
	CertFile string `json:"certFile,omitempty"`
	KeyFile  string `json:"keyFile,omitempty"`
	CAFile   string `json:"caFile,omitempty"`
}

// fileConfig is the daemon's configuration file.
type fileConfig struct {
	// AllowList is the allow-list file (egress.Config JSON).
	AllowList string `json:"allowList"`
	// Listen addresses for the proxy (one per sandbox network, or one
	// address when sandboxes are identified by source IP or token).
	Listen []string `json:"listen"`
	// Control is the control socket path.
	Control string `json:"control"`
	// ControlMode is the socket's file mode (0660 when zero).
	ControlMode uint32          `json:"controlMode,omitempty"`
	Services    []serviceConfig `json:"services,omitempty"`
	// DenyBurst: denies within the window that raise a warning.
	DenyBurst       int    `json:"denyBurst,omitempty"`
	DenyBurstWindow string `json:"denyBurstWindow,omitempty"`
}

func main() {
	cfgPath := flag.String("config", "/etc/goflow/egress.json", "daemon configuration file")
	check := flag.Bool("check", false, "validate the configuration and the allow-list, then exit")
	flag.Parse()
	log := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	if err := run(*cfgPath, *check, log); err != nil {
		log.Error("goflow-egress", "error", err.Error())
		os.Exit(1)
	}
}

func loadFile(path string) (*fileConfig, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var c fileConfig
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&c); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if c.AllowList == "" || len(c.Listen) == 0 || c.Control == "" {
		return nil, errors.New("allowList, listen and control are required")
	}
	return &c, nil
}

func upstreamTLS(s serviceConfig) (*tls.Config, error) {
	if s.CertFile == "" && s.CAFile == "" {
		return nil, nil
	}
	tc := &tls.Config{MinVersion: tls.VersionTLS12}
	if s.CertFile != "" {
		cert, err := tls.LoadX509KeyPair(s.CertFile, s.KeyFile)
		if err != nil {
			return nil, fmt.Errorf("service %s: %w", s.Name, err)
		}
		tc.Certificates = []tls.Certificate{cert}
	}
	if s.CAFile != "" {
		pem, err := os.ReadFile(s.CAFile)
		if err != nil {
			return nil, err
		}
		pool := x509.NewCertPool()
		if !pool.AppendCertsFromPEM(pem) {
			return nil, fmt.Errorf("service %s: no certificates in %s", s.Name, s.CAFile)
		}
		tc.RootCAs = pool
	}
	return tc, nil
}

func run(path string, checkOnly bool, log *slog.Logger) error {
	fc, err := loadFile(path)
	if err != nil {
		return err
	}
	allow, err := egress.LoadConfig(fc.AllowList)
	if err != nil {
		return err
	}
	if checkOnly {
		fmt.Println("ok")
		return nil
	}
	reg := egress.NewRegistry()
	proxy, err := egress.NewProxy(allow, reg)
	if err != nil {
		return err
	}
	proxy.Logger = log
	window, _ := time.ParseDuration(fc.DenyBurstWindow)
	proxy.Burst = &egress.DenyWatcher{Threshold: fc.DenyBurst, Window: window, OnBurst: func(sb string, n int) {
		log.Warn("egress deny burst", "sandbox", sb, "denies", n)
	}}
	reload := func() error {
		c, err := egress.LoadConfig(fc.AllowList)
		if err != nil {
			return err
		}
		if err := proxy.SetConfig(c); err != nil {
			return err
		}
		log.Info("egress allow-list reloaded", "file", fc.AllowList)
		return nil
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	var servers []*http.Server
	errc := make(chan error, 8)
	serve := func(name string, ln net.Listener, h http.Handler) {
		srv := &http.Server{Handler: h, ReadHeaderTimeout: 10 * time.Second}
		servers = append(servers, srv)
		go func() {
			log.Info("listening", "listener", name, "addr", ln.Addr().String())
			if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
				errc <- fmt.Errorf("%s: %w", name, err)
			}
		}()
	}
	for _, addr := range fc.Listen {
		ln, err := net.Listen("tcp", addr)
		if err != nil {
			return err
		}
		serve("proxy", ln, proxy)
	}
	for _, s := range fc.Services {
		u, err := url.Parse(s.Upstream)
		if err != nil || u.Host == "" {
			return fmt.Errorf("service %s: bad upstream %q", s.Name, s.Upstream)
		}
		tc, err := upstreamTLS(s)
		if err != nil {
			return err
		}
		svc := &egress.Service{Name: s.Name, Upstream: u, TLS: tc, Registry: reg, Config: proxy.Config,
			Keep: s.Keep, ExtraHeaders: s.Headers, Proxy: proxy}
		ln, err := net.Listen("tcp", s.Listen)
		if err != nil {
			return err
		}
		serve("service:"+s.Name, ln, svc.Handler())
	}
	_ = os.Remove(fc.Control)
	cln, err := net.Listen("unix", fc.Control)
	if err != nil {
		return err
	}
	mode := os.FileMode(fc.ControlMode)
	if mode == 0 {
		mode = 0o660
	}
	if err := os.Chmod(fc.Control, mode); err != nil {
		return err
	}
	serve("control", cln, egress.ControlHandler(reg, reload, proxy.Burst))

	hup := make(chan os.Signal, 1)
	signal.Notify(hup, syscall.SIGHUP)
	for {
		select {
		case <-hup:
			if err := reload(); err != nil {
				log.Error("reload refused; keeping the old allow-list", "error", err.Error())
			}
		case err := <-errc:
			shutdown(servers)
			return err
		case <-ctx.Done():
			shutdown(servers)
			_ = os.Remove(fc.Control)
			return nil
		}
	}
}

func shutdown(servers []*http.Server) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	for _, s := range servers {
		_ = s.Shutdown(ctx)
	}
}
