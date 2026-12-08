package preview

import (
	"archive/tar"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// Runner runs a command and returns its combined output (tests replace it).
type Runner func(ctx context.Context, dir string, env []string, name string, args ...string) ([]byte, error)

func execRunner(ctx context.Context, dir string, env []string, name string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir, cmd.Env = dir, env
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	err := cmd.Run()
	if err != nil {
		return out.Bytes(), fmt.Errorf("%s %s: %v: %s", name, strings.Join(args, " "), err, strings.TrimSpace(out.String()))
	}
	return out.Bytes(), nil
}

// composeEnv is the environment docker compose gets: enough to reach the
// engine, nothing else (no credentials).
func composeEnv() []string {
	var env []string
	for _, k := range []string{"PATH", "HOME", "DOCKER_HOST", "DOCKER_CONTEXT", "DOCKER_CONFIG", "XDG_RUNTIME_DIR", "TMPDIR"} {
		if v, ok := os.LookupEnv(k); ok {
			env = append(env, k+"="+v)
		}
	}
	return env
}

// ExecCompose drives "docker compose" through exec.
type ExecCompose struct {
	// Binary is "docker" when empty.
	Binary string
	// Run replaces exec (tests).
	Run Runner
}

func (c *ExecCompose) run(ctx context.Context, dir string, args ...string) ([]byte, error) {
	bin := c.Binary
	if bin == "" {
		bin = "docker"
	}
	run := c.Run
	if run == nil {
		run = execRunner
	}
	return run(ctx, dir, composeEnv(), bin, append([]string{"compose"}, args...)...)
}

// Up implements Compose: build and start, wait for health.
func (c *ExecCompose) Up(ctx context.Context, project, dir, file string) error {
	_, err := c.run(ctx, dir, "-p", project, "-f", file, "up", "-d", "--build", "--wait", "--remove-orphans")
	return err
}

// Down implements Compose: stop and remove with volumes.
func (c *ExecCompose) Down(ctx context.Context, project, dir, file string) error {
	args := []string{"-p", project}
	if file != "" {
		args = append(args, "-f", file)
	}
	if _, err := os.Stat(dir); err != nil {
		dir = ""
	}
	_, err := c.run(ctx, dir, append(args, "down", "-v", "--remove-orphans", "--timeout", "10")...)
	return err
}

// Projects implements Compose.
func (c *ExecCompose) Projects(ctx context.Context) ([]string, error) {
	out, err := c.run(ctx, "", "ls", "--all", "--format", "json", "--filter", "name=preview-")
	if err != nil {
		return nil, err
	}
	var list []struct {
		Name string `json:"Name"`
	}
	if err := json.Unmarshal(bytes.TrimSpace(out), &list); err != nil {
		return nil, fmt.Errorf("compose ls: %w", err)
	}
	var names []string
	for _, p := range list {
		names = append(names, p.Name)
	}
	return names, nil
}

// GitArchiveExporter exports a commit from the host's own mirror with git
// archive (tracked files only, no .git) and unpacks it with path checks:
// only regular files and directories, no absolute paths, no "..", nothing
// outside dst, no symlinks.
type GitArchiveExporter struct {
	// Repo is the mirror (a bare repository the preview host fetches).
	Repo string
	// MaxBytes caps the archive (512 MiB).
	MaxBytes int64
	Run      Runner
}

// Export implements Exporter.
func (g *GitArchiveExporter) Export(ctx context.Context, _ string, commit, dst string) error {
	run := g.Run
	if run == nil {
		run = execRunner
	}
	env := append(composeEnv(), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_DIR="+g.Repo)
	out, err := run(ctx, g.Repo, env, "git", "-c", "core.hooksPath=/dev/null", "-c", "core.fsmonitor=",
		"archive", "--format=tar", commit+"^{commit}")
	if err != nil {
		return err
	}
	max := g.MaxBytes
	if max <= 0 {
		max = 512 << 20
	}
	return Untar(bytes.NewReader(out), dst, max)
}

// Untar unpacks regular files and directories into dst, refusing any entry
// that would land outside it. Symlinks, hard links and devices are skipped.
func Untar(r io.Reader, dst string, max int64) error {
	root, err := filepath.Abs(dst)
	if err != nil {
		return err
	}
	tr := tar.NewReader(r)
	var total int64
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		name := filepath.FromSlash(h.Name)
		if filepath.IsAbs(name) || strings.Contains(h.Name, "\x00") {
			return fmt.Errorf("untar: absolute path %q", h.Name)
		}
		target := filepath.Join(root, name)
		if target != root && !strings.HasPrefix(target, root+string(filepath.Separator)) {
			return fmt.Errorf("untar: %q escapes the export", h.Name)
		}
		switch h.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(target, 0o755); err != nil {
				return err
			}
		case tar.TypeReg:
			total += h.Size
			if total > max {
				return fmt.Errorf("untar: export larger than %d bytes", max)
			}
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				return err
			}
			if fi, err := os.Lstat(filepath.Dir(target)); err != nil || fi.Mode()&os.ModeSymlink != 0 {
				return fmt.Errorf("untar: %q: parent is not a directory", h.Name)
			}
			mode := os.FileMode(0o644)
			if h.Mode&0o111 != 0 {
				mode = 0o755
			}
			f, err := os.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
			if err != nil {
				return err
			}
			_, err = io.Copy(f, io.LimitReader(tr, h.Size))
			if cerr := f.Close(); err == nil {
				err = cerr
			}
			if err != nil {
				return err
			}
		default:
			// pax headers, symlinks, links, devices: skipped.
		}
	}
}
