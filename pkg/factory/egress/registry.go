package egress

import (
	"crypto/subtle"
	"encoding/base64"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"regexp"
	"slices"
	"strings"
	"sync"
)

// Phases of a registration.
const (
	PhaseSession = "session" // the agent's session: the profile's connect list
	PhaseSetup   = "setup"   // the runner's setup step: the profile's setup list, no listeners
)

// Registration is one sandbox known to the proxy. The runner registers it
// before the sandbox can send anything; nothing a sandbox sends changes it.
type Registration struct {
	Sandbox string `json:"sandbox"`
	Hire    string `json:"hire,omitempty"`
	Team    string `json:"team,omitempty"`
	Role    string `json:"role,omitempty"`
	JobKind string `json:"job_kind,omitempty"`
	Image   string `json:"image,omitempty"`
	// Profile names the egress profile (else Roles[Role]).
	Profile string `json:"profile,omitempty"`
	// Phase is "session" (default) or "setup".
	Phase string `json:"phase,omitempty"`
	// Subnets and IPs identify the sandbox by source address (its own
	// internal network).
	Subnets []string `json:"subnets,omitempty"`
	IPs     []string `json:"ips,omitempty"`
	// ListenAddrs identify it by the proxy address the connection arrived on
	// (the proxy's address on that sandbox's network).
	ListenAddrs []string `json:"listen_addrs,omitempty"`
	// Token identifies it by Proxy-Authorization (Bearer or Basic password).
	Token string `json:"token,omitempty"`
	// JobHosts are the job's own hosts (import, verify profiles).
	JobHosts []string `json:"job_hosts,omitempty"`

	prefixes []netip.Prefix
}

var reSandbox = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{1,62}$`)

// Validate checks a registration.
func (r *Registration) Validate() error {
	var errs []string
	if !reSandbox.MatchString(r.Sandbox) {
		errs = append(errs, fmt.Sprintf("sandbox %q: want a lower-case DNS label", r.Sandbox))
	}
	switch r.Phase {
	case "", PhaseSession, PhaseSetup:
	default:
		errs = append(errs, fmt.Sprintf("phase %q: want session or setup", r.Phase))
	}
	if r.Profile == "" && r.Role == "" {
		errs = append(errs, "profile or role is required")
	}
	if len(r.Subnets) == 0 && len(r.IPs) == 0 && len(r.ListenAddrs) == 0 && r.Token == "" {
		errs = append(errs, "one of subnets, ips, listen_addrs or token is required to identify the sandbox")
	}
	if r.Token != "" && len(r.Token) < 16 {
		errs = append(errs, "token: at least 16 characters")
	}
	var pfx []netip.Prefix
	for _, s := range append(slices.Clone(r.Subnets), r.IPs...) {
		p, err := netip.ParsePrefix(s)
		if err != nil {
			a, aerr := netip.ParseAddr(s)
			if aerr != nil {
				errs = append(errs, fmt.Sprintf("address %q: %v", s, err))
				continue
			}
			p = netip.PrefixFrom(a, a.BitLen())
		}
		pfx = append(pfx, p.Masked())
	}
	r.prefixes = pfx
	if len(errs) > 0 {
		return fmt.Errorf("egress registration: %s", strings.Join(errs, "; "))
	}
	if r.Phase == "" {
		r.Phase = PhaseSession
	}
	return nil
}

// Registry holds the registered sandboxes. It is safe for concurrent use.
type Registry struct {
	mu   sync.RWMutex
	regs map[string]*Registration
}

// NewRegistry returns an empty registry.
func NewRegistry() *Registry { return &Registry{regs: map[string]*Registration{}} }

// Register adds or replaces a sandbox. Its subnets, IPs, listen addresses
// and token must not overlap another sandbox's.
func (r *Registry) Register(reg Registration) error {
	if err := reg.Validate(); err != nil {
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.regs == nil {
		r.regs = map[string]*Registration{}
	}
	for name, o := range r.regs {
		if name == reg.Sandbox {
			continue
		}
		for _, a := range reg.prefixes {
			for _, b := range o.prefixes {
				if a.Overlaps(b) {
					return fmt.Errorf("egress registration: %s overlaps sandbox %s (%s)", a, name, b)
				}
			}
		}
		for _, l := range reg.ListenAddrs {
			if slices.Contains(o.ListenAddrs, l) {
				return fmt.Errorf("egress registration: listen address %s belongs to sandbox %s", l, name)
			}
		}
		if reg.Token != "" && subtle.ConstantTimeCompare([]byte(reg.Token), []byte(o.Token)) == 1 {
			return fmt.Errorf("egress registration: token is already in use")
		}
	}
	c := reg
	r.regs[reg.Sandbox] = &c
	return nil
}

// SetPhase switches a sandbox between setup and session.
func (r *Registry) SetPhase(sandbox, phase string) error {
	if phase != PhaseSetup && phase != PhaseSession {
		return fmt.Errorf("egress: phase %q: want session or setup", phase)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	reg, ok := r.regs[sandbox]
	if !ok {
		return fmt.Errorf("egress: sandbox %s is not registered", sandbox)
	}
	c := *reg
	c.Phase = phase
	r.regs[sandbox] = &c
	return nil
}

// Unregister removes a sandbox (idempotent).
func (r *Registry) Unregister(sandbox string) {
	r.mu.Lock()
	delete(r.regs, sandbox)
	r.mu.Unlock()
}

// Get returns a copy of a registration.
func (r *Registry) Get(sandbox string) (Registration, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	reg, ok := r.regs[sandbox]
	if !ok {
		return Registration{}, false
	}
	return redacted(reg), true
}

// List returns every registration (tokens redacted).
func (r *Registry) List() []Registration {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]Registration, 0, len(r.regs))
	for _, name := range sortedKeys(r.regs) {
		out = append(out, redacted(r.regs[name]))
	}
	return out
}

func redacted(reg *Registration) Registration {
	c := *reg
	if c.Token != "" {
		c.Token = "redacted"
	}
	return c
}

// Identify finds the sandbox a request comes from: by Proxy-Authorization
// token when the request carries one (an unknown token is an error, never a
// fallback), else by the listener address it arrived on, else by its source
// address.
func (r *Registry) Identify(req *http.Request) (*Registration, string, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if tok := proxyToken(req.Header.Get("Proxy-Authorization")); tok != "" {
		for _, reg := range r.regs {
			if reg.Token != "" && subtle.ConstantTimeCompare([]byte(tok), []byte(reg.Token)) == 1 {
				c := *reg
				return &c, "token", nil
			}
		}
		return nil, "", fmt.Errorf("unknown proxy token")
	}
	if la, ok := req.Context().Value(http.LocalAddrContextKey).(net.Addr); ok && la != nil {
		for _, reg := range r.regs {
			if slices.Contains(reg.ListenAddrs, la.String()) {
				c := *reg
				return &c, "listener", nil
			}
		}
	}
	host, _, err := net.SplitHostPort(req.RemoteAddr)
	if err != nil {
		host = req.RemoteAddr
	}
	ip, err := netip.ParseAddr(host)
	if err != nil {
		return nil, "", fmt.Errorf("source address %q: %v", req.RemoteAddr, err)
	}
	ip = ip.Unmap()
	for _, reg := range r.regs {
		for _, p := range reg.prefixes {
			if p.Contains(ip) {
				c := *reg
				return &c, "source_ip", nil
			}
		}
	}
	return nil, "", fmt.Errorf("no sandbox is registered for %s", ip)
}

// proxyToken extracts a token from "Bearer <t>" or "Basic base64(user:<t>)".
func proxyToken(h string) string {
	scheme, val, ok := strings.Cut(strings.TrimSpace(h), " ")
	if !ok {
		return ""
	}
	switch strings.ToLower(scheme) {
	case "bearer":
		return strings.TrimSpace(val)
	case "basic":
		b, err := base64.StdEncoding.DecodeString(strings.TrimSpace(val))
		if err != nil {
			return ""
		}
		_, pass, _ := strings.Cut(string(b), ":")
		return pass
	}
	return ""
}
