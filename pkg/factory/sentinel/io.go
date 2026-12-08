package sentinel

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/nuulab/goflow/pkg/factory/audit"
	"github.com/nuulab/goflow/pkg/factory/receipt"
)

/* ───────────────────────── notifiers ───────────────────────── */

// Webhook POSTs each page as JSON. With a Secret, the body is signed:
// X-GoFlow-Signature: sha256=<hex HMAC-SHA256 of the body>.
type Webhook struct {
	URL     string
	Secret  string
	Headers map[string]string
	Client  *http.Client
}

func (w *Webhook) Notify(ctx context.Context, p Page) error {
	body, err := json.Marshal(p)
	if err != nil {
		return err
	}
	h := map[string]string{"Content-Type": "application/json"}
	for k, v := range w.Headers {
		h[k] = v
	}
	if w.Secret != "" {
		m := hmac.New(sha256.New, []byte(w.Secret))
		m.Write(body)
		h["X-GoFlow-Signature"] = "sha256=" + hex.EncodeToString(m.Sum(nil))
	}
	return post(ctx, w.Client, w.URL, body, h)
}

// Slack posts each page as {"text": ...} to a Slack incoming webhook (or
// anything that accepts the same body: Mattermost, Rocket.Chat, Discord's
// /slack endpoint).
type Slack struct {
	WebhookURL string
	// Channel overrides the webhook's channel where the server allows it.
	Channel string
	Client  *http.Client
}

func (s *Slack) Notify(ctx context.Context, p Page) error {
	msg := map[string]any{"text": p.Text()}
	if s.Channel != "" {
		msg["channel"] = s.Channel
	}
	body, _ := json.Marshal(msg)
	return post(ctx, s.Client, s.WebhookURL, body, map[string]string{"Content-Type": "application/json"})
}

// Multi sends every page to every notifier and joins their errors.
type Multi []Notifier

func (m Multi) Notify(ctx context.Context, p Page) error {
	var errs []error
	for _, n := range m {
		if err := n.Notify(ctx, p); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// NotifierFunc adapts a function.
type NotifierFunc func(ctx context.Context, p Page) error

func (f NotifierFunc) Notify(ctx context.Context, p Page) error { return f(ctx, p) }

// Writer prints each page as one line (a dry run, or a log channel).
type Writer struct{ W io.Writer }

func (w Writer) Notify(_ context.Context, p Page) error {
	_, err := fmt.Fprintln(w.W, p.At.UTC().Format(time.RFC3339), p.Text())
	return err
}

func post(ctx context.Context, c *http.Client, url string, body []byte, headers map[string]string) error {
	if url == "" {
		return errors.New("sentinel: notifier has no URL")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return err
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	if c == nil {
		c = &http.Client{Timeout: 15 * time.Second}
	}
	resp, err := c.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<16))
	if resp.StatusCode >= 300 {
		return fmt.Errorf("sentinel: notifier answered HTTP %d", resp.StatusCode)
	}
	return nil
}

/* ───────────────────────── sources ───────────────────────── */

// HTTPSource GETs the snapshot as JSON from URL with a read-only
// credential: "Authorization: Bearer <Token>" (or Header: Token when
// Header is set).
type HTTPSource struct {
	URL    string
	Token  string
	Header string
	Client *http.Client
}

func (h *HTTPSource) Snapshot(ctx context.Context) (*Snapshot, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, h.URL, nil)
	if err != nil {
		return nil, err
	}
	if h.Token != "" {
		if h.Header != "" {
			req.Header.Set(h.Header, h.Token)
		} else {
			req.Header.Set("Authorization", "Bearer "+h.Token)
		}
	}
	req.Header.Set("Accept", "application/json")
	c := h.Client
	if c == nil {
		c = &http.Client{Timeout: 30 * time.Second}
	}
	resp, err := c.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("status source answered HTTP %d", resp.StatusCode)
	}
	var s Snapshot
	if err := json.NewDecoder(io.LimitReader(resp.Body, 8<<20)).Decode(&s); err != nil {
		return nil, fmt.Errorf("status source: %w", err)
	}
	return &s, nil
}

// SourceFunc adapts a function.
type SourceFunc func(ctx context.Context) (*Snapshot, error)

func (f SourceFunc) Snapshot(ctx context.Context) (*Snapshot, error) { return f(ctx) }

// DirReceipts reads receipts from a directory laid out like the
// write-once store: <Root>/<head sha>/<receipt id>.json, each a
// receipt.Receipt. (With a project-key level above, point Root at it.)
type DirReceipts struct{ Root string }

func (d DirReceipts) Receipts(_ context.Context, m Merge) ([]receipt.Receipt, error) {
	if strings.ContainsAny(m.HeadSHA, `/\.`) || m.HeadSHA == "" {
		return nil, fmt.Errorf("bad head sha %q", m.HeadSHA)
	}
	dir := filepath.Join(d.Root, m.HeadSHA)
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
	var out []receipt.Receipt
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			return nil, err
		}
		var r receipt.Receipt
		if err := json.Unmarshal(raw, &r); err != nil {
			return nil, fmt.Errorf("%s: %w", e.Name(), err)
		}
		out = append(out, r)
	}
	return out, nil
}

// AuditDir reads an audit FileSink directory afresh on every call, so
// chains created after the sentinel started are seen.
type AuditDir struct{ Dir string }

func (a AuditDir) open() (*audit.FileSink, error) {
	if _, err := os.Stat(a.Dir); err != nil {
		return nil, err
	}
	return audit.OpenFileSink(a.Dir)
}

func (a AuditDir) Chains(ctx context.Context) ([]string, error) {
	s, err := a.open()
	if err != nil {
		return nil, err
	}
	return s.Chains(ctx)
}

func (a AuditDir) Checkpoints(ctx context.Context, chain string) ([]audit.Checkpoint, error) {
	s, err := a.open()
	if err != nil {
		return nil, err
	}
	return s.Checkpoints(ctx, chain)
}

func (a AuditDir) Events(ctx context.Context, chain string, from uint64) ([]audit.Event, error) {
	s, err := a.open()
	if err != nil {
		return nil, err
	}
	return s.Events(ctx, chain, from)
}
