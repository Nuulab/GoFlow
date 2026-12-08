package console

import (
	"embed"
	"io/fs"
)

// distFS holds the Vite build of the console UI.
//
// The "all:" prefix is needed so files Vite emits with a leading underscore are
// included. It also embeds dotfiles and the "._*" AppleDouble files macOS
// writes on some volumes; the static handler therefore refuses to serve any
// path with a segment starting with ".".
//
//go:embed all:dist
var distFS embed.FS

// embeddedAssets returns the embedded dist directory as an fs.FS rooted at its
// contents.
func embeddedAssets() fs.FS {
	sub, err := fs.Sub(distFS, "dist")
	if err != nil {
		// fs.Sub only fails for an invalid directory name, which "dist" is not.
		panic("console: embedded dist: " + err.Error())
	}
	return sub
}
