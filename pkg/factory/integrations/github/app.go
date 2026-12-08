package github

import (
	"context"
	"crypto"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// AppAuth authenticates as a GitHub App: it signs the App JWT (RS256, stdlib
// crypto) and mints installation tokens, cached per (installation,
// repositories, permissions) until five minutes before they expire.
type AppAuth struct {
	// AppID is the JWT issuer: the App's client id (recommended by GitHub)
	// or its numeric App id.
	AppID   string
	Key     *rsa.PrivateKey
	BaseURL string
	HTTP    *http.Client
	// Now is the clock (tests).
	Now func() time.Time

	mu    sync.Mutex
	cache map[string]*InstallationToken
}

// NewAppAuth parses pemKey (PKCS#1 "RSA PRIVATE KEY", as GitHub issues it,
// or PKCS#8) and returns an AppAuth.
func NewAppAuth(appID string, pemKey []byte) (*AppAuth, error) {
	if appID == "" {
		return nil, errors.New("github: app id required")
	}
	key, err := ParsePrivateKey(pemKey)
	if err != nil {
		return nil, err
	}
	return &AppAuth{AppID: appID, Key: key}, nil
}

// ParsePrivateKey decodes an RSA private key in PEM (PKCS#1 or PKCS#8).
func ParsePrivateKey(pemKey []byte) (*rsa.PrivateKey, error) {
	block, _ := pem.Decode(pemKey)
	if block == nil {
		return nil, errors.New("github: app key is not PEM")
	}
	if k, err := x509.ParsePKCS1PrivateKey(block.Bytes); err == nil {
		return k, nil
	}
	k, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, fmt.Errorf("github: parse app key: %w", err)
	}
	rk, ok := k.(*rsa.PrivateKey)
	if !ok {
		return nil, errors.New("github: app key is not RSA")
	}
	return rk, nil
}

func (a *AppAuth) now() time.Time {
	if a.Now != nil {
		return a.Now()
	}
	return time.Now()
}

// JWT returns an App JWT: RS256, iss = AppID, iat = now - 60 s (clock
// drift), exp = now + 9 minutes (GitHub's limit is 10).
func (a *AppAuth) JWT() (string, error) {
	if a.Key == nil {
		return "", errors.New("github: app has no key")
	}
	now := a.now()
	header, _ := json.Marshal(map[string]string{"alg": "RS256", "typ": "JWT"})
	claims, _ := json.Marshal(map[string]any{
		"iat": now.Add(-60 * time.Second).Unix(),
		"exp": now.Add(9 * time.Minute).Unix(),
		"iss": a.AppID,
	})
	enc := base64.RawURLEncoding
	signing := enc.EncodeToString(header) + "." + enc.EncodeToString(claims)
	h := sha256.Sum256([]byte(signing))
	sig, err := rsa.SignPKCS1v15(nil, a.Key, crypto.SHA256, h[:])
	if err != nil {
		return "", err
	}
	return signing + "." + enc.EncodeToString(sig), nil
}

// TokenOptions narrow an installation token (always one repository and a
// permission subset).
type TokenOptions struct {
	RepositoryIDs []int64           `json:"repository_ids,omitempty"`
	Repositories  []string          `json:"repositories,omitempty"` // names without owner
	Permissions   map[string]string `json:"permissions,omitempty"`  // {"checks":"write"}
}

func (o *TokenOptions) cacheKey(inst int64) string {
	var b strings.Builder
	b.WriteString(strconv.FormatInt(inst, 10))
	if o == nil {
		return b.String()
	}
	ids := append([]int64(nil), o.RepositoryIDs...)
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	for _, id := range ids {
		b.WriteString("|r" + strconv.FormatInt(id, 10))
	}
	names := append([]string(nil), o.Repositories...)
	sort.Strings(names)
	for _, n := range names {
		b.WriteString("|n" + n)
	}
	perms := make([]string, 0, len(o.Permissions))
	for k, v := range o.Permissions {
		perms = append(perms, k+"="+v)
	}
	sort.Strings(perms)
	for _, p := range perms {
		b.WriteString("|p" + p)
	}
	return b.String()
}

// InstallationToken is a minted token. It is never written to disk.
type InstallationToken struct {
	Token       string            `json:"token"`
	ExpiresAt   time.Time         `json:"expires_at"`
	Permissions map[string]string `json:"permissions,omitempty"`
}

// RefreshMargin is how long before expiry a cached token is replaced.
const RefreshMargin = 5 * time.Minute

func (a *AppAuth) client() *Client {
	return &Client{BaseURL: a.BaseURL, HTTP: a.HTTP}
}

func (a *AppAuth) appRequest(ctx context.Context, method, path string, body, out any) error {
	jwt, err := a.JWT()
	if err != nil {
		return err
	}
	c := a.client()
	_, err = doJSON(ctx, c.httpClient(), method, c.base()+path, "Bearer "+jwt, body, out)
	if ae, ok := err.(*APIError); ok {
		ae.Path = path
	}
	return err
}

// InstallationToken returns a cached or freshly minted installation token
// (POST /app/installations/{id}/access_tokens).
func (a *AppAuth) InstallationToken(ctx context.Context, installationID int64, opts *TokenOptions) (*InstallationToken, error) {
	key := opts.cacheKey(installationID)
	a.mu.Lock()
	if t, ok := a.cache[key]; ok && a.now().Add(RefreshMargin).Before(t.ExpiresAt) {
		a.mu.Unlock()
		return t, nil
	}
	a.mu.Unlock()

	var body any
	if opts != nil {
		body = opts
	}
	var tok InstallationToken
	if err := a.appRequest(ctx, http.MethodPost,
		"/app/installations/"+strconv.FormatInt(installationID, 10)+"/access_tokens", body, &tok); err != nil {
		return nil, err
	}
	if tok.Token == "" {
		return nil, errors.New("github: empty installation token")
	}
	a.mu.Lock()
	if a.cache == nil {
		a.cache = map[string]*InstallationToken{}
	}
	a.cache[key] = &tok
	a.mu.Unlock()
	return &tok, nil
}

// TokenSource returns a TokenSource minting installation tokens on demand.
func (a *AppAuth) TokenSource(installationID int64, opts *TokenOptions) TokenSource {
	return func(ctx context.Context) (string, error) {
		t, err := a.InstallationToken(ctx, installationID, opts)
		if err != nil {
			return "", err
		}
		return t.Token, nil
	}
}

// Client returns a Client authenticated as the installation.
func (a *AppAuth) Client(installationID int64, opts *TokenOptions) *Client {
	return &Client{BaseURL: a.BaseURL, HTTP: a.HTTP, Token: a.TokenSource(installationID, opts)}
}

// RepoInstallation looks up the App's installation id on owner/repo
// (GET /repos/{o}/{r}/installation, App JWT).
func (a *AppAuth) RepoInstallation(ctx context.Context, owner, repo string) (int64, error) {
	var out struct {
		ID int64 `json:"id"`
	}
	if err := a.appRequest(ctx, http.MethodGet, repoPath(owner, repo)+"/installation", nil, &out); err != nil {
		return 0, err
	}
	return out.ID, nil
}

// Forget drops every cached token (after a revoke or an incident).
func (a *AppAuth) Forget() {
	a.mu.Lock()
	a.cache = nil
	a.mu.Unlock()
}

// RevokeToken revokes an installation token with the token itself
// (DELETE /installation/token).
func RevokeToken(ctx context.Context, baseURL string, hc *http.Client, token string) error {
	c := &Client{BaseURL: baseURL, HTTP: hc, Token: StaticToken(token)}
	return c.do(ctx, http.MethodDelete, "/installation/token", nil, nil)
}
