package notify

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"math/big"
	"mime/quotedprintable"
	"net"
	"net/http"
	"net/http/httptest"
	"net/textproto"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

/* ───────────────────────── fake SMTP ───────────────────────── */

type smtpMail struct {
	from, auth string
	rcpts      []string
	data       string
	tls        bool
}

type fakeSMTP struct {
	ln       net.Listener
	cert     tls.Certificate
	startTLS bool
	mu       sync.Mutex
	mails    []smtpMail
}

func selfSigned(t *testing.T) (tls.Certificate, *x509.CertPool) {
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	tpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "smtp.test"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		IPAddresses: []net.IP{net.ParseIP("127.0.0.1")}, KeyUsage: x509.KeyUsageDigitalSignature,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	c, _ := x509.ParseCertificate(der)
	pool := x509.NewCertPool()
	pool.AddCert(c)
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}, pool
}

func newFakeSMTP(t *testing.T, cert tls.Certificate, startTLS bool) *fakeSMTP {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	f := &fakeSMTP{ln: ln, cert: cert, startTLS: startTLS}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go f.serve(c)
		}
	}()
	return f
}

func (f *fakeSMTP) serve(c net.Conn) {
	defer c.Close()
	tp := textproto.NewConn(c)
	var m smtpMail
	tp.PrintfLine("220 smtp.test ESMTP")
	for {
		line, err := tp.ReadLine()
		if err != nil {
			return
		}
		cmd := strings.ToUpper(strings.SplitN(line, " ", 2)[0])
		switch cmd {
		case "EHLO", "HELO":
			if f.startTLS && !m.tls {
				tp.PrintfLine("250-smtp.test\r\n250 STARTTLS")
			} else {
				tp.PrintfLine("250-smtp.test\r\n250 AUTH PLAIN")
			}
		case "STARTTLS":
			tp.PrintfLine("220 go ahead")
			tc := tls.Server(c, &tls.Config{Certificates: []tls.Certificate{f.cert}})
			if err := tc.Handshake(); err != nil {
				return
			}
			c = tc
			tp = textproto.NewConn(tc)
			m.tls = true
		case "AUTH":
			parts := strings.Fields(line)
			raw, _ := base64.StdEncoding.DecodeString(parts[len(parts)-1])
			m.auth = string(raw)
			tp.PrintfLine("235 ok")
		case "MAIL":
			m.from = line
			tp.PrintfLine("250 ok")
		case "RCPT":
			m.rcpts = append(m.rcpts, line)
			tp.PrintfLine("250 ok")
		case "DATA":
			tp.PrintfLine("354 go")
			data, _ := tp.ReadDotBytes()
			m.data = string(data)
			f.mu.Lock()
			f.mails = append(f.mails, m)
			f.mu.Unlock()
			tp.PrintfLine("250 queued")
		case "QUIT":
			tp.PrintfLine("221 bye")
			return
		default:
			tp.PrintfLine("502 no")
		}
	}
}

func TestSMTPWithSTARTTLS(t *testing.T) {
	cert, pool := selfSigned(t)
	srv := newFakeSMTP(t, cert, true)
	s := &SMTP{Addr: srv.ln.Addr().String(), Username: "notify", Password: "pw", From: "GoFlow <notify@example.org>",
		To: []string{"ops@example.org"}, TLSConfig: &tls.Config{RootCAs: pool}}
	msg, err := Render(Event{ID: "ev-1", Kind: KindApprovalWaiting, Title: "Add export\r\nBcc: victim@evil", Key: "GF-12",
		URL: "https://mc.example/approvals/1", Project: "GoFlow"})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Notify(context.Background(), msg); err != nil {
		t.Fatal(err)
	}
	srv.mu.Lock()
	defer srv.mu.Unlock()
	if len(srv.mails) != 1 {
		t.Fatalf("%d mails", len(srv.mails))
	}
	m := srv.mails[0]
	if !m.tls || m.auth != "\x00notify\x00pw" || !strings.Contains(m.from, "notify@example.org") || len(m.rcpts) != 1 {
		t.Fatalf("%+v", m)
	}
	headers, body, _ := strings.Cut(m.data, "\n\n")
	if strings.Contains("\n"+headers, "\nBcc:") || !strings.Contains(headers, "Message-ID: <ev-1@example.org>") ||
		!strings.Contains(headers, "Subject: Needs you: approve GF-12 Add export Bcc: victim@evil") {
		t.Fatalf("headers:\n%s", headers)
	}
	plain, _ := io.ReadAll(quotedprintable.NewReader(strings.NewReader(body)))
	if !strings.Contains(string(plain), "waiting for your approval in GoFlow") || !strings.Contains(string(plain), "https://mc.example/approvals/1") {
		t.Fatalf("body %q", plain)
	}
}

func TestSMTPRefusesWithoutSTARTTLS(t *testing.T) {
	cert, pool := selfSigned(t)
	srv := newFakeSMTP(t, cert, false)
	s := &SMTP{Addr: srv.ln.Addr().String(), Username: "u", Password: "p", From: "notify@example.org",
		To: []string{"a@example.org"}, TLSConfig: &tls.Config{RootCAs: pool}}
	if err := s.Notify(context.Background(), Message{Subject: "x", Text: "y"}); !errors.Is(err, ErrNoStartTLS) {
		t.Fatalf("%v", err)
	}
	srv.mu.Lock()
	defer srv.mu.Unlock()
	if len(srv.mails) != 0 {
		t.Fatal("sent in clear text")
	}
	// A certificate the client does not trust also stops the send.
	srv2 := newFakeSMTP(t, cert, true)
	s.Addr = srv2.ln.Addr().String()
	s.TLSConfig = nil
	if err := s.Notify(context.Background(), Message{Subject: "x", Text: "y"}); err == nil {
		t.Fatal("untrusted certificate accepted")
	}
}

/* ───────────────────────── Slack, Teams ───────────────────────── */

func TestSlackAndTeams(t *testing.T) {
	var mu sync.Mutex
	got := map[string]map[string]any{}
	var slackCalls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var b map[string]any
		json.NewDecoder(r.Body).Decode(&b)
		mu.Lock()
		got[r.URL.Path] = b
		mu.Unlock()
		switch r.URL.Path {
		case "/slack":
			if slackCalls.Add(1) == 1 {
				w.Header().Set("Retry-After", "3")
				w.WriteHeader(429)
				return
			}
			w.Write([]byte("ok"))
		case "/teams":
			w.WriteHeader(202)
		default:
			w.WriteHeader(404)
		}
	}))
	defer srv.Close()
	msg, _ := Render(Event{ID: "ev-2", Kind: KindWorkOrderBlocked, Title: "Fix <b>login</b> & more", Key: "GF-3",
		URL: "https://mc.example/wo/GF-3", Reason: "qa_retries_exhausted"})
	slack := &Slack{WebhookURL: srv.URL + "/slack"}
	err := slack.Notify(context.Background(), msg)
	var re *RetryableError
	if !errors.As(err, &re) || re.RetryAfter != 3*time.Second {
		t.Fatalf("429: %v", err)
	}
	if err := slack.Notify(context.Background(), msg); err != nil {
		t.Fatal(err)
	}
	text := got["/slack"]["blocks"].([]any)[0].(map[string]any)["text"].(map[string]any)["text"].(string)
	if !strings.Contains(text, "<https://mc.example/wo/GF-3|Blocked: GF-3 Fix &lt;b&gt;login&lt;/b&gt; &amp; more>") {
		t.Fatalf("slack text %q", text)
	}

	teams := &Teams{WebhookURL: srv.URL + "/teams"}
	if err := teams.Notify(context.Background(), msg); err != nil {
		t.Fatal(err)
	}
	att := got["/teams"]["attachments"].([]any)[0].(map[string]any)
	card := att["content"].(map[string]any)
	if att["contentType"] != "application/vnd.microsoft.card.adaptive" || card["type"] != "AdaptiveCard" ||
		card["actions"].([]any)[0].(map[string]any)["url"] != "https://mc.example/wo/GF-3" {
		t.Fatalf("teams %v", got["/teams"])
	}
	if err := (&Teams{WebhookURL: srv.URL + "/nope"}).Notify(context.Background(), msg); err == nil {
		t.Fatal("404 accepted")
	}
}

/* ───────────────────────── fan-out ───────────────────────── */

func TestFanout(t *testing.T) {
	a, b := &Recorder{Channel: "a"}, &Recorder{Channel: "b"}
	failing := &Recorder{Channel: "c", Err: errors.New("down")}
	f := &Fanout{Notifiers: []Notifier{a, b, failing}, Dedupe: NewMemoryDedupe(),
		Route: func(m Message, ch string) bool { return !(m.Kind == KindAlert && ch == "b") }}
	ctx := context.Background()
	m := Message{EventID: "ev-9", Kind: KindEscalation, Subject: "s"}
	err := f.Notify(ctx, m)
	if err == nil || !strings.Contains(err.Error(), "c: down") {
		t.Fatalf("%v", err)
	}
	// Retry: a and b are not sent again; c (released after failing) is retried.
	failing.Err = nil
	if err := f.Notify(ctx, m); err != nil {
		t.Fatal(err)
	}
	if len(a.Messages()) != 1 || len(b.Messages()) != 1 || len(failing.Messages()) != 1 {
		t.Fatalf("%d %d %d", len(a.Messages()), len(b.Messages()), len(failing.Messages()))
	}
	// Routing.
	_ = f.Notify(ctx, Message{EventID: "ev-10", Kind: KindAlert})
	if len(b.Messages()) != 1 || len(a.Messages()) != 2 {
		t.Fatal("route ignored")
	}

	// Quiet hours hold normal messages, not critical ones.
	night := time.Date(2026, 12, 7, 23, 30, 0, 0, time.UTC)
	f.Quiet = &QuietHours{Start: 22 * time.Hour, End: 7 * time.Hour}
	f.Now = func() time.Time { return night }
	if err := f.Notify(ctx, Message{EventID: "ev-11", Kind: KindEscalation}); !errors.Is(err, ErrQuietHours) {
		t.Fatalf("quiet: %v", err)
	}
	if err := f.Notify(ctx, Message{EventID: "ev-12", Kind: KindAlert, Severity: SeverityCritical}); err != nil {
		t.Fatal(err)
	}
	if !(QuietHours{Start: 22 * time.Hour, End: 7 * time.Hour}).Active(time.Date(2026, 1, 1, 6, 59, 0, 0, time.UTC)) ||
		(QuietHours{Start: 22 * time.Hour, End: 7 * time.Hour}).Active(time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)) {
		t.Fatal("quiet hours window")
	}
}

func TestTemplates(t *testing.T) {
	for kind := range Templates {
		m, err := Render(Event{ID: "e", Kind: kind, Title: "T", Key: "GF-1", URL: "https://x", Count: 3,
			Due: time.Date(2026, 12, 8, 9, 0, 0, 0, time.UTC)})
		if err != nil || m.Subject == "" || !strings.Contains(m.Text, "https://x") || strings.Contains(m.Subject, "\n") {
			t.Errorf("%s: %+v %v", kind, m, err)
		}
	}
	m, _ := Render(Event{Kind: KindQARetriesExhausted, Title: "T", Key: "GF-1", Count: 3})
	if !strings.Contains(m.Text, "3 times") {
		t.Fatal(m.Text)
	}
	if _, err := Render(Event{Kind: "unknown"}); err == nil {
		t.Fatal("unknown kind rendered")
	}
	custom := map[string]Template{"x": {Subject: "{{.Nope}}", Body: ""}}
	if _, err := RenderWith(custom, Event{Kind: "x"}); err == nil {
		t.Fatal("bad template field accepted")
	}
}
