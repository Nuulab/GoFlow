package sandbox

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/nuulab/goflow/pkg/trace"
)

// DockerConfig configures a DockerProvider.
type DockerConfig struct {
	// Socket is the engine's Unix socket. Empty: DOCKER_HOST (unix:// only),
	// then /var/run/docker.sock.
	Socket string
	// APIVersion pins the Engine API version ("1.45"); empty negotiates.
	APIVersion string
	// Policy is checked before any Docker call. Nil is the zero Policy,
	// which refuses every image.
	Policy *Policy
	// Runtime is used when a spec names none (e.g. "runsc" for gVisor on
	// every sandbox). It must be allowed by the Policy.
	Runtime string
	// Egress connects each per-sandbox network to the egress proxy and
	// points the sandbox's HTTP(S)_PROXY at it.
	Egress *Egress
	// KeepAlive replaces the container's waiting entrypoint (it needs
	// /bin/sh by default).
	KeepAlive []string
	// PullPolicy: "missing" (default) pulls an image the engine lacks;
	// "never" fails instead.
	PullPolicy string
}

// Egress is the per-host egress proxy every networked sandbox goes through.
type Egress struct {
	// ProxyURL is set as HTTP_PROXY and HTTPS_PROXY (and lower-case forms).
	ProxyURL string `json:"proxyUrl"`
	// NoProxy is set as NO_PROXY (names reached directly on the sandbox
	// network, such as the model gateway).
	NoProxy string `json:"noProxy,omitempty"`
	// Container is the egress proxy's container name or id. When set, the
	// provider connects it to each sandbox network it creates.
	Container string `json:"container,omitempty"`
	// Aliases are the names the proxy answers to on each sandbox network.
	Aliases []string `json:"aliases,omitempty"`
}

// DockerProvider creates hardened sandboxes on a Docker Engine through its
// Unix socket, with no Docker SDK.
type DockerProvider struct {
	cfg    DockerConfig
	policy *Policy
	dc     *dockerClient
	now    func() time.Time
}

// NewDockerProvider returns a provider for the engine at cfg.Socket. It does
// not contact the engine until the first call.
func NewDockerProvider(cfg DockerConfig) (*DockerProvider, error) {
	if cfg.Socket == "" {
		s, err := DockerSocketFromEnv()
		if err != nil {
			return nil, err
		}
		cfg.Socket = s
	}
	pol := cfg.Policy
	if pol == nil {
		pol = &Policy{}
	}
	if err := pol.Validate(); err != nil {
		return nil, err
	}
	if cfg.Runtime != "" && !slices.Contains(pol.Runtimes, cfg.Runtime) {
		return nil, fmt.Errorf("sandbox: runtime %q is not allowed by the policy", cfg.Runtime)
	}
	switch cfg.PullPolicy {
	case "", "missing", "never":
	default:
		return nil, fmt.Errorf("sandbox: pull policy %q: want missing or never", cfg.PullPolicy)
	}
	return &DockerProvider{cfg: cfg, policy: pol, dc: newDockerClient(cfg.Socket, cfg.APIVersion), now: time.Now}, nil
}

// Name implements Provider.
func (d *DockerProvider) Name() string { return ProviderDocker }

// Capabilities implements Provider.
func (d *DockerProvider) Capabilities() Capabilities {
	return Capabilities{
		Provider: ProviderDocker, Verify: VerifyFull,
		EnforcesUser: true, EnforcesCaps: true, EnforcesLimits: true, EnforcesNetwork: true,
		HostMounts: true, ReadOnlyRootfs: true, Runtime: true,
		StreamingExec: true, Logs: true, Reap: true,
		Notes: []string{
			"images need /bin/sh and tar (keep-alive entrypoint, file transfer, background start, exec timeout kill)",
			"Start's process output goes to the container log (Logs)",
		},
	}
}

// effective applies the provider's defaults and the policy. It is the only
// way a spec reaches Docker.
func (d *DockerProvider) effective(spec Spec) (Spec, error) {
	if spec.Provider != ProviderDocker {
		return Spec{}, refused(fmt.Sprintf("provider %q: this is the docker provider", spec.Provider))
	}
	s := spec.Clone()
	if s.Runtime == "" {
		s.Runtime = d.cfg.Runtime
	}
	return d.policy.Resolve(s)
}

// Create implements Provider.
func (d *DockerProvider) Create(ctx context.Context, spec Spec) (sb *Sandbox, err error) {
	ctx, span := startSpan(ctx, trace.KindInternal, "sandbox.create", ProviderDocker, spec.Sandbox, spec.Image, nil)
	defer func() { span.End(err) }()

	eff, err := d.effective(spec)
	if err != nil {
		return nil, err // refused: nothing touched Docker
	}
	now := d.now().Unix()
	want, err := d.expect(eff, now)
	if err != nil {
		return nil, err
	}

	// The same key returns the same sandbox.
	if existing, err := d.inspectRaw(ctx, eff.Sandbox); err == nil {
		if existing.Config.Labels[LabelManaged] != "true" || existing.Config.Labels[LabelKey] != eff.Key ||
			existing.Config.Labels[LabelSandbox] != eff.Sandbox {
			return nil, fmt.Errorf("%w: %s is taken by another key or an unmanaged container", ErrExists, eff.Sandbox)
		}
		if !existing.State.Running {
			if err := d.dc.doJSON(ctx, http.MethodPost, "/containers/"+existing.ID+"/start", nil, nil, nil); err != nil &&
				!isStatus(err, http.StatusNotModified) {
				return nil, err
			}
		}
		if err := d.verify(ctx, eff.Sandbox, want); err != nil {
			return nil, err // a reconnect never destroys what it did not just create
		}
		return d.verified(ctx, eff.Sandbox)
	} else if !errors.Is(err, ErrNotFound) {
		return nil, err
	}

	createdNet := false
	if eff.NetworkMode != "" {
		if createdNet, err = d.ensureNetwork(ctx, eff); err != nil {
			return nil, err
		}
	}
	cleanup := func() {
		cctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
		defer cancel()
		_ = d.destroy(cctx, eff.Sandbox)
		if createdNet {
			d.removeNetwork(cctx, eff.NetworkMode, eff.Sandbox)
		}
	}

	var created struct {
		ID string `json:"Id"`
	}
	q := url.Values{"name": {eff.Sandbox}}
	err = d.dc.doJSON(ctx, http.MethodPost, "/containers/create", q, want.req, &created)
	if isStatus(err, http.StatusNotFound) && d.cfg.PullPolicy != "never" {
		if perr := d.pull(ctx, eff.Image); perr != nil {
			if createdNet {
				cleanup()
			}
			return nil, perr
		}
		err = d.dc.doJSON(ctx, http.MethodPost, "/containers/create", q, want.req, &created)
	}
	if err != nil {
		if createdNet && !isStatus(err, http.StatusConflict) {
			cleanup()
		}
		if isStatus(err, http.StatusConflict) {
			return nil, fmt.Errorf("%w: %v", ErrExists, err)
		}
		return nil, err
	}
	span.SetAttr("container_id", created.ID)
	if err := d.dc.doJSON(ctx, http.MethodPost, "/containers/"+created.ID+"/start", nil, nil, nil); err != nil {
		cleanup()
		return nil, err
	}
	if err := d.verify(ctx, eff.Sandbox, want); err != nil {
		cleanup()
		span.AddEvent("sandbox.verify_failed", map[string]any{"error": err.Error()})
		return nil, err
	}
	return d.verified(ctx, eff.Sandbox)
}

func (d *DockerProvider) verified(ctx context.Context, id string) (*Sandbox, error) {
	sb, err := d.Inspect(ctx, id)
	if err != nil {
		return nil, err
	}
	sb.Verified = true
	return sb, nil
}

// ensureNetwork creates the per-sandbox internal network (or checks an
// existing one is internal) and connects the egress proxy to it.
func (d *DockerProvider) ensureNetwork(ctx context.Context, spec Spec) (created bool, err error) {
	name := spec.NetworkMode
	var nw dkNetworkJSON
	err = d.dc.doJSON(ctx, http.MethodGet, "/networks/"+url.PathEscape(name), nil, nil, &nw)
	switch {
	case err == nil:
		if !nw.Internal {
			return false, refused(fmt.Sprintf("network %s exists and is not internal: it would give the sandbox a route out", name))
		}
	case errors.Is(err, ErrNotFound):
		body := map[string]any{
			"Name": name, "Driver": "bridge", "Internal": true, "CheckDuplicate": true,
			"Labels": map[string]string{LabelManaged: "true", LabelSandbox: spec.Sandbox},
		}
		if err := d.dc.doJSON(ctx, http.MethodPost, "/networks/create", nil, body, nil); err != nil {
			return false, err
		}
		created = true
	default:
		return false, err
	}
	if e := d.cfg.Egress; e != nil && e.Container != "" {
		body := map[string]any{"Container": e.Container, "EndpointConfig": dkEndpointSettings{Aliases: e.Aliases}}
		if err := d.dc.doJSON(ctx, http.MethodPost, "/networks/"+url.PathEscape(name)+"/connect", nil, body, nil); err != nil &&
			!strings.Contains(err.Error(), "already exists") {
			if created {
				d.removeNetwork(ctx, name, spec.Sandbox)
			}
			return false, fmt.Errorf("connect egress proxy to %s: %w", name, err)
		}
	}
	return created, nil
}

func (d *DockerProvider) removeNetwork(ctx context.Context, name, sandbox string) {
	var nw dkNetworkJSON
	if err := d.dc.doJSON(ctx, http.MethodGet, "/networks/"+url.PathEscape(name), nil, nil, &nw); err != nil {
		return
	}
	if nw.Labels[LabelManaged] != "true" || nw.Labels[LabelSandbox] != sandbox {
		return // not ours
	}
	if e := d.cfg.Egress; e != nil && e.Container != "" {
		_ = d.dc.doJSON(ctx, http.MethodPost, "/networks/"+url.PathEscape(name)+"/disconnect", nil,
			map[string]any{"Container": e.Container, "Force": true}, nil)
	}
	_ = d.dc.doJSON(ctx, http.MethodDelete, "/networks/"+url.PathEscape(name), nil, nil, nil)
}

func (d *DockerProvider) pull(ctx context.Context, image string) error {
	resp, err := d.dc.do(ctx, http.MethodPost, "/images/create", url.Values{"fromImage": {image}}, nil)
	if err != nil {
		return fmt.Errorf("pull %s: %w", image, err)
	}
	defer resp.Body.Close()
	dec := json.NewDecoder(resp.Body)
	for {
		var msg struct {
			Error string `json:"error"`
		}
		if err := dec.Decode(&msg); err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}
			return fmt.Errorf("pull %s: %w", image, err)
		}
		if msg.Error != "" {
			return fmt.Errorf("pull %s: %s", image, msg.Error)
		}
	}
}

// inspectRaw inspects a managed sandbox by name.
func (d *DockerProvider) inspectRaw(ctx context.Context, id string) (*dkContainerJSON, error) {
	if !reSandboxName.MatchString(id) {
		return nil, fmt.Errorf("%w: bad sandbox id %q", ErrNotFound, id)
	}
	var c dkContainerJSON
	if err := d.dc.doJSON(ctx, http.MethodGet, "/containers/"+id+"/json", nil, nil, &c); err != nil {
		if errors.Is(err, ErrNotFound) {
			return nil, fmt.Errorf("%w: %s", ErrNotFound, id)
		}
		return nil, err
	}
	return &c, nil
}

// resolve returns a running-or-not managed sandbox, refusing any container
// that the provider did not create (whatever its name).
func (d *DockerProvider) resolve(ctx context.Context, id string) (*dkContainerJSON, error) {
	c, err := d.inspectRaw(ctx, id)
	if err != nil {
		return nil, err
	}
	if c.Config.Labels[LabelManaged] != "true" || c.Config.Labels[LabelSandbox] != id {
		return nil, fmt.Errorf("%w: %s is not a managed sandbox", ErrNotFound, id)
	}
	return c, nil
}

// Verify implements Provider.
func (d *DockerProvider) Verify(ctx context.Context, id string, spec Spec) (err error) {
	ctx, span := startSpan(ctx, trace.KindInternal, "sandbox.verify", ProviderDocker, id, spec.Image, nil)
	defer func() { span.End(err) }()
	if spec.Sandbox != id {
		return &MismatchError{ID: id, Diffs: []string{fmt.Sprintf("spec is for sandbox %q", spec.Sandbox)}}
	}
	eff, err := d.effective(spec)
	if err != nil {
		return err
	}
	want, err := d.expect(eff, 0)
	if err != nil {
		return err
	}
	return d.verify(ctx, id, want)
}

func (d *DockerProvider) verify(ctx context.Context, id string, want *expectation) error {
	c, err := d.resolve(ctx, id)
	if err != nil {
		return err
	}
	diffs := diffContainer(want, c)
	// The image the container runs must carry the pinned digest.
	if want.digest != "" {
		var img dkImageJSON
		if err := d.dc.doJSON(ctx, http.MethodGet, "/images/"+c.Image+"/json", nil, nil, &img); err != nil {
			diffs = append(diffs, "image: cannot inspect "+c.Image+": "+err.Error())
		} else if !hasRepoDigest(img.RepoDigests, want.repo, want.digest) {
			diffs = append(diffs, fmt.Sprintf("image: %s does not carry digest %s (repo digests %v)", c.Image, want.digest, img.RepoDigests))
		}
	}
	// The network must still be internal.
	if want.internal {
		var nw dkNetworkJSON
		if err := d.dc.doJSON(ctx, http.MethodGet, "/networks/"+url.PathEscape(want.network), nil, nil, &nw); err != nil {
			diffs = append(diffs, "network "+want.network+": "+err.Error())
		} else if !nw.Internal {
			diffs = append(diffs, "network "+want.network+": not internal")
		}
	}
	if len(diffs) > 0 {
		return &MismatchError{ID: id, Diffs: diffs}
	}
	return nil
}

func hasRepoDigest(repoDigests []string, repo, digest string) bool {
	for _, rd := range repoDigests {
		ref, err := ParseImageRef(rd)
		if err == nil && ref.Digest == digest && ref.Repository == repo {
			return true
		}
	}
	return false
}

// Inspect implements Provider.
func (d *DockerProvider) Inspect(ctx context.Context, id string) (*Sandbox, error) {
	c, err := d.resolve(ctx, id)
	if err != nil {
		return nil, err
	}
	return sandboxFromLabels(c.Config.Labels, c.ID, c.Config.Image, c.HostConfig.NetworkMode, dockerState(c.State.Status), c.Created), nil
}

func dockerState(s string) State {
	switch s {
	case "running", "paused", "restarting":
		return StateStarted
	case "created":
		return StateCreated
	case "exited", "dead", "removing":
		return StateStopped
	}
	return StateUnknown
}

func sandboxFromLabels(labels map[string]string, cid, image, network string, state State, created string) *Sandbox {
	sb := &Sandbox{
		ID: labels[LabelSandbox], Key: labels[LabelKey], Provider: ProviderDocker, ContainerID: cid,
		Image: image, State: state, Labels: labels,
	}
	if network != "none" && network != "" {
		sb.Network = network
	}
	if n, err := strconv.ParseInt(labels[LabelCreated], 10, 64); err == nil {
		sb.CreatedAt = time.Unix(n, 0).UTC()
	} else if t, err := time.Parse(time.RFC3339Nano, created); err == nil {
		sb.CreatedAt = t
	}
	if n, err := strconv.ParseInt(labels[LabelExpires], 10, 64); err == nil {
		sb.ExpiresAt = time.Unix(n, 0).UTC()
	}
	return sb
}

// Destroy implements Provider.
func (d *DockerProvider) Destroy(ctx context.Context, id string) (err error) {
	ctx, span := startSpan(ctx, trace.KindInternal, "sandbox.destroy", ProviderDocker, id, "", nil)
	defer func() { span.End(err) }()
	return d.destroy(ctx, id)
}

func (d *DockerProvider) destroy(ctx context.Context, id string) error {
	c, err := d.resolve(ctx, id)
	if errors.Is(err, ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	q := url.Values{"force": {"1"}, "v": {"1"}}
	if err := d.dc.doJSON(ctx, http.MethodDelete, "/containers/"+c.ID, q, nil, nil); err != nil && !errors.Is(err, ErrNotFound) {
		return err
	}
	if n := c.HostConfig.NetworkMode; n != "" && n != "none" && n != "default" && n != "bridge" && n != "host" {
		d.removeNetwork(ctx, n, id)
	}
	return nil
}

// List implements Provider.
func (d *DockerProvider) List(ctx context.Context, labels map[string]string) ([]*Sandbox, error) {
	filter := []string{LabelManaged + "=true", LabelProvider + "=" + ProviderDocker}
	for _, k := range sortedKeys(labels) {
		filter = append(filter, k+"="+labels[k])
	}
	f, _ := json.Marshal(map[string][]string{"label": filter})
	var list []struct {
		ID         string            `json:"Id"`
		Image      string            `json:"Image"`
		Labels     map[string]string `json:"Labels"`
		State      string            `json:"State"`
		Created    int64             `json:"Created"`
		HostConfig struct {
			NetworkMode string `json:"NetworkMode"`
		} `json:"HostConfig"`
	}
	if err := d.dc.doJSON(ctx, http.MethodGet, "/containers/json", url.Values{"all": {"1"}, "filters": {string(f)}}, nil, &list); err != nil {
		return nil, err
	}
	out := make([]*Sandbox, 0, len(list))
	for _, c := range list {
		if !hasLabels(c.Labels, labels) || c.Labels[LabelManaged] != "true" {
			continue // the engine filtered already; check again anyway
		}
		sb := sandboxFromLabels(c.Labels, c.ID, c.Image, c.HostConfig.NetworkMode, dockerState(c.State), "")
		if sb.CreatedAt.IsZero() && c.Created > 0 {
			sb.CreatedAt = time.Unix(c.Created, 0).UTC()
		}
		out = append(out, sb)
	}
	return out, nil
}

func hasLabels(have, want map[string]string) bool {
	for k, v := range want {
		if have[k] != v {
			return false
		}
	}
	return true
}

// Reap implements Provider.
func (d *DockerProvider) Reap(ctx context.Context, opts ReapOptions) ([]string, error) {
	list, err := d.List(ctx, opts.Labels)
	if err != nil {
		return nil, err
	}
	return reapList(ctx, d.now(), list, opts, d.Destroy)
}

// reapList applies ReapOptions to a list and destroys the selected ones.
func reapList(ctx context.Context, now time.Time, list []*Sandbox, opts ReapOptions, destroy func(context.Context, string) error) ([]string, error) {
	var reaped []string
	var errs []error
	for _, sb := range list {
		stale := false
		switch {
		case opts.OlderThan > 0 && !sb.CreatedAt.IsZero() && now.Sub(sb.CreatedAt) > opts.OlderThan:
			stale = true
		case opts.Expired && !sb.ExpiresAt.IsZero() && now.After(sb.ExpiresAt):
			stale = true
		case opts.Orphans && !slices.Contains(opts.Live, sb.ID):
			stale = true
		}
		if !stale {
			continue
		}
		if err := destroy(ctx, sb.ID); err != nil {
			errs = append(errs, fmt.Errorf("reap %s: %w", sb.ID, err))
			continue
		}
		reaped = append(reaped, sb.ID)
	}
	return reaped, errors.Join(errs...)
}

/* ───────────────────────── exec ───────────────────────── */

// execUser returns the user to run commands as: the container's verified
// user, never root.
func execUser(c *dkContainerJSON) (string, error) {
	u := c.Config.User
	uid, _ := splitUser(u)
	if uid <= 0 {
		return "", fmt.Errorf("sandbox: %s runs as %q; refusing to exec as root", strings.TrimPrefix(c.Name, "/"), u)
	}
	return u, nil
}

func checkExecInput(cmd []string, env map[string]string, workdir string) error {
	var r []string
	if len(cmd) == 0 || cmd[0] == "" {
		r = append(r, "cmd: empty")
	}
	for _, a := range cmd {
		if strings.ContainsRune(a, 0) {
			r = append(r, "cmd: argument contains NUL")
		}
	}
	for _, k := range sortedKeys(env) {
		if msg := checkEnvName(k); msg != "" {
			r = append(r, "env "+msg)
		}
		if strings.ContainsRune(env[k], 0) {
			r = append(r, "env "+k+": value contains NUL")
		}
	}
	if workdir != "" {
		if msg := checkHostPath(workdir); msg != "" {
			r = append(r, "workDir "+msg)
		}
	}
	if len(r) > 0 {
		return &RefusedError{Reasons: r}
	}
	return nil
}

func envList(env map[string]string, extra ...string) []string {
	out := make([]string, 0, len(env)+len(extra))
	for _, k := range sortedKeys(env) {
		out = append(out, k+"="+env[k])
	}
	return append(out, extra...)
}

// Start implements Provider: the command runs detached, its output appended
// to PID 1's stdout and stderr so it shows in Logs.
func (d *DockerProvider) Start(ctx context.Context, id string, cmd []string, opts StartOptions) (pid string, err error) {
	ctx, span := startSpan(ctx, trace.KindInternal, "sandbox.start", ProviderDocker, id, "", cmd)
	defer func() { span.End(err) }()
	if err := checkExecInput(cmd, opts.Env, opts.WorkDir); err != nil {
		return "", err
	}
	c, err := d.resolve(ctx, id)
	if err != nil {
		return "", err
	}
	user, err := execUser(c)
	if err != nil {
		return "", err
	}
	wrapped := append([]string{"/bin/sh", "-c", `exec "$@" >>/proc/1/fd/1 2>>/proc/1/fd/2`, "goflow-start"}, cmd...)
	var created struct {
		ID string `json:"Id"`
	}
	body := map[string]any{
		"Cmd": wrapped, "Env": envList(opts.Env), "WorkingDir": opts.WorkDir, "User": user,
		"Privileged": false, "Tty": false, "AttachStdin": false, "AttachStdout": false, "AttachStderr": false,
	}
	if err := d.dc.doJSON(ctx, http.MethodPost, "/containers/"+c.ID+"/exec", nil, body, &created); err != nil {
		return "", err
	}
	if err := d.dc.doJSON(ctx, http.MethodPost, "/exec/"+created.ID+"/start", nil, map[string]any{"Detach": true, "Tty": false}, nil); err != nil {
		return "", err
	}
	return created.ID, nil
}

// Exec implements Provider.
func (d *DockerProvider) Exec(ctx context.Context, id string, cmd []string, opts ExecOptions) (res *ExecResult, err error) {
	ctx, span := startSpan(ctx, trace.KindTool, "sandbox.exec", ProviderDocker, id, "", cmd)
	defer func() {
		if res != nil {
			span.SetAttrs(map[string]any{"exit_code": res.ExitCode, "timed_out": res.TimedOut})
		}
		span.End(err)
	}()
	if err := checkExecInput(cmd, opts.Env, opts.WorkDir); err != nil {
		return nil, err
	}
	c, err := d.resolve(ctx, id)
	if err != nil {
		return nil, err
	}
	if !c.State.Running {
		return nil, fmt.Errorf("sandbox: %s is not running", id)
	}
	user, err := execUser(c)
	if err != nil {
		return nil, err
	}
	return d.exec(ctx, c.ID, user, cmd, opts)
}

func (d *DockerProvider) exec(ctx context.Context, cid, user string, cmd []string, opts ExecOptions) (*ExecResult, error) {
	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = DefaultExecTimeout
	}
	limit := opts.MaxOutputBytes
	if limit <= 0 {
		limit = DefaultMaxOutputBytes
	}
	marker := newMarker()
	body := map[string]any{
		"Cmd": cmd, "Env": envList(opts.Env, "GOFLOW_EXEC_ID="+marker), "WorkingDir": opts.WorkDir, "User": user,
		"Privileged": false, "Tty": false, "AttachStdin": opts.Stdin != nil, "AttachStdout": true, "AttachStderr": true,
	}
	var created struct {
		ID string `json:"Id"`
	}
	if err := d.dc.doJSON(ctx, http.MethodPost, "/containers/"+cid+"/exec", nil, body, &created); err != nil {
		return nil, err
	}
	start := time.Now()
	conn, stream, err := d.dc.hijack(ctx, "/exec/"+created.ID+"/start", map[string]any{"Detach": false, "Tty": false})
	if err != nil {
		return nil, err
	}
	defer conn.Close()

	if opts.Stdin != nil {
		go func() {
			_, _ = io.Copy(conn, opts.Stdin)
			if cw, ok := conn.(interface{ CloseWrite() error }); ok {
				_ = cw.CloseWrite()
			}
		}()
	}
	stdout := &capBuffer{limit: limit}
	stderr := &capBuffer{limit: limit}
	done := make(chan error, 1)
	go func() { done <- demux(stream, teeWriter(stdout, opts.Stdout), teeWriter(stderr, opts.Stderr)) }()

	timer := time.NewTimer(timeout)
	defer timer.Stop()
	res := &ExecResult{}
	var streamErr error
	select {
	case streamErr = <-done:
	case <-timer.C:
		res.TimedOut = true
	case <-ctx.Done():
		res.TimedOut = true
	}
	if res.TimedOut {
		conn.Close()
		<-done
		kctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
		d.killMarked(kctx, cid, user, marker)
		cancel()
		res.ExitCode = -1
	} else {
		if streamErr != nil && !errors.Is(streamErr, net.ErrClosed) {
			return nil, fmt.Errorf("sandbox: exec stream: %w", streamErr)
		}
		code, err := d.execExitCode(ctx, created.ID)
		if err != nil {
			return nil, err
		}
		res.ExitCode = code
	}
	res.Stdout, res.Stderr = stdout.Bytes(), stderr.Bytes()
	res.Truncated = stdout.truncated || stderr.truncated
	res.Duration = time.Since(start)
	if ctx.Err() != nil {
		return res, ctx.Err()
	}
	return res, nil
}

func (d *DockerProvider) execExitCode(ctx context.Context, execID string) (int, error) {
	for i := 0; ; i++ {
		var st struct {
			Running  bool `json:"Running"`
			ExitCode int  `json:"ExitCode"`
		}
		if err := d.dc.doJSON(ctx, http.MethodGet, "/exec/"+execID+"/json", nil, nil, &st); err != nil {
			return -1, err
		}
		if !st.Running {
			return st.ExitCode, nil
		}
		if i > 100 {
			return -1, fmt.Errorf("sandbox: exec %s still running after its stream closed", execID)
		}
		select {
		case <-ctx.Done():
			return -1, ctx.Err()
		case <-time.After(20 * time.Millisecond):
		}
	}
}

// killMarked kills every process in the container carrying this exec's
// marker in its environment (the command and all its children). Docker has
// no API to kill an exec, so it is a best-effort second exec.
func (d *DockerProvider) killMarked(ctx context.Context, cid, user, marker string) {
	script := `for d in /proc/[0-9]*; do if tr '\0' '\n' <"$d/environ" 2>/dev/null | grep -qx "GOFLOW_EXEC_ID=$1"; then kill -KILL "${d#/proc/}" 2>/dev/null; fi; done; exit 0`
	_, _ = d.exec(ctx, cid, user, []string{"/bin/sh", "-c", script, "goflow-kill", marker},
		ExecOptions{Timeout: 10 * time.Second, MaxOutputBytes: 4096})
}

func newMarker() string {
	var b [12]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

// capBuffer keeps the first limit bytes written.
type capBuffer struct {
	buf       bytes.Buffer
	limit     int
	truncated bool
}

func (c *capBuffer) Write(p []byte) (int, error) {
	room := c.limit - c.buf.Len()
	if room <= 0 {
		if len(p) > 0 {
			c.truncated = true
		}
		return len(p), nil
	}
	if len(p) > room {
		c.buf.Write(p[:room])
		c.truncated = true
		return len(p), nil
	}
	return c.buf.Write(p)
}

func (c *capBuffer) Bytes() []byte {
	if c.buf.Len() == 0 {
		return nil
	}
	return bytes.Clone(c.buf.Bytes())
}

func teeWriter(capture io.Writer, user io.Writer) io.Writer {
	if user == nil {
		return capture
	}
	return io.MultiWriter(capture, user)
}

/* ───────────────────────── files ───────────────────────── */

func checkSandboxPath(p string) error {
	if msg := checkHostPath(p); msg != "" {
		return refused("path " + strconv.Quote(p) + " " + msg)
	}
	return nil
}

// WriteFile implements Provider: a one-file tar is extracted in the
// sandbox by tar running as the sandbox's user, so it lands with the right
// owner on a tmpfs or a bind mount alike.
func (d *DockerProvider) WriteFile(ctx context.Context, id, p string, data []byte, mode fs.FileMode) error {
	if err := checkSandboxPath(p); err != nil {
		return err
	}
	if len(data) > MaxFileSize {
		return fmt.Errorf("sandbox: %s: file larger than %d bytes", p, MaxFileSize)
	}
	tarball, err := tarOneFile(path.Base(p), data, mode)
	if err != nil {
		return err
	}
	res, err := d.Exec(ctx, id, []string{"tar", "-x", "-C", path.Dir(p), "-f", "-"},
		ExecOptions{Stdin: bytes.NewReader(tarball), Timeout: 2 * time.Minute, MaxOutputBytes: 64 << 10})
	if err != nil {
		return err
	}
	if res.ExitCode != 0 {
		return fmt.Errorf("sandbox: write %s: tar exited %d: %s", p, res.ExitCode, strings.TrimSpace(string(res.Stderr)))
	}
	return nil
}

// ReadFile implements Provider.
func (d *DockerProvider) ReadFile(ctx context.Context, id, p string) ([]byte, error) {
	if err := checkSandboxPath(p); err != nil {
		return nil, err
	}
	res, err := d.Exec(ctx, id, []string{"tar", "-c", "-C", path.Dir(p), "-f", "-", "./" + path.Base(p)},
		ExecOptions{Timeout: 2 * time.Minute, MaxOutputBytes: MaxFileSize + 1<<20})
	if err != nil {
		return nil, err
	}
	if res.ExitCode != 0 {
		msg := strings.TrimSpace(string(res.Stderr))
		if strings.Contains(msg, "No such file") || strings.Contains(msg, "not found") {
			return nil, fmt.Errorf("%w: %s", fs.ErrNotExist, p)
		}
		return nil, fmt.Errorf("sandbox: read %s: tar exited %d: %s", p, res.ExitCode, msg)
	}
	if res.Truncated {
		return nil, fmt.Errorf("sandbox: %s: file larger than %d bytes", p, MaxFileSize)
	}
	return untarOneFile(bytes.NewReader(res.Stdout), path.Base(p), MaxFileSize)
}

/* ───────────────────────── logs ───────────────────────── */

// Logs implements Provider.
func (d *DockerProvider) Logs(ctx context.Context, id string, opts LogOptions) (io.ReadCloser, error) {
	c, err := d.resolve(ctx, id)
	if err != nil {
		return nil, err
	}
	q := url.Values{"stdout": {"1"}, "stderr": {"1"}}
	if opts.Follow {
		q.Set("follow", "1")
	}
	if opts.Tail > 0 {
		q.Set("tail", strconv.Itoa(opts.Tail))
	}
	if !opts.Since.IsZero() {
		q.Set("since", strconv.FormatInt(opts.Since.Unix(), 10))
	}
	if opts.Timestamps {
		q.Set("timestamps", "1")
	}
	resp, err := d.dc.do(ctx, http.MethodGet, "/containers/"+c.ID+"/logs", q, nil)
	if err != nil {
		return nil, err
	}
	pr, pw := io.Pipe()
	go func() {
		defer resp.Body.Close()
		pw.CloseWithError(demux(resp.Body, pw, pw))
	}()
	return &logReader{PipeReader: pr, body: resp.Body}, nil
}

// logReader closes the engine's stream too, so closing a followed log
// early does not leave the copy goroutine blocked on the engine.
type logReader struct {
	*io.PipeReader
	body io.Closer
}

func (l *logReader) Close() error {
	l.body.Close()
	return l.PipeReader.Close()
}
