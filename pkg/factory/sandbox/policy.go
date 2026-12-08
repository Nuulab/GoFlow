package sandbox

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// Policy is the allow-list a provider checks every Spec against before any
// backend call. It denies by default: the zero Policy allows no image, no
// bind mount and no environment variable, and ceilings left at zero mean the
// schema's own maximum. Load one from JSON with LoadPolicy.
type Policy struct {
	// ImageDigests are approved digests ("sha256:<hex>"). An image pinned to
	// one of them is allowed from any repository.
	ImageDigests []string `json:"imageDigests,omitempty"`
	// ImageRegistries are approved repository prefixes, e.g.
	// "registry.example.com/goflow/" or "docker.io/library/alpine". An image
	// under one must still be pinned by digest unless AllowUnpinnedImages.
	ImageRegistries []string `json:"imageRegistries,omitempty"`
	// AllowUnpinnedImages allows tag-only references from ImageRegistries.
	// For development only: a tag can be moved under you.
	AllowUnpinnedImages bool `json:"allowUnpinnedImages,omitempty"`

	// MountRoots are the host directories bind-mount sources must lie under
	// after symlinks are resolved. Empty: no bind mounts at all.
	MountRoots []string `json:"mountRoots,omitempty"`
	// PerSandboxRoots are roots (each also in MountRoots or under one) whose
	// first path component must be a Spec's own sandbox name, so one sandbox
	// can never mount another's worktree or run folder.
	PerSandboxRoots []string `json:"perSandboxRoots,omitempty"`

	// EnvNames are the environment names a spec may set: exact names, or
	// prefixes ending in "*" ("GOFLOW_*"). Credential-like names are refused
	// whatever this says.
	EnvNames []string `json:"envNames,omitempty"`

	// User is the only user allowed (DefaultUser when empty).
	User string `json:"user,omitempty"`
	// Runtimes a spec may name (e.g. "runsc").
	Runtimes []string `json:"runtimes,omitempty"`
	// SeccompProfiles maps profile names to host JSON files. "default"
	// (Docker's built-in profile) is always allowed.
	SeccompProfiles map[string]string `json:"seccompProfiles,omitempty"`
	// AllowAppArmor allows securityOpt apparmor=docker-default (a rootful or
	// userns-remap engine; rootless Docker cannot apply AppArmor).
	AllowAppArmor bool `json:"allowAppArmor,omitempty"`
	// AllowWritableRootfs allows readOnlyRootfs: false.
	AllowWritableRootfs bool `json:"allowWritableRootfs,omitempty"`
	// NetworkPrefix: networkMode must be exactly this plus the sandbox name
	// ("goflow-net-" when empty).
	NetworkPrefix string `json:"networkPrefix,omitempty"`

	// Ceilings (0 = the schema maximum).
	MaxCPU       float64 `json:"maxCpu,omitempty"`
	MaxMemoryMb  int     `json:"maxMemoryMb,omitempty"`
	MaxPids      int     `json:"maxPids,omitempty"`
	MaxTimeoutMs int64   `json:"maxTimeoutMs,omitempty"`
	// MaxUlimits are the ulimit names a spec may set and their hard ceilings.
	MaxUlimits map[string]int64 `json:"maxUlimits,omitempty"`
}

// DefaultEnvNames are the non-secret settings DefaultPolicy allows.
var DefaultEnvNames = []string{
	"HTTP_PROXY", "HTTPS_PROXY", "NO_PROXY",
	"*_BASE_URL", "ANTHROPIC_MODEL", "ANTHROPIC_DEFAULT_*", "CLAUDE_CODE_*", "OPENAI_MODEL",
	"GOFLOW_*", "GIT_AUTHOR_NAME", "GIT_AUTHOR_EMAIL", "GIT_COMMITTER_NAME", "GIT_COMMITTER_EMAIL",
	"NPM_CONFIG_CACHE", "CARGO_HOME", "PNPM_HOME", "GOCACHE", "GOMODCACHE", "GOFLAGS", "PIP_CACHE_DIR",
	"CI", "TZ", "LANG", "LC_ALL", "TERM",
	"DISABLE_TELEMETRY", "DISABLE_ERROR_REPORTING", "DISABLE_AUTOUPDATER", "E2E_TELEMETRY_DISABLED",
}

// DefaultPolicy returns a policy with the hardening defaults and the
// DefaultEnvNames, allowing the gVisor runtime and the usual ulimits. It
// still allows no image and no bind mount: add ImageDigests or
// ImageRegistries and MountRoots for your hosts.
func DefaultPolicy() *Policy {
	return &Policy{
		EnvNames: slices.Clone(DefaultEnvNames),
		User:     DefaultUser,
		Runtimes: []string{"runsc"},
		MaxUlimits: map[string]int64{
			"nofile": 65536, "nproc": 4096, "core": 0, "stack": 64 << 20, "memlock": 64 << 10, "fsize": 1 << 34,
		},
	}
}

// LoadPolicy reads a Policy from a JSON file, refusing unknown fields.
func LoadPolicy(path string) (*Policy, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return ParsePolicy(data)
}

// ParsePolicy parses a Policy from JSON, refusing unknown fields.
func ParsePolicy(data []byte) (*Policy, error) {
	var p Policy
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&p); err != nil {
		return nil, fmt.Errorf("sandbox policy: %w", err)
	}
	if err := p.Validate(); err != nil {
		return nil, err
	}
	return &p, nil
}

// Validate checks the policy itself.
func (p *Policy) Validate() error {
	var errs []string
	for _, d := range p.ImageDigests {
		if !reDigest.MatchString(d) {
			errs = append(errs, fmt.Sprintf("imageDigests: %q is not sha256:<64 hex>", d))
		}
	}
	for _, r := range append(slices.Clone(p.MountRoots), p.PerSandboxRoots...) {
		if msg := checkHostPath(r); msg != "" {
			errs = append(errs, fmt.Sprintf("mount root %q %s", r, msg))
		}
	}
	for name, file := range p.SeccompProfiles {
		if !reProfileName.MatchString(name) || name == "default" || name == "unconfined" {
			errs = append(errs, fmt.Sprintf("seccompProfiles: bad name %q", name))
		}
		if !filepath.IsAbs(file) {
			errs = append(errs, fmt.Sprintf("seccompProfiles[%s]: path must be absolute", name))
		}
	}
	if p.User != "" {
		if uid, gid := splitUser(p.User); uid <= 0 || gid <= 0 {
			errs = append(errs, fmt.Sprintf("user %q: want a non-root numeric uid:gid", p.User))
		}
	}
	if len(errs) > 0 {
		return fmt.Errorf("sandbox policy: %s", strings.Join(errs, "; "))
	}
	return nil
}

func (p *Policy) user() string {
	if p.User == "" {
		return DefaultUser
	}
	return p.User
}

// NetworkName is the only networkMode the policy allows for a sandbox.
func (p *Policy) NetworkName(sandbox string) string {
	prefix := p.NetworkPrefix
	if prefix == "" {
		prefix = "goflow-net-"
	}
	return prefix + sandbox
}

// Check validates spec and enforces the allow-lists. It returns a
// *RefusedError with every reason.
func (p *Policy) Check(spec Spec) error {
	_, err := p.Resolve(spec)
	return err
}

// Resolve is Check that also returns a copy of spec with every bind source
// replaced by its symlink-resolved path. Providers mount the resolved path,
// so a symlink swapped after the check cannot redirect the mount.
func (p *Policy) Resolve(spec Spec) (Spec, error) {
	if p == nil {
		p = &Policy{}
	}
	if err := spec.Validate(); err != nil {
		return Spec{}, err
	}
	out := spec.Clone()
	var r []string
	add := func(format string, a ...any) { r = append(r, fmt.Sprintf(format, a...)) }

	if msg := p.checkImage(spec.Image); msg != "" {
		add("image %q: %s", spec.Image, msg)
	}
	if spec.User != p.user() {
		add("user %q: only %s is allowed", spec.User, p.user())
	}
	if slices.Contains(spec.SecurityOpt, "apparmor=docker-default") && !p.AllowAppArmor {
		add("securityOpt apparmor=docker-default: not allowed on this host (allowAppArmor)")
	}
	if spec.SeccompProfile != "default" {
		if _, ok := p.SeccompProfiles[spec.SeccompProfile]; !ok {
			add("seccompProfile %q: not configured on this host", spec.SeccompProfile)
		}
	}
	if spec.Runtime != "" && !slices.Contains(p.Runtimes, spec.Runtime) {
		add("runtime %q: not allowed", spec.Runtime)
	}
	if !spec.ReadOnlyRoot() && !p.AllowWritableRootfs {
		add("readOnlyRootfs false: not allowed")
	}
	cpu, mem := spec.Size.Limits()
	if p.MaxCPU > 0 && cpu > p.MaxCPU {
		add("size.cpu %v: over the ceiling %v", cpu, p.MaxCPU)
	}
	if p.MaxMemoryMb > 0 && mem > p.MaxMemoryMb {
		add("size.memoryMb %d: over the ceiling %d", mem, p.MaxMemoryMb)
	}
	if p.MaxPids > 0 && spec.PidsLimit > p.MaxPids {
		add("pidsLimit %d: over the ceiling %d", spec.PidsLimit, p.MaxPids)
	}
	if p.MaxTimeoutMs > 0 && spec.TimeoutMs > p.MaxTimeoutMs {
		add("timeoutMs %d: over the ceiling %d", spec.TimeoutMs, p.MaxTimeoutMs)
	}
	for _, u := range spec.Ulimits {
		ceiling, ok := p.MaxUlimits[u.Name]
		switch {
		case !ok:
			add("ulimits %q: not allowed", u.Name)
		case u.Hard > ceiling:
			add("ulimits %q: hard %d over the ceiling %d", u.Name, u.Hard, ceiling)
		}
	}
	if spec.NetworkMode != "" && spec.NetworkMode != p.NetworkName(spec.Sandbox) {
		add("networkMode %q: must be exactly %q", spec.NetworkMode, p.NetworkName(spec.Sandbox))
	}
	for _, name := range sortedKeys(spec.Env) {
		if !p.envAllowed(name) {
			add("env %q: not on the allow-list", name)
		}
	}
	for i, m := range spec.Mounts {
		if m.Type != "bind" {
			continue
		}
		resolved, msg := p.resolveMount(m.Source, spec.Sandbox)
		if msg != "" {
			add("mounts[%d] source %q: %s", i, m.Source, msg)
			continue
		}
		out.Mounts[i].Source = resolved
	}
	if len(r) > 0 {
		return Spec{}, &RefusedError{Reasons: r}
	}
	return out, nil
}

func (p *Policy) checkImage(image string) string {
	ref, err := ParseImageRef(image)
	if err != nil {
		return err.Error()
	}
	if ref.Pinned() && slices.Contains(p.ImageDigests, ref.Digest) {
		return ""
	}
	for _, reg := range p.ImageRegistries {
		if repoMatches(ref.Repository, reg) {
			if !ref.Pinned() && !p.AllowUnpinnedImages {
				return "must be pinned by digest (name@sha256:...)"
			}
			return ""
		}
	}
	if ref.Pinned() {
		return "digest is not on the allow-list and the repository is not an allowed registry"
	}
	return "not on the allow-list (and not pinned by digest)"
}

func (p *Policy) envAllowed(name string) bool {
	if checkEnvName(name) != "" {
		return false
	}
	for _, pat := range p.EnvNames {
		switch {
		case pat == name:
			return true
		case strings.HasPrefix(pat, "*") && strings.HasSuffix(name, pat[1:]) && len(name) > len(pat)-1:
			return true
		case strings.HasSuffix(pat, "*") && strings.HasPrefix(name, pat[:len(pat)-1]) && len(name) > len(pat)-1:
			return true
		}
	}
	return false
}

// deniedHostPaths are never mountable, whatever the roots say.
var deniedHostPaths = []string{"/etc", "/proc", "/sys", "/dev", "/boot", "/root", "/var/lib/docker",
	"/var/run", "/run/docker", "/run/containerd", "/var/lib/containerd", "/usr", "/bin", "/sbin", "/lib"}

// resolveMount resolves source's symlinks and checks it is under an allowed
// root (whose own symlinks are resolved too), not on the deny list and, under
// a per-sandbox root, inside the sandbox's own folder.
func (p *Policy) resolveMount(source, sandbox string) (string, string) {
	if len(p.MountRoots) == 0 {
		return "", "no bind mounts are allowed (no mountRoots)"
	}
	if msg := checkHostPath(source); msg != "" {
		return "", msg
	}
	resolved, err := filepath.EvalSymlinks(source)
	if err != nil {
		return "", "cannot be resolved: " + err.Error()
	}
	resolved = filepath.Clean(resolved)
	if strings.Contains(filepath.Base(resolved), "docker.sock") || strings.Contains(filepath.Base(resolved), "containerd.sock") {
		return "", "the container engine socket is never mountable"
	}
	for _, d := range deniedHostPaths {
		if under(resolved, d) || under(source, d) {
			return "", "under " + d + ", which is never mountable"
		}
	}
	root := ""
	for _, rt := range p.MountRoots {
		if rr := resolveRoot(rt); rr != "" && under(resolved, rr) && resolved != rr {
			root = rr
			break
		}
	}
	if root == "" {
		return "", "not under an allowed root (after resolving symlinks)"
	}
	for _, ps := range p.PerSandboxRoots {
		pr := resolveRoot(ps)
		if pr == "" || !under(resolved, pr) {
			continue
		}
		rel, _ := filepath.Rel(pr, resolved)
		first, _, _ := strings.Cut(rel, string(filepath.Separator))
		if first != sandbox {
			return "", fmt.Sprintf("under the per-sandbox root %s but not in %s/%s", ps, ps, sandbox)
		}
	}
	return resolved, ""
}

func resolveRoot(root string) string {
	r, err := filepath.EvalSymlinks(root)
	if err != nil {
		return ""
	}
	return filepath.Clean(r)
}

// under reports whether p is dir or inside it.
func under(p, dir string) bool {
	dir = strings.TrimSuffix(dir, "/")
	return p == dir || strings.HasPrefix(p, dir+"/")
}
