package sandbox

import (
	"fmt"
	"regexp"
	"strings"
)

// ImageRef is a parsed image reference.
type ImageRef struct {
	// Repository is the normalised name with its registry, e.g.
	// "docker.io/library/alpine" or "ghcr.io/acme/sandbox-go".
	Repository string
	Tag        string // "" when absent
	Digest     string // "sha256:<64 hex>" or ""
}

// Pinned reports whether the reference names a digest.
func (r ImageRef) Pinned() bool { return r.Digest != "" }

var (
	reDigest   = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)
	reTag      = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]{0,127}$`)
	rePathPart = regexp.MustCompile(`^[a-z0-9]+(?:(?:[._]|__|-+)[a-z0-9]+)*$`)
	reDomain   = regexp.MustCompile(`^[a-z0-9.-]+(:[0-9]+)?$`)
)

// ParseImageRef parses and normalises an image reference the way Docker does:
// a name without a registry is on docker.io, and a one-part docker.io name is
// under library/.
func ParseImageRef(ref string) (ImageRef, error) {
	var out ImageRef
	name := ref
	if i := strings.IndexByte(ref, '@'); i >= 0 {
		name, out.Digest = ref[:i], ref[i+1:]
		if !reDigest.MatchString(out.Digest) {
			return ImageRef{}, fmt.Errorf("bad digest %q", out.Digest)
		}
	}
	if i := strings.LastIndexByte(name, ':'); i > strings.LastIndexByte(name, '/') {
		name, out.Tag = name[:i], name[i+1:]
		if !reTag.MatchString(out.Tag) {
			return ImageRef{}, fmt.Errorf("bad tag %q", out.Tag)
		}
	}
	if name == "" {
		return ImageRef{}, fmt.Errorf("empty name")
	}
	parts := strings.Split(name, "/")
	domain := "docker.io"
	if len(parts) > 1 && (strings.ContainsAny(parts[0], ".:") || parts[0] == "localhost") {
		domain, parts = parts[0], parts[1:]
		if !reDomain.MatchString(domain) {
			return ImageRef{}, fmt.Errorf("bad registry %q", domain)
		}
	}
	for _, p := range parts {
		if !rePathPart.MatchString(p) {
			return ImageRef{}, fmt.Errorf("bad name component %q", p)
		}
	}
	if domain == "docker.io" && len(parts) == 1 {
		parts = append([]string{"library"}, parts...)
	}
	out.Repository = domain + "/" + strings.Join(parts, "/")
	return out, nil
}

// repoMatches reports whether repo is prefix itself or under it, on a path
// boundary. The prefix is normalised like a reference.
func repoMatches(repo, prefix string) bool {
	prefix = strings.TrimSuffix(prefix, "/")
	if prefix == "" {
		return false
	}
	if pr, err := ParseImageRef(prefix); err == nil && pr.Tag == "" && pr.Digest == "" {
		if repo == pr.Repository {
			return true
		}
	}
	return repo == prefix || strings.HasPrefix(repo, prefix+"/")
}
