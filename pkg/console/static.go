package console

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"io/fs"
	"mime"
	"net/http"
	"path"
	"strings"
	"time"
)

const indexFile = "index.html"

// Cache policies for static files.
const (
	cacheImmutable  = "public, max-age=31536000, immutable" // Vite hashed output
	cacheRevalidate = "no-cache"                            // index.html / SPA fallback
	cacheShort      = "public, max-age=3600"                // other root files
)

// contentSecurityPolicy is sent with every HTML response.
const contentSecurityPolicy = "default-src 'self'; img-src 'self' data:; style-src 'self' 'unsafe-inline'; " +
	"font-src 'self' data:; connect-src 'self'; frame-ancestors 'none'; base-uri 'self'; form-action 'self'"

// serveStatic serves rel (a cleaned path relative to the prefix, without a
// leading slash) from the UI build, falling back to index.html for
// extension-less paths so client-side routes work.
func (c *Console) serveStatic(w http.ResponseWriter, r *http.Request, rel string) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if rel == "" {
		c.serveIndex(w, r)
		return
	}
	// Never serve dotfiles. This also covers the "._*" AppleDouble files that
	// "go:embed all:" picks up on macOS volumes.
	if !fs.ValidPath(rel) || strings.Contains(rel, `\`) {
		http.NotFound(w, r)
		return
	}
	for _, seg := range strings.Split(rel, "/") {
		if strings.HasPrefix(seg, ".") {
			http.NotFound(w, r)
			return
		}
	}

	if info, err := fs.Stat(c.assets, rel); err == nil && info.Mode().IsRegular() {
		cache := cacheShort
		switch {
		case rel == indexFile:
			cache = cacheRevalidate
		case strings.HasPrefix(rel, "assets/"):
			cache = cacheImmutable
		}
		c.serveFile(w, r, rel, cache)
		return
	}

	// Missing file. Paths that look like files fail loudly so broken asset
	// links are noticed; everything else is a client-side route.
	if path.Ext(rel) != "" {
		http.NotFound(w, r)
		return
	}
	c.serveIndex(w, r)
}

func (c *Console) serveIndex(w http.ResponseWriter, r *http.Request) {
	if _, err := fs.Stat(c.assets, indexFile); err != nil {
		http.Error(w, "console UI not built", http.StatusNotFound)
		return
	}
	c.serveFile(w, r, indexFile, cacheRevalidate)
}

// serveFile writes the asset at name with the given Cache-Control policy.
// http.ServeContent handles HEAD, ranges and conditional requests.
func (c *Console) serveFile(w http.ResponseWriter, r *http.Request, name, cacheControl string) {
	data, err := fs.ReadFile(c.assets, name)
	if err != nil {
		http.NotFound(w, r)
		return
	}

	ctype := mime.TypeByExtension(path.Ext(name))
	if ctype == "" {
		ctype = http.DetectContentType(data)
	}

	h := w.Header()
	h.Set("Content-Type", ctype)
	h.Set("Cache-Control", cacheControl)
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("ETag", c.etag(name, data))
	if strings.HasPrefix(ctype, "text/html") {
		h.Set("Referrer-Policy", "same-origin")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Content-Security-Policy", contentSecurityPolicy)
	}
	http.ServeContent(w, r, name, time.Time{}, bytes.NewReader(data))
}

// etag returns a strong ETag for the asset, cached because the asset FS is
// immutable for the life of the Console.
func (c *Console) etag(name string, data []byte) string {
	if v, ok := c.etags.Load(name); ok {
		return v.(string)
	}
	sum := sha256.Sum256(data)
	tag := `"` + base64.RawURLEncoding.EncodeToString(sum[:12]) + `"`
	c.etags.Store(name, tag)
	return tag
}
