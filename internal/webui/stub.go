//go:build !embedweb

// Package webui carries the built web frontend inside the binary. This stub
// is compiled when the frontend has not been embedded (plain `go build`).
package webui

import "io/fs"

// FS returns the built frontend, or false when the binary was built without it.
func FS() (fs.FS, bool) { return nil, false }
