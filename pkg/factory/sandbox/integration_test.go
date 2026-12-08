package sandbox

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Integration tests against a real Docker daemon. They run only with
// GOFLOW_TEST_DOCKER=1 (DOCKER_HOST or /var/run/docker.sock), pull
// alpine:3.20 (override with GOFLOW_TEST_DOCKER_IMAGE) and clean up after
// themselves.

func dockerIntegration(t *testing.T) (*DockerProvider, *Policy, string, string) {
	t.Helper()
	if os.Getenv("GOFLOW_TEST_DOCKER") != "1" {
		t.Skip("set GOFLOW_TEST_DOCKER=1 to run against a real Docker daemon")
	}
	image := os.Getenv("GOFLOW_TEST_DOCKER_IMAGE")
	if image == "" {
		image = "alpine:3.20"
	}
	ref, err := ParseImageRef(image)
	if err != nil {
		t.Fatal(err)
	}
	root, err := os.MkdirTemp("", "gfsbit")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(root) })
	pol := DefaultPolicy()
	pol.ImageRegistries = []string{ref.Repository}
	pol.AllowUnpinnedImages = !ref.Pinned()
	pol.MountRoots = []string{root}
	pol.PerSandboxRoots = []string{filepath.Join(root, "work"), filepath.Join(root, "run")}
	p, err := NewDockerProvider(DockerConfig{Policy: pol})
	if err != nil {
		t.Fatal(err)
	}
	return p, pol, root, image
}

func integrationSpec(t *testing.T, root, image, name string) Spec {
	t.Helper()
	work := filepath.Join(root, "work", name)
	run := filepath.Join(root, "run", name, "ctx")
	for _, d := range []string{work, run} {
		if err := os.MkdirAll(d, 0o777); err != nil {
			t.Fatal(err)
		}
		_ = os.Chmod(d, 0o777) // uid 10001 must be able to write the worktree
	}
	if err := os.WriteFile(filepath.Join(run, "context.json"), []byte(`{"job":"it"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	s := NewSpec("it-"+name, name, image, "it-job-"+name)
	s.Mounts = append(s.Mounts,
		Mount{Type: "bind", Source: work, Target: "/work"},
		Mount{Type: "bind", Source: run, Target: "/run/factory", ReadOnly: true})
	s.Env = map[string]string{"GOFLOW_WORKDIR": "/work"}
	s.TimeoutMs = 120_000
	return s
}

func uniqueName(prefix string) string {
	return fmt.Sprintf("%s-%x", prefix, time.Now().UnixNano()&0xffffff)
}

func TestIntegrationDockerLifecycle(t *testing.T) {
	p, _, root, image := dockerIntegration(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	name := uniqueName("gf-it")
	spec := integrationSpec(t, root, image, name)
	t.Cleanup(func() { _ = p.Destroy(context.Background(), name) })

	sb, err := p.Create(ctx, spec)
	if err != nil {
		t.Fatal(err)
	}
	if !sb.Verified || sb.State != StateStarted {
		t.Fatalf("sandbox = %+v", sb)
	}
	if err := p.Verify(ctx, name, spec); err != nil {
		t.Fatalf("verify: %v", err)
	}

	run := func(cmd ...string) *ExecResult {
		t.Helper()
		res, err := p.Exec(ctx, name, cmd, ExecOptions{Timeout: 30 * time.Second})
		if err != nil {
			t.Fatalf("%v: %v", cmd, err)
		}
		return res
	}
	sh := func(script string) *ExecResult { return run("/bin/sh", "-c", script) }

	// Hardening, seen from inside.
	if out := strings.TrimSpace(string(run("id", "-u").Stdout)); out != "10001" {
		t.Errorf("uid = %q", out)
	}
	status := string(run("cat", "/proc/self/status").Stdout)
	for _, want := range []string{"CapEff:\t0000000000000000", "CapBnd:\t0000000000000000", "NoNewPrivs:\t1"} {
		if !strings.Contains(status, want) {
			t.Errorf("/proc/self/status lacks %q", want)
		}
	}
	if !strings.Contains(status, "Seccomp:\t2") {
		t.Errorf("seccomp filter not active")
	}
	if res := sh("touch /etc/goflow-x"); res.ExitCode == 0 {
		t.Error("root filesystem is writable")
	}
	if res := sh("touch /tmp/x && touch /home/agent/x"); res.ExitCode != 0 {
		t.Errorf("tmpfs not writable: %s", res.Stderr)
	}
	if res := sh("echo x > /run/factory/y"); res.ExitCode == 0 {
		t.Error("run folder is writable")
	}
	if out := strings.TrimSpace(string(run("cat", "/run/factory/context.json").Stdout)); out != `{"job":"it"}` {
		t.Errorf("context.json = %q", out)
	}
	// network none: no routes at all (the kernel may still show idle tunnel
	// devices in every namespace; only loopback is up).
	if out := strings.TrimSpace(string(sh("tail -n +2 /proc/net/route | wc -l").Stdout)); out != "0" {
		t.Errorf("%s routes in a network-none sandbox", out)
	}
	if out := strings.Fields(string(sh("for i in /sys/class/net/*; do [ \"$(cat $i/operstate)\" = up ] && basename $i; done; true").Stdout)); len(out) != 0 {
		t.Errorf("interfaces up: %v", out)
	}
	if res := sh("ls -la / | grep -c docker.sock"); strings.TrimSpace(string(res.Stdout)) != "0" {
		t.Error("docker socket visible")
	}

	// Files both ways, on a bind mount and on a tmpfs.
	if err := p.WriteFile(ctx, name, "/work/hello.txt", []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(filepath.Join(root, "work", name, "hello.txt")); err != nil || string(b) != "hello" {
		t.Errorf("host side = %q, %v", b, err)
	}
	if err := p.WriteFile(ctx, name, "/tmp/t.bin", []byte{0, 1, 2, 255}, 0o600); err != nil {
		t.Fatal(err)
	}
	if b, err := p.ReadFile(ctx, name, "/tmp/t.bin"); err != nil || string(b) != "\x00\x01\x02\xff" {
		t.Errorf("tmpfs read = %v, %v", b, err)
	}
	if _, err := p.ReadFile(ctx, name, "/tmp/missing"); err == nil {
		t.Error("missing file read")
	}
	if err := p.WriteFile(ctx, name, "/etc/x", []byte("x"), 0); err == nil {
		t.Error("write to read-only root succeeded")
	}

	// Stdin and streaming.
	res, err := p.Exec(ctx, name, []string{"cat"}, ExecOptions{Stdin: strings.NewReader("piped")})
	if err != nil || string(res.Stdout) != "piped" {
		t.Errorf("stdin = %+v, %v", res, err)
	}

	// A timeout kills the whole command tree.
	start := time.Now()
	res, err = p.Exec(ctx, name, []string{"/bin/sh", "-c", "sleep 31337 & sleep 31337; wait"}, ExecOptions{Timeout: time.Second})
	if err != nil || !res.TimedOut || time.Since(start) > 20*time.Second {
		t.Fatalf("timeout = %+v, %v", res, err)
	}
	// The bracket keeps the checking shell's own command line from matching.
	if out := strings.TrimSpace(string(sh("pgrep -f 'sleep 3133[7]' | wc -l").Stdout)); out != "0" {
		t.Errorf("%s processes survived the timeout", out)
	}

	// A background start writes to the logs.
	if _, err := p.Start(ctx, name, []string{"/bin/sh", "-c", "echo started-in-background"}, StartOptions{}); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		rc, err := p.Logs(ctx, name, LogOptions{})
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(rc)
		rc.Close()
		if strings.Contains(string(b), "started-in-background") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("logs = %q", b)
		}
		time.Sleep(200 * time.Millisecond)
	}

	// The same key reconnects; list and reap find it by label.
	again, err := p.Create(ctx, spec)
	if err != nil || again.ContainerID != sb.ContainerID {
		t.Fatalf("reconnect = %+v, %v", again, err)
	}
	list, err := p.List(ctx, map[string]string{LabelJob: spec.Labels[LabelJob]})
	if err != nil || len(list) != 1 {
		t.Fatalf("list = %v, %v", list, err)
	}
	ids, err := p.Reap(ctx, ReapOptions{Orphans: true, Labels: map[string]string{LabelJob: spec.Labels[LabelJob]}})
	if err != nil || len(ids) != 1 || ids[0] != name {
		t.Fatalf("reap = %v, %v", ids, err)
	}
	if _, err := p.Inspect(ctx, name); !errors.Is(err, ErrNotFound) {
		t.Fatalf("after reap: %v", err)
	}
}

func TestIntegrationDockerInternalNetwork(t *testing.T) {
	p, pol, root, image := dockerIntegration(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	name := uniqueName("gf-itn")
	spec := integrationSpec(t, root, image, name)
	spec.Network, spec.NetworkMode = "", pol.NetworkName(name)
	t.Cleanup(func() { _ = p.Destroy(context.Background(), name) })

	if _, err := p.Create(ctx, spec); err != nil {
		t.Fatal(err)
	}
	// Internal network: an interface, but no route out.
	res, err := p.Exec(ctx, name, []string{"/bin/sh", "-c", "wget -q -T 3 -O- http://1.1.1.1 >/dev/null 2>&1; echo $?"},
		ExecOptions{Timeout: 30 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(string(res.Stdout)) == "0" {
		t.Error("sandbox on an internal network reached the internet")
	}
	if err := p.Destroy(ctx, name); err != nil {
		t.Fatal(err)
	}
	var nw dkNetworkJSON
	if err := p.dc.doJSON(ctx, "GET", "/networks/"+spec.NetworkMode, nil, nil, &nw); !errors.Is(err, ErrNotFound) {
		t.Fatalf("network left behind: %v", err)
	}
}
