package shell

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// KeychainService names the shell's entries in the OS keychain; the account
// is the factory's base URL.
const KeychainService = "goflow-desktop"

// Session is the connection to one GoFlow factory: its URL (a plain setting,
// in a JSON file) and its API token (in the keychain).
type Session struct {
	keychain   Keychain
	configPath string
	client     *http.Client

	mu     sync.Mutex
	server string
}

// NewSession loads the saved server URL from configPath (if any).
func NewSession(kc Keychain, configPath string, client *http.Client) *Session {
	if client == nil {
		client = &http.Client{Timeout: 15 * time.Second}
	}
	s := &Session{keychain: kc, configPath: configPath, client: client}
	if data, err := os.ReadFile(configPath); err == nil {
		var cfg struct {
			Server string `json:"server"`
		}
		if json.Unmarshal(data, &cfg) == nil {
			s.server = cfg.Server
		}
	}
	return s
}

// DefaultConfigPath is <user config dir>/GoFlow/desktop.json.
func DefaultConfigPath() string {
	dir, err := os.UserConfigDir()
	if err != nil {
		dir = "."
	}
	return filepath.Join(dir, "GoFlow", "desktop.json")
}

// NormalizeServer checks a factory URL and strips its trailing slash. Only
// https is accepted, except for loopback hosts.
func NormalizeServer(raw string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" {
		return "", fmt.Errorf("%q is not a URL", raw)
	}
	host := u.Hostname()
	loopback := host == "localhost" || host == "127.0.0.1" || host == "::1"
	if u.Scheme != "https" && !(u.Scheme == "http" && loopback) {
		return "", errors.New("use https (http is allowed only for localhost)")
	}
	if u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return "", errors.New("the URL must not carry credentials, a query or a fragment")
	}
	u.Path = strings.TrimRight(u.Path, "/")
	return u.String(), nil
}

// Connect checks the token against the factory and, when it works, stores it
// in the keychain and remembers the server.
func (s *Session) Connect(ctx context.Context, server, token string) error {
	server, err := NormalizeServer(server)
	if err != nil {
		return err
	}
	token = strings.TrimSpace(token)
	if token == "" {
		return errors.New("a token is required")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, server+"/api/factory/v1/stats", nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := s.client.Do(req)
	if err != nil {
		return fmt.Errorf("cannot reach %s: %w", server, err)
	}
	resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
		return errors.New("the factory refused the token")
	case resp.StatusCode >= 300:
		return fmt.Errorf("%s answered %s; is it a GoFlow factory?", server, resp.Status)
	}
	if err := s.keychain.Set(KeychainService, server, token); err != nil {
		return fmt.Errorf("keychain: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(s.configPath), 0o700); err != nil {
		return err
	}
	data, _ := json.Marshal(map[string]string{"server": server})
	if err := os.WriteFile(s.configPath, data, 0o600); err != nil {
		return err
	}
	s.mu.Lock()
	old := s.server
	s.server = server
	s.mu.Unlock()
	if old != "" && old != server {
		_ = s.keychain.Delete(KeychainService, old)
	}
	return nil
}

// Disconnect forgets the token and the server.
func (s *Session) Disconnect() error {
	s.mu.Lock()
	server := s.server
	s.server = ""
	s.mu.Unlock()
	if server != "" {
		if err := s.keychain.Delete(KeychainService, server); err != nil {
			return err
		}
	}
	if err := os.Remove(s.configPath); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

// Server returns the connected factory's URL, or "".
func (s *Session) Server() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.server
}

// credentials returns the server and its token from the keychain.
func (s *Session) credentials() (server, token string, err error) {
	server = s.Server()
	if server == "" {
		return "", "", ErrNoSecret
	}
	token, err = s.keychain.Get(KeychainService, server)
	return server, token, err
}

// Connected reports whether a server and its token are present.
func (s *Session) Connected() bool {
	_, _, err := s.credentials()
	return err == nil
}
