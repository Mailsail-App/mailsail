//go:build embedweb

// Package webui carries the built web frontend inside the binary. Build the
// frontend first (`pnpm --dir web build` writes to internal/webui/dist), then
// compile with `-tags embedweb`.
package webui

import (
	"embed"
	"io/fs"
)

//go:embed all:dist
var dist embed.FS

// FS returns the built frontend, or false when the binary was built without it.
func FS() (fs.FS, bool) {
	sub, err := fs.Sub(dist, "dist")
	if err != nil {
		return nil, false
	}
	return sub, true
}
