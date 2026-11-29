//go:build !webdist

// Package web embeds the built console (web/dist) when the binary is built
// with -tags webdist (scripts/build-console.sh builds dist first).
package web

import "io/fs"

// Dist returns the built console, or nil if this binary has none. Without
// -tags webdist, serve shows a page explaining how to build it.
func Dist() fs.FS { return nil }
