package egress

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net"
	"net/netip"
	"os"
	"slices"
	"strconv"
	"strings"
)

// Config is the egress allow-list (allowlist.yaml, as JSON).
type Config struct {
	Version int `json:"version"`
	// Hosts are named entries a profile can refer to by name.
	Hosts map[string]HostEntry `json:"hosts,omitempty"`
	// Lists are named host lists ("research_domains").
	Lists map[string][]string `json:"lists,omitempty"`
	// Profiles by name.
	Profiles map[string]Profile `json:"profiles"`
	// Roles maps a role to its profile (used when a registration names a
	// role and no profile).
	Roles map[string]string `json:"roles,omitempty"`
	// AllowCIDRs are private destinations explicitly allowed for every
	// profile (for example an internal mirror). Empty: none.
	AllowCIDRs []string `json:"allow_cidrs,omitempty"`
	// ForbiddenHosts may appear in no profile's connect, setup or report
	// list (model providers, code hosts): loading fails if one does.
	ForbiddenHosts []string `json:"forbidden_hosts,omitempty"`

	allow []netip.Prefix
	eff   map[string]*effectiveProfile
}

// HostEntry is one named host.
type HostEntry struct {
	Host string `json:"host"`
	Port int    `json:"port,omitempty"` // 443 when zero
}

// Profile is one egress profile.
type Profile struct {
	Extends string `json:"extends,omitempty"`
	// Mode "report" allows what the profile would deny, logging would_deny.
	Mode string `json:"mode,omitempty"`
	// Connect entries: a name from Hosts, "@<list>" for a named list, or a
	// literal "host", "host:port" or "*.domain" (port 443 when omitted).
	Connect []string `json:"connect,omitempty"`
	// Setup entries are allowed only in the setup phase (never an agent's
	// session).
	Setup []string `json:"setup,omitempty"`
	// Report entries are new: allowed, but logged as would_deny.
	Report    []string `json:"report,omitempty"`
	DenyHosts []string `json:"deny_hosts,omitempty"`
	DenyCIDRs []string `json:"deny_cidrs,omitempty"`
	// AllowCIDRs adds explicitly allowed private destinations.
	AllowCIDRs []string `json:"allow_cidrs,omitempty"`
	// MaxBytes caps one tunnel or request (both directions); 0 = no cap.
	MaxBytes int64 `json:"max_bytes,omitempty"`
	// Listeners this profile may use ("gateway", "mcp", "laya"). Nil
	// inherits; an empty list means none.
	Listeners []string `json:"listeners,omitempty"`
	// JobHosts allows the registration's own job hosts (the import and
	// verify profiles).
	JobHosts bool `json:"job_hosts,omitempty"`
}

// Entry is one resolved allow-list entry.
type Entry struct {
	Name     string // the entry as written
	Host     string // lower-case; "*.example.com" for a wildcard
	Port     int
	Wildcard bool
}

// Matches reports whether host:port matches the entry.
func (e Entry) Matches(host string, port int) bool {
	if port != e.Port {
		return false
	}
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	if e.Wildcard {
		suffix := strings.TrimPrefix(e.Host, "*")
		return strings.HasSuffix(host, suffix) && len(host) > len(suffix)
	}
	return host == e.Host
}

// effectiveProfile is a profile with extends resolved and entries parsed.
type effectiveProfile struct {
	Name       string
	Report     bool
	Connect    []Entry
	Setup      []Entry
	ReportOnly []Entry
	DenyHosts  []Entry
	DenyCIDRs  []netip.Prefix
	AllowCIDRs []netip.Prefix
	MaxBytes   int64
	Listeners  []string
	JobHosts   bool
}

// LoadConfig reads a JSON config file.
func LoadConfig(path string) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return ParseConfig(data)
}

// ParseConfig parses and validates a config, refusing unknown fields.
func ParseConfig(data []byte) (*Config, error) {
	var c Config
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&c); err != nil {
		return nil, fmt.Errorf("egress config: %w", err)
	}
	if err := c.Validate(); err != nil {
		return nil, err
	}
	return &c, nil
}

// Validate checks the config: every profile resolves, every entry parses,
// no forbidden host or private CIDR is allowed to a sandbox by name.
func (c *Config) Validate() error {
	var errs []string
	allow, err := parseCIDRs(c.AllowCIDRs)
	if err != nil {
		errs = append(errs, "allow_cidrs: "+err.Error())
	}
	c.allow = allow
	c.eff = map[string]*effectiveProfile{}
	for _, name := range sortedKeys(c.Profiles) {
		p, err := c.resolve(name, 0)
		if err != nil {
			errs = append(errs, err.Error())
			continue
		}
		c.eff[name] = p
		for _, list := range [][]Entry{p.Connect, p.Setup, p.ReportOnly} {
			for _, e := range list {
				for _, f := range c.ForbiddenHosts {
					fe, ferr := parseEntry(f, 0)
					if ferr == nil && (fe.Matches(strings.TrimPrefix(e.Host, "*."), e.Port) || fe.Host == e.Host) {
						errs = append(errs, fmt.Sprintf("profile %s: %s is a forbidden host", name, e.Name))
					}
				}
				if ip, err := netip.ParseAddr(e.Host); err == nil && Forbidden(ip) {
					errs = append(errs, fmt.Sprintf("profile %s: %s is a private or reserved address", name, e.Name))
				}
			}
		}
	}
	for role, prof := range c.Roles {
		if _, ok := c.Profiles[prof]; !ok {
			errs = append(errs, fmt.Sprintf("roles: %s names unknown profile %q", role, prof))
		}
	}
	if len(errs) > 0 {
		return fmt.Errorf("egress config: %s", strings.Join(errs, "; "))
	}
	return nil
}

func (c *Config) resolve(name string, depth int) (*effectiveProfile, error) {
	if depth > 8 {
		return nil, fmt.Errorf("profile %s: extends chain too deep (a loop?)", name)
	}
	p, ok := c.Profiles[name]
	if !ok {
		return nil, fmt.Errorf("unknown profile %q", name)
	}
	eff := &effectiveProfile{Name: name}
	if p.Extends != "" {
		base, err := c.resolve(p.Extends, depth+1)
		if err != nil {
			return nil, fmt.Errorf("profile %s: %w", name, err)
		}
		*eff = *base
		eff.Name = name
		eff.Connect = slices.Clone(base.Connect)
		eff.Setup = slices.Clone(base.Setup)
		eff.ReportOnly = slices.Clone(base.ReportOnly)
		eff.DenyHosts = slices.Clone(base.DenyHosts)
		eff.DenyCIDRs = slices.Clone(base.DenyCIDRs)
		eff.AllowCIDRs = slices.Clone(base.AllowCIDRs)
		eff.Listeners = slices.Clone(base.Listeners)
	}
	var errs []string
	add := func(dst *[]Entry, items []string, field string) {
		for _, it := range items {
			es, err := c.expand(it)
			if err != nil {
				errs = append(errs, fmt.Sprintf("profile %s: %s: %v", name, field, err))
				continue
			}
			*dst = append(*dst, es...)
		}
	}
	add(&eff.Connect, p.Connect, "connect")
	add(&eff.Setup, p.Setup, "setup")
	add(&eff.ReportOnly, p.Report, "report")
	add(&eff.DenyHosts, p.DenyHosts, "deny_hosts")
	deny, err := parseCIDRs(p.DenyCIDRs)
	if err != nil {
		errs = append(errs, fmt.Sprintf("profile %s: deny_cidrs: %v", name, err))
	}
	eff.DenyCIDRs = append(eff.DenyCIDRs, deny...)
	allow, err := parseCIDRs(p.AllowCIDRs)
	if err != nil {
		errs = append(errs, fmt.Sprintf("profile %s: allow_cidrs: %v", name, err))
	}
	eff.AllowCIDRs = append(eff.AllowCIDRs, allow...)
	switch p.Mode {
	case "", "enforce":
	case "report":
		eff.Report = true
	default:
		errs = append(errs, fmt.Sprintf("profile %s: mode %q: want enforce or report", name, p.Mode))
	}
	if p.MaxBytes > 0 {
		eff.MaxBytes = p.MaxBytes
	}
	if p.Listeners != nil {
		eff.Listeners = slices.Clone(p.Listeners)
	}
	if p.JobHosts {
		eff.JobHosts = true
	}
	if len(errs) > 0 {
		return nil, fmt.Errorf("%s", strings.Join(errs, "; "))
	}
	return eff, nil
}

// expand turns one profile item into entries.
func (c *Config) expand(item string) ([]Entry, error) {
	if list, ok := strings.CutPrefix(item, "@"); ok {
		hosts, ok := c.Lists[list]
		if !ok {
			return nil, fmt.Errorf("unknown list %q", list)
		}
		var out []Entry
		for _, h := range hosts {
			e, err := parseEntry(h, 0)
			if err != nil {
				return nil, err
			}
			out = append(out, e)
		}
		return out, nil
	}
	if h, ok := c.Hosts[item]; ok {
		e, err := parseEntry(h.Host, h.Port)
		if err != nil {
			return nil, err
		}
		e.Name = item
		return []Entry{e}, nil
	}
	e, err := parseEntry(item, 0)
	if err != nil {
		return nil, err
	}
	return []Entry{e}, nil
}

// parseEntry parses "host", "host:port" or "*.domain[:port]".
func parseEntry(s string, port int) (Entry, error) {
	raw := s
	s = strings.ToLower(strings.TrimSpace(s))
	if s == "" {
		return Entry{}, fmt.Errorf("empty host")
	}
	if h, p, err := net.SplitHostPort(s); err == nil {
		n, err := strconv.Atoi(p)
		if err != nil || n < 1 || n > 65535 {
			return Entry{}, fmt.Errorf("%q: bad port", raw)
		}
		s, port = h, n
	}
	if port == 0 {
		port = 443
	}
	e := Entry{Name: raw, Host: s, Port: port}
	if strings.HasPrefix(s, "*.") {
		e.Wildcard = true
		if strings.Contains(s[2:], "*") || len(s) < 4 {
			return Entry{}, fmt.Errorf("%q: only a leading *. wildcard is allowed", raw)
		}
	} else if strings.ContainsAny(s, "*/ ") {
		return Entry{}, fmt.Errorf("%q: not a host name", raw)
	}
	return e, nil
}

func parseCIDRs(in []string) ([]netip.Prefix, error) {
	var out []netip.Prefix
	for _, s := range in {
		p, err := netip.ParsePrefix(s)
		if err != nil {
			a, aerr := netip.ParseAddr(s)
			if aerr != nil {
				return nil, fmt.Errorf("%q: %v", s, err)
			}
			p = netip.PrefixFrom(a, a.BitLen())
		}
		out = append(out, p.Masked())
	}
	return out, nil
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

/* ───────────────────────── decisions ───────────────────────── */

// Decision outcomes.
const (
	Allowed   = "allow"
	Denied    = "deny"
	WouldDeny = "would_deny" // allowed in report mode
)

// Verdict is the outcome of checking one target.
type Verdict struct {
	Decision string
	Rule     string
	MaxBytes int64
}

// Allowed reports whether the connection may proceed.
func (v Verdict) Allowed() bool { return v.Decision != Denied }

// Check decides a target host and port for a registration (before DNS).
func (c *Config) Check(reg *Registration, host string, port int) Verdict {
	p, err := c.profileFor(reg)
	if err != nil {
		return Verdict{Decision: Denied, Rule: "profile: " + err.Error()}
	}
	v := Verdict{MaxBytes: p.MaxBytes}
	for _, e := range p.DenyHosts {
		if e.Matches(host, e.Port) { // any port
			v.Decision, v.Rule = Denied, "deny_hosts:"+e.Name
			return v
		}
	}
	lists := p.Connect
	phase := "session"
	if reg.Phase == PhaseSetup {
		lists, phase = p.Setup, "setup"
	}
	for _, e := range lists {
		if e.Matches(host, port) {
			v.Decision, v.Rule = Allowed, phase+":"+e.Name
			return v
		}
	}
	if p.JobHosts {
		for _, h := range reg.JobHosts {
			if e, err := parseEntry(h, 0); err == nil && e.Matches(host, port) {
				v.Decision, v.Rule = Allowed, "job_host:"+h
				return v
			}
		}
	}
	for _, e := range p.ReportOnly {
		if e.Matches(host, port) {
			v.Decision, v.Rule = WouldDeny, "report:"+e.Name
			return v
		}
	}
	if p.Report {
		v.Decision, v.Rule = WouldDeny, "profile_report_mode"
		return v
	}
	v.Decision, v.Rule = Denied, "not_allowlisted"
	return v
}

// CheckIP decides one resolved destination address.
func (c *Config) CheckIP(reg *Registration, ip netip.Addr) Verdict {
	p, err := c.profileFor(reg)
	if err != nil {
		return Verdict{Decision: Denied, Rule: "profile: " + err.Error()}
	}
	ip = ip.Unmap()
	for _, d := range p.DenyCIDRs {
		if d.Contains(ip) {
			return Verdict{Decision: Denied, Rule: "deny_cidrs:" + d.String()}
		}
	}
	if Forbidden(ip) {
		for _, a := range append(slices.Clone(c.allow), p.AllowCIDRs...) {
			if a.Contains(ip) {
				return Verdict{Decision: Allowed, Rule: "allow_cidrs:" + a.String()}
			}
		}
		return Verdict{Decision: Denied, Rule: "private_address"}
	}
	return Verdict{Decision: Allowed}
}

// Listener reports whether the registration's profile may use a listener.
func (c *Config) Listener(reg *Registration, name string) bool {
	if reg.Phase == PhaseSetup {
		return false
	}
	p, err := c.profileFor(reg)
	if err != nil {
		return false
	}
	return slices.Contains(p.Listeners, name) || slices.Contains(p.Listeners, "all")
}

func (c *Config) profileFor(reg *Registration) (*effectiveProfile, error) {
	name := reg.Profile
	if name == "" {
		name = c.Roles[reg.Role]
	}
	if name == "" {
		return nil, fmt.Errorf("sandbox %s has no egress profile", reg.Sandbox)
	}
	if p, ok := c.eff[name]; ok {
		return p, nil
	}
	return c.resolve(name, 0)
}

/* ───────────────────────── addresses ───────────────────────── */

var reserved = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),
	netip.MustParsePrefix("100.64.0.0/10"), // CGNAT
	netip.MustParsePrefix("192.0.0.0/24"),
	netip.MustParsePrefix("192.0.2.0/24"),
	netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("198.51.100.0/24"),
	netip.MustParsePrefix("203.0.113.0/24"),
	netip.MustParsePrefix("240.0.0.0/4"),
	netip.MustParsePrefix("64:ff9b::/96"), // NAT64 can reach private IPv4
	netip.MustParsePrefix("64:ff9b:1::/48"),
	netip.MustParsePrefix("2001:db8::/32"),
	netip.MustParsePrefix("100::/64"),
}

// Forbidden reports whether ip is a destination no sandbox may reach unless
// explicitly allowed: loopback, private (RFC 1918 and fc00::/7), link-local
// (which includes the 169.254.169.254 metadata address), unspecified,
// multicast, CGNAT, documentation, benchmark, reserved and NAT64 ranges.
func Forbidden(ip netip.Addr) bool {
	ip = ip.Unmap()
	if !ip.IsValid() || ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() ||
		ip.IsInterfaceLocalMulticast() || ip.IsMulticast() || ip.IsUnspecified() {
		return true
	}
	if ip.Is4() && ip.As4() == [4]byte{255, 255, 255, 255} {
		return true
	}
	for _, p := range reserved {
		if p.Contains(ip) {
			return true
		}
	}
	return false
}
