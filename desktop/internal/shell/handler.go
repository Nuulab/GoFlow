package shell

import (
	"embed"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"

	"github.com/nuulab/goflow/pkg/console"
)

//go:embed static/connect.html static/connect.js static/connect.css
var static embed.FS

// Handler serves everything the desktop web view loads. The web view talks
// only to this handler (Wails' asset server; there is no network listener):
//
//	/console/…          the console UI, embedded from pkg/console
//	/api/…              proxied to the connected factory with the token from
//	                    the keychain added here, so the web view never holds it
//	/desktop/           the connect screen (server URL and token)
//	/desktop/api/…      connect, disconnect, status
//	/                   the console when connected, else the connect screen
func Handler(s *Session) http.Handler {
	mux := http.NewServeMux()

	// The console's own sign-in is off: the shell authenticates every API
	// call with the keychain token instead.
	ui := console.New(console.Config{Mode: console.ModeOff})
	mux.Handle("/console/", ui.Handler())
	mux.Handle("/console", ui.Handler())

	proxy := apiProxy(s)
	mux.Handle("/api/", proxy)
	mux.Handle("/health", proxy)
	mux.Handle("/ready", proxy)
	mux.Handle("/ws", proxy)

	mux.HandleFunc("GET /desktop/{$}", func(w http.ResponseWriter, r *http.Request) {
		// The form uses fetch. Block native submissions even if the script fails to load.
		w.Header().Set("Content-Security-Policy", "default-src 'none'; script-src 'self'; style-src 'self'; connect-src 'self'; base-uri 'none'; frame-ancestors 'none'; form-action 'none'")
		http.ServeFileFS(w, r, static, "static/connect.html")
	})
	for _, asset := range []string{"connect.js", "connect.css"} {
		mux.HandleFunc("GET /desktop/"+asset, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("X-Content-Type-Options", "nosniff")
			http.ServeFileFS(w, r, static, "static/"+asset)
		})
	}
	mux.HandleFunc("GET /desktop/api/status", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"connected": s.Connected(), "server": s.Server()})
	})
	mux.HandleFunc("POST /desktop/api/connect", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Server string `json:"server"`
			Token  string `json:"token"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 64<<10)).Decode(&body); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON"})
			return
		}
		if err := s.Connect(r.Context(), body.Server, body.Token); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		// The token is never echoed back.
		writeJSON(w, http.StatusOK, map[string]any{"connected": true, "server": s.Server()})
	})
	mux.HandleFunc("POST /desktop/api/disconnect", func(w http.ResponseWriter, r *http.Request) {
		if err := s.Disconnect(); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"connected": false})
	})
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		target := "/desktop/"
		if s.Connected() {
			target = "/console/"
		}
		http.Redirect(w, r, target, http.StatusFound)
	})
	return mux
}

// apiProxy forwards /api/… to the connected factory. It drops any
// Authorization and Cookie the web view sends and adds the keychain token.
func apiProxy(s *Session) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		server, token, err := s.credentials()
		if err != nil {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "the desktop app is not connected to a factory", "code": "desktop_not_connected"})
			return
		}
		target, err := url.Parse(server)
		if err != nil {
			writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
			return
		}
		proxy := &httputil.ReverseProxy{
			Rewrite: func(pr *httputil.ProxyRequest) {
				pr.SetURL(target)
				pr.Out.Header.Del("Cookie")
				pr.Out.Header.Del("Origin")
				pr.Out.Header.Set("Authorization", "Bearer "+token)
			},
			ModifyResponse: func(resp *http.Response) error {
				resp.Header.Del("Set-Cookie") // no factory cookie reaches the web view
				return nil
			},
			FlushInterval: -1, // server-sent events stream through
			ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
				writeJSON(w, http.StatusBadGateway, map[string]string{"error": "cannot reach the factory: " + redact(err.Error(), token)})
			},
		}
		proxy.ServeHTTP(w, r)
	})
}

func redact(s, secret string) string {
	if secret == "" {
		return s
	}
	return strings.ReplaceAll(s, secret, "[redacted]")
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
