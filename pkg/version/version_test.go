package version

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func TestString(t *testing.T) {
	old := Version
	t.Cleanup(func() { Version = old })
	Version = "0.9.1"
	if got := String(); got != "v0.9.1" {
		t.Fatalf("String() = %q", got)
	}
	Version = ""
	if got := String(); !strings.HasPrefix(got, "v") {
		t.Fatalf("String() = %q, want a v-prefixed version", got)
	}
	if Get().Release != Release {
		t.Fatal("Get().Release")
	}
}

// TestVersionsAgree keeps every versioned part of the repository on the same
// release: the npm packages, the console, the docs' version badge and the
// newest CHANGELOG entry.
func TestVersionsAgree(t *testing.T) {
	root := filepath.Join("..", "..")
	for _, pkg := range []string{"sdk/js/package.json", "sdk/workflow-kit/package.json", "ui/package.json"} {
		data, err := os.ReadFile(filepath.Join(root, pkg))
		if err != nil {
			t.Fatal(err)
		}
		var p struct{ Version string }
		if err := json.Unmarshal(data, &p); err != nil {
			t.Fatalf("%s: %v", pkg, err)
		}
		if p.Version != Release {
			t.Errorf("%s version %q, want %q (pkg/version.Release)", pkg, p.Version, Release)
		}
	}
	docs, err := os.ReadFile(filepath.Join(root, "docs/lib/version.ts"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(docs), "'"+Release+"'") {
		t.Errorf("docs/lib/version.ts does not say %q", Release)
	}
	changelog, err := os.ReadFile(filepath.Join(root, "CHANGELOG.md"))
	if err != nil {
		t.Fatal(err)
	}
	first := regexp.MustCompile(`(?m)^## \[?v?(\d+\.\d+\.\d+)`).FindSubmatch(changelog)
	if first == nil || string(first[1]) != Release {
		t.Errorf("the newest CHANGELOG.md entry should be %s, got %q", Release, first)
	}
}
