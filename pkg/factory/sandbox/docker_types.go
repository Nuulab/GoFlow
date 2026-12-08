package sandbox

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"slices"
	"sort"
	"strconv"
	"strings"
)

// Docker Engine API shapes (only the fields this package sends or checks).

type dkContainerConfig struct {
	Hostname     string            `json:"Hostname,omitempty"`
	User         string            `json:"User"`
	Env          []string          `json:"Env"`
	Cmd          []string          `json:"Cmd"`
	Entrypoint   []string          `json:"Entrypoint"`
	Image        string            `json:"Image"`
	Labels       map[string]string `json:"Labels"`
	WorkingDir   string            `json:"WorkingDir,omitempty"`
	AttachStdin  bool              `json:"AttachStdin"`
	AttachStdout bool              `json:"AttachStdout"`
	AttachStderr bool              `json:"AttachStderr"`
	Tty          bool              `json:"Tty"`
	OpenStdin    bool              `json:"OpenStdin"`
	ExposedPorts map[string]any    `json:"ExposedPorts,omitempty"`
}

type dkMount struct {
	Type        string         `json:"Type"`
	Source      string         `json:"Source"`
	Target      string         `json:"Target"`
	ReadOnly    bool           `json:"ReadOnly"`
	BindOptions *dkBindOptions `json:"BindOptions,omitempty"`
}

type dkBindOptions struct {
	Propagation string `json:"Propagation,omitempty"`
}

type dkUlimit struct {
	Name string `json:"Name"`
	Soft int64  `json:"Soft"`
	Hard int64  `json:"Hard"`
}

type dkRestartPolicy struct {
	Name string `json:"Name"`
}

type dkHostConfig struct {
	Privileged        bool              `json:"Privileged"`
	CapAdd            []string          `json:"CapAdd"`
	CapDrop           []string          `json:"CapDrop"`
	SecurityOpt       []string          `json:"SecurityOpt"`
	ReadonlyRootfs    bool              `json:"ReadonlyRootfs"`
	NetworkMode       string            `json:"NetworkMode"`
	PidMode           string            `json:"PidMode"`
	IpcMode           string            `json:"IpcMode"`
	UTSMode           string            `json:"UTSMode"`
	UsernsMode        string            `json:"UsernsMode"`
	CgroupnsMode      string            `json:"CgroupnsMode,omitempty"`
	Mounts            []dkMount         `json:"Mounts"`
	Binds             []string          `json:"Binds"`
	Tmpfs             map[string]string `json:"Tmpfs"`
	VolumesFrom       []string          `json:"VolumesFrom"`
	Memory            int64             `json:"Memory"`
	MemorySwap        int64             `json:"MemorySwap"`
	NanoCpus          int64             `json:"NanoCpus"`
	PidsLimit         *int64            `json:"PidsLimit"`
	Ulimits           []dkUlimit        `json:"Ulimits"`
	Runtime           string            `json:"Runtime,omitempty"`
	Init              *bool             `json:"Init"`
	RestartPolicy     dkRestartPolicy   `json:"RestartPolicy"`
	AutoRemove        bool              `json:"AutoRemove"`
	PublishAllPorts   bool              `json:"PublishAllPorts"`
	PortBindings      map[string]any    `json:"PortBindings"`
	Devices           []any             `json:"Devices"`
	DeviceRequests    []any             `json:"DeviceRequests"`
	DeviceCgroupRules []string          `json:"DeviceCgroupRules"`
	Links             []string          `json:"Links"`
	OomKillDisable    *bool             `json:"OomKillDisable,omitempty"`
}

type dkEndpointSettings struct {
	Aliases []string `json:"Aliases,omitempty"`
}

type dkNetworkingConfig struct {
	EndpointsConfig map[string]dkEndpointSettings `json:"EndpointsConfig"`
}

type dkCreateRequest struct {
	dkContainerConfig
	HostConfig       dkHostConfig        `json:"HostConfig"`
	NetworkingConfig *dkNetworkingConfig `json:"NetworkingConfig,omitempty"`
}

type dkMountPoint struct {
	Type        string `json:"Type"`
	Name        string `json:"Name,omitempty"`
	Source      string `json:"Source"`
	Destination string `json:"Destination"`
	RW          bool   `json:"RW"`
}

type dkContainerJSON struct {
	ID      string `json:"Id"`
	Name    string `json:"Name"`
	Created string `json:"Created"`
	Image   string `json:"Image"` // image id
	State   struct {
		Status  string `json:"Status"`
		Running bool   `json:"Running"`
	} `json:"State"`
	Config          dkContainerConfig `json:"Config"`
	HostConfig      dkHostConfig      `json:"HostConfig"`
	Mounts          []dkMountPoint    `json:"Mounts"`
	NetworkSettings struct {
		Networks map[string]json.RawMessage `json:"Networks"`
		Ports    map[string]json.RawMessage `json:"Ports"`
	} `json:"NetworkSettings"`
}

type dkImageJSON struct {
	ID          string   `json:"Id"`
	RepoDigests []string `json:"RepoDigests"`
	RepoTags    []string `json:"RepoTags"`
}

type dkNetworkJSON struct {
	ID       string            `json:"Id"`
	Name     string            `json:"Name"`
	Internal bool              `json:"Internal"`
	Labels   map[string]string `json:"Labels"`
}

/* ───────────────────────── expected configuration ───────────────────────── */

// The keep-alive entrypoint: the container's main process only waits, so the
// sandbox lives until it is destroyed. docker-init (Init: true) is PID 1 and
// reaps zombies; the shell exits on SIGTERM.
var defaultKeepAlive = []string{"/bin/sh", "-c", "trap 'exit 0' TERM INT; while :; do sleep 3600 & wait $!; done"}

// Default ulimits when a Spec names none: enough files for builds, and no
// core dumps (a core dump could hold a token).
var defaultUlimits = []Ulimit{{Name: "nofile", Soft: 8192, Hard: 8192}, {Name: "core", Soft: 0, Hard: 0}}

// expectation is everything the provider asks Docker for, derived from a
// resolved spec. Create sends it; Verify compares the container with it.
type expectation struct {
	req      dkCreateRequest
	network  string // network name, or "none"
	internal bool   // the network must be internal
	digest   string // image digest to check against RepoDigests ("" when unpinned)
	repo     string // normalised repository
}

func (d *DockerProvider) expect(spec Spec, now int64) (*expectation, error) {
	ref, err := ParseImageRef(spec.Image)
	if err != nil {
		return nil, err
	}
	cpu, mem := spec.Size.Limits()
	memBytes := int64(mem) << 20
	pids := int64(spec.PidsLimit)
	yes := true

	secOpt := slices.Clone(spec.SecurityOpt)
	if spec.SeccompProfile != "default" {
		file := d.policy.SeccompProfiles[spec.SeccompProfile]
		raw, err := os.ReadFile(file)
		if err != nil {
			return nil, fmt.Errorf("seccomp profile %q: %w", spec.SeccompProfile, err)
		}
		var compact strings.Builder
		var v any
		if err := json.Unmarshal(raw, &v); err != nil {
			return nil, fmt.Errorf("seccomp profile %q: %w", spec.SeccompProfile, err)
		}
		b, _ := json.Marshal(v)
		compact.Write(b)
		secOpt = append(secOpt, "seccomp="+compact.String())
	}
	sort.Strings(secOpt)

	var mounts []dkMount
	tmpfs := map[string]string{}
	workdir := "/tmp"
	tmpfsSize := max(memBytes/4, 64<<20)
	for _, m := range spec.Mounts {
		switch m.Type {
		case "bind":
			mounts = append(mounts, dkMount{Type: "bind", Source: m.Source, Target: m.Target, ReadOnly: m.ReadOnly,
				BindOptions: &dkBindOptions{Propagation: "rprivate"}})
			if m.Target == "/work" {
				workdir = "/work"
			}
		case "tmpfs":
			opts := "rw,nosuid,nodev,size=" + strconv.FormatInt(tmpfsSize, 10)
			if m.Target == "/tmp" {
				opts += ",mode=1777"
			} else {
				opts += fmt.Sprintf(",mode=0700,uid=%d,gid=%d", spec.UID(), spec.GID())
			}
			tmpfs[m.Target] = opts
		}
	}

	ulimits := spec.Ulimits
	if len(ulimits) == 0 {
		ulimits = defaultUlimits
	}
	var dkUl []dkUlimit
	for _, u := range ulimits {
		dkUl = append(dkUl, dkUlimit{Name: u.Name, Soft: u.Soft, Hard: u.Hard})
	}

	env := maps.Clone(spec.Env)
	if env == nil {
		env = map[string]string{}
	}
	network := "none"
	if spec.NetworkMode != "" {
		network = spec.NetworkMode
		if e := d.cfg.Egress; e != nil && e.ProxyURL != "" {
			for _, k := range []string{"HTTP_PROXY", "HTTPS_PROXY", "http_proxy", "https_proxy"} {
				env[k] = e.ProxyURL
			}
			if e.NoProxy != "" {
				env["NO_PROXY"], env["no_proxy"] = e.NoProxy, e.NoProxy
			}
		}
	}
	envList := make([]string, 0, len(env))
	for _, k := range sortedKeys(env) {
		envList = append(envList, k+"="+env[k])
	}

	labels := maps.Clone(spec.Labels)
	labels[LabelManaged] = "true"
	labels[LabelKey] = spec.Key
	labels[LabelProvider] = ProviderDocker
	if now > 0 {
		labels[LabelCreated] = strconv.FormatInt(now, 10)
		labels[LabelExpires] = strconv.FormatInt(now+spec.TimeoutMs/1000, 10)
	}

	keepAlive := d.cfg.KeepAlive
	if len(keepAlive) == 0 {
		keepAlive = defaultKeepAlive
	}

	req := dkCreateRequest{
		dkContainerConfig: dkContainerConfig{
			Hostname:   spec.Sandbox,
			User:       spec.User,
			Env:        envList,
			Entrypoint: slices.Clone(keepAlive),
			Cmd:        []string{},
			Image:      spec.Image,
			Labels:     labels,
			WorkingDir: workdir,
		},
		HostConfig: dkHostConfig{
			CapDrop:        []string{"ALL"},
			SecurityOpt:    secOpt,
			ReadonlyRootfs: spec.ReadOnlyRoot(),
			NetworkMode:    network,
			IpcMode:        "private",
			CgroupnsMode:   "private",
			Mounts:         mounts,
			Tmpfs:          tmpfs,
			Memory:         memBytes,
			MemorySwap:     memBytes, // no swap: the memory limit is the whole limit
			NanoCpus:       int64(cpu * 1e9),
			PidsLimit:      &pids,
			Ulimits:        dkUl,
			Runtime:        spec.Runtime,
			Init:           &yes,
			RestartPolicy:  dkRestartPolicy{Name: "no"},
		},
	}
	if network != "none" {
		req.NetworkingConfig = &dkNetworkingConfig{EndpointsConfig: map[string]dkEndpointSettings{network: {}}}
	}
	return &expectation{req: req, network: network, internal: network != "none", digest: ref.Digest, repo: ref.Repository}, nil
}

/* ───────────────────────── the diff ───────────────────────── */

// diffContainer compares an inspected container with the expectation and
// returns one line per difference. It is the heart of Verify: any line means
// the sandbox must not be used.
func diffContainer(want *expectation, got *dkContainerJSON) []string {
	var d []string
	add := func(format string, a ...any) { d = append(d, fmt.Sprintf(format, a...)) }
	w, g := want.req, got
	wh, gh := w.HostConfig, g.HostConfig

	if !g.State.Running {
		add("state: %q, want running", g.State.Status)
	}
	if g.Config.Image != w.Image {
		add("image: %q, want %q", g.Config.Image, w.Image)
	}
	if g.Config.User != w.User {
		add("user: %q, want %q", g.Config.User, w.User)
	}
	if g.Config.Tty || g.Config.OpenStdin {
		add("tty/stdin: must be off")
	}
	if len(g.Config.ExposedPorts) > 0 {
		add("exposed ports: %d, want none", len(g.Config.ExposedPorts))
	}
	for k, v := range w.Labels {
		if k == LabelCreated || k == LabelExpires {
			continue
		}
		if g.Config.Labels[k] != v {
			add("label %s: %q, want %q", k, g.Config.Labels[k], v)
		}
	}
	// Env: every expected entry present; nothing credential-like at all
	// (the image's own env, such as PATH, is merged in by Docker).
	have := map[string]string{}
	for _, kv := range g.Config.Env {
		k, v, _ := strings.Cut(kv, "=")
		have[k] = v
		if LooksLikeCredential(k) {
			add("env: %s looks like a credential", k)
		}
	}
	for _, kv := range w.Env {
		k, v, _ := strings.Cut(kv, "=")
		if hv, ok := have[k]; !ok || hv != v {
			add("env %s: %q, want %q", k, hv, v)
		}
	}

	if gh.Privileged {
		add("privileged: true")
	}
	if len(gh.CapAdd) > 0 {
		add("capAdd: %v, want none", gh.CapAdd)
	}
	if !slices.Equal(gh.CapDrop, []string{"ALL"}) {
		add("capDrop: %v, want [ALL]", gh.CapDrop)
	}
	gotOpt := slices.Clone(gh.SecurityOpt)
	sort.Strings(gotOpt)
	if !slices.Equal(normaliseSecOpt(gotOpt), normaliseSecOpt(wh.SecurityOpt)) {
		add("securityOpt: %v, want %v", shortOpts(gotOpt), shortOpts(wh.SecurityOpt))
	}
	if gh.ReadonlyRootfs != wh.ReadonlyRootfs {
		add("readonlyRootfs: %v, want %v", gh.ReadonlyRootfs, wh.ReadonlyRootfs)
	}
	if gh.NetworkMode != wh.NetworkMode {
		add("networkMode: %q, want %q", gh.NetworkMode, wh.NetworkMode)
	}
	for _, ns := range []struct{ name, v string }{{"pid", gh.PidMode}, {"uts", gh.UTSMode}, {"userns", gh.UsernsMode}} {
		if ns.v != "" {
			add("%s namespace mode: %q, want the container's own", ns.name, ns.v)
		}
	}
	if gh.IpcMode != "private" && gh.IpcMode != "" {
		add("ipc mode: %q, want private", gh.IpcMode)
	}
	if gh.CgroupnsMode == "host" {
		add("cgroupns mode: host")
	}
	if len(gh.Binds) > 0 || len(gh.VolumesFrom) > 0 || len(gh.Links) > 0 {
		add("binds/volumesFrom/links: must be empty")
	}
	if len(gh.Devices) > 0 || len(gh.DeviceRequests) > 0 || len(gh.DeviceCgroupRules) > 0 {
		add("devices: must be none")
	}
	if gh.PublishAllPorts || len(gh.PortBindings) > 0 || len(g.NetworkSettings.Ports) > 0 && hasBoundPorts(g.NetworkSettings.Ports) {
		add("ports: must publish none")
	}
	if gh.Memory != wh.Memory {
		add("memory: %d, want %d", gh.Memory, wh.Memory)
	}
	if gh.MemorySwap != wh.MemorySwap {
		add("memorySwap: %d, want %d", gh.MemorySwap, wh.MemorySwap)
	}
	if gh.NanoCpus != wh.NanoCpus {
		add("nanoCpus: %d, want %d", gh.NanoCpus, wh.NanoCpus)
	}
	if gh.PidsLimit == nil || *gh.PidsLimit != *wh.PidsLimit {
		add("pidsLimit: %v, want %d", derefInt(gh.PidsLimit), *wh.PidsLimit)
	}
	if !ulimitsEqual(gh.Ulimits, wh.Ulimits) {
		add("ulimits: %v, want %v", gh.Ulimits, wh.Ulimits)
	}
	wantRT, gotRT := wh.Runtime, gh.Runtime
	if wantRT == "" {
		wantRT = "runc"
	}
	if gotRT == "" {
		gotRT = "runc"
	}
	if gotRT != wantRT {
		add("runtime: %q, want %q", gotRT, wantRT)
	}
	if gh.Init == nil || !*gh.Init {
		add("init: off, want docker-init as PID 1")
	}
	if gh.OomKillDisable != nil && *gh.OomKillDisable {
		add("oomKillDisable: true")
	}

	// Mounts: the requested binds exactly, the requested tmpfs exactly, and
	// nothing else (no volumes, no image VOLUMEs).
	if !mountsEqual(gh.Mounts, wh.Mounts) {
		add("hostConfig.mounts: %s, want %s", fmtMounts(gh.Mounts), fmtMounts(wh.Mounts))
	}
	if !maps.Equal(gh.Tmpfs, wh.Tmpfs) {
		add("tmpfs: %v, want %v", gh.Tmpfs, wh.Tmpfs)
	}
	binds := map[string]dkMount{}
	for _, m := range wh.Mounts {
		binds[m.Target] = m
	}
	seenBind := 0
	for _, mp := range g.Mounts {
		if mp.Type == "tmpfs" {
			if _, ok := wh.Tmpfs[mp.Destination]; !ok {
				add("mount %s: unexpected tmpfs", mp.Destination)
			}
			continue
		}
		wm, ok := binds[mp.Destination]
		switch {
		case !ok || mp.Type != "bind":
			add("mount %s: unexpected %s mount %q", mp.Destination, mp.Type, mp.Source+mp.Name)
		case mp.Source != wm.Source:
			add("mount %s: source %q, want %q", mp.Destination, mp.Source, wm.Source)
		case mp.RW == wm.ReadOnly:
			add("mount %s: rw=%v, want rw=%v", mp.Destination, mp.RW, !wm.ReadOnly)
		default:
			seenBind++
		}
	}
	if seenBind != len(wh.Mounts) {
		add("mounts: %d binds in effect, want %d", seenBind, len(wh.Mounts))
	}

	// Networks: exactly the one asked for.
	nets := sortedKeys(g.NetworkSettings.Networks)
	if want.network == "none" {
		if len(nets) > 1 || (len(nets) == 1 && nets[0] != "none") {
			add("networks: %v, want none", nets)
		}
	} else if len(nets) != 1 || nets[0] != want.network {
		add("networks: %v, want [%s]", nets, want.network)
	}
	return d
}

func normaliseSecOpt(opts []string) []string {
	out := make([]string, 0, len(opts))
	for _, o := range opts {
		switch o {
		case "no-new-privileges:true", "no-new-privileges=true":
			o = "no-new-privileges"
		}
		out = append(out, o)
	}
	sort.Strings(out)
	return out
}

func shortOpts(opts []string) []string {
	out := make([]string, len(opts))
	for i, o := range opts {
		if strings.HasPrefix(o, "seccomp=") && len(o) > 40 {
			o = "seccomp=<profile>"
		}
		out[i] = o
	}
	return out
}

func hasBoundPorts(ports map[string]json.RawMessage) bool {
	for _, v := range ports {
		if s := strings.TrimSpace(string(v)); s != "null" && s != "[]" && s != "" {
			return true
		}
	}
	return false
}

func derefInt(p *int64) any {
	if p == nil {
		return nil
	}
	return *p
}

func ulimitsEqual(a, b []dkUlimit) bool {
	if len(a) != len(b) {
		return false
	}
	m := map[string]dkUlimit{}
	for _, u := range a {
		m[u.Name] = u
	}
	for _, u := range b {
		if m[u.Name] != u {
			return false
		}
	}
	return true
}

func mountsEqual(a, b []dkMount) bool {
	if len(a) != len(b) {
		return false
	}
	key := func(m dkMount) string {
		return fmt.Sprintf("%s|%s|%s|%v", m.Type, m.Source, m.Target, m.ReadOnly)
	}
	ka, kb := make([]string, len(a)), make([]string, len(b))
	for i := range a {
		ka[i], kb[i] = key(a[i]), key(b[i])
	}
	sort.Strings(ka)
	sort.Strings(kb)
	return slices.Equal(ka, kb)
}

func fmtMounts(ms []dkMount) string {
	parts := make([]string, len(ms))
	for i, m := range ms {
		ro := "rw"
		if m.ReadOnly {
			ro = "ro"
		}
		parts[i] = fmt.Sprintf("%s:%s:%s", m.Source, m.Target, ro)
	}
	return "[" + strings.Join(parts, " ") + "]"
}
