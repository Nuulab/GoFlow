package runner

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// HTTPControlPlane implements TokenSource, LeaseKeeper and ResultSink over a
// control plane's runner API:
//
//	POST   {base}/api/v1/runner/runs/{run}/tokens      {"sandbox"} → Tokens
//	POST   {base}/api/v1/runner/runs/{run}/mcp-token   → {"mcp_token","mcp_expires_at"}
//	DELETE {base}/api/v1/runner/runs/{run}/tokens
//	POST   {base}/api/v1/runner/jobs/{job}/lease       (409: the lease is lost)
//	POST   {base}/api/v1/runner/jobs/{job}/result      Result
//
// Authenticate the runner with HTTP's client (mTLS with the runner's
// certificate) and/or AuthHeader.
type HTTPControlPlane struct {
	BaseURL string
	HTTP    *http.Client
	// AuthHeader returns the Authorization header value (optional).
	AuthHeader func(ctx context.Context) (string, error)
}

func (c *HTTPControlPlane) do(ctx context.Context, method, p string, in, out any) error {
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(c.BaseURL, "/")+p, body)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	if c.AuthHeader != nil {
		h, err := c.AuthHeader(ctx)
		if err != nil {
			return err
		}
		req.Header.Set("Authorization", h)
	}
	hc := c.HTTP
	if hc == nil {
		hc = &http.Client{Timeout: 30 * time.Second}
	}
	resp, err := hc.Do(req)
	if err != nil {
		return fmt.Errorf("control plane: %w", err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode == http.StatusConflict && strings.Contains(p, "/lease") {
		return ErrLeaseLost
	}
	if resp.StatusCode >= 300 {
		return fmt.Errorf("control plane: %s %s: HTTP %d: %s", method, p, resp.StatusCode, strings.TrimSpace(string(data)))
	}
	if out != nil && len(data) > 0 {
		return json.Unmarshal(data, out)
	}
	return nil
}

// MintTokens implements TokenSource.
func (c *HTTPControlPlane) MintTokens(ctx context.Context, job *Job, sb string) (Tokens, error) {
	var t Tokens
	err := c.do(ctx, http.MethodPost, "/api/v1/runner/runs/"+url.PathEscape(job.RunID)+"/tokens", map[string]string{"sandbox": sb}, &t)
	if err == nil && t.Run == "" {
		err = fmt.Errorf("control plane: no run token returned")
	}
	return t, err
}

// RenewMCP implements TokenSource.
func (c *HTTPControlPlane) RenewMCP(ctx context.Context, job *Job) (string, time.Time, error) {
	var t Tokens
	err := c.do(ctx, http.MethodPost, "/api/v1/runner/runs/"+url.PathEscape(job.RunID)+"/mcp-token", nil, &t)
	return t.MCP, t.MCPExpires, err
}

// Revoke implements TokenSource.
func (c *HTTPControlPlane) Revoke(ctx context.Context, job *Job) error {
	return c.do(ctx, http.MethodDelete, "/api/v1/runner/runs/"+url.PathEscape(job.RunID)+"/tokens", nil, nil)
}

// RenewLease implements LeaseKeeper.
func (c *HTTPControlPlane) RenewLease(ctx context.Context, job *Job) error {
	return c.do(ctx, http.MethodPost, "/api/v1/runner/jobs/"+url.PathEscape(job.ID)+"/lease", nil, nil)
}

// PostResult implements ResultSink.
func (c *HTTPControlPlane) PostResult(ctx context.Context, res *Result) error {
	return c.do(ctx, http.MethodPost, "/api/v1/runner/jobs/"+url.PathEscape(res.JobID)+"/result", res, nil)
}

// LocalControlPlane mints random opaque tokens and logs results to a folder:
// for running the runner on one machine without a control plane (the model
// gateway must then accept these tokens, e.g. a dev gateway that trusts any
// token it is told about through Issued).
type LocalControlPlane struct {
	ResultsDir string
	// Issued is called with every minted token (to tell a dev gateway).
	Issued func(job *Job, kind, token string)

	mu      sync.Mutex
	revoked map[string]bool
}

// MintTokens implements TokenSource.
func (l *LocalControlPlane) MintTokens(_ context.Context, job *Job, _ string) (Tokens, error) {
	t := Tokens{Run: "gfrun_" + randHex(24), MCP: "gfmcp_" + randHex(24), MCPExpires: time.Now().Add(time.Hour)}
	if l.Issued != nil {
		l.Issued(job, "run", t.Run)
		l.Issued(job, "mcp", t.MCP)
	}
	return t, nil
}

// RenewMCP implements TokenSource.
func (l *LocalControlPlane) RenewMCP(_ context.Context, job *Job) (string, time.Time, error) {
	t := "gfmcp_" + randHex(24)
	if l.Issued != nil {
		l.Issued(job, "mcp", t)
	}
	return t, time.Now().Add(time.Hour), nil
}

// Revoke implements TokenSource.
func (l *LocalControlPlane) Revoke(_ context.Context, job *Job) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.revoked == nil {
		l.revoked = map[string]bool{}
	}
	l.revoked[job.RunID] = true
	return nil
}

// RenewLease implements LeaseKeeper (always held).
func (l *LocalControlPlane) RenewLease(context.Context, *Job) error { return nil }

// PostResult implements ResultSink: <ResultsDir>/<job>.json.
func (l *LocalControlPlane) PostResult(_ context.Context, res *Result) error {
	if l.ResultsDir == "" {
		return nil
	}
	if err := os.MkdirAll(l.ResultsDir, 0o755); err != nil {
		return err
	}
	b, _ := json.MarshalIndent(res, "", "  ")
	return os.WriteFile(filepath.Join(l.ResultsDir, SandboxName(res.JobID)+".json"), b, 0o644)
}

// DirEvidence stores evidence under Root/<job>/<name>: a stand-in until
// pkg/factory/blob lands.
type DirEvidence struct{ Root string }

// Put implements EvidenceStore.
func (d DirEvidence) Put(_ context.Context, jobID, name string, r io.Reader, size int64) error {
	clean := path.Clean("/" + name)
	if clean == "/" || strings.Contains(name, "\x00") {
		return fmt.Errorf("evidence: bad name %q", name)
	}
	dst := filepath.Join(d.Root, SandboxName(jobID), filepath.FromSlash(clean))
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	f, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o644)
	if err != nil {
		return err
	}
	_, err = io.Copy(f, io.LimitReader(r, size))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return err
}
