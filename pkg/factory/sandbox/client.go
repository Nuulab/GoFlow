package sandbox

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"sync"
	"time"

	"github.com/nuulab/goflow/pkg/trace"
)

// Client implements Provider against a sandbox driver daemon (Server) on a
// Unix socket. The daemon enforces its own policy and verification; the
// client holds no Docker access.
type Client struct {
	socket string
	http   *http.Client

	capsOnce sync.Once
	caps     Capabilities
}

// NewClient returns a client for the daemon listening on socket.
func NewClient(socket string) *Client {
	return &Client{socket: socket, http: &http.Client{Transport: &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "unix", socket)
		},
		MaxIdleConns:    4,
		IdleConnTimeout: 30 * time.Second,
	}}}
}

// Name implements Provider.
func (c *Client) Name() string { return "driver" }

// Capabilities implements Provider: the daemon's provider's capabilities
// (fetched once; a minimal row when the daemon is unreachable).
func (c *Client) Capabilities() Capabilities {
	c.capsOnce.Do(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := c.call(ctx, http.MethodGet, "/v1/capabilities", nil, nil, &c.caps); err != nil {
			c.caps = Capabilities{Provider: "driver", Notes: []string{"daemon unreachable: " + err.Error()}}
		}
	})
	return c.caps
}

func (c *Client) request(ctx context.Context, method, path string, q url.Values, body io.Reader, ctype string) (*http.Response, error) {
	u := "http://sandboxd" + path
	if len(q) > 0 {
		u += "?" + q.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, method, u, body)
	if err != nil {
		return nil, err
	}
	if ctype != "" {
		req.Header.Set("Content-Type", ctype)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("sandbox driver: %w", err)
	}
	if resp.StatusCode/100 != 2 {
		defer resp.Body.Close()
		return nil, decodeError(resp)
	}
	return resp, nil
}

func (c *Client) call(ctx context.Context, method, path string, q url.Values, in, out any) error {
	var body io.Reader
	ctype := ""
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body, ctype = bytes.NewReader(b), "application/json"
	}
	resp, err := c.request(ctx, method, path, q, body, ctype)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if out == nil {
		_, _ = io.Copy(io.Discard, resp.Body)
		return nil
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 32<<20)).Decode(out)
}

func decodeError(resp *http.Response) error {
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	var e errorBody
	if json.Unmarshal(b, &e) != nil || e.Code == "" {
		return fmt.Errorf("sandbox driver: %s: %s", resp.Status, bytes.TrimSpace(b))
	}
	return fromErrorBody(&e)
}

func fromErrorBody(e *errorBody) error {
	switch e.Code {
	case "refused":
		return &RefusedError{Reasons: e.Reasons}
	case "mismatch":
		return &MismatchError{ID: e.ID, Diffs: e.Reasons}
	case "not_found":
		return fmt.Errorf("%w (driver: %s)", ErrNotFound, e.Error)
	case "exists":
		return fmt.Errorf("%w (driver: %s)", ErrExists, e.Error)
	case "unsupported":
		return fmt.Errorf("%w (driver: %s)", ErrUnsupported, e.Error)
	}
	return errors.New("sandbox driver: " + e.Error)
}

func sbPath(id string, rest ...string) string {
	p := "/v1/sandboxes/" + url.PathEscape(id)
	for _, r := range rest {
		p += "/" + r
	}
	return p
}

// Create implements Provider. A Spec is validated locally first (no
// round trip for an obviously bad one), then by the daemon's policy.
func (c *Client) Create(ctx context.Context, spec Spec) (sb *Sandbox, err error) {
	ctx, span := startSpan(ctx, trace.KindInternal, "sandbox.create", "driver", spec.Sandbox, spec.Image, nil)
	defer func() { span.End(err) }()
	if err := spec.Validate(); err != nil {
		return nil, err
	}
	sb = &Sandbox{}
	if err := c.call(ctx, http.MethodPost, "/v1/sandboxes", nil, spec, sb); err != nil {
		return nil, err
	}
	return sb, nil
}

// Start implements Provider.
func (c *Client) Start(ctx context.Context, id string, cmd []string, opts StartOptions) (pid string, err error) {
	ctx, span := startSpan(ctx, trace.KindInternal, "sandbox.start", "driver", id, "", cmd)
	defer func() { span.End(err) }()
	var out struct {
		PID string `json:"pid"`
	}
	err = c.call(ctx, http.MethodPost, sbPath(id, "start"), nil, startRequest{Cmd: cmd, Env: opts.Env, WorkDir: opts.WorkDir}, &out)
	return out.PID, err
}

// Exec implements Provider; output is streamed from the daemon as it comes.
func (c *Client) Exec(ctx context.Context, id string, cmd []string, opts ExecOptions) (res *ExecResult, err error) {
	ctx, span := startSpan(ctx, trace.KindTool, "sandbox.exec", "driver", id, "", cmd)
	defer func() {
		if res != nil {
			span.SetAttrs(map[string]any{"exit_code": res.ExitCode, "timed_out": res.TimedOut})
		}
		span.End(err)
	}()
	req := execRequest{Cmd: cmd, Env: opts.Env, WorkDir: opts.WorkDir, TimeoutMs: opts.Timeout.Milliseconds(),
		MaxOutputBytes: opts.MaxOutputBytes}
	if opts.Stdin != nil {
		b, err := io.ReadAll(io.LimitReader(opts.Stdin, MaxFileSize+1))
		if err != nil {
			return nil, err
		}
		if len(b) > MaxFileSize {
			return nil, fmt.Errorf("sandbox: stdin larger than %d bytes", MaxFileSize)
		}
		req.Stdin, req.HasStdin = b, true
	}
	b, err := json.Marshal(req)
	if err != nil {
		return nil, err
	}
	resp, err := c.request(ctx, http.MethodPost, sbPath(id, "exec"), nil, bytes.NewReader(b), "application/json")
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	limit := opts.MaxOutputBytes
	if limit <= 0 {
		limit = DefaultMaxOutputBytes
	}
	stdout, stderr := &capBuffer{limit: limit}, &capBuffer{limit: limit}
	wout, werr := teeWriter(stdout, opts.Stdout), teeWriter(stderr, opts.Stderr)
	sc := bufio.NewScanner(resp.Body)
	sc.Buffer(make([]byte, 64<<10), 16<<20)
	for sc.Scan() {
		var f execFrame
		if err := json.Unmarshal(sc.Bytes(), &f); err != nil {
			return nil, fmt.Errorf("sandbox driver: exec frame: %w", err)
		}
		switch {
		case f.Error != nil:
			return nil, fromErrorBody(f.Error)
		case f.Result != nil:
			r := *f.Result
			r.Stdout, r.Stderr = stdout.Bytes(), stderr.Bytes()
			r.Truncated = r.Truncated || stdout.truncated || stderr.truncated
			return &r, nil
		default:
			data, err := base64.StdEncoding.DecodeString(f.Data)
			if err != nil {
				return nil, fmt.Errorf("sandbox driver: exec frame: %w", err)
			}
			if f.Stream == "stderr" {
				_, _ = werr.Write(data)
			} else {
				_, _ = wout.Write(data)
			}
		}
	}
	if err := sc.Err(); err != nil {
		return nil, fmt.Errorf("sandbox driver: exec stream: %w", err)
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	return nil, errors.New("sandbox driver: exec stream ended without a result")
}

// WriteFile implements Provider.
func (c *Client) WriteFile(ctx context.Context, id, p string, data []byte, mode fs.FileMode) error {
	if mode == 0 {
		mode = 0o644
	}
	q := url.Values{"path": {p}, "mode": {strconv.FormatUint(uint64(mode.Perm()), 8)}}
	resp, err := c.request(ctx, http.MethodPut, sbPath(id, "files"), q, bytes.NewReader(data), "application/octet-stream")
	if err != nil {
		return err
	}
	resp.Body.Close()
	return nil
}

// ReadFile implements Provider.
func (c *Client) ReadFile(ctx context.Context, id, p string) ([]byte, error) {
	resp, err := c.request(ctx, http.MethodGet, sbPath(id, "files"), url.Values{"path": {p}}, nil, "")
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			return nil, fmt.Errorf("%w: %w", fs.ErrNotExist, err)
		}
		return nil, err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, MaxFileSize+1))
	if err != nil {
		return nil, err
	}
	if len(b) > MaxFileSize {
		return nil, fmt.Errorf("sandbox: %s: file larger than %d bytes", p, MaxFileSize)
	}
	return b, nil
}

// Logs implements Provider.
func (c *Client) Logs(ctx context.Context, id string, opts LogOptions) (io.ReadCloser, error) {
	q := url.Values{}
	if opts.Follow {
		q.Set("follow", "1")
	}
	if opts.Timestamps {
		q.Set("timestamps", "1")
	}
	if opts.Tail > 0 {
		q.Set("tail", strconv.Itoa(opts.Tail))
	}
	if !opts.Since.IsZero() {
		q.Set("since", strconv.FormatInt(opts.Since.Unix(), 10))
	}
	resp, err := c.request(ctx, http.MethodGet, sbPath(id, "logs"), q, nil, "")
	if err != nil {
		return nil, err
	}
	return resp.Body, nil
}

// Inspect implements Provider.
func (c *Client) Inspect(ctx context.Context, id string) (*Sandbox, error) {
	sb := &Sandbox{}
	if err := c.call(ctx, http.MethodGet, sbPath(id), nil, nil, sb); err != nil {
		return nil, err
	}
	return sb, nil
}

// Verify implements Provider (the daemon reads the container back itself).
func (c *Client) Verify(ctx context.Context, id string, spec Spec) (err error) {
	ctx, span := startSpan(ctx, trace.KindInternal, "sandbox.verify", "driver", id, spec.Image, nil)
	defer func() { span.End(err) }()
	return c.call(ctx, http.MethodPost, sbPath(id, "verify"), nil, spec, nil)
}

// Destroy implements Provider.
func (c *Client) Destroy(ctx context.Context, id string) (err error) {
	ctx, span := startSpan(ctx, trace.KindInternal, "sandbox.destroy", "driver", id, "", nil)
	defer func() { span.End(err) }()
	return c.call(ctx, http.MethodDelete, sbPath(id), nil, nil, nil)
}

// List implements Provider.
func (c *Client) List(ctx context.Context, labels map[string]string) ([]*Sandbox, error) {
	q := url.Values{}
	for _, k := range sortedKeys(labels) {
		q.Add("label", k+"="+labels[k])
	}
	var out []*Sandbox
	if err := c.call(ctx, http.MethodGet, "/v1/sandboxes", q, nil, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// Reap implements Provider.
func (c *Client) Reap(ctx context.Context, opts ReapOptions) ([]string, error) {
	var out struct {
		Reaped []string `json:"reaped"`
	}
	err := c.call(ctx, http.MethodPost, "/v1/reap", nil, opts, &out)
	return out.Reaped, err
}

var (
	_ Provider = (*DockerProvider)(nil)
	_ Provider = (*MemoryProvider)(nil)
	_ Provider = (*E2BProvider)(nil)
	_ Provider = (*Client)(nil)
)
