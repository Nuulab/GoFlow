// Package version reports which GoFlow release a binary was built from.
//
// GoFlow versions every part of a release together: the Go module, the
// server and its embedded console, the goflow CLI, the side binaries, and
// the npm packages @nuulab/goflow and @nuulab/workflow-kit all share one
// version number (see CHANGELOG.md and the docs' Versioning page).
//
// Release builds stamp the exact version with
//
//	go build -ldflags "-X github.com/nuulab/goflow/pkg/version.Version=v0.3.0" ./cmd/server
//
// Without that, String falls back to the module version Go records for
// `go install github.com/nuulab/goflow/cmd/...@v0.3.0`, and then to
// Release plus "-dev" for builds from a source checkout.
package version

import (
	"runtime/debug"
	"strings"
)

// Release is the version this source tree is being developed as. It is
// bumped when a release is cut and must match CHANGELOG.md, sdk/js,
// sdk/workflow-kit, ui and docs/lib/version.ts (TestVersionsAgree checks).
const Release = "0.3.0"

// Version is stamped at build time with -ldflags "-X …/pkg/version.Version=v0.3.0".
var Version = ""

// String returns the version of the running binary, always with a leading
// "v": the stamped Version, else the module version from the build info,
// else "v" + Release + "-dev".
func String() string {
	if v := strings.TrimSpace(Version); v != "" {
		return withV(v)
	}
	if info, ok := debug.ReadBuildInfo(); ok {
		if v := info.Main.Version; v != "" && v != "(devel)" {
			return withV(v)
		}
	}
	return "v" + Release + "-dev"
}

// Info is the version and build details reported by /health and
// `goflow version`.
type Info struct {
	Version   string `json:"version"`
	Release   string `json:"release"`
	GoVersion string `json:"go_version,omitempty"`
	Commit    string `json:"commit,omitempty"`
	Modified  bool   `json:"modified,omitempty"`
}

// Get returns the running binary's version and, when Go recorded them, its
// toolchain and VCS revision.
func Get() Info {
	in := Info{Version: String(), Release: Release}
	if info, ok := debug.ReadBuildInfo(); ok {
		in.GoVersion = info.GoVersion
		for _, s := range info.Settings {
			switch s.Key {
			case "vcs.revision":
				in.Commit = s.Value
			case "vcs.modified":
				in.Modified = s.Value == "true"
			}
		}
	}
	return in
}

func withV(v string) string {
	if strings.HasPrefix(v, "v") {
		return v
	}
	return "v" + v
}
