//go:build webdist

// Package web embeds the built console (web/dist) when the binary is built
// with -tags webdist (scripts/build-console.sh builds dist first).
package web

import (
	"embed"
	"io/fs"
)

//go:embed all:dist
var dist embed.FS

// Dist returns the built console, or nil if this binary has none.
func Dist() fs.FS {
	sub, err := fs.Sub(dist, "dist")
	if err != nil {
		return nil
	}
	return sub
}
