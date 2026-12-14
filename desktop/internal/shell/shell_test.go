package shell

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nuulab/goflow/pkg/factory"
)

// fakeFactory answers /api/factory/v1/stats for token "secret" and echoes
// what reached it on /api/factory/v1/echo.
func fakeFactory(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer secret" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/api/factory/v1/stats":
			_, _ = io.WriteString(w, `{}`)
		case "/api/factory/v1/echo":
			http.SetCookie(w, &http.Cookie{Name: "factory", Value: "x"})
			_ = json.NewEncoder(w).Encode(map[string]string{"cookie": r.Header.Get("Cookie"), "path": r.URL.Path, "query": r.URL.RawQuery})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestNormalizeServer(t *testing.T) {
	for in, want := range map[string]string{
		"https://f.example.com/":  "https://f.example.com",
		"http://localhost:8080":   "http://localhost:8080",
		"http://127.0.0.1:8080/x": "http://127.0.0.1:8080/x",
	} {
		if got, err := NormalizeServer(in); err != nil || got != want {
			t.Errorf("NormalizeServer(%q) = %q, %v", in, got, err)
		}
	}
	for _, bad := range []string{"", "f.example.com", "http://f.example.com", "https://u:p@f.example.com", "https://f.example.com/?a=1"} {
		if _, err := NormalizeServer(bad); err == nil {
			t.Errorf("NormalizeServer(%q) accepted", bad)
		}
	}
}

func TestConnectPageCSP(t *testing.T) {
	h := Handler(NewSession(&MemoryKeychain{}, filepath.Join(t.TempDir(), "desktop.json"), nil))
	get := func(path string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		if w.Code != http.StatusOK {
			t.Fatalf("%s: %d", path, w.Code)
		}
		return w
	}
	page := get("/desktop/")
	policy := strings.Split(page.Header().Get("Content-Security-Policy"), "; ")
	for _, directive := range []string{"default-src 'none'", "script-src 'self'", "style-src 'self'", "connect-src 'self'", "form-action 'none'", "frame-ancestors 'none'", "base-uri 'none'"} {
		if !slices.Contains(policy, directive) {
			t.Errorf("missing %q in %v", directive, policy)
		}
	}
	html := page.Body.String()
	if strings.Contains(html, "<script>") || strings.Contains(html, "<style>") {
		t.Error("inline assets would be blocked on the connection screen")
	}
	for path, kind := range map[string]string{"/desktop/connect.js": "javascript", "/desktop/connect.css": "text/css"} {
		asset := get(path)
		if !strings.Contains(html, `"`+path+`"`) || asset.Body.Len() == 0 || !strings.Contains(asset.Header().Get("Content-Type"), kind) {
			t.Errorf("missing or invalid asset %s", path)
		}
	}
}

func TestConnectProxyDisconnect(t *testing.T) {
	srv := fakeFactory(t)
	kc := &MemoryKeychain{}
	cfg := filepath.Join(t.TempDir(), "desktop.json")
	s := NewSession(kc, cfg, srv.Client())
	h := Handler(s)

	do := func(method, path, body string, hdr map[string]string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		for k, v := range hdr {
			r.Header.Set(k, v)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}

	if w := do("GET", "/", "", nil); w.Code != http.StatusFound || w.Header().Get("Location") != "/desktop/" {
		t.Fatalf("/ before connect: %d %s", w.Code, w.Header().Get("Location"))
	}
	if w := do("GET", "/api/factory/v1/echo", "", nil); w.Code != http.StatusUnauthorized || !strings.Contains(w.Body.String(), "desktop_not_connected") {
		t.Fatalf("proxy before connect: %d %s", w.Code, w.Body)
	}
	if w := do("GET", "/desktop/", "", nil); w.Code != 200 || !strings.Contains(w.Body.String(), "Connect to a GoFlow factory") {
		t.Fatalf("connect page: %d", w.Code)
	}
	if w := do("POST", "/desktop/api/connect", fmt.Sprintf(`{"server":%q,"token":"wrong"}`, srv.URL), nil); w.Code != 400 || !strings.Contains(w.Body.String(), "refused") {
		t.Fatalf("wrong token: %d %s", w.Code, w.Body)
	}
	w := do("POST", "/desktop/api/connect", fmt.Sprintf(`{"server":%q,"token":"secret"}`, srv.URL), nil)
	if w.Code != 200 || strings.Contains(w.Body.String(), "secret") {
		t.Fatalf("connect: %d %s", w.Code, w.Body)
	}
	if tok, _ := kc.Get(KeychainService, srv.URL); tok != "secret" {
		t.Fatalf("keychain holds %q", tok)
	}
	// A new session reads the server from the config file and the token from the keychain.
	if !NewSession(kc, cfg, nil).Connected() {
		t.Fatal("session not restored")
	}

	w = do("GET", "/api/factory/v1/echo?a=1", "", map[string]string{"Cookie": "webview=1", "Authorization": "Bearer evil"})
	if w.Code != 200 {
		t.Fatalf("proxy: %d %s", w.Code, w.Body)
	}
	var echo map[string]string
	_ = json.Unmarshal(w.Body.Bytes(), &echo)
	if echo["cookie"] != "" || echo["query"] != "a=1" || echo["path"] != "/api/factory/v1/echo" {
		t.Errorf("proxied request: %v", echo)
	}
	if w.Header().Get("Set-Cookie") != "" || strings.Contains(w.Body.String(), "secret") {
		t.Error("the factory's cookie or the token reached the web view")
	}
	if w := do("GET", "/", "", nil); w.Header().Get("Location") != "/console/" {
		t.Fatalf("/ after connect: %s", w.Header().Get("Location"))
	}

	if w := do("POST", "/desktop/api/disconnect", "", nil); w.Code != 200 {
		t.Fatalf("disconnect: %d", w.Code)
	}
	if _, err := kc.Get(KeychainService, srv.URL); err != ErrNoSecret {
		t.Fatalf("token left in keychain: %v", err)
	}
	if w := do("GET", "/api/factory/v1/echo", "", nil); w.Code != http.StatusUnauthorized {
		t.Fatalf("proxy after disconnect: %d", w.Code)
	}
}

func TestWatcherNotifiesNeedsYou(t *testing.T) {
	events := make(chan factory.Event, 8)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer secret" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if r.URL.Path == "/api/factory/v1/stats" {
			_, _ = io.WriteString(w, `{}`)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(200)
		w.(http.Flusher).Flush()
		for {
			select {
			case <-r.Context().Done():
				return
			case e := <-events:
				b, _ := json.Marshal(e)
				fmt.Fprintf(w, "id: %d\ndata: %s\n\n", e.Seq, b)
				w.(http.Flusher).Flush()
			}
		}
	}))
	defer srv.Close()

	s := NewSession(&MemoryKeychain{}, filepath.Join(t.TempDir(), "d.json"), nil)
	if err := s.Connect(context.Background(), srv.URL, "secret"); err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var got []string
	wt := &Watcher{Session: s, Retry: 10 * time.Millisecond, Notifier: NotifierFunc(func(id, title, body string) error {
		mu.Lock()
		defer mu.Unlock()
		got = append(got, title)
		return nil
	})}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go wt.Run(ctx)

	approval := factory.Approval{ID: "a1", Status: factory.ApprovalPending, HeadSHA: "8d41e07c2b9a6f5e"}
	events <- factory.Event{Seq: 1, Type: factory.EventApprovalRequested, Data: approval}
	events <- factory.Event{Seq: 2, Type: factory.EventApprovalRequested, Data: approval} // duplicate
	events <- factory.Event{Seq: 3, Type: factory.EventMissionUpdated, Data: factory.Mission{ID: "m1", Key: "GF-M1", Status: factory.MissionInProgress}}
	events <- factory.Event{Seq: 4, Type: factory.EventMissionUpdated, Data: factory.Mission{ID: "m1", Key: "GF-M1", Status: factory.MissionBlocked, BlockedReason: "qa_retries_exhausted"}}

	deadline := time.Now().Add(5 * time.Second)
	for {
		mu.Lock()
		n := len(got)
		mu.Unlock()
		if n >= 2 || time.Now().After(deadline) {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	time.Sleep(50 * time.Millisecond)
	mu.Lock()
	defer mu.Unlock()
	if len(got) != 2 || got[0] != "Review needed" || got[1] != "GF-M1 is blocked" {
		t.Fatalf("notifications = %q", got)
	}
}
