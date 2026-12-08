package sandbox

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Docker Engine API versions this client speaks. It negotiates the highest
// version both sides support and refuses an engine older than the minimum.
const (
	DockerMinAPIVersion = "1.41" // Docker 20.10
	DockerMaxAPIVersion = "1.47"
)

// DefaultDockerSocket is used when neither the config nor DOCKER_HOST names one.
const DefaultDockerSocket = "/var/run/docker.sock"

// DockerSocketFromEnv returns the socket path from DOCKER_HOST (unix:// only)
// or DefaultDockerSocket. Any other scheme is an error: the provider only
// talks to a local engine over its Unix socket.
func DockerSocketFromEnv() (string, error) {
	h := os.Getenv("DOCKER_HOST")
	if h == "" {
		return DefaultDockerSocket, nil
	}
	if p, ok := strings.CutPrefix(h, "unix://"); ok && p != "" {
		return p, nil
	}
	return "", fmt.Errorf("sandbox: DOCKER_HOST %q: only unix:// sockets are supported", h)
}

// dockerClient is a minimal Docker Engine API client over a Unix socket.
type dockerClient struct {
	socket string
	http   *http.Client

	mu      sync.Mutex
	version string // negotiated, e.g. "1.45"
}

func newDockerClient(socket, pinnedVersion string) *dockerClient {
	c := &dockerClient{socket: socket, version: pinnedVersion}
	c.http = &http.Client{Transport: &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "unix", socket)
		},
		MaxIdleConns:          8,
		IdleConnTimeout:       30 * time.Second,
		ResponseHeaderTimeout: 0,
	}}
	return c
}

// dockerError is an error response from the engine.
type dockerError struct {
	Status  int
	Message string
}

func (e *dockerError) Error() string { return fmt.Sprintf("docker: %d: %s", e.Status, e.Message) }
func (e *dockerError) Is(target error) bool {
	return target == ErrNotFound && e.Status == http.StatusNotFound
}

func isStatus(err error, status int) bool {
	var de *dockerError
	return errors.As(err, &de) && de.Status == status
}

// negotiate fixes the API version once per client.
func (c *dockerClient) negotiate(ctx context.Context) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.version != "" {
		return c.version, nil
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://docker/version", nil)
	if err != nil {
		return "", err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return "", fmt.Errorf("docker: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", readDockerError(resp)
	}
	var v struct {
		APIVersion    string `json:"ApiVersion"`
		MinAPIVersion string `json:"MinAPIVersion"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&v); err != nil {
		return "", fmt.Errorf("docker: /version: %w", err)
	}
	ver, err := chooseAPIVersion(v.APIVersion, v.MinAPIVersion)
	if err != nil {
		return "", err
	}
	c.version = ver
	return ver, nil
}

func chooseAPIVersion(server, serverMin string) (string, error) {
	if server == "" {
		return "", errors.New("docker: engine did not report an API version")
	}
	if compareVersion(server, DockerMinAPIVersion) < 0 {
		return "", fmt.Errorf("docker: engine API %s is older than the minimum %s", server, DockerMinAPIVersion)
	}
	if serverMin != "" && compareVersion(serverMin, DockerMaxAPIVersion) > 0 {
		return "", fmt.Errorf("docker: engine requires API >= %s, this client speaks up to %s", serverMin, DockerMaxAPIVersion)
	}
	if compareVersion(server, DockerMaxAPIVersion) > 0 {
		return DockerMaxAPIVersion, nil
	}
	return server, nil
}

// compareVersion compares dotted numeric versions.
func compareVersion(a, b string) int {
	as, bs := strings.Split(a, "."), strings.Split(b, ".")
	for i := 0; i < max(len(as), len(bs)); i++ {
		var x, y int
		if i < len(as) {
			x, _ = strconv.Atoi(as[i])
		}
		if i < len(bs) {
			y, _ = strconv.Atoi(bs[i])
		}
		if x != y {
			if x < y {
				return -1
			}
			return 1
		}
	}
	return 0
}

func (c *dockerClient) url(ctx context.Context, path string, q url.Values) (string, error) {
	ver, err := c.negotiate(ctx)
	if err != nil {
		return "", err
	}
	u := "http://docker/v" + ver + path
	if len(q) > 0 {
		u += "?" + q.Encode()
	}
	return u, nil
}

// do sends a request and returns the response for a 2xx status; anything else
// is a *dockerError. The caller closes the body.
func (c *dockerClient) do(ctx context.Context, method, path string, q url.Values, body any) (*http.Response, error) {
	u, err := c.url(ctx, path, q)
	if err != nil {
		return nil, err
	}
	var rd io.Reader
	if body != nil {
		if r, ok := body.(io.Reader); ok {
			rd = r
		} else {
			b, err := json.Marshal(body)
			if err != nil {
				return nil, err
			}
			rd = bytes.NewReader(b)
		}
	}
	req, err := http.NewRequestWithContext(ctx, method, u, rd)
	if err != nil {
		return nil, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("docker: %s %s: %w", method, path, err)
	}
	if resp.StatusCode/100 != 2 {
		defer resp.Body.Close()
		return nil, readDockerError(resp)
	}
	return resp, nil
}

// doJSON sends a request and decodes a JSON response into out (if not nil).
func (c *dockerClient) doJSON(ctx context.Context, method, path string, q url.Values, body, out any) error {
	resp, err := c.do(ctx, method, path, q, body)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if out == nil {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
		return nil
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 32<<20)).Decode(out); err != nil {
		return fmt.Errorf("docker: %s %s: decode: %w", method, path, err)
	}
	return nil
}

func readDockerError(resp *http.Response) error {
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	var m struct {
		Message string `json:"message"`
	}
	msg := strings.TrimSpace(string(b))
	if json.Unmarshal(b, &m) == nil && m.Message != "" {
		msg = m.Message
	}
	return &dockerError{Status: resp.StatusCode, Message: msg}
}

// hijack starts a request that upgrades the connection to a raw stream (exec
// start, attach). It returns the connection (for writing stdin and closing)
// and a reader for the stream.
func (c *dockerClient) hijack(ctx context.Context, path string, body any) (net.Conn, io.Reader, error) {
	u, err := c.url(ctx, path, nil)
	if err != nil {
		return nil, nil, err
	}
	b, err := json.Marshal(body)
	if err != nil {
		return nil, nil, err
	}
	var d net.Dialer
	conn, err := d.DialContext(ctx, "unix", c.socket)
	if err != nil {
		return nil, nil, fmt.Errorf("docker: %w", err)
	}
	req, err := http.NewRequest(http.MethodPost, u, bytes.NewReader(b))
	if err != nil {
		conn.Close()
		return nil, nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Connection", "Upgrade")
	req.Header.Set("Upgrade", "tcp")
	if dl, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(dl)
	}
	if err := req.Write(conn); err != nil {
		conn.Close()
		return nil, nil, fmt.Errorf("docker: hijack %s: %w", path, err)
	}
	br := bufio.NewReader(conn)
	resp, err := http.ReadResponse(br, req)
	if err != nil {
		conn.Close()
		return nil, nil, fmt.Errorf("docker: hijack %s: %w", path, err)
	}
	switch resp.StatusCode {
	case http.StatusSwitchingProtocols:
		return conn, br, nil
	case http.StatusOK:
		return conn, resp.Body, nil
	default:
		err := readDockerError(resp)
		conn.Close()
		return nil, nil, err
	}
}

// demux splits Docker's multiplexed stream (8-byte frame headers: stream
// type, three zero bytes, big-endian length) into stdout and stderr.
func demux(r io.Reader, stdout, stderr io.Writer) error {
	var hdr [8]byte
	for {
		if _, err := io.ReadFull(r, hdr[:]); err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}
			return err
		}
		n := int64(binary.BigEndian.Uint32(hdr[4:]))
		var w io.Writer
		switch hdr[0] {
		case 0, 1:
			w = stdout
		case 2:
			w = stderr
		case 3: // systemerr
			b, _ := io.ReadAll(io.LimitReader(r, n))
			return fmt.Errorf("docker: stream error: %s", b)
		default:
			return fmt.Errorf("docker: bad stream frame type %d", hdr[0])
		}
		if w == nil {
			w = io.Discard
		}
		if _, err := io.CopyN(w, r, n); err != nil {
			return err
		}
	}
}
