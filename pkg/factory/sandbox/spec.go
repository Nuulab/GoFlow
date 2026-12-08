package sandbox

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// SchemaVersion is the version of Spec JSON this package writes. Version 1.1
// is version 1 plus the optional fields readOnlyRootfs and ulimits; minor
// versions only add optional fields.
const SchemaVersion = "1.1"

// DefaultUser is the only user a sandbox runs as unless the Policy says
// otherwise: uid and gid 10001, never root.
const DefaultUser = "10001:10001"

// Provider names accepted in Spec.Provider.
const (
	ProviderDocker         = "docker"
	ProviderKubernetesKata = "kubernetes-kata" // reserved, not built yet
	ProviderE2B            = "e2b"
	ProviderMemory         = "memory"
)

// Label keys. A Spec may set only the first five; the provider adds the rest.
const (
	LabelSandbox = "goflow.sandbox" // required, equals Spec.Sandbox
	LabelJob     = "goflow.job"     // required
	LabelHire    = "goflow.hire"
	LabelTeam    = "goflow.team"
	LabelRole    = "goflow.role"

	LabelManaged  = "goflow.managed"  // "true" on everything a provider creates
	LabelKey      = "goflow.key"      // Spec.Key
	LabelProvider = "goflow.provider" // provider name
	LabelCreated  = "goflow.created"  // unix seconds
	LabelExpires  = "goflow.expires"  // unix seconds: created + timeoutMs
)

// Spec is one sandbox's create request. Labels use the goflow.* prefix; host
// roots and image registries are configured on the Policy, not in a Spec.
// There is deliberately no field
// for capAdd, privileged mode, host namespaces, devices, ports, volumes or
// secrets: a Spec cannot ask for them.
type Spec struct {
	SchemaVersion  string            `json:"schema_version"`
	Provider       string            `json:"provider"`
	Key            string            `json:"key"`
	Sandbox        string            `json:"sandbox"`
	Image          string            `json:"image"`
	User           string            `json:"user"`
	CapDrop        []string          `json:"capDrop"`
	SecurityOpt    []string          `json:"securityOpt"`
	SeccompProfile string            `json:"seccompProfile"`
	PidsLimit      int               `json:"pidsLimit"`
	Size           Size              `json:"size"`
	Runtime        string            `json:"runtime,omitempty"`
	NetworkMode    string            `json:"networkMode,omitempty"`
	Network        string            `json:"network,omitempty"`
	Mounts         []Mount           `json:"mounts"`
	Labels         map[string]string `json:"labels"`
	Env            map[string]string `json:"env"`
	TimeoutMs      int64             `json:"timeoutMs"`

	// GoFlow extensions (schema 1.1).

	// ReadOnlyRootfs defaults to true. A writable root needs
	// Policy.AllowWritableRootfs.
	ReadOnlyRootfs *bool `json:"readOnlyRootfs,omitempty"`
	// Ulimits override the provider defaults (nofile 8192, core 0) within
	// Policy.MaxUlimits.
	Ulimits []Ulimit `json:"ulimits,omitempty"`
}

// Mount is a bind mount of a host path or a tmpfs.
type Mount struct {
	Type     string `json:"type"` // "bind" or "tmpfs"
	Source   string `json:"source,omitempty"`
	Target   string `json:"target"`
	ReadOnly bool   `json:"readOnly,omitempty"`
}

// Ulimit is one resource limit.
type Ulimit struct {
	Name string `json:"name"`
	Soft int64  `json:"soft"`
	Hard int64  `json:"hard"`
}

// Size is a preset ("small", "medium", "large") or explicit limits. In JSON
// it is either the preset string or {"cpu": n, "memoryMb": n}.
type Size struct {
	Preset   string
	CPU      float64
	MemoryMb int
}

// Size presets.
var sizePresets = map[string]Size{
	"small":  {CPU: 1, MemoryMb: 2048},
	"medium": {CPU: 2, MemoryMb: 4096},
	"large":  {CPU: 4, MemoryMb: 8192},
}

// Limits returns the CPU count and memory in MiB, resolving a preset.
func (s Size) Limits() (cpu float64, memoryMb int) {
	if s.Preset != "" {
		p := sizePresets[s.Preset]
		return p.CPU, p.MemoryMb
	}
	return s.CPU, s.MemoryMb
}

// MarshalJSON writes the preset string or the explicit object.
func (s Size) MarshalJSON() ([]byte, error) {
	if s.Preset != "" {
		return json.Marshal(s.Preset)
	}
	return json.Marshal(struct {
		CPU      float64 `json:"cpu"`
		MemoryMb int     `json:"memoryMb"`
	}{s.CPU, s.MemoryMb})
}

// UnmarshalJSON reads either form, refusing unknown fields.
func (s *Size) UnmarshalJSON(b []byte) error {
	b = bytes.TrimSpace(b)
	if len(b) > 0 && b[0] == '"' {
		*s = Size{}
		return json.Unmarshal(b, &s.Preset)
	}
	var v struct {
		CPU      *float64 `json:"cpu"`
		MemoryMb *int     `json:"memoryMb"`
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&v); err != nil {
		return fmt.Errorf("size: %w", err)
	}
	if v.CPU == nil || v.MemoryMb == nil {
		return fmt.Errorf("size: cpu and memoryMb are required")
	}
	*s = Size{CPU: *v.CPU, MemoryMb: *v.MemoryMb}
	return nil
}

// DecodeSpec parses a Spec from JSON strictly (unknown fields are an error,
// as with the schema's additionalProperties: false) and validates it.
func DecodeSpec(data []byte) (Spec, error) {
	var s Spec
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&s); err != nil {
		return Spec{}, refused("spec: " + err.Error())
	}
	if dec.More() {
		return Spec{}, refused("spec: trailing data after the JSON object")
	}
	if err := s.Validate(); err != nil {
		return Spec{}, err
	}
	return s, nil
}

// NewSpec returns a Spec with the hardening defaults filled in: the non-root
// user, capDrop ALL, no-new-privileges, Docker's default seccomp profile,
// pidsLimit 1024, the small size, no network, a tmpfs /tmp and /home/agent,
// the two required labels and a one-hour timeout. Add bind mounts, env and a
// network as the job needs, then pass it to a Provider.
func NewSpec(key, sandbox, image, job string) Spec {
	return Spec{
		SchemaVersion:  SchemaVersion,
		Provider:       ProviderDocker,
		Key:            key,
		Sandbox:        sandbox,
		Image:          image,
		User:           DefaultUser,
		CapDrop:        []string{"ALL"},
		SecurityOpt:    []string{"no-new-privileges"},
		SeccompProfile: "default",
		PidsLimit:      1024,
		Size:           Size{Preset: "small"},
		Network:        "none",
		Mounts: []Mount{
			{Type: "tmpfs", Target: "/tmp"},
			{Type: "tmpfs", Target: "/home/agent"},
		},
		Labels:    map[string]string{LabelSandbox: sandbox, LabelJob: job},
		Env:       map[string]string{},
		TimeoutMs: 3_600_000,
	}
}

// Clone returns a deep copy.
func (s Spec) Clone() Spec {
	c := s
	c.CapDrop = slices.Clone(s.CapDrop)
	c.SecurityOpt = slices.Clone(s.SecurityOpt)
	c.Mounts = slices.Clone(s.Mounts)
	c.Ulimits = slices.Clone(s.Ulimits)
	if s.Labels != nil {
		c.Labels = make(map[string]string, len(s.Labels))
		for k, v := range s.Labels {
			c.Labels[k] = v
		}
	}
	if s.Env != nil {
		c.Env = make(map[string]string, len(s.Env))
		for k, v := range s.Env {
			c.Env[k] = v
		}
	}
	if s.ReadOnlyRootfs != nil {
		v := *s.ReadOnlyRootfs
		c.ReadOnlyRootfs = &v
	}
	return c
}

// ReadOnlyRoot reports whether the root filesystem is read-only (the default).
func (s Spec) ReadOnlyRoot() bool { return s.ReadOnlyRootfs == nil || *s.ReadOnlyRootfs }

// UID and GID parse User ("uid:gid").
func (s Spec) UID() int { u, _ := splitUser(s.User); return u }
func (s Spec) GID() int { _, g := splitUser(s.User); return g }

func splitUser(u string) (int, int) {
	a, b, ok := strings.Cut(u, ":")
	if !ok {
		return -1, -1
	}
	uid, err1 := strconv.Atoi(a)
	gid, err2 := strconv.Atoi(b)
	if err1 != nil || err2 != nil {
		return -1, -1
	}
	return uid, gid
}

var (
	reSchemaVersion = regexp.MustCompile(`^1(\.[0-9]+)?$`)
	reKey           = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`)
	reSandboxName   = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{1,62}$`)
	reImage         = regexp.MustCompile(`^[a-z0-9][a-z0-9._/:-]*(@sha256:[0-9a-f]{64})?$`)
	reUser          = regexp.MustCompile(`^[0-9]{1,10}:[0-9]{1,10}$`)
	reProfileName   = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,63}$`)
	reNetworkName   = regexp.MustCompile(`^[a-z0-9][a-z0-9_.-]{0,127}$`)
	reLabelValue    = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:@-]{0,127}$`)
	reEnvName       = regexp.MustCompile(`^[A-Z][A-Z0-9_]*$`)
	reCredential    = regexp.MustCompile(`(TOKEN|SECRET|PASSWORD|PASSWD|API_KEY|APIKEY|CREDENTIAL|PRIVATE_KEY|ACCESS_KEY)`)
)

// Allowed mount targets, from the schema.
var (
	bindTargets = []string{"/work", "/out", "/cache", "/opt/factory", "/run/factory",
		"/run/factory/handoff.json", "/run/factory/events.sock"}
	readOnlyTargets = []string{"/opt/factory", "/run/factory", "/cache"}
	tmpfsTargets    = []string{"/tmp", "/home/agent"}
	specLabelKeys   = []string{LabelSandbox, LabelJob, LabelHire, LabelTeam, LabelRole}
	knownUlimits    = []string{"core", "cpu", "data", "fsize", "locks", "memlock", "msgqueue",
		"nice", "nofile", "nproc", "rss", "rtprio", "rttime", "sigpending", "stack"}
)

// Schema bounds.
const (
	minPids      = 16
	maxPids      = 4096
	maxCPU       = 16.0
	minMemoryMb  = 512
	maxMemoryMb  = 32768
	minTimeoutMs = 60_000
	maxTimeoutMs = 90_000_000
	maxMounts    = 12
	maxEnv       = 128
	maxEnvValue  = 2000
)

// LooksLikeCredential reports whether an environment name looks like it holds
// a credential. Such names are refused in a Spec and in Exec: tokens reach a
// sandbox as files in its run folder, never through its specification.
func LooksLikeCredential(name string) bool { return reCredential.MatchString(strings.ToUpper(name)) }

// Validate checks a Spec against the schema rules. It reports every
// problem at once as a *RefusedError. It does not consult any allow-list;
// Policy.Check does both.
func (s Spec) Validate() error {
	var r []string
	add := func(format string, a ...any) { r = append(r, fmt.Sprintf(format, a...)) }

	if !reSchemaVersion.MatchString(s.SchemaVersion) {
		add("schema_version %q: want 1 or 1.x", s.SchemaVersion)
	}
	switch s.Provider {
	case ProviderDocker, ProviderKubernetesKata, ProviderE2B, ProviderMemory:
	default:
		add("provider %q: want docker, kubernetes-kata, e2b or memory", s.Provider)
	}
	if !reKey.MatchString(s.Key) {
		add("key %q: want [A-Za-z0-9][A-Za-z0-9._-]{0,127}", s.Key)
	}
	if !reSandboxName.MatchString(s.Sandbox) {
		add("sandbox %q: want a lower-case DNS label of 2 to 63 characters", s.Sandbox)
	}
	if !reImage.MatchString(s.Image) {
		add("image %q: not a valid image reference", s.Image)
	} else if _, err := ParseImageRef(s.Image); err != nil {
		add("image %q: %v", s.Image, err)
	}
	if !reUser.MatchString(s.User) {
		add("user %q: want numeric uid:gid", s.User)
	} else if uid, gid := splitUser(s.User); uid == 0 || gid == 0 {
		add("user %q: root is never allowed", s.User)
	}
	if len(s.CapDrop) != 1 || s.CapDrop[0] != "ALL" {
		add("capDrop: must be exactly [\"ALL\"]")
	}
	seen := map[string]bool{}
	hasNNP := false
	for _, o := range s.SecurityOpt {
		if seen[o] {
			add("securityOpt: duplicate %q", o)
		}
		seen[o] = true
		switch o {
		case "no-new-privileges":
			hasNNP = true
		case "apparmor=docker-default":
		default:
			add("securityOpt %q: only no-new-privileges and apparmor=docker-default are allowed", o)
		}
	}
	if !hasNNP {
		add("securityOpt: must contain no-new-privileges")
	}
	if !reProfileName.MatchString(s.SeccompProfile) || s.SeccompProfile == "unconfined" {
		add("seccompProfile %q: want a profile name (\"default\" for Docker's default)", s.SeccompProfile)
	}
	if s.PidsLimit < minPids || s.PidsLimit > maxPids {
		add("pidsLimit %d: want %d..%d", s.PidsLimit, minPids, maxPids)
	}
	if s.Size.Preset != "" {
		if _, ok := sizePresets[s.Size.Preset]; !ok {
			add("size %q: want small, medium or large", s.Size.Preset)
		}
	} else {
		if !(s.Size.CPU > 0 && s.Size.CPU <= maxCPU) || math.IsNaN(s.Size.CPU) {
			add("size.cpu %v: want > 0 and <= %v", s.Size.CPU, maxCPU)
		}
		if s.Size.MemoryMb < minMemoryMb || s.Size.MemoryMb > maxMemoryMb {
			add("size.memoryMb %d: want %d..%d", s.Size.MemoryMb, minMemoryMb, maxMemoryMb)
		}
	}
	if s.Runtime != "" && s.Runtime != "runsc" {
		add("runtime %q: only runsc (gVisor) may be named", s.Runtime)
	}
	switch {
	case s.NetworkMode != "" && s.Network != "":
		add("networkMode and network: exactly one is allowed")
	case s.NetworkMode == "" && s.Network == "":
		add("networkMode or network: one is required")
	case s.Network != "" && s.Network != "none":
		add("network %q: only \"none\" is allowed", s.Network)
	case s.NetworkMode != "":
		if !reNetworkName.MatchString(s.NetworkMode) || s.NetworkMode == "host" || s.NetworkMode == "bridge" ||
			s.NetworkMode == "default" || s.NetworkMode == "none" {
			add("networkMode %q: must name the sandbox's own user-defined network", s.NetworkMode)
		}
	}
	r = append(r, validateMounts(s)...)
	r = append(r, validateLabels(s)...)
	if len(s.Env) > maxEnv {
		add("env: at most %d entries", maxEnv)
	}
	for _, name := range sortedKeys(s.Env) {
		if err := checkEnvName(name); err != "" {
			add("env %s", err)
		}
		v := s.Env[name]
		if len(v) > maxEnvValue {
			add("env %s: value longer than %d", name, maxEnvValue)
		}
		if strings.ContainsRune(v, 0) {
			add("env %s: value contains NUL", name)
		}
	}
	if s.TimeoutMs < minTimeoutMs || s.TimeoutMs > maxTimeoutMs {
		add("timeoutMs %d: want %d..%d", s.TimeoutMs, minTimeoutMs, maxTimeoutMs)
	}
	ul := map[string]bool{}
	for _, u := range s.Ulimits {
		if !slices.Contains(knownUlimits, u.Name) {
			add("ulimits %q: unknown name", u.Name)
		}
		if ul[u.Name] {
			add("ulimits %q: duplicate", u.Name)
		}
		ul[u.Name] = true
		if u.Soft < 0 || u.Hard < 0 || u.Soft > u.Hard {
			add("ulimits %q: want 0 <= soft <= hard", u.Name)
		}
	}
	if len(r) > 0 {
		return &RefusedError{Reasons: r}
	}
	return nil
}

func checkEnvName(name string) string {
	if !reEnvName.MatchString(name) {
		return fmt.Sprintf("%q: names are upper case [A-Z][A-Z0-9_]*", name)
	}
	if LooksLikeCredential(name) {
		return fmt.Sprintf("%q: looks like a credential; tokens go in the run folder, never the environment", name)
	}
	return ""
}

func validateMounts(s Spec) []string {
	var r []string
	add := func(format string, a ...any) { r = append(r, fmt.Sprintf(format, a...)) }
	if len(s.Mounts) < 1 || len(s.Mounts) > maxMounts {
		add("mounts: want 1..%d entries", maxMounts)
	}
	targets := map[string]bool{}
	hasTmp := false
	for i, m := range s.Mounts {
		if targets[m.Target] {
			add("mounts[%d]: duplicate target %q", i, m.Target)
		}
		targets[m.Target] = true
		switch m.Type {
		case "bind":
			if !slices.Contains(bindTargets, m.Target) {
				add("mounts[%d]: bind target %q is not allowed", i, m.Target)
			}
			if slices.Contains(readOnlyTargets, m.Target) && !m.ReadOnly {
				add("mounts[%d]: %s must be readOnly", i, m.Target)
			}
			if msg := checkHostPath(m.Source); msg != "" {
				add("mounts[%d]: source %q %s", i, m.Source, msg)
			}
		case "tmpfs":
			if !slices.Contains(tmpfsTargets, m.Target) {
				add("mounts[%d]: tmpfs target %q is not allowed (only /tmp and /home/agent)", i, m.Target)
			}
			if m.Source != "" || m.ReadOnly {
				add("mounts[%d]: a tmpfs has no source and no readOnly", i)
			}
			if m.Target == "/tmp" {
				hasTmp = true
			}
		default:
			add("mounts[%d]: type %q: only bind and tmpfs (never a volume)", i, m.Type)
		}
	}
	if s.ReadOnlyRoot() && !hasTmp {
		add("mounts: a read-only root filesystem needs a tmpfs at /tmp")
	}
	return r
}

// checkHostPath is the lexical part of the mount-source check: absolute,
// clean, no "..", no NUL. Policy.Resolve does the filesystem part.
func checkHostPath(p string) string {
	switch {
	case p == "":
		return "is required"
	case !path.IsAbs(p):
		return "must be absolute"
	case strings.ContainsRune(p, 0):
		return "contains NUL"
	case slices.Contains(strings.Split(p, "/"), ".."):
		return "must not contain .."
	case path.Clean(p) != p:
		return "must be a clean path"
	case p == "/":
		return "must not be /"
	}
	return ""
}

func validateLabels(s Spec) []string {
	var r []string
	for _, k := range sortedKeys(s.Labels) {
		if !slices.Contains(specLabelKeys, k) {
			r = append(r, fmt.Sprintf("labels: %q is not allowed (want %s)", k, strings.Join(specLabelKeys, ", ")))
			continue
		}
		if !reLabelValue.MatchString(s.Labels[k]) {
			r = append(r, fmt.Sprintf("labels: %s value %q is not allowed", k, s.Labels[k]))
		}
	}
	if s.Labels[LabelSandbox] != s.Sandbox {
		r = append(r, fmt.Sprintf("labels: %s must equal the sandbox name %q", LabelSandbox, s.Sandbox))
	}
	if s.Labels[LabelJob] == "" {
		r = append(r, fmt.Sprintf("labels: %s is required", LabelJob))
	}
	return r
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}
