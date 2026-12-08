package notify

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/quotedprintable"
	"net"
	"net/http"
	"net/mail"
	"net/smtp"
	"strconv"
	"strings"
	"time"
)

/* ───────────────────────── email ───────────────────────── */

// ErrNoStartTLS is returned when the SMTP server does not offer STARTTLS.
var ErrNoStartTLS = errors.New("notify email: server does not offer STARTTLS (required)")

// SMTP sends email by SMTP submission (port 587) with STARTTLS required:
// it never sends credentials or a message in clear text.
type SMTP struct {
	Addr     string // host:port, usually :587
	Username string
	Password string
	From     string   // notify@example.org
	To       []string // default recipients
	// TLSConfig for STARTTLS; ServerName defaults to the host of Addr.
	TLSConfig *tls.Config
	// LocalName is sent in EHLO (default "localhost").
	LocalName string
	Timeout   time.Duration // default 30 s
	Now       func() time.Time
}

func (s *SMTP) Name() string { return "email" }

// Notify sends m as a plain-text email to m.To, or s.To.
func (s *SMTP) Notify(ctx context.Context, m Message) error {
	from, err := mail.ParseAddress(s.From)
	if err != nil {
		return fmt.Errorf("notify email: from: %w", err)
	}
	rcpts := m.To
	if len(rcpts) == 0 {
		rcpts = s.To
	}
	if len(rcpts) == 0 {
		return errors.New("notify email: no recipients")
	}
	var to []string
	for _, r := range rcpts {
		a, err := mail.ParseAddress(r)
		if err != nil {
			return fmt.Errorf("notify email: recipient %q: %w", r, err)
		}
		to = append(to, a.Address)
	}
	host, _, err := net.SplitHostPort(s.Addr)
	if err != nil {
		return fmt.Errorf("notify email: addr: %w", err)
	}
	timeout := s.Timeout
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	if dl, ok := ctx.Deadline(); !ok || time.Until(dl) > timeout {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}
	conn, err := (&net.Dialer{}).DialContext(ctx, "tcp", s.Addr)
	if err != nil {
		return err
	}
	if dl, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(dl)
	}
	c, err := smtp.NewClient(conn, host)
	if err != nil {
		conn.Close()
		return err
	}
	defer c.Close()
	local := s.LocalName
	if local == "" {
		local = "localhost"
	}
	if err := c.Hello(local); err != nil {
		return err
	}
	if ok, _ := c.Extension("STARTTLS"); !ok {
		return ErrNoStartTLS
	}
	tlsCfg := &tls.Config{ServerName: host, MinVersion: tls.VersionTLS12}
	if s.TLSConfig != nil {
		tlsCfg = s.TLSConfig.Clone()
		if tlsCfg.ServerName == "" {
			tlsCfg.ServerName = host
		}
	}
	if err := c.StartTLS(tlsCfg); err != nil {
		return fmt.Errorf("notify email: STARTTLS: %w", err)
	}
	if s.Username != "" {
		if err := c.Auth(smtp.PlainAuth("", s.Username, s.Password, host)); err != nil {
			return fmt.Errorf("notify email: auth: %w", err)
		}
	}
	if err := c.Mail(from.Address); err != nil {
		return err
	}
	for _, r := range to {
		if err := c.Rcpt(r); err != nil {
			return err
		}
	}
	w, err := c.Data()
	if err != nil {
		return err
	}
	if _, err := w.Write(s.compose(from, to, m)); err != nil {
		w.Close()
		return err
	}
	if err := w.Close(); err != nil {
		return err
	}
	return c.Quit()
}

func (s *SMTP) compose(from *mail.Address, to []string, m Message) []byte {
	now := time.Now
	if s.Now != nil {
		now = s.Now
	}
	var b bytes.Buffer
	hdr := func(k, v string) { b.WriteString(k + ": " + v + "\r\n") }
	hdr("From", from.String())
	hdr("To", strings.Join(to, ", "))
	hdr("Subject", mime.QEncoding.Encode("utf-8", oneLine(m.Subject)))
	hdr("Date", now().Format(time.RFC1123Z))
	if m.EventID != "" {
		domain := "goflow.local"
		if i := strings.LastIndex(from.Address, "@"); i >= 0 {
			domain = from.Address[i+1:]
		}
		hdr("Message-ID", "<"+sanitizeID(m.EventID)+"@"+domain+">")
	}
	hdr("MIME-Version", "1.0")
	hdr("Content-Type", "text/plain; charset=utf-8")
	hdr("Content-Transfer-Encoding", "quoted-printable")
	hdr("Auto-Submitted", "auto-generated")
	b.WriteString("\r\n")
	qp := quotedprintable.NewWriter(&b)
	body := m.Text
	if m.URL != "" && !strings.Contains(body, m.URL) {
		body += "\n\n" + m.URL
	}
	qp.Write([]byte(strings.ReplaceAll(body, "\n", "\r\n")))
	qp.Close()
	return b.Bytes()
}

func sanitizeID(s string) string {
	return strings.Map(func(r rune) rune {
		if r < 0x21 || r > 0x7e || r == '<' || r == '>' || r == '@' {
			return '.'
		}
		return r
	}, s)
}

/* ───────────────────────── webhooks ───────────────────────── */

func postJSON(ctx context.Context, hc *http.Client, channel, u string, v any) error {
	if u == "" {
		return fmt.Errorf("notify %s: no webhook URL", channel)
	}
	body, err := json.Marshal(v)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	if hc == nil {
		hc = &http.Client{Timeout: 30 * time.Second}
	}
	resp, err := hc.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if resp.StatusCode/100 == 2 {
		return nil
	}
	err = fmt.Errorf("notify %s: %d %s", channel, resp.StatusCode, strings.TrimSpace(string(data)))
	if resp.StatusCode == 429 || resp.StatusCode >= 500 {
		ra := time.Second
		if n, perr := strconv.Atoi(resp.Header.Get("Retry-After")); perr == nil {
			ra = time.Duration(n) * time.Second
		}
		return &RetryableError{Channel: channel, Status: resp.StatusCode, RetryAfter: ra, Err: err}
	}
	return err
}

// Slack posts to a Slack incoming webhook.
type Slack struct {
	WebhookURL string
	HTTP       *http.Client
}

func (s *Slack) Name() string { return "slack" }

// slackEscape escapes Slack's control characters in mrkdwn.
func slackEscape(s string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;").Replace(s)
}

// SlackPayload builds the webhook body: a fallback text and one section block.
func SlackPayload(m Message) map[string]any {
	title := slackEscape(oneLine(m.Subject))
	if m.URL != "" {
		title = "<" + strings.NewReplacer("|", "%7C", ">", "%3E").Replace(m.URL) + "|" + title + ">"
	}
	text := "*" + title + "*"
	if m.Text != "" {
		text += "\n" + slackEscape(m.Text)
	}
	return map[string]any{
		"text": slackEscape(oneLine(m.Subject)),
		"blocks": []any{map[string]any{
			"type": "section",
			"text": map[string]any{"type": "mrkdwn", "text": text},
		}},
	}
}

func (s *Slack) Notify(ctx context.Context, m Message) error {
	return postJSON(ctx, s.HTTP, s.Name(), s.WebhookURL, SlackPayload(m))
}

// Teams posts an Adaptive Card to a Microsoft Teams Workflows webhook.
type Teams struct {
	WebhookURL string
	HTTP       *http.Client
}

func (t *Teams) Name() string { return "teams" }

// TeamsPayload builds the Workflows webhook body: one Adaptive Card.
func TeamsPayload(m Message) map[string]any {
	body := []any{
		map[string]any{"type": "TextBlock", "text": oneLine(m.Subject), "weight": "Bolder", "size": "Medium", "wrap": true},
	}
	if m.Text != "" {
		body = append(body, map[string]any{"type": "TextBlock", "text": m.Text, "wrap": true})
	}
	card := map[string]any{
		"$schema": "http://adaptivecards.io/schemas/adaptive-card.json",
		"type":    "AdaptiveCard",
		"version": "1.4",
		"body":    body,
	}
	if m.URL != "" {
		card["actions"] = []any{map[string]any{"type": "Action.OpenUrl", "title": "Open in GoFlow", "url": m.URL}}
	}
	if m.EventID != "" {
		card["metadata"] = map[string]any{"eventId": m.EventID}
	}
	return map[string]any{
		"type": "message",
		"attachments": []any{map[string]any{
			"contentType": "application/vnd.microsoft.card.adaptive",
			"contentUrl":  nil,
			"content":     card,
		}},
	}
}

func (t *Teams) Notify(ctx context.Context, m Message) error {
	return postJSON(ctx, t.HTTP, t.Name(), t.WebhookURL, TeamsPayload(m))
}
