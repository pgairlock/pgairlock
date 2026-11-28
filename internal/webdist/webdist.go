//go:build !webdist

// Package webdist exposes the console bundle embedded at release time.
// Build with -tags webdist after scripts/build-console.sh to embed it;
// without the tag FS returns nil and `pgairlock serve` needs --web-dir.
package webdist

import "io/fs"

// FS returns the embedded console, or nil when the binary was built without it.
func FS() fs.FS { return nil }
