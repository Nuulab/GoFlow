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

// TestVersionsAgree checks the development version separately from published
// installation examples, which stay on the latest tag until release day.
func TestVersionsAgree(t *testing.T) {
	root := filepath.Join("..", "..")
	read := func(path string) []byte {
		t.Helper()
		data, err := os.ReadFile(filepath.Join(root, path))
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	for _, pkg := range []string{"sdk/js/package.json", "sdk/workflow-kit/package.json", "ui/package.json"} {
		var p struct{ Version string }
		if err := json.Unmarshal(read(pkg), &p); err != nil {
			t.Fatalf("%s: %v", pkg, err)
		}
		if p.Version != Release {
			t.Errorf("%s version %q, want %q (pkg/version.Release)", pkg, p.Version, Release)
		}
	}
	var spec struct{ Info struct{ Version string } }
	if err := json.Unmarshal(read("sdk/openapi.json"), &spec); err != nil {
		t.Fatal(err)
	}
	if spec.Info.Version != Release {
		t.Errorf("OpenAPI version %q, want %q", spec.Info.Version, Release)
	}
	if !strings.Contains(string(read("docs/lib/version.ts")), "export const GOFLOW_VERSION = '"+Release+"'") {
		t.Errorf("docs/lib/version.ts must set GOFLOW_VERSION to %q", Release)
	}
	crate := regexp.MustCompile(`(?m)^name = "goflow-client"\r?\nversion = "([^"]+)"`)
	heading := regexp.MustCompile(`(?m)^## \[?v?(\d+\.\d+\.\d+)\]?(?: |\r?$)`)
	for path, pattern := range map[string]*regexp.Regexp{
		"sdk/rust/Cargo.toml": crate,
		"sdk/rust/Cargo.lock": crate,
		"CHANGELOG.md":        heading,
		"sdk/js/CHANGELOG.md": heading,
	} {
		match := pattern.FindSubmatch(read(path))
		if match == nil || string(match[1]) != Release {
			t.Errorf("%s should report %s, got %q", path, Release, match)
		}
	}
}
