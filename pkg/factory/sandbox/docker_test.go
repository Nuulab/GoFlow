package sandbox

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func newTestDocker(t *testing.T, mut func(*DockerConfig)) (*DockerProvider, *fakeDocker, *fixture) {
	t.Helper()
	fd := newFakeDocker(t)
	fx := newFixture(t)
	cfg := DockerConfig{Socket: fd.socket, Policy: fx.pol}
	if mut != nil {
		mut(&cfg)
	}
	p, err := NewDockerProvider(cfg)
	if err != nil {
		t.Fatal(err)
	}
	fd.addImage(fx.spec().Image, testDigest)
	return p, fd, fx
}

func TestDockerCreateIsHardened(t *testing.T) {
	p, fd, fx := newTestDocker(t, nil)
	ctx := context.Background()
	sb, err := p.Create(ctx, fx.spec())
	if err != nil {
		t.Fatal(err)
	}
	if sb.State != StateStarted || !sb.Verified || sb.ID != testSandbox || sb.Key != "H-dev2-00017" {
		t.Fatalf("sandbox = %+v", sb)
	}

	cj := fd.only(t)
	hc, cfg := cj.HostConfig, cj.Config
	checks := map[string]bool{
		"user 10001":        cfg.User == "10001:10001",
		"capDrop ALL":       slices.Equal(hc.CapDrop, []string{"ALL"}) && len(hc.CapAdd) == 0,
		"no-new-privileges": slices.Contains(hc.SecurityOpt, "no-new-privileges"),
		"read-only root":    hc.ReadonlyRootfs,
		"not privileged":    !hc.Privileged,
		"network none":      hc.NetworkMode == "none",
		"no host ns":        hc.PidMode == "" && hc.UTSMode == "" && hc.UsernsMode == "" && hc.IpcMode == "private",
		"memory = swap":     hc.Memory == 2048<<20 && hc.MemorySwap == hc.Memory,
		"cpus":              hc.NanoCpus == 1e9,
		"pids":              hc.PidsLimit != nil && *hc.PidsLimit == 1024,
		"ulimits":           len(hc.Ulimits) == 2,
		"init":              hc.Init != nil && *hc.Init,
		"tmpfs /tmp":        strings.Contains(hc.Tmpfs["/tmp"], "mode=1777") && strings.Contains(hc.Tmpfs["/tmp"], "nosuid"),
		"tmpfs home owner":  strings.Contains(hc.Tmpfs["/home/agent"], "uid=10001"),
		"binds only":        len(hc.Mounts) == 4 && len(hc.Binds) == 0,
		"labels":            cfg.Labels[LabelSandbox] == testSandbox && cfg.Labels[LabelJob] == "job-1" && cfg.Labels[LabelManaged] == "true",
		"no ports":          len(hc.PortBindings) == 0 && !hc.PublishAllPorts,
		"workdir":           cfg.WorkingDir == "/work",
		"restart no":        hc.RestartPolicy.Name == "no",
	}
	for name, ok := range checks {
		if !ok {
			t.Errorf("hardening: %s", name)
		}
	}
	for _, m := range hc.Mounts {
		if (m.Target == "/run/factory" || m.Target == "/opt/factory") && !m.ReadOnly {
			t.Errorf("%s is writable", m.Target)
		}
	}

	// Exec runs as the sandbox user, streams and captures.
	var streamed bytes.Buffer
	res, err := p.Exec(ctx, testSandbox, []string{"whoami"}, ExecOptions{Stdout: &streamed})
	if err != nil {
		t.Fatal(err)
	}
	if res.ExitCode != 0 || strings.TrimSpace(string(res.Stdout)) != "10001:10001" || streamed.String() != string(res.Stdout) {
		t.Fatalf("whoami = %+v (streamed %q)", res, streamed.String())
	}
	res, err = p.Exec(ctx, testSandbox, []string{"fail"}, ExecOptions{})
	if err != nil || res.ExitCode != 3 || string(res.Stderr) != "boom\n" {
		t.Fatalf("fail = %+v, %v", res, err)
	}

	// Files go through tar both ways.
	if err := p.WriteFile(ctx, testSandbox, "/work/hello.txt", []byte("hi there"), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := p.ReadFile(ctx, testSandbox, "/work/hello.txt")
	if err != nil || string(got) != "hi there" {
		t.Fatalf("read = %q, %v", got, err)
	}
	if _, err := p.ReadFile(ctx, testSandbox, "/work/missing"); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("missing file: %v", err)
	}
	if err := p.WriteFile(ctx, testSandbox, "/work/../etc/passwd", []byte("x"), 0); !errors.Is(err, ErrRefused) {
		t.Fatalf("dotdot write: %v", err)
	}

	// Start runs detached; its output reaches Logs.
	if _, err := p.Start(ctx, testSandbox, []string{"agent-host", "--serve"}, StartOptions{WorkDir: "/work"}); err != nil {
		t.Fatal(err)
	}
	rc, err := p.Logs(ctx, testSandbox, LogOptions{})
	if err != nil {
		t.Fatal(err)
	}
	logs, _ := io.ReadAll(rc)
	rc.Close()
	if !strings.Contains(string(logs), "started: agent-host --serve") {
		t.Fatalf("logs = %q", logs)
	}

	// Verify passes on the untouched container.
	if err := p.Verify(ctx, testSandbox, fx.spec()); err != nil {
		t.Fatalf("verify: %v", err)
	}

	list, err := p.List(ctx, map[string]string{LabelJob: "job-1"})
	if err != nil || len(list) != 1 || list[0].ID != testSandbox {
		t.Fatalf("list = %v, %v", list, err)
	}
	if err := p.Destroy(ctx, testSandbox); err != nil {
		t.Fatal(err)
	}
	if err := p.Destroy(ctx, testSandbox); err != nil {
		t.Fatalf("second destroy: %v", err)
	}
	if list, _ := p.List(ctx, nil); len(list) != 0 {
		t.Fatalf("after destroy: %v", list)
	}
}

func TestDockerRefusesBeforeAnyCall(t *testing.T) {
	p, fd, fx := newTestDocker(t, nil)
	outside, _ := os.MkdirTemp("", "gfsbout")
	t.Cleanup(func() { os.RemoveAll(outside) })
	cases := map[string]func(*Spec){
		"unapproved image": func(s *Spec) { s.Image = "docker.io/library/alpine:latest" },
		"mount outside":    func(s *Spec) { s.Mounts[2].Source = outside },
		"credential env":   func(s *Spec) { s.Env["GITHUB_TOKEN"] = "x" },
		"root user":        func(s *Spec) { s.User = "0:0" },
		"wrong provider":   func(s *Spec) { s.Provider = ProviderE2B },
		"unlisted runtime": func(s *Spec) { s.Runtime = "runsc"; fx.pol.Runtimes = nil },
	}
	for name, mut := range cases {
		t.Run(name, func(t *testing.T) {
			s := fx.spec()
			mut(&s)
			_, err := p.Create(context.Background(), s)
			if !errors.Is(err, ErrRefused) {
				t.Fatalf("err = %v, want refused", err)
			}
			if calls := fd.callLog(); len(calls) != 0 {
				t.Fatalf("Docker was called before the policy check: %v", calls)
			}
		})
	}
}

func TestDockerVerifyCatchesTampering(t *testing.T) {
	cases := map[string]struct {
		tamper func(*dkContainerJSON)
		want   string
	}{
		"privileged": {func(c *dkContainerJSON) { c.HostConfig.Privileged = true }, "privileged"},
		"capAdd":     {func(c *dkContainerJSON) { c.HostConfig.CapAdd = []string{"SYS_ADMIN"} }, "capAdd"},
		"capDrop":    {func(c *dkContainerJSON) { c.HostConfig.CapDrop = nil }, "capDrop"},
		"root user":  {func(c *dkContainerJSON) { c.Config.User = "0:0" }, "user"},
		"no nnp":     {func(c *dkContainerJSON) { c.HostConfig.SecurityOpt = nil }, "securityOpt"},
		"seccomp off": {func(c *dkContainerJSON) {
			c.HostConfig.SecurityOpt = append(c.HostConfig.SecurityOpt, "seccomp=unconfined")
		}, "securityOpt"},
		"writable root": {func(c *dkContainerJSON) { c.HostConfig.ReadonlyRootfs = false }, "readonlyRootfs"},
		"host network":  {func(c *dkContainerJSON) { c.HostConfig.NetworkMode = "host" }, "networkMode"},
		"extra network": {func(c *dkContainerJSON) { c.NetworkSettings.Networks["bridge"] = json.RawMessage(`{}`) }, "networks"},
		"host pid":      {func(c *dkContainerJSON) { c.HostConfig.PidMode = "host" }, "pid namespace"},
		"host ipc":      {func(c *dkContainerJSON) { c.HostConfig.IpcMode = "host" }, "ipc"},
		"userns host":   {func(c *dkContainerJSON) { c.HostConfig.UsernsMode = "host" }, "userns"},
		"memory":        {func(c *dkContainerJSON) { c.HostConfig.Memory = 0 }, "memory"},
		"swap":          {func(c *dkContainerJSON) { c.HostConfig.MemorySwap = -1 }, "memorySwap"},
		"cpus":          {func(c *dkContainerJSON) { c.HostConfig.NanoCpus = 0 }, "nanoCpus"},
		"pids":          {func(c *dkContainerJSON) { c.HostConfig.PidsLimit = nil }, "pidsLimit"},
		"ulimits":       {func(c *dkContainerJSON) { c.HostConfig.Ulimits = nil }, "ulimits"},
		"runtime":       {func(c *dkContainerJSON) { c.HostConfig.Runtime = "kata" }, "runtime"},
		"init":          {func(c *dkContainerJSON) { c.HostConfig.Init = nil }, "init"},
		"bind rw":       {func(c *dkContainerJSON) { c.Mounts[2].RW = true }, "rw="},
		"bind source":   {func(c *dkContainerJSON) { c.Mounts[0].Source = "/" }, "source"},
		"docker sock": {func(c *dkContainerJSON) {
			c.Mounts = append(c.Mounts, dkMountPoint{Type: "bind", Source: "/var/run/docker.sock", Destination: "/var/run/docker.sock", RW: true})
		}, "unexpected bind"},
		"anonymous volume": {func(c *dkContainerJSON) {
			c.Mounts = append(c.Mounts, dkMountPoint{Type: "volume", Name: "abc", Destination: "/data", RW: true})
		}, "unexpected volume"},
		"binds":            {func(c *dkContainerJSON) { c.HostConfig.Binds = []string{"/:/host"} }, "binds"},
		"hostconfig mount": {func(c *dkContainerJSON) { c.HostConfig.Mounts = c.HostConfig.Mounts[1:] }, "hostConfig.mounts"},
		"tmpfs":            {func(c *dkContainerJSON) { c.HostConfig.Tmpfs["/var"] = "rw" }, "tmpfs"},
		"devices":          {func(c *dkContainerJSON) { c.HostConfig.Devices = []any{map[string]string{"PathOnHost": "/dev/kvm"}} }, "devices"},
		"ports":            {func(c *dkContainerJSON) { c.HostConfig.PortBindings = map[string]any{"22/tcp": []any{}} }, "ports"},
		"label":            {func(c *dkContainerJSON) { c.Config.Labels[LabelJob] = "other" }, "label goflow.job"},
		"token env":        {func(c *dkContainerJSON) { c.Config.Env = append(c.Config.Env, "RUN_TOKEN=x") }, "credential"},
		"env changed":      {func(c *dkContainerJSON) { c.Config.Env = c.Config.Env[:1] }, "env"},
		"image":            {func(c *dkContainerJSON) { c.Config.Image = "alpine:latest" }, "image"},
		"not running":      {func(c *dkContainerJSON) { c.State.Running, c.State.Status = false, "exited" }, "state"},
		"cgroupns host":    {func(c *dkContainerJSON) { c.HostConfig.CgroupnsMode = "host" }, "cgroupns"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			p, fd, fx := newTestDocker(t, nil)
			fd.setTamper(c.tamper)
			_, err := p.Create(context.Background(), fx.spec())
			var me *MismatchError
			if !errors.As(err, &me) {
				t.Fatalf("err = %v, want *MismatchError", err)
			}
			if !strings.Contains(err.Error(), c.want) {
				t.Fatalf("err = %v, want it to mention %q", err, c.want)
			}
			if fd.count() != 0 {
				t.Fatalf("a container that failed verification was left behind")
			}
		})
	}
}

func TestDockerVerifyImageDigest(t *testing.T) {
	p, fd, fx := newTestDocker(t, nil)
	// The engine has the image under a different digest.
	fd.mu.Lock()
	for ref, img := range fd.images {
		img.RepoDigests = []string{"registry.example.com/goflow/sandbox-go@sha256:" + strings.Repeat("c", 64)}
		fd.images[ref] = img
	}
	fd.mu.Unlock()
	_, err := p.Create(context.Background(), fx.spec())
	if !errors.Is(err, ErrMismatch) || !strings.Contains(err.Error(), "does not carry digest") {
		t.Fatalf("err = %v", err)
	}
}

func TestDockerPullsMissingImage(t *testing.T) {
	p, fd, fx := newTestDocker(t, nil)
	fd.mu.Lock()
	fd.images = map[string]dkImageJSON{}
	fd.mu.Unlock()
	if _, err := p.Create(context.Background(), fx.spec()); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(fd.callLog(), "POST /v1.45/images/create") {
		t.Fatalf("no pull: %v", fd.callLog())
	}

	p2, fd2, fx2 := newTestDocker(t, func(c *DockerConfig) { c.PullPolicy = "never" })
	fd2.mu.Lock()
	fd2.images = map[string]dkImageJSON{}
	fd2.mu.Unlock()
	if _, err := p2.Create(context.Background(), fx2.spec()); err == nil || !strings.Contains(err.Error(), "No such image") {
		t.Fatalf("pull never: %v", err)
	}
}

func TestDockerSameKeyReconnects(t *testing.T) {
	p, fd, fx := newTestDocker(t, nil)
	ctx := context.Background()
	a, err := p.Create(ctx, fx.spec())
	if err != nil {
		t.Fatal(err)
	}
	b, err := p.Create(ctx, fx.spec())
	if err != nil {
		t.Fatal(err)
	}
	if a.ContainerID != b.ContainerID {
		t.Fatal("same key made a second container")
	}
	other := fx.spec()
	other.Key = "H-dev2-00018"
	if _, err := p.Create(ctx, other); !errors.Is(err, ErrExists) {
		t.Fatalf("other key: %v", err)
	}
	// Reconnecting to a tampered container fails but does not destroy it.
	fd.setTamper(func(c *dkContainerJSON) { c.HostConfig.Privileged = true })
	if _, err := p.Create(ctx, fx.spec()); !errors.Is(err, ErrMismatch) {
		t.Fatalf("tampered reconnect: %v", err)
	}
	if fd.count() != 1 {
		t.Fatal("reconnect destroyed the existing sandbox")
	}
}

func TestDockerIgnoresUnmanagedContainers(t *testing.T) {
	p, fd, fx := newTestDocker(t, nil)
	ctx := context.Background()
	// Someone else's container with the sandbox's name and no labels.
	fd.mu.Lock()
	c := &fakeContainer{files: map[string][]byte{}}
	c.json.ID, c.json.Name = "cforeign", "/"+testSandbox
	c.json.Config.User = "0"
	c.json.State.Running = true
	fd.containers[c.json.ID] = c
	fd.mu.Unlock()

	if _, err := p.Exec(ctx, testSandbox, []string{"echo"}, ExecOptions{}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("exec into an unmanaged container: %v", err)
	}
	if _, err := p.Create(ctx, fx.spec()); !errors.Is(err, ErrExists) {
		t.Fatalf("create over an unmanaged container: %v", err)
	}
	if err := p.Destroy(ctx, testSandbox); err != nil {
		t.Fatal(err)
	}
	if fd.count() != 1 {
		t.Fatal("Destroy removed a container it did not create")
	}
	if _, err := p.Exec(ctx, "Not_A_Name", []string{"echo"}, ExecOptions{}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("bad id: %v", err)
	}
}

func TestDockerExecTimeoutKillsTree(t *testing.T) {
	p, fd, fx := newTestDocker(t, nil)
	ctx := context.Background()
	if _, err := p.Create(ctx, fx.spec()); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	res, err := p.Exec(ctx, testSandbox, []string{"sleep", "100"}, ExecOptions{Timeout: 200 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	if !res.TimedOut || res.ExitCode != -1 || time.Since(start) > 5*time.Second {
		t.Fatalf("res = %+v", res)
	}
	fd.mu.Lock()
	kills := slices.Clone(fd.kills)
	var marker string
	for _, e := range fd.execs {
		if e.cmd[0] == "sleep" {
			for _, kv := range e.env {
				if v, ok := strings.CutPrefix(kv, "GOFLOW_EXEC_ID="); ok {
					marker = v
				}
			}
		}
	}
	fd.mu.Unlock()
	if marker == "" || !slices.Contains(kills, marker) {
		t.Fatalf("timed-out exec %q not killed (kills %v)", marker, kills)
	}
}

func TestDockerExecCapsCapture(t *testing.T) {
	p, _, fx := newTestDocker(t, nil)
	ctx := context.Background()
	if _, err := p.Create(ctx, fx.spec()); err != nil {
		t.Fatal(err)
	}
	var all bytes.Buffer
	res, err := p.Exec(ctx, testSandbox, []string{"big"}, ExecOptions{MaxOutputBytes: 100, Stdout: &all})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Stdout) != 100 || !res.Truncated || all.Len() != 5000 {
		t.Fatalf("captured %d (truncated %v), streamed %d", len(res.Stdout), res.Truncated, all.Len())
	}
	for _, bad := range []ExecOptions{
		{Env: map[string]string{"GH_TOKEN": "x"}},
		{Env: map[string]string{"lower": "x"}},
		{WorkDir: "relative"},
	} {
		if _, err := p.Exec(ctx, testSandbox, []string{"echo"}, bad); !errors.Is(err, ErrRefused) {
			t.Errorf("exec %+v: %v", bad, err)
		}
	}
	if _, err := p.Exec(ctx, testSandbox, nil, ExecOptions{}); !errors.Is(err, ErrRefused) {
		t.Errorf("empty cmd: %v", err)
	}
}

func TestDockerNetworkWithEgress(t *testing.T) {
	p, fd, fx := newTestDocker(t, func(c *DockerConfig) {
		c.Egress = &Egress{ProxyURL: "http://egress.internal:3128", NoProxy: "gateway.internal", Container: "goflow-egress",
			Aliases: []string{"egress.internal", "gateway.internal"}}
	})
	ctx := context.Background()
	s := fx.spec()
	s.Network, s.NetworkMode = "", fx.pol.NetworkName(testSandbox)
	if _, err := p.Create(ctx, s); err != nil {
		t.Fatal(err)
	}
	nw := fd.network(s.NetworkMode)
	env := fd.only(t).Config.Env
	if nw == nil || !nw.Internal || nw.Labels[LabelSandbox] != testSandbox {
		t.Fatalf("network = %+v", nw)
	}
	for _, want := range []string{"HTTPS_PROXY=http://egress.internal:3128", "http_proxy=http://egress.internal:3128", "NO_PROXY=gateway.internal"} {
		if !slices.Contains(env, want) {
			t.Errorf("env lacks %s: %v", want, env)
		}
	}
	if !slices.Contains(fd.callLog(), "POST /v1.45/networks/"+s.NetworkMode+"/connect") {
		t.Error("egress proxy was not connected to the sandbox network")
	}
	if err := p.Verify(ctx, testSandbox, s); err != nil {
		t.Fatal(err)
	}
	// A network that loses its internal flag fails verification.
	fd.mu.Lock()
	fd.networks[s.NetworkMode].Internal = false
	fd.mu.Unlock()
	if err := p.Verify(ctx, testSandbox, s); !errors.Is(err, ErrMismatch) {
		t.Fatalf("non-internal network: %v", err)
	}
	if err := p.Destroy(ctx, testSandbox); err != nil {
		t.Fatal(err)
	}
	if fd.network(s.NetworkMode) != nil {
		t.Fatal("network left behind")
	}
}

func TestDockerRefusesExistingNonInternalNetwork(t *testing.T) {
	p, fd, fx := newTestDocker(t, nil)
	s := fx.spec()
	s.Network, s.NetworkMode = "", fx.pol.NetworkName(testSandbox)
	fd.mu.Lock()
	fd.networks[s.NetworkMode] = &dkNetworkJSON{Name: s.NetworkMode, Internal: false}
	fd.mu.Unlock()
	if _, err := p.Create(context.Background(), s); !errors.Is(err, ErrRefused) {
		t.Fatalf("err = %v", err)
	}
	if fd.count() != 0 {
		t.Fatal("container created on a routed network")
	}
}

func TestDockerReap(t *testing.T) {
	p, _, fx := newTestDocker(t, nil)
	ctx := context.Background()
	if _, err := p.Create(ctx, fx.spec()); err != nil {
		t.Fatal(err)
	}
	// Nothing is stale yet.
	if ids, err := p.Reap(ctx, ReapOptions{Expired: true, OlderThan: time.Hour}); err != nil || len(ids) != 0 {
		t.Fatalf("reap = %v, %v", ids, err)
	}
	// Orphan: not in the live set.
	if ids, _ := p.Reap(ctx, ReapOptions{Orphans: true, Live: []string{testSandbox}}); len(ids) != 0 {
		t.Fatalf("reaped a live sandbox: %v", ids)
	}
	// Two hours later it has expired (timeoutMs is one hour).
	p.now = func() time.Time { return time.Now().Add(2 * time.Hour) }
	ids, err := p.Reap(ctx, ReapOptions{Expired: true})
	if err != nil || !slices.Equal(ids, []string{testSandbox}) {
		t.Fatalf("reap expired = %v, %v", ids, err)
	}
}

func TestDockerSeccompProfile(t *testing.T) {
	var fxPol *Policy
	p, fd, fx := newTestDocker(t, func(c *DockerConfig) { fxPol = c.Policy })
	profile := filepath.Join(fx.root, "agent.json")
	if err := os.WriteFile(profile, []byte(`{ "defaultAction": "SCMP_ACT_ERRNO" }`), 0o600); err != nil {
		t.Fatal(err)
	}
	fxPol.SeccompProfiles = map[string]string{"agent": profile}
	s := fx.spec()
	s.SeccompProfile = "agent"
	if _, err := p.Create(context.Background(), s); err != nil {
		t.Fatal(err)
	}
	if c := fd.only(t); !slices.Contains(c.HostConfig.SecurityOpt, `seccomp={"defaultAction":"SCMP_ACT_ERRNO"}`) {
		t.Fatalf("securityOpt = %v", c.HostConfig.SecurityOpt)
	}
}

func TestDockerRuntimeDefault(t *testing.T) {
	p, fd, fx := newTestDocker(t, func(c *DockerConfig) { c.Runtime = "runsc" })
	if _, err := p.Create(context.Background(), fx.spec()); err != nil {
		t.Fatal(err)
	}
	if c := fd.only(t); c.HostConfig.Runtime != "runsc" {
		t.Fatalf("runtime = %q", c.HostConfig.Runtime)
	}
	if _, err := NewDockerProvider(DockerConfig{Socket: fd.socket, Runtime: "runsc", Policy: &Policy{}}); err == nil {
		t.Fatal("a runtime the policy does not allow was accepted")
	}
}

func TestAPIVersionNegotiation(t *testing.T) {
	cases := []struct {
		server, min, want string
		err               bool
	}{
		{"1.45", "1.24", "1.45", false},
		{"1.51", "1.24", DockerMaxAPIVersion, false},
		{"1.40", "1.12", "", true},
		{"1.50", "1.48", "", true},
		{"", "", "", true},
	}
	for _, c := range cases {
		got, err := chooseAPIVersion(c.server, c.min)
		if (err != nil) != c.err || got != c.want {
			t.Errorf("chooseAPIVersion(%s, %s) = %q, %v", c.server, c.min, got, err)
		}
	}
	// End to end: an old engine is refused at the first call.
	fd := newFakeDocker(t)
	fd.apiVersion = "1.40"
	fx := newFixture(t)
	p, _ := NewDockerProvider(DockerConfig{Socket: fd.socket, Policy: fx.pol})
	if _, err := p.Create(context.Background(), fx.spec()); err == nil || !strings.Contains(err.Error(), "older than") {
		t.Fatalf("old engine: %v", err)
	}
	// A pinned version skips /version.
	fd2 := newFakeDocker(t)
	p2, _ := NewDockerProvider(DockerConfig{Socket: fd2.socket, APIVersion: "1.45", Policy: fx.pol})
	fd2.addImage(fx.spec().Image, testDigest)
	if _, err := p2.Create(context.Background(), fx.spec()); err != nil {
		t.Fatal(err)
	}
	if slices.Contains(fd2.callLog(), "GET /version") {
		t.Fatal("pinned version still negotiated")
	}
}

func TestDockerSocketFromEnv(t *testing.T) {
	t.Setenv("DOCKER_HOST", "")
	if s, err := DockerSocketFromEnv(); err != nil || s != DefaultDockerSocket {
		t.Fatalf("%q %v", s, err)
	}
	t.Setenv("DOCKER_HOST", "unix:///run/user/1000/docker.sock")
	if s, err := DockerSocketFromEnv(); err != nil || s != "/run/user/1000/docker.sock" {
		t.Fatalf("%q %v", s, err)
	}
	t.Setenv("DOCKER_HOST", "tcp://10.0.0.1:2375")
	if _, err := DockerSocketFromEnv(); err == nil {
		t.Fatal("tcp DOCKER_HOST accepted")
	}
}
